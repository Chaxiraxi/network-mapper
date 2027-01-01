package main

import (
	"context"
	"database/sql"
	"math"
	"sort"
	"strings"
)

const (
	minQualityStabilityMs = 60000
	qualitySameTripAgeMs  = 30 * 60 * 1000
	qualityOtherTripAgeMs = 7 * 24 * 60 * 60 * 1000
)

type mapQualitySummary struct {
	Score             *float64 `json:"score"`
	Availability      *float64 `json:"availability"`
	ThroughputScore   *float64 `json:"throughputScore"`
	LatencyScore      *float64 `json:"latencyScore"`
	StabilityScore    *float64 `json:"stabilityScore"`
	DownloadMbps      *float64 `json:"downloadMbps"`
	UploadMbps        *float64 `json:"uploadMbps"`
	IdleLatencyMs     *float64 `json:"idleLatencyMs"`
	OutageCount       *int     `json:"outageCount"`
	Partial           bool     `json:"partial"`
	AvailabilityOnly  bool     `json:"availabilityOnly"`
	Estimated         bool     `json:"estimated"`
	EstimatedDownload bool     `json:"estimatedDownload"`
	EstimatedUpload   bool     `json:"estimatedUpload"`
}

type qualityMean struct {
	sum, weight float64
}

func (m *qualityMean) add(value *float64, weight float64) {
	if value != nil && weight > 0 {
		m.sum += *value * weight
		m.weight += weight
	}
}

func (m qualityMean) result() *float64 {
	if m.weight == 0 {
		return nil
	}
	value := m.sum / m.weight
	return &value
}

type qualityScope struct {
	uuid, operator string
}

type qualityDeviceArea struct {
	observed, outage float64
	windows          map[qualityScope][][2]float64
	episodes         map[qualityScope]map[int64]bool
	incomplete       bool
}

type qualitySample struct {
	uuid, device, operator, kind string
	start, end                   int64
	point                        mapPoint
	value                        float64
}

type qualityAreas struct {
	cells    map[mapCellID]map[string]*qualityDeviceArea
	samples  map[mapCellID]map[string][]qualitySample
	episodes map[string][]interval
	indexed  map[string]bool
}

func newQualityAreas(ctx context.Context, tx *sql.Tx, accountID string, query mapQuery) (*qualityAreas, error) {
	a := &qualityAreas{
		cells:    make(map[mapCellID]map[string]*qualityDeviceArea),
		samples:  make(map[mapCellID]map[string][]qualitySample),
		episodes: make(map[string][]interval), indexed: make(map[string]bool),
	}
	rows, err := tx.QueryContext(ctx, `SELECT q.uuid,q.failed,e.start_ms,e.end_ms
		FROM map_quality_index q LEFT JOIN map_quality_episodes e ON e.account_id=q.account_id AND e.uuid=q.uuid
		AND e.start_ms<? AND e.end_ms>? WHERE q.account_id=? ORDER BY q.uuid,e.start_ms`, query.to, query.from, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var uuid string
		var failed bool
		var start, end sql.NullInt64
		if err := rows.Scan(&uuid, &failed, &start, &end); err != nil {
			return nil, err
		}
		a.indexed[uuid] = !failed
		if start.Valid {
			a.episodes[uuid] = append(a.episodes[uuid], interval{start.Int64, end.Int64})
		}
	}
	return a, rows.Err()
}

