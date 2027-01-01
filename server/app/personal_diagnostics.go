package main

import (
	"context"
	"database/sql"
	"math"
	"sort"
)

type diagnosticDetails struct {
	Rate                *float64 `json:"rate"`
	MeanTripRate        *float64 `json:"meanTripRate"`
	OutageCount         *int     `json:"outageCount"`
	OutagesPerHour      *float64 `json:"outagesPerHour"`
	MedianOutageMs      *float64 `json:"medianOutageMs"`
	P95OutageMs         *float64 `json:"p95OutageMs"`
	AffectedTrips       int      `json:"affectedTrips"`
	Trips               int      `json:"trips"`
	AffectedTripRate    *float64 `json:"affectedTripRate"`
	ConfirmedRecoveries *int     `json:"confirmedRecoveries"`
	SignalDbm           *float64 `json:"signalDbm"`
	IdleLatencyMs       *float64 `json:"idleLatencyMs"`
	DownloadMbps        *float64 `json:"downloadMbps"`
	UploadMbps          *float64 `json:"uploadMbps"`
	DownloadSource      string   `json:"downloadSource"`
	UploadSource        string   `json:"uploadSource"`
	LatencySource       string   `json:"latencySource"`
	SignalSource        string   `json:"signalSource"`
	Partial             bool     `json:"partial"`
}

type diagnosticIncident struct {
	trip  string
	start int64
}

type diagnosticArea struct {
	comparisonTotals
	trips                           map[string]comparisonTotals
	coverage                        map[string][][2]float64
	incidents                       map[diagnosticIncident][][2]float64
	recovered                       map[diagnosticIncident]bool
	signals                         []float64
	missingIncidents, missingEvents bool
}

func newDiagnosticArea() *diagnosticArea {
	return &diagnosticArea{
		trips:     make(map[string]comparisonTotals),
		coverage:  make(map[string][][2]float64),
		incidents: make(map[diagnosticIncident][][2]float64),
		recovered: make(map[diagnosticIncident]bool),
	}
}

type personalDiagnostics struct {
	quality    *qualityAreas
	cells      map[mapCellID]*diagnosticArea
	total      *diagnosticArea
	eventIndex map[string]bool
	pending    bool
}

func newPersonalDiagnostics(ctx context.Context, tx *sql.Tx, account string, q mapQuery) (*personalDiagnostics, error) {
	quality, err := newQualityAreas(ctx, tx, account, q)
	if err != nil {
		return nil, err
	}
	d := &personalDiagnostics{quality: quality, cells: make(map[mapCellID]*diagnosticArea), total: newDiagnosticArea(), eventIndex: make(map[string]bool)}
	rows, err := tx.QueryContext(ctx, `SELECT q.uuid,q.failed FROM map_diagnostic_index q JOIN trip_sync t
		ON t.account_id=q.account_id AND t.uuid=q.uuid WHERE q.account_id=? AND t.device_id=? AND t.deleted=0`, account, q.device)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var trip string
		var failed bool
		if err := rows.Scan(&trip, &failed); err != nil {
			return nil, err
		}
		d.eventIndex[trip] = !failed
	}
	return d, rows.Err()
}

