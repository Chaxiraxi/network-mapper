package main

import (
	"context"
	"database/sql"
	"math"
	"strconv"
	"strings"
)

const (
	minEmptyCoverageZoom = 12
	emptyCoverageSides   = 4
	emptyCoverageWidth   = 9
	maxEmptyCoverageScan = 1 << 17
	maxEmptySpatialProbe = 129
)

type emptyMapBand struct {
	box             mercatorBox
	probe           []mercatorBox
	empty           bool
	needsScopedRead bool
}

func privateEmptyCoverage(ctx context.Context, tx *sql.Tx, query mapQuery, account string,
	grid mapViewGrid) ([][4]float64, error) {
	if grid.z < minEmptyCoverageZoom || query.transport.includeExtent || len(grid.view) == 0 {
		return nil, nil
	}
	var count int
	// Scope the cost bound to this account. A crowded region belonging to other
	// accounts cannot change whether these empty rectangles are certified.
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM (
		SELECT 1 FROM map_segments INDEXED BY map_segments_trip WHERE account_id=? LIMIT ?
	)`, account, maxEmptyCoverageScan+1).Scan(&count)
	if err != nil || count > maxEmptyCoverageScan {
		return nil, err
	}
	viewport := *query.bbox
	cell := math.Ldexp(1, -grid.z)
	margin := cell
	if grid.hex {
		margin *= 2
	}
	width := viewport.east - viewport.west
	if math.Abs(width) >= 360 {
		return nil, nil
	}
	if width < 0 {
		width += 360
	}
	west := (viewport.west + 180) / 360
	north, south := mercator(viewport.north, 0).y, mercator(viewport.south, 0).y
	base := mercatorBox{west, north, west + width/360, south}
	buffer := emptyCoverageWidth * cell
	outer := growEmptyCoverageBox(base, buffer)
	bands := newEmptyMapBands(base, outer, margin)
	if len(bands) == 0 {
		return nil, nil
	}
	if count > 0 {
		if err := resolveEmptyMapBands(ctx, tx, query, account, bands); err != nil {
			return nil, err
		}
		if err := scanUnresolvedEmptyMapBands(ctx, tx, query, account, base, outer, margin, bands); err != nil {
			return nil, err
		}
	}
	result := make([][4]float64, 0, len(bands))
	for _, band := range bands {
		if band.empty {
			b := band.box
			result = append(result, [4]float64{b.minX*360 - 180, geographic(mapPoint{0, b.maxY})[0],
				b.maxX*360 - 180, geographic(mapPoint{0, b.minY})[0]})
		}
	}
	return result, nil
}

func resolveEmptyMapBands(ctx context.Context, tx *sql.Tx, query mapQuery, account string, bands []emptyMapBand) error {
	var values []string
	var args []any
	for i, band := range bands {
		for _, box := range band.probe {
			values = append(values, "(?,?,?,?,?)")
			args = append(args, i, box.minX, box.maxX, box.minY, box.maxY)
		}
	}
	condition, scopeArgs := query.conditions(account)
	args = append(args, scopeArgs...)
	// Stop after a bounded number of candidates per rectangle. A crowded
	// shared index can force the account-local fallback, but cannot change the
	// proof. Compare exact geometric bounds after the RTree's rounded bounds.
	candidates := `SELECT b.id FROM map_segment_boxes b WHERE b.max_x>=p.x0 AND b.min_x<=p.x1
		AND b.max_y>=p.y0 AND b.min_y<=p.y1 LIMIT ` + strconv.Itoa(maxEmptySpatialProbe)
	rows, err := tx.QueryContext(ctx, `WITH probe(band,x0,x1,y0,y1) AS (VALUES `+strings.Join(values, ",")+`)
		SELECT p.band,
			CASE WHEN EXISTS (
				SELECT 1 FROM (`+candidates+`) AS candidate CROSS JOIN map_segments m ON m.id=candidate.id
				WHERE `+condition+` AND max(m.x0,m.x1)>=p.x0 AND min(m.x0,m.x1)<=p.x1
					AND max(m.y0,m.y1)>=p.y0 AND min(m.y0,m.y1)<=p.y1
			) THEN 1 WHEN (SELECT count(*) FROM (`+candidates+`)) >= `+strconv.Itoa(maxEmptySpatialProbe)+`
			THEN -1 ELSE 0 END FROM probe p`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, status int
		if err := rows.Scan(&id, &status); err != nil {
			return err
		}
		if status == 1 {
			bands[id].empty = false
		} else if status == -1 {
			bands[id].needsScopedRead = true
		}
	}
	return rows.Err()
}

func scanUnresolvedEmptyMapBands(ctx context.Context, tx *sql.Tx, query mapQuery, account string,
	base, outer mercatorBox, margin float64, bands []emptyMapBand) error {
	left := 0
	for _, band := range bands {
		if band.empty && band.needsScopedRead {
			left++
		}
	}
	if left == 0 {
		return nil
	}
	probeOuter := wrapEmptyCoverageBox(growEmptyCoverageBox(outer, margin))
	probeInner := wrapEmptyCoverageBox(growEmptyCoverageBox(base, -margin))
	condition, args := query.conditions(account)
	// One scoped read of the perimeter, with the inner rectangle removed.
	// Bounding-box overlap is conservative, including exact cell boundaries.
	condition, args = appendEmptyCoverageFilter(condition, args, probeOuter,
		"(max(m.x0,m.x1)>=? AND min(m.x0,m.x1)<=? AND max(m.y0,m.y1)>=? AND min(m.y0,m.y1)<=?)", false)
	condition, args = appendEmptyCoverageFilter(condition, args, probeInner,
		"(min(m.x0,m.x1)>? AND max(m.x0,m.x1)<? AND min(m.y0,m.y1)>? AND max(m.y0,m.y1)<?)", true)
	rows, err := tx.QueryContext(ctx, `SELECT min(m.x0,m.x1),max(m.x0,m.x1),min(m.y0,m.y1),max(m.y0,m.y1)
		FROM map_segments m INDEXED BY map_segments_trip WHERE `+condition, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for left > 0 && rows.Next() {
		var piece mercatorBox
		if err := rows.Scan(&piece.minX, &piece.maxX, &piece.minY, &piece.maxY); err != nil {
			return err
		}
		for i := range bands {
			band := &bands[i]
			if !band.empty || !band.needsScopedRead {
				continue
			}
			for _, probe := range band.probe {
				if piece.maxX >= probe.minX && piece.minX <= probe.maxX &&
					piece.maxY >= probe.minY && piece.minY <= probe.maxY {
					band.empty = false
					left--
					break
				}
			}
		}
	}
	return rows.Err()
}

func appendEmptyCoverageFilter(condition string, args []any, boxes []mercatorBox, predicate string, exclude bool) (string, []any) {
	if len(boxes) == 0 {
		return condition, args
	}
	match := make([]string, 0, len(boxes))
	for _, box := range boxes {
		match = append(match, predicate)
		args = append(args, box.minX, box.maxX, box.minY, box.maxY)
	}
	condition += " AND "
	if exclude {
		condition += "NOT "
	}
	return condition + "(" + strings.Join(match, " OR ") + ")", args
}

func growEmptyCoverageBox(box mercatorBox, margin float64) mercatorBox {
	return mercatorBox{box.minX - margin, max(0, box.minY-margin), box.maxX + margin, min(1, box.maxY+margin)}
}

func wrapEmptyCoverageBox(box mercatorBox) []mercatorBox {
	width := box.maxX - box.minX
	if width <= 0 || box.minY >= box.maxY {
		return nil
	}
	if width >= 1 {
		return []mercatorBox{{0, box.minY, 1, box.maxY}}
	}
	x := box.minX - math.Floor(box.minX)
	if x+width <= 1 {
		return []mercatorBox{{x, box.minY, x + width, box.maxY}}
	}
	return []mercatorBox{{x, box.minY, 1, box.maxY}, {0, box.minY, x + width - 1, box.maxY}}
}

func newEmptyMapBands(base, outer mercatorBox, margin float64) []emptyMapBand {
	bands := make([]emptyMapBand, 0, 4*emptyCoverageSides)
	add := func(box mercatorBox) {
		if box.minX < box.maxX && box.minY < box.maxY {
			bands = append(bands, emptyMapBand{box: box, probe: wrapEmptyCoverageBox(growEmptyCoverageBox(box, margin)), empty: true})
		}
	}
	for i := range emptyCoverageSides {
		x0 := outer.minX + (outer.maxX-outer.minX)*float64(i)/emptyCoverageSides
		x1 := outer.minX + (outer.maxX-outer.minX)*float64(i+1)/emptyCoverageSides
		y0 := base.minY + (base.maxY-base.minY)*float64(i)/emptyCoverageSides
		y1 := base.minY + (base.maxY-base.minY)*float64(i+1)/emptyCoverageSides
		add(mercatorBox{x0, outer.minY, x1, base.minY})
		add(mercatorBox{x0, base.maxY, x1, outer.maxY})
		add(mercatorBox{outer.minX, y0, base.minX, y1})
		add(mercatorBox{base.maxX, y0, outer.maxX, y1})
	}
	return bands
}