func (a *qualityAreas) add(id mapCellID, piece mapTripFragment, duration float64) {
	if piece.deviceID == "" {
		return
	}
	devices := a.cells[id]
	if devices == nil {
		devices = make(map[string]*qualityDeviceArea)
		a.cells[id] = devices
	}
	area := devices[piece.deviceID]
	if area == nil {
		area = &qualityDeviceArea{windows: make(map[qualityScope][][2]float64), episodes: make(map[qualityScope]map[int64]bool)}
		devices[piece.deviceID] = area
	}
	area.observed += duration
	if !piece.outage {
		key := qualityScope{piece.uuid, piece.operator.ID}
		windows := area.windows[key]
		if n := len(windows); n > 0 && piece.start <= windows[n-1][1]+1e-6 {
			windows[n-1][1] = max(windows[n-1][1], piece.end)
		} else {
			windows = append(windows, [2]float64{piece.start, piece.end})
		}
		area.windows[key] = windows
		return
	}
	area.outage += duration
	if !a.indexed[piece.uuid] {
		area.incomplete = true
		return
	}
	episodes := a.episodes[piece.uuid]
	i := sort.Search(len(episodes), func(i int) bool { return float64(episodes[i][1]) > piece.start+1e-6 })
	key := qualityScope{uuid: piece.uuid}
	dedup := area.episodes[key]
	if dedup == nil {
		dedup = make(map[int64]bool)
		area.episodes[key] = dedup
	}
	var classified float64
	for ; i < len(episodes) && float64(episodes[i][0]) < piece.end; i++ {
		dedup[episodes[i][0]] = true
		classified += min(piece.end, float64(episodes[i][1])) - max(piece.start, float64(episodes[i][0]))
	}
	if classified < (piece.end-piece.start)-1e-6 {
		area.incomplete = true
	}
}

func qualityCellFor(point mapPoint, z int) mapCellID {
	n := 1 << z
	return mapCellID{z, min(n-1, max(0, int(point.x*float64(n)))), min(n-1, max(0, int(point.y*float64(n))))}
}

func mapGridCellFor(point mapPoint, z int, hex bool) mapCellID {
	if hex {
		return hexCellFor(point, z)
	}
	return qualityCellFor(point, z)
}

func (a *qualityAreas) readSamples(ctx context.Context, tx *sql.Tx, accountID string, q mapQuery, z int, boxes []mercatorBox) error {
	if len(a.cells) == 0 {
		return nil
	}
	condition, args := q.conditions(accountID)
	condition += " AND m.start_ms>=? AND m.end_ms<=?"
	args = append(args, q.from, q.to)
	n := math.Exp2(float64(z))
	space := 1 / n
	var boxConditions []string
	for _, box := range boxes {
		// A single adjacent-cell ring is sufficient for nearby estimates.
		minX, maxX := box.minX-space, box.maxX+space
		ranges := [][2]float64{{max(0, minX), min(1, maxX)}}
		if minX < 0 {
			ranges = append(ranges, [2]float64{1 + minX, 1})
		}
		if maxX > 1 {
			ranges = append(ranges, [2]float64{0, maxX - 1})
		}
		for _, span := range ranges {
			boxConditions = append(boxConditions, "(m.min_x>=? AND m.max_x<=? AND m.min_y>=? AND m.max_y<=?)")
			args = append(args, span[0], span[1], max(0, box.minY-space), min(1, box.maxY+space))
		}
	}
	condition += " AND (" + strings.Join(boxConditions, " OR ") + ")"
	rows, err := tx.QueryContext(ctx, `SELECT m.uuid,m.device_id,m.operator_id,m.kind,m.start_ms,m.end_ms,
		m.min_x,m.min_y,m.max_x,m.max_y,m.value FROM map_quality_samples m WHERE `+condition+
		" ORDER BY m.id", args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var sample qualitySample
		var first, last mapPoint
		if err := rows.Scan(&sample.uuid, &sample.device, &sample.operator, &sample.kind, &sample.start, &sample.end, &first.x, &first.y, &last.x, &last.y, &sample.value); err != nil {
			return err
		}
		id, fits := qualitySampleCell(first, last, z, q.grid == "hex")
		if !fits {
			continue
		}
		sample.point = interpolateMap(first, last, .5)
		devices := a.samples[id]
		if devices == nil {
			devices = make(map[string][]qualitySample)
			a.samples[id] = devices
		}
		devices[sample.device] = append(devices[sample.device], sample)
	}
	return rows.Err()
}

func qualitySampleCell(first, last mapPoint, z int, hex bool) (mapCellID, bool) {
	id := mapGridCellFor(first, z, hex)
	if id != mapGridCellFor(last, z, hex) {
		return id, false
	}
	if hex {
		// Equal canonical IDs can refer to opposite sides of the seam.
		box := id.box()
		if math.Ceil(last.x-box.maxX-1e-12) > math.Floor(first.x-box.minX+1e-12) ||
			id != hexCellFor(mapPoint{first.x, last.y}, z) || id != hexCellFor(mapPoint{last.x, first.y}, z) {
			return id, false
		}
	}
	return id, true
}