func (d *personalDiagnostics) add(id mapCellID, f comparisonObservation) {
	fragment := mapTripFragment{mapFragment: f.mapFragment, uuid: f.uuid, deviceID: f.device}
	fragment.operator = operatorIdentity{ID: f.operator}
	area := d.cells[id]
	if area == nil {
		area = newDiagnosticArea()
		d.cells[id] = area
	}
	duration := f.end - f.start
	d.quality.add(id, fragment, duration)
	area.coverage[f.uuid] = append(area.coverage[f.uuid], [2]float64{f.start, f.end})
	_, hasIndex := d.eventIndex[f.uuid]
	d.pending = d.pending || !hasIndex
	for _, target := range []*diagnosticArea{area, d.total} {
		target.add(duration, f.outage)
		trip := target.trips[f.uuid]
		trip.add(duration, f.outage)
		target.trips[f.uuid] = trip
		target.missingEvents = target.missingEvents || !d.eventIndex[f.uuid]
		if !f.outage {
			continue
		}
		episodes := d.quality.episodes[f.uuid]
		first := sort.Search(len(episodes), func(i int) bool { return float64(episodes[i][1]) > f.start })
		var classified float64
		for i := first; i < len(episodes) && float64(episodes[i][0]) < f.end; i++ {
			incident := diagnosticIncident{f.uuid, episodes[i][0]}
			span := [2]float64{max(f.start, float64(episodes[i][0])), min(f.end, float64(episodes[i][1]))}
			classified += span[1] - span[0]
			target.incidents[incident] = append(target.incidents[incident], span)
		}
		if !d.quality.indexed[f.uuid] || classified < duration-1e-6 {
			target.missingIncidents = true
		}
	}
}

func mergeDiagnosticSpans(spans [][2]float64) [][2]float64 {
	sort.Slice(spans, func(i, j int) bool { return spans[i][0] < spans[j][0] })
	result := spans[:0]
	for _, span := range spans {
		if n := len(result); n > 0 && span[0] <= result[n-1][1]+1e-6 {
			result[n-1][1] = max(result[n-1][1], span[1])
		} else {
			result = append(result, span)
		}
	}
	return result
}

func (a *diagnosticArea) prepareCoverage() {
	for trip, spans := range a.coverage {
		a.coverage[trip] = mergeDiagnosticSpans(spans)
	}
}

func (a *diagnosticArea) sees(trip string, at int64) bool {
	spans := a.coverage[trip]
	offset := float64(at)
	i := sort.Search(len(spans), func(i int) bool { return spans[i][1] > offset })
	return i < len(spans) && spans[i][0] <= offset
}

func (d *personalDiagnostics) readEvents(ctx context.Context, tx *sql.Tx, account string, q mapQuery, z int) error {
	if len(d.cells) == 0 {
		return nil
	}
	for _, area := range d.cells {
		area.prepareCoverage()
	}
	query := `SELECT e.uuid,e.kind,e.time_ms,e.x,e.y,e.value,e.incident_start_ms
		FROM map_diagnostic_events e JOIN trip_sync t ON t.account_id=e.account_id AND t.uuid=e.uuid
		WHERE e.account_id=? AND t.device_id=? AND t.deleted=0 AND e.time_ms>=? AND e.time_ms<?`
	args := []any{account, q.device, q.from, q.to}
	if q.operator == "unknown" {
		query += ` AND (length(e.operator_id) NOT BETWEEN 5 AND 6 OR e.operator_id GLOB '*[^0-9]*')`
	} else if q.operator != "" {
		query += ` AND e.operator_id=?`
		args = append(args, q.operator)
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var trip, kind string
		var at int64
		var point mapPoint
		var value sql.NullFloat64
		var start sql.NullInt64
		if err := rows.Scan(&trip, &kind, &at, &point.x, &point.y, &value, &start); err != nil {
			return err
		}
		area := d.cells[mapGridCellFor(point, z, q.grid == "hex")]
		if area == nil || !area.sees(trip, at) {
			continue
		}
		if kind == diagnosticSignalKind && value.Valid {
			area.signals = append(area.signals, value.Float64)
			d.total.signals = append(d.total.signals, value.Float64)
		}
		if kind == diagnosticRecoveryKind && start.Valid {
			incident := diagnosticIncident{trip, start.Int64}
			for _, target := range []*diagnosticArea{area, d.total} {
				if len(target.incidents[incident]) > 0 {
					target.recovered[incident] = true
				}
			}
		}
	}
	return rows.Err()
}

