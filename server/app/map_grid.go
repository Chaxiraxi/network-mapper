package main

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"slices"
	"sort"
)

var errMapResolution = errors.New("résolution trop fine pour cette emprise")

type mapViewGrid struct {
	z       int
	hex     bool
	view    []mercatorBox
	fetched []mercatorBox
	visible map[mapCellID]bool
}

func gridFits(z int, hex bool, bounds []mercatorBox) bool {
	n, count := math.Ldexp(1, z), 0.0
	for _, box := range bounds {
		if hex {
			columns := min(n, math.Ceil((box.maxX-box.minX)*n)+2)
			rows := min(float64(maxHexRow(z)+1), math.Ceil((box.maxY-box.minY)*n/hexStride)+3)
			count += columns * rows
		} else {
			count += (math.Floor(box.maxX*n) - math.Floor(box.minX*n) + 1) *
				(math.Floor(box.maxY*n) - math.Floor(box.minY*n) + 1)
		}
	}
	return count <= maxVisibleMapCells
}

func newMapViewGrid(q mapQuery, view, bounds []mercatorBox) (mapViewGrid, error) {
	z, hex := q.resolution, q.grid == "hex"
	if q.exact && !gridFits(z, hex, bounds) {
		return mapViewGrid{}, errMapResolution
	}
	if !hex {
		z = adaptiveResolution(z, bounds)
	} else {
		for z > 0 && !gridFits(z, true, bounds) {
			z--
		}
	}
	return gridAt(z, hex, view), nil
}

func gridAt(z int, hex bool, view []mercatorBox) mapViewGrid {
	g := mapViewGrid{z: z, hex: hex, view: view, visible: make(map[mapCellID]bool)}
	if len(view) == 0 || len(view) == 1 && view[0] == (mercatorBox{0, 0, 1, 1}) {
		g.view = nil
		g.fetched = []mercatorBox{{0, 0, 1, 1}}
	} else if !hex {
		g.fetched = coveringCells(view, z)
	} else {
		h := math.Ldexp(1, -z)
		g.fetched = paddedMapBoxes(view, h, 2*h*hexRadius)
	}
	return g
}

func paddedMapBoxes(view []mercatorBox, horizontal, vertical float64) []mercatorBox {
	boxes := make([]mercatorBox, 0, 4)
	for _, b := range view {
		minX, maxX := b.minX-horizontal, b.maxX+horizontal
		y0, y1 := max(0, b.minY-vertical), min(1, b.maxY+vertical)
		if maxX-minX >= 1 {
			return []mercatorBox{{0, y0, 1, y1}}
		}
		boxes = append(boxes, mercatorBox{max(0, minX), y0, min(1, maxX), y1})
		if minX < 0 {
			boxes = append(boxes, mercatorBox{1 + minX, y0, 1, y1})
		}
		if maxX > 1 {
			boxes = append(boxes, mercatorBox{0, y0, maxX - 1, y1})
		}
	}
	sort.Slice(boxes, func(i, j int) bool { return boxes[i].minX < boxes[j].minX })
	merged := boxes[:0]
	for _, b := range boxes {
		last := len(merged) - 1
		if last >= 0 && b.minX <= merged[last].maxX {
			merged[last].maxX = max(merged[last].maxX, b.maxX)
		} else {
			merged = append(merged, b)
		}
	}
	return merged
}

func (g mapViewGrid) includes(id mapCellID) bool {
	if !g.hex || len(g.view) == 0 {
		return true
	}
	if hit, ok := g.visible[id]; ok {
		return hit
	}
	hit := false
	for _, b := range g.view {
		if len(id.hexPolygons(b)) > 0 {
			hit = true
			break
		}
	}
	g.visible[id] = hit
	return hit
}

func (g mapViewGrid) visit(f mapFragment, visit func(mapCellID, float64, float64)) {
	if !g.hex {
		f.visitCellRanges(g.z, visit)
		return
	}
	f.visitHexRanges(g.z, func(id mapCellID, from, to float64) {
		if g.includes(id) {
			visit(id, from, to)
		}
	})
}

func (g mapViewGrid) name() string {
	if g.hex {
		return "hex"
	}
	return "square"
}

type mapDensity struct{ rich, total int }

func (d *mapDensity) observe(observed float64, trips int) {
	d.total++
	if math.Round(observed) >= 120000 && trips >= 2 {
		d.rich++
	}
}

func (d mapDensity) refine(q mapQuery, g mapViewGrid, bounds []mercatorBox) bool {
	return q.adaptive && d.rich > d.total/2 && g.z < maxMapZoom && gridFits(g.z+1, g.hex, bounds)
}

func (c mapCellID) neighbors() []mapCellID {
	z := c.zoom()
	maxRow := (1 << z) - 1
	if c.hex() {
		maxRow = maxHexRow(z)
	}
	var neighbors []mapCellID
	for dx := -1; dx <= 1; dx++ {
		for y := max(0, c.y-1); y <= min(maxRow, c.y+1); y++ {
			if c.hex() && y != c.y && dx != 0 && dx != 2*(c.y&1)-1 {
				continue
			}
			next := mapCellID{c.z, (c.x + dx) & ((1 << z) - 1), y}
			if next != c && (!c.hex() || !slices.Contains(neighbors, next)) {
				neighbors = append(neighbors, next)
			}
		}
	}
	return neighbors
}

const (
	mapSpatialProbeLimit = 16 << 10
	mapScopedScanLimit   = 8 * mapSpatialProbeLimit
)

type mapSpatialScan struct {
	from      string
	condition string
	args      []any
}

func spatialMapScan(box mercatorBox) mapSpatialScan {
	if box == (mercatorBox{0, 0, 1, 1}) {
		return mapSpatialScan{from: "map_segments m"}
	}
	// SQLite keeps the R-tree outermost for the CROSS JOIN. For a limited
	// viewport, this avoids walking every account or region in the store.
	return mapSpatialScan{from: "map_segment_boxes b CROSS JOIN map_segments m ON m.id=b.id",
		args:      []any{box.maxX, box.minX, box.maxY, box.minY},
		condition: " AND b.min_x<=? AND b.max_x>=? AND b.min_y<=? AND b.max_y>=?"}
}

func privateSpatialMapScan(ctx context.Context, tx *sql.Tx, box mercatorBox, accountID string) (mapSpatialScan, error) {
	spatial := spatialMapScan(box)
	if len(spatial.args) == 0 {
		return spatial, nil
	}
	direct := mapSpatialScan{from: "map_segments m", args: spatial.args,
		condition: " AND min(m.x0,m.x1)<=? AND max(m.x0,m.x1)>=? AND min(m.y0,m.y1)<=? AND max(m.y0,m.y1)>=?"}
	var dense bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM map_segment_boxes b WHERE
		b.min_x<=? AND b.max_x>=? AND b.min_y<=? AND b.max_y>=? LIMIT 1 OFFSET ?)`,
		box.maxX, box.minX, box.maxY, box.minY, mapSpatialProbeLimit).Scan(&dense)
	if err != nil || !dense {
		return spatial, err
	}
	// A crowded box would require many rowid lookups, including rows from
	// other accounts. Bound the account probe with a simple indexed range,
	// independent of operator/date selectivity, before changing plans.
	var largeScope bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM map_segments WHERE account_id=? LIMIT 1 OFFSET ?)`,
		accountID, mapScopedScanLimit).Scan(&largeScope)
	if err != nil || largeScope {
		return spatial, err
	}
	return direct, nil
}