func qualityDistance(a, b mapPoint) float64 {
	first, last := geographic(a), geographic(b)
	dLat := (first[0] - last[0]) * math.Pi / 180
	dLon := (first[1] - last[1]) * math.Pi / 180
	x := math.Sin(dLat / 2)
	y := math.Sin(dLon / 2)
	h := x*x + math.Cos(first[0]*math.Pi/180)*math.Cos(last[0]*math.Pi/180)*y*y
	return 12742000 * math.Asin(math.Sqrt(min(1, h)))
}

func (a *qualityAreas) estimate(id mapCellID, device, kind string, area *qualityDeviceArea) *float64 {
	return a.estimateAdmitted(id, device, kind, area, nil)
}

func (a *qualityAreas) estimateAdmitted(id mapCellID, device, kind string, area *qualityDeviceArea,
	admit func(mapCellID, qualitySample) bool) *float64 {
	center := id.center()
	var value *float64
	bestPriority, bestDistance, bestAge := 2, math.Inf(1), math.Inf(1)
	var downloads []float64
	for _, neighbor := range id.neighbors() {
		for _, sample := range a.samples[neighbor][device] {
			if sample.kind != kind || !publicOperatorCode.MatchString(sample.operator) || (admit != nil && !admit(neighbor, sample)) {
				continue
			}
			distance := qualityDistance(center, sample.point)
			if distance > 1000 {
				continue
			}
			mid := float64(sample.start) + float64(sample.end-sample.start)/2
			samplePriority, sampleAge := 2, math.Inf(1)
			for scope, spans := range area.windows {
				if scope.operator != sample.operator {
					continue
				}
				age := qualityObservationAge(spans, mid)
				priority := 1
				if scope.uuid == sample.uuid {
					if age > qualitySameTripAgeMs {
						continue
					}
					priority = 0
				} else if age > qualityOtherTripAgeMs {
					continue
				}
				if priority < samplePriority || priority == samplePriority && age < sampleAge {
					samplePriority, sampleAge = priority, age
				}
			}
			if samplePriority > bestPriority || samplePriority == 2 {
				continue
			}
			if kind == qualityDownload {
				if samplePriority < bestPriority {
					downloads = downloads[:0]
					bestPriority = samplePriority
				}
				downloads = append(downloads, sample.value)
			} else if samplePriority < bestPriority || distance < bestDistance || distance == bestDistance && sampleAge < bestAge {
				observed := sample.value
				value = &observed
				bestPriority, bestDistance, bestAge = samplePriority, distance, sampleAge
			}
		}
	}
	if len(downloads) > 0 {
		sort.Float64s(downloads)
		middle := len(downloads) / 2
		median := downloads[middle]
		if len(downloads)%2 == 0 {
			median = (downloads[middle-1] + median) / 2
		}
		return &median
	}
	return value
}

func qualityObservationAge(spans [][2]float64, mid float64) float64 {
	index := sort.Search(len(spans), func(i int) bool { return spans[i][1] >= mid })
	age := math.Inf(1)
	if index < len(spans) {
		age = max(0, spans[index][0]-mid)
	}
	if index > 0 {
		age = min(age, mid-spans[index-1][1])
	}
	return age
}

