package main

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"slices"
	"sort"
)

type communityQuality struct {
	Score            float64 `json:"score"`
	Partial          bool    `json:"partial"`
	Estimated        bool    `json:"estimated"`
	AvailabilityOnly bool    `json:"availabilityOnly"`
}

type communityQualityScope struct {
	account, trip, device, operator string
	outage                          bool
}

type communityQualitySpan struct {
	start, end, duration float64
}

func (t *communityCellTotals) addQualityPiece(account string, f mapTripFragment, from, to, duration float64) {
	if t.qualityPieces == nil {
		t.qualityPieces = make(map[communityQualityScope][]communityQualitySpan)
	}
	key := communityQualityScope{account, f.uuid, f.deviceID, f.operator.ID, f.outage}
	spans := t.qualityPieces[key]
	span := f.end - f.start
	start, end := f.start+span*from, f.start+span*to
	if i := len(spans) - 1; i >= 0 && math.Abs(spans[i].end-start) < 1e-6 {
		spans[i].end = end
		spans[i].duration += duration
		return
	}
	t.qualityPieces[key] = append(spans, communityQualitySpan{start, end, duration})
}

func communityQualityKey(account, id string) string { return account + "/" + id }

func readCommunityQuality(ctx context.Context, tx *sql.Tx, grid mapViewGrid, query mapQuery, period bool, threshold, sourceThreshold int,
	cells map[mapCellID]communityCellWindow) (map[mapCellID]*communityQuality, error) {
	allCells := make(map[mapCellID]communityCellWindow, len(cells))
	missingNeighbors := make(map[mapCellID]bool)
	for id, cell := range cells {
		allCells[id] = cell
		if len(cell.totals.accounts) >= threshold {
			for _, neighbor := range id.neighbors() {
				if _, present := cells[neighbor]; !present {
					missingNeighbors[neighbor] = true
				}
			}
		}
	}
	if len(grid.view) > 0 && len(missingNeighbors) > 0 {
		// Search just one cell ring, even when the requested edge cuts a cell.
		extra := grid
		extra.view = nil
		h := math.Ldexp(1, -grid.z)
		excluded := grid.fetched
		if grid.hex {
			excluded = grid.view
		}
		boxes := paddedMapBoxes(grid.fetched, h, h)
		for _, inner := range excluded {
			var remaining []mercatorBox
			for _, outer := range boxes {
				remaining = append(remaining, communityQualityBoxDifference(outer, inner)...)
			}
			boxes = remaining
		}
		for _, box := range boxes {
			if err := collectCommunityCells(ctx, tx, query, box, extra, !period, allCells, missingNeighbors); err != nil {
				return nil, err
			}
		}
	}
	trips := make(map[[2]string]struct{})
	for _, cell := range allCells {
		if len(cell.totals.accounts) >= threshold {
			for scope := range cell.totals.qualityPieces {
				trips[[2]string{scope.account, scope.trip}] = struct{}{}
			}
		}
	}
	if len(trips) == 0 {
		return nil, nil
	}
	keys := make([][2]string, 0, len(trips))
	for trip := range trips {
		keys = append(keys, trip)
	}
	encoded, err := json.Marshal(keys)
	if err != nil {
		return nil, err
	}
	area := &qualityAreas{
		cells: make(map[mapCellID]map[string]*qualityDeviceArea), samples: make(map[mapCellID]map[string][]qualitySample),
		episodes: make(map[string][]interval), indexed: make(map[string]bool),
	}
	if err := readCommunityQualityEpisodes(ctx, tx, string(encoded), area); err != nil {
		return nil, err
	}
	deviceAccounts := make(map[string]string)
	for id, cell := range allCells {
		if len(cell.totals.accounts) < threshold {
			continue
		}
		scopes := make([]communityQualityScope, 0, len(cell.totals.qualityPieces))
		for scope := range cell.totals.qualityPieces {
			scopes = append(scopes, scope)
		}
		slices.SortFunc(scopes, func(a, b communityQualityScope) int {
			ordered := cmp.Or(cmp.Compare(a.account, b.account), cmp.Compare(a.device, b.device), cmp.Compare(a.trip, b.trip), cmp.Compare(a.operator, b.operator))
			if ordered != 0 || a.outage == b.outage {
				return ordered
			}
			if a.outage {
				return 1
			}
			return -1
		})
		for _, scope := range scopes {
			spans := cell.totals.qualityPieces[scope]
			var f mapTripFragment
			f.uuid = communityQualityKey(scope.account, scope.trip)
			f.deviceID = communityQualityKey(scope.account, scope.device)
			if !area.indexed[f.uuid] {
				// A partially projected population cannot produce a complete note.
				delete(area.cells, id)
				break
			}
			deviceAccounts[f.deviceID] = scope.account
			f.outage, f.operator.ID = scope.outage, scope.operator
			sort.SliceStable(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
			for _, span := range spans {
				f.start, f.end = span.start, span.end
				area.add(id, f, span.duration)
			}
		}
	}
	if err := readCommunityQualitySamples(ctx, tx, string(encoded), grid, area); err != nil {
		return nil, err
	}
	sources := communityQualitySources(area, deviceAccounts)
	result := make(map[mapCellID]*communityQuality)
	for id, cell := range cells {
		if len(area.cells[id]) == 0 {
			continue
		}
		admit := func(neighbor mapCellID, sample qualitySample) bool {
			source := allCells[neighbor]
			return source.start == cell.start && source.end == cell.end &&
				len(sources[communityQualitySource{neighbor, sample.operator, sample.kind}]) >= sourceThreshold
		}
		result[id] = summarizeCommunityQuality(area, id, deviceAccounts, threshold, admit)
	}
	return result, nil
}

func communityQualityBoxDifference(outer, inner mercatorBox) []mercatorBox {
	x0, x1 := max(outer.minX, inner.minX), min(outer.maxX, inner.maxX)
	y0, y1 := max(outer.minY, inner.minY), min(outer.maxY, inner.maxY)
	if x0 >= x1 || y0 >= y1 {
		return []mercatorBox{outer}
	}
	var result []mercatorBox
	for _, b := range []mercatorBox{
		{outer.minX, outer.minY, x0, outer.maxY},
		{x1, outer.minY, outer.maxX, outer.maxY},
		{x0, outer.minY, x1, y0},
		{x0, y1, x1, outer.maxY},
	} {
		if b.minX < b.maxX && b.minY < b.maxY {
			result = append(result, b)
		}
	}
	return result
}

const communityQualityTripKeys = `WITH selected AS (
	SELECT value->>0 account_id,value->>1 uuid FROM json_each(?)
)`

func readCommunityQualityEpisodes(ctx context.Context, tx *sql.Tx, keys string, area *qualityAreas) error {
	rows, err := tx.QueryContext(ctx, communityQualityTripKeys+`
		SELECT q.account_id,q.uuid,q.failed,e.start_ms,e.end_ms
		FROM selected p CROSS JOIN map_quality_index q ON q.account_id=p.account_id AND q.uuid=p.uuid
		LEFT JOIN map_quality_episodes e ON e.account_id=q.account_id AND e.uuid=q.uuid
		ORDER BY q.account_id,q.uuid,e.start_ms`, keys)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var account, uuid string
		var failed bool
		var start, end sql.NullInt64
		if err := rows.Scan(&account, &uuid, &failed, &start, &end); err != nil {
			return err
		}
		key := communityQualityKey(account, uuid)
		area.indexed[key] = !failed
		if start.Valid {
			area.episodes[key] = append(area.episodes[key], interval{start.Int64, end.Int64})
		}
	}
	return rows.Err()
}