func (a *diagnosticArea) incidentMetrics(details *diagnosticDetails) {
	if a.observed <= 0 {
		return
	}
	if !a.missingEvents && !a.missingIncidents {
		count := len(a.recovered)
		details.ConfirmedRecoveries = &count
	}
	if a.missingIncidents {
		return
	}
	count := len(a.incidents)
	details.OutageCount = &count
	if a.observed >= minQualityStabilityMs {
		frequency := float64(count) * 3600000 / a.observed
		details.OutagesPerHour = &frequency
	}
	if count == 0 {
		return
	}
	durations := make([]float64, 0, count)
	for _, spans := range a.incidents {
		var duration float64
		for _, span := range mergeDiagnosticSpans(spans) {
			duration += span[1] - span[0]
		}
		durations = append(durations, duration)
	}
	details.MedianOutageMs = medianDiagnostic(durations)
	p95 := math.Round(durations[(95*count+99)/100-1])
	details.P95OutageMs = &p95
}

func medianDiagnostic(values []float64) *float64 {
	n := len(values)
	if n == 0 {
		return nil
	}
	sort.Float64s(values)
	value := (values[(n-1)/2] + values[n/2]) / 2
	return &value
}

func diagnosticSource(value *float64, estimated bool) string {
	if value == nil {
		return "unknown"
	}
	if estimated {
		return "estimated"
	}
	return "observed"
}

func (a *diagnosticArea) details(quality *mapQualitySummary) *diagnosticDetails {
	result := &diagnosticDetails{Trips: len(a.trips), Partial: a.missingEvents || a.missingIncidents || quality.Partial}
	for _, trip := range a.trips {
		if trip.outage > 0 {
			result.AffectedTrips++
		}
	}
	if result.Trips > 0 {
		cumulative, mean := a.outage/a.observed, comparisonMeanTripRate(a.trips)
		result.Rate, result.MeanTripRate = &cumulative, &mean
		rate := float64(result.AffectedTrips) / float64(result.Trips)
		result.AffectedTripRate = &rate
	}
	a.incidentMetrics(result)
	result.SignalDbm = medianDiagnostic(a.signals)
	result.IdleLatencyMs = quality.IdleLatencyMs
	result.DownloadMbps = quality.DownloadMbps
	result.UploadMbps = quality.UploadMbps
	result.SignalSource = diagnosticSource(result.SignalDbm, false)
	result.LatencySource = diagnosticSource(result.IdleLatencyMs, false)
	result.DownloadSource = diagnosticSource(result.DownloadMbps, quality.EstimatedDownload)
	result.UploadSource = diagnosticSource(result.UploadMbps, quality.EstimatedUpload)
	return result
}

func (d *personalDiagnostics) globalQuality(device string, cells map[mapCellID]*mapQualitySummary) *mapQualitySummary {
	if d.total.observed <= 0 {
		return &mapQualitySummary{}
	}
	measured := make(map[string]qualityMean)
	var estimatedDownload, estimatedUpload qualityMean
	for id, area := range d.cells {
		addQualitySamples(measured, d.quality.samples[id][device])
		q := cells[id]
		if q.EstimatedDownload {
			estimatedDownload.add(q.DownloadMbps, area.observed-area.outage)
		}
		if q.EstimatedUpload {
			estimatedUpload.add(q.UploadMbps, area.observed-area.outage)
		}
	}
	dlMean, ulMean, latencyMean := measured[qualityDownload], measured[qualityUpload], measured[qualityLatency]
	dl, ul, latency := dlMean.result(), ulMean.result(), latencyMean.result()
	usedDL, usedUL := false, false
	if dl == nil {
		dl = estimatedDownload.result()
		usedDL = dl != nil
	}
	if ul == nil {
		ul = estimatedUpload.result()
		usedUL = ul != nil
	}
	availability := max(0, 1-d.total.outage/d.total.observed)
	var count *int
	if !d.total.missingIncidents {
		distinct := len(d.total.incidents)
		count = &distinct
	}
	result := scoreQualityDevice(availability, dl, ul, latency, count, d.total.observed, usedDL || usedUL)
	result.EstimatedDownload, result.EstimatedUpload = usedDL, usedUL
	return &result
}