func scoreQualityDevice(availability float64, download, upload, latency *float64, outages *int, observed float64, estimated bool) mapQualitySummary {
	result := mapQualitySummary{Availability: &availability, DownloadMbps: download, UploadMbps: upload,
		IdleLatencyMs: latency, OutageCount: outages, Estimated: estimated}
	var directionQuality, weighted qualityMean
	if download != nil {
		part := min(100, 100*math.Log1p(*download)/math.Log1p(50))
		directionQuality.add(&part, 1)
	}
	if upload != nil {
		part := min(100, 100*math.Log1p(*upload)/math.Log1p(10))
		directionQuality.add(&part, 1)
	}
	result.ThroughputScore = directionQuality.result()
	if latency != nil {
		part := 100 * (1 - math.Log(max(30, *latency)/30)/math.Log(10))
		part = max(0, min(100, part))
		result.LatencyScore = &part
	}
	if outages != nil && observed >= minQualityStabilityMs {
		frequency := float64(*outages) * 3600000 / observed
		part := 100 / (1 + frequency/6)
		result.StabilityScore = &part
	}
	weighted.add(result.ThroughputScore, 50)
	weighted.add(result.LatencyScore, 30)
	weighted.add(result.StabilityScore, 20)
	result.Partial = download == nil || upload == nil || result.LatencyScore == nil || result.StabilityScore == nil
	result.AvailabilityOnly = weighted.weight == 0
	score := 100 * availability
	if base := weighted.result(); base != nil {
		score = *base * availability
	}
	result.Score = &score
	return result
}

func addQualitySamples(means map[string]qualityMean, samples []qualitySample) {
	for _, sample := range samples {
		mean := means[sample.kind]
		weight := float64(sample.end - sample.start)
		if sample.kind == qualityLatency {
			weight = 1
		}
		mean.add(&sample.value, weight)
		means[sample.kind] = mean
	}
}

func (a *qualityAreas) summarizeDevice(id mapCellID, device string, area *qualityDeviceArea) mapQualitySummary {
	availability := max(0, 1-area.outage/area.observed)
	means := make(map[string]qualityMean)
	addQualitySamples(means, a.samples[id][device])
	metric := func(kind string) (*float64, bool) {
		if value := means[kind].result(); value != nil {
			return value, false
		}
		if availability == 0 {
			return nil, false
		}
		value := a.estimate(id, device, kind, area)
		return value, value != nil
	}
	download, estimatedDownload := metric(qualityDownload)
	upload, estimatedUpload := metric(qualityUpload)
	latency := means[qualityLatency].result()
	var outages *int
	if !area.incomplete {
		count := 0
		for _, episodes := range area.episodes {
			count += len(episodes)
		}
		outages = &count
	}
	result := scoreQualityDevice(availability, download, upload, latency, outages, area.observed, estimatedDownload || estimatedUpload)
	result.EstimatedDownload, result.EstimatedUpload = estimatedDownload, estimatedUpload
	return result
}

func (a *qualityAreas) summarize(id mapCellID) (*mapQualitySummary, map[string]*mapQualitySummary) {
	devices := a.cells[id]
	if len(devices) == 0 {
		return &mapQualitySummary{}, nil
	}
	byDevice := make(map[string]*mapQualitySummary, len(devices))
	result := &mapQualitySummary{AvailabilityOnly: true}
	var score, availability, throughput, latency, stability, download, upload, idle qualityMean
	var outages, outageSources int
	for device, area := range devices {
		quality := a.summarizeDevice(id, device, area)
		byDevice[device] = &quality
		score.add(quality.Score, 1)
		availability.add(quality.Availability, 1)
		throughput.add(quality.ThroughputScore, 1)
		latency.add(quality.LatencyScore, 1)
		stability.add(quality.StabilityScore, 1)
		download.add(quality.DownloadMbps, 1)
		upload.add(quality.UploadMbps, 1)
		idle.add(quality.IdleLatencyMs, 1)
		if quality.OutageCount != nil {
			outages += *quality.OutageCount
			outageSources++
		}
		result.Partial = result.Partial || quality.Partial
		result.Estimated = result.Estimated || quality.Estimated
		result.EstimatedDownload = result.EstimatedDownload || quality.EstimatedDownload
		result.EstimatedUpload = result.EstimatedUpload || quality.EstimatedUpload
		result.AvailabilityOnly = result.AvailabilityOnly && quality.AvailabilityOnly
	}
	result.Score, result.Availability = score.result(), availability.result()
	result.ThroughputScore, result.LatencyScore, result.StabilityScore = throughput.result(), latency.result(), stability.result()
	result.DownloadMbps, result.UploadMbps, result.IdleLatencyMs = download.result(), upload.result(), idle.result()
	if outageSources == len(devices) {
		result.OutageCount = &outages
	}
	return result, byDevice
}