func readCommunityQualitySamples(ctx context.Context, tx *sql.Tx, keys string, grid mapViewGrid, area *qualityAreas) error {
	rows, err := tx.QueryContext(ctx, communityQualityTripKeys+`
		SELECT m.account_id,m.uuid,m.device_id,m.operator_id,m.kind,m.start_ms,m.end_ms,
		       m.min_x,m.min_y,m.max_x,m.max_y,m.value
		FROM selected p CROSS JOIN map_quality_samples m ON m.account_id=p.account_id AND m.uuid=p.uuid
		WHERE `+publicCommunitySegment+` ORDER BY m.id`, keys)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var account string
		var sample qualitySample
		var first, last mapPoint
		if err := rows.Scan(&account, &sample.uuid, &sample.device, &sample.operator, &sample.kind, &sample.start, &sample.end,
			&first.x, &first.y, &last.x, &last.y, &sample.value); err != nil {
			return err
		}
		id, fits := qualitySampleCell(first, last, grid.z, grid.hex)
		if !fits {
			continue
		}
		sample.uuid = communityQualityKey(account, sample.uuid)
		sample.device = communityQualityKey(account, sample.device)
		areaInCell := area.cells[id][sample.device]
		if areaInCell == nil || !communityQualityCovers(areaInCell, sample) {
			continue
		}
		sample.point = interpolateMap(first, last, .5)
		devices := area.samples[id]
		if devices == nil {
			devices = make(map[string][]qualitySample)
			area.samples[id] = devices
		}
		devices[sample.device] = append(devices[sample.device], sample)
	}
	return rows.Err()
}

func communityQualityCovers(area *qualityDeviceArea, sample qualitySample) bool {
	spans := area.windows[qualityScope{sample.uuid, sample.operator}]
	start, end := float64(sample.start), float64(sample.end)
	index := sort.Search(len(spans), func(i int) bool { return spans[i][1] >= end-1e-6 })
	return index < len(spans) && spans[index][0] <= start+1e-6
}

type communityQualitySource struct {
	cell             mapCellID
	operator, metric string
}

func communityQualitySources(area *qualityAreas, deviceAccounts map[string]string) map[communityQualitySource]map[string]struct{} {
	sources := make(map[communityQualitySource]map[string]struct{})
	for id, devices := range area.samples {
		for device, samples := range devices {
			for _, sample := range samples {
				if sample.kind != qualityDownload && sample.kind != qualityUpload {
					continue
				}
				key := communityQualitySource{id, sample.operator, sample.kind}
				if sources[key] == nil {
					sources[key] = make(map[string]struct{})
				}
				sources[key][deviceAccounts[device]] = struct{}{}
			}
		}
	}
	return sources
}

func summarizeCommunityQuality(quality *qualityAreas, id mapCellID, deviceAccounts map[string]string, threshold int,
	admit func(mapCellID, qualitySample) bool) *communityQuality {
	devices := quality.cells[id]
	samples := quality.samples[id]
	metricAccounts := make(map[string]map[string]struct{})
	authorize := func(metric, device string) {
		if metricAccounts[metric] == nil {
			metricAccounts[metric] = make(map[string]struct{})
		}
		metricAccounts[metric][deviceAccounts[device]] = struct{}{}
	}
	const stability = "stability"
	type availableMetrics struct {
		means     map[string]qualityMean
		outages   *int
		estimated map[string]*float64
	}
	metrics := make(map[string]availableMetrics)
	keys := make([]string, 0, len(devices))
	for device, area := range devices {
		values := availableMetrics{means: make(map[string]qualityMean)}
		addQualitySamples(values.means, samples[device])
		for metric, mean := range values.means {
			if mean.weight > 0 {
				authorize(metric, device)
			}
		}
		if !area.incomplete && area.observed >= minQualityStabilityMs {
			count := 0
			for _, episodes := range area.episodes {
				count += len(episodes)
			}
			values.outages = &count
			authorize(stability, device)
		}
		metrics[device] = values
		keys = append(keys, device)
	}
	sort.Strings(keys)
	for _, kind := range []string{qualityDownload, qualityUpload} {
		measuredPublic := len(metricAccounts[kind]) >= threshold
		if !measuredPublic {
			// Rare local values cannot influence the note or estimation flags.
			delete(metricAccounts, kind)
		}
		for _, device := range keys {
			area, values := devices[device], metrics[device]
			if !measuredPublic {
				delete(values.means, kind)
			}
			if values.means[kind].weight > 0 || area.outage >= area.observed {
				continue
			}
			if estimate := quality.estimateAdmitted(id, device, kind, area, admit); estimate != nil {
				if values.estimated == nil {
					values.estimated = make(map[string]*float64)
				}
				values.estimated[kind] = estimate
				metrics[device] = values
				authorize(kind, device)
			}
		}
	}
	result := &communityQuality{AvailabilityOnly: true}
	var scores qualityMean
	for _, device := range keys {
		area, values := devices[device], metrics[device]
		estimated := false
		get := func(metric string) *float64 {
			if len(metricAccounts[metric]) < threshold {
				return nil
			}
			if estimate := values.estimated[metric]; estimate != nil {
				estimated = true
				return estimate
			}
			return values.means[metric].result()
		}
		outages := values.outages
		if len(metricAccounts[stability]) < threshold {
			outages = nil
		}
		download, upload, latency := get(qualityDownload), get(qualityUpload), get(qualityLatency)
		q := scoreQualityDevice(max(0, 1-area.outage/area.observed), download, upload, latency, outages, area.observed, estimated)
		scores.add(q.Score, 1)
		result.Partial = result.Partial || q.Partial
		result.Estimated = result.Estimated || q.Estimated
		result.AvailabilityOnly = result.AvailabilityOnly && q.AvailabilityOnly
	}
	result.Score = *scores.result()
	return result
}
