package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"
)

type comparisonQuery struct {
	mapQuery
	hypothesisFrom, hypothesisTo int64
	reference                    string
	community, customPeriod      bool
}

func parseComparisonQuery(r *http.Request, now time.Time) (comparisonQuery, error) {
	values := r.URL.Query()
	query, err := parseMapQuery(values)
	if err != nil {
		return comparisonQuery{}, err
	}
	input := comparisonQuery{mapQuery: query, reference: strings.ToLower(values.Get("referenceDeviceId"))}
	input.unidentifiedOperator = query.operator == "unknown"
	if len(values["deviceId"]) != 1 || !validUUID(query.device) || values.Has("paths") {
		return input, errors.New("un appareil à comparer est requis")
	}
	switch values.Get("mode") {
	case "community":
		input.community = true
		if values.Has("referenceDeviceId") {
			return input, errors.New("référence communautaire invalide")
		}
	case "personal":
		if input.reference != "" && (!validUUID(input.reference) || input.reference == query.device) {
			return input, errors.New("choisissez un autre appareil du compte")
		}
	default:
		return input, errors.New("type de comparaison invalide")
	}
	if query.operator != "" && query.operator != "unknown" && !publicOperatorCode.MatchString(query.operator) {
		return input, errors.New("code opérateur invalide")
	}
	dayEnd := (now.UnixMilli()/communityDayMs + 1) * communityDayMs
	defaultStart := dayEnd - 90*communityDayMs
	input.hypothesisFrom, input.hypothesisTo = defaultStart, dayEnd
	if values.Has("toMs") {
		if values.Get("toMs") == "" || query.to%communityDayMs != 0 {
			return input, errors.New("la période doit être exprimée en jours UTC")
		}
	} else {
		input.to = dayEnd
	}
	if values.Has("fromMs") {
		if values.Get("fromMs") == "" || query.from%communityDayMs != 0 {
			return input, errors.New("la période doit être exprimée en jours UTC")
		}
	} else {
		input.from = max(0, input.to-90*communityDayMs)
	}
	if input.from >= input.to {
		return input, errors.New("période invalide")
	}
	input.customPeriod = input.from != defaultStart || input.to != dayEnd
	return input, nil
}

type comparisonTotals struct {
	observed, outage float64
}

func (t *comparisonTotals) add(duration float64, outage bool) {
	t.observed += duration
	if outage {
		t.outage += duration
	}
}

func comparisonMeanTripRate(trips map[string]comparisonTotals) float64 {
	var sum float64
	for _, trip := range trips {
		sum += trip.outage / trip.observed
	}
	return sum / float64(len(trips))
}

type comparisonObservation struct {
	account, uuid, device, model, operator string
	motion                                 int
	mapFragment
}

type comparisonDevice struct {
	comparisonTotals
	account, model string
	trips          map[string]comparisonTotals
	hypothesisDays map[int64]struct{}
}

func (d *comparisonDevice) observe(f comparisonObservation, duration float64) {
	if d.model != f.model {
		d.model = ""
	}
	trip := d.trips[f.uuid]
	trip.add(duration, f.outage)
	d.trips[f.uuid] = trip
	d.add(duration, f.outage)
}

type comparisonCellData struct {
	comparisonTotals
	unknownOperator float64
	trips           map[string]bool
	matching        hypothesisCell
	hypothesis      hypothesisCell
}

type comparisonBaseline struct {
	rate, meanTripRate float64
	lowReliability     bool
	confidence         int
}

func compareBaseline(devices map[string]*comparisonDevice, threshold int, community bool,
	include func(*comparisonDevice) bool) (comparisonBaseline, bool) {
	accounts := make(map[string]struct{})
	days := make(map[int64]struct{})
	trips := 0
	var sum, sumTripRates float64
	count := 0
	for _, device := range devices {
		if !include(device) || device.observed <= 0 {
			continue
		}
		accounts[device.account] = struct{}{}
		for day := range device.hypothesisDays {
			days[day] = struct{}{}
		}
		trips += len(device.trips)
		sum += device.outage / device.observed
		sumTripRates += comparisonMeanTripRate(device.trips)
		count++
	}
	if count == 0 || len(accounts) < threshold {
		return comparisonBaseline{}, false
	}
	lowReliability := trips < 3 || (community && len(accounts) < 3)
	confidence := 1
	if !lowReliability && len(days) >= 2 {
		confidence = 2
		if len(days) >= 3 && trips >= 6 && (!community || len(accounts) >= 3) {
			confidence = 3
		}
	}
	return comparisonBaseline{sum / float64(count), sumTripRates / float64(count), lowReliability, confidence}, true
}

func anyComparisonDevice(*comparisonDevice) bool { return true }

type comparisonGroup struct {
	comparable, actual, expected float64
	weightedTripRates            float64
	percentileSum, percentileMs  float64
	confidence                   int
}

func (g *comparisonGroup) add(target *comparisonTotals, baseline comparisonBaseline, percentile *float64) {
	g.comparable += target.observed
	g.actual += target.outage
	g.expected += target.observed * baseline.rate
	g.weightedTripRates += target.observed * baseline.meanTripRate
	if g.confidence == 0 || baseline.confidence < g.confidence {
		g.confidence = baseline.confidence
	}
	if percentile != nil {
		g.percentileSum += target.observed * *percentile
		g.percentileMs += target.observed
	}
}

type comparisonGroupResponse struct {
	ComparableMs          int64    `json:"comparableMs"`
	ReferenceRate         float64  `json:"referenceRate"`
	ReferenceMeanTripRate float64  `json:"referenceMeanTripRate"`
	Confidence            string   `json:"confidence"`
	Informational         bool     `json:"informational"`
	ExpectedOutageMs      *float64 `json:"expectedOutageMs,omitempty"`
	ExcessPoints          *float64 `json:"excessPoints,omitempty"`
	PerformancePercentile *float64 `json:"performancePercentile,omitempty"`
}

func (g comparisonGroup) response(informational bool) *comparisonGroupResponse {
	if g.comparable == 0 {
		return nil
	}
	result := &comparisonGroupResponse{ComparableMs: int64(math.Round(g.comparable)), ReferenceRate: g.expected / g.comparable,
		ReferenceMeanTripRate: g.weightedTripRates / g.comparable, Confidence: [4]string{"", "low", "moderate", "high"}[g.confidence], Informational: informational}
	if !informational {
		points := 100 * (g.actual - g.expected) / g.comparable
		result.ExpectedOutageMs = &g.expected
		result.ExcessPoints = &points
		result.PerformancePercentile = g.percentile()
	}
	return result
}

func (g comparisonGroup) percentile() *float64 {
	if g.percentileMs <= 0 {
		return nil
	}
	value := g.percentileSum / g.percentileMs
	return &value
}

type comparisonClientInput struct {
	ComparableMs       float64 `json:"comparableMs"`
	ComparableOutageMs float64 `json:"comparableOutageMs"`
}

type comparisonMetrics struct {
	ComparisonInput          *comparisonClientInput `json:"comparisonInput,omitempty"`
	workerInput              comparisonClientInput
	Quality                  *mapQualitySummary          `json:"quality"`
	DiagnosticDetails        *diagnosticDetails          `json:"diagnosticDetails"`
	Hypothesis               *comparisonHypothesis       `json:"hypothesis"`
	ObservedMs               int64                       `json:"observedMs"`
	OutageMs                 int64                       `json:"outageMs"`
	ComparableMs             int64                       `json:"comparableMs"`
	ComparableOutageMs       int64                       `json:"comparableOutageMs"`
	NonComparableMs          int64                       `json:"nonComparableMs"`
	WithoutMatchingContextMs int64                       `json:"withoutMatchingContextMs"`
	UnknownOperatorMs        int64                       `json:"unknownOperatorMs"`
	OutageOnNonComparableMs  int64                       `json:"outageOnNonComparableMs"`
	ReferenceRate            *float64                    `json:"referenceRate"`
	ReferenceMeanTripRate    *float64                    `json:"referenceMeanTripRate"`
	OtherOperators           []comparisonOperatorContext `json:"otherOperators"`
	ExpectedOutageMs         *float64                    `json:"expectedOutageMs"`
	ExcessOutageMs           *float64                    `json:"excessOutageMs"`
	ExcessPoints             *float64                    `json:"excessPoints"`
	ExcessMinutesPerHour     *float64                    `json:"excessMinutesPerHour"`
	Coverage                 *float64                    `json:"coverage"`
	LowReliability           bool                        `json:"lowReliability"`
	SameModel                *comparisonGroupResponse    `json:"sameModel"`
	OtherModels              *comparisonGroupResponse    `json:"otherModels"`
	SameModelOtherNetworks   *comparisonGroupResponse    `json:"sameModelOtherNetworks"`
	AllNetworks              *comparisonGroupResponse    `json:"allNetworks"`
	PerformancePercentile    *float64                    `json:"performancePercentile"`
}

type comparisonOperatorContext struct {
	ID                    string  `json:"id"`
	Label                 string  `json:"label"`
	Rate                  float64 `json:"rate"`
	ObservedMs            int64   `json:"observedMs"`
	ReferenceMeanTripRate float64 `json:"referenceMeanTripRate"`
}

type comparisonRollup struct {
	comparisonTotals
	main, sameModel, otherModels, sameModelOtherNetworks, allNetworks comparisonGroup
	unknownOperator                                                   float64
	lowReliability                                                    bool
	operators                                                         map[string]comparisonGroup
}

func (r *comparisonRollup) merge(cell comparisonRollup) {
	if len(cell.operators) > 0 && r.operators == nil {
		r.operators = make(map[string]comparisonGroup)
	}
	for code, src := range cell.operators {
		dst := r.operators[code]
		dst.comparable += src.comparable
		dst.expected += src.expected
		dst.weightedTripRates += src.weightedTripRates
		r.operators[code] = dst
	}
	r.observed += cell.observed
	r.outage += cell.outage
	r.unknownOperator += cell.unknownOperator
	r.lowReliability = r.lowReliability || cell.lowReliability
	for _, groups := range [][2]*comparisonGroup{{&r.main, &cell.main}, {&r.sameModel, &cell.sameModel}, {&r.otherModels, &cell.otherModels},
		{&r.sameModelOtherNetworks, &cell.sameModelOtherNetworks}, {&r.allNetworks, &cell.allNetworks}} {
		dst, src := groups[0], groups[1]
		dst.comparable += src.comparable
		dst.actual += src.actual
		dst.expected += src.expected
		dst.weightedTripRates += src.weightedTripRates
		dst.percentileSum += src.percentileSum
		dst.percentileMs += src.percentileMs
		if src.confidence != 0 && (dst.confidence == 0 || src.confidence < dst.confidence) {
			dst.confidence = src.confidence
		}
	}
}

func (r comparisonRollup) metrics() comparisonMetrics {
	out := comparisonMetrics{
		workerInput: comparisonClientInput{r.main.comparable, r.main.actual},
		ObservedMs:  int64(math.Round(r.observed)), OutageMs: int64(math.Round(r.outage)),
		ComparableMs: int64(math.Round(r.main.comparable)), ComparableOutageMs: int64(math.Round(r.main.actual)),
		UnknownOperatorMs: int64(math.Round(r.unknownOperator)), SameModel: r.sameModel.response(false), OtherModels: r.otherModels.response(false),
		SameModelOtherNetworks: r.sameModelOtherNetworks.response(true), AllNetworks: r.allNetworks.response(true),
	}
	out.NonComparableMs = max(0, out.ObservedMs-out.ComparableMs)
	out.WithoutMatchingContextMs = max(0, out.NonComparableMs-out.UnknownOperatorMs)
	out.OutageOnNonComparableMs = max(0, out.OutageMs-out.ComparableOutageMs)
	if r.observed > 0 {
		coverage := min(1, r.main.comparable/r.observed)
		out.Coverage = &coverage
		out.LowReliability = r.lowReliability || coverage < .5
	}
	if r.main.comparable > 0 {
		rate, meanTripRate := r.main.expected/r.main.comparable, r.main.weightedTripRates/r.main.comparable
		out.ReferenceRate, out.ReferenceMeanTripRate = &rate, &meanTripRate
		excess := r.main.actual - r.main.expected
		points, minutes := excess/r.main.comparable*100, excess/r.main.comparable*60
		out.ExpectedOutageMs = &r.main.expected
		out.ExcessOutageMs = &excess
		out.ExcessPoints = &points
		out.ExcessMinutesPerHour = &minutes
	}
	out.PerformancePercentile = r.main.percentile()
	out.OtherOperators = comparisonOperatorRows(r.operators)
	return out
}

func (m *comparisonMetrics) forClient() {
	m.ComparisonInput = &m.workerInput
	m.ExpectedOutageMs = nil
	m.ExcessOutageMs = nil
	m.ExcessPoints = nil
	m.ExcessMinutesPerHour = nil
}

func outagePercentile(target comparisonTotals, references map[string]*comparisonDevice, include func(*comparisonDevice) bool) float64 {
	rate := target.outage / target.observed
	var rank float64
	count := 0
	for _, other := range references {
		if !include(other) || other.observed <= 0 {
			continue
		}
		count++
		delta := other.outage/other.observed - rate
		if math.Abs(delta) <= 1e-9 {
			rank += .5
		} else if delta > 0 {
			rank++
		}
	}
	return 100 * rank / float64(count)
}

func addComparisonGroup(group *comparisonGroup, target *comparisonTotals, devices map[string]*comparisonDevice,
	threshold int, community, informational bool, include func(*comparisonDevice) bool) (comparisonBaseline, bool) {
	baseline, ok := compareBaseline(devices, threshold, community, include)
	if !ok {
		return baseline, false
	}
	var percentile *float64
	if community && !informational {
		rank := outagePercentile(*target, devices, include)
		percentile = &rank
	}
	group.add(target, baseline, percentile)
	return baseline, true
}

func compareCell(cell *comparisonCellData, threshold int, community bool) comparisonRollup {
	rollup := comparisonRollup{comparisonTotals: cell.comparisonTotals, unknownOperator: cell.unknownOperator}
	contexts := make(map[hypothesisContext]float64)
	for key, personal := range cell.matching.target {
		context, target := key.context, &personal.comparisonTotals
		contexts[context] += target.observed
		devices := cell.matching.reference[context]
		baseline, mainOK := addComparisonGroup(&rollup.main, target, devices, threshold, community, false, anyComparisonDevice)
		if mainOK {
			rollup.lowReliability = rollup.lowReliability || baseline.lowReliability
		}
		elsewhere := cell.matching.elsewhere(context)
		if _, elsewhereOK := compareBaseline(elsewhere, threshold, community, anyComparisonDevice); mainOK && elsewhereOK {
			addComparisonGroup(&rollup.allNetworks, target, cell.matching.acrossNetworks(context, true), threshold, community, true, anyComparisonDevice)
		}
		if key.model != "" {
			same := func(d *comparisonDevice) bool { return d.model == key.model }
			other := func(d *comparisonDevice) bool { return d.model != "" && d.model != key.model }
			addComparisonGroup(&rollup.sameModel, target, devices, threshold, community, false, same)
			addComparisonGroup(&rollup.otherModels, target, devices, threshold, community, false, other)
			addComparisonGroup(&rollup.sameModelOtherNetworks, target, elsewhere, threshold, community, true, same)
		}
	}
	operators := make(map[string]comparisonGroup)
	for context, devices := range cell.matching.reference {
		if contexts[context] > 0 {
			continue
		}
		var duration float64
		for subject, observed := range contexts {
			if subject.slot == context.slot && subject.motion == context.motion && subject.corridor == context.corridor {
				duration += observed
			}
		}
		if duration <= 0 {
			continue
		}
		baseline, ok := compareBaseline(devices, threshold, community, anyComparisonDevice)
		if !ok {
			continue
		}
		total := operators[context.operator]
		total.add(&comparisonTotals{observed: duration}, baseline, nil)
		operators[context.operator] = total
	}
	rollup.operators = operators
	return rollup
}

func comparisonOperatorRows(operators map[string]comparisonGroup) []comparisonOperatorContext {
	rows := make([]comparisonOperatorContext, 0, len(operators))
	for code, total := range operators {
		rows = append(rows, comparisonOperatorContext{code, communityOperatorLabel(code), total.expected / total.comparable, int64(math.Round(total.comparable)), total.weightedTripRates / total.comparable})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	return rows
}

const comparisonSlotMs = float64(4 * time.Hour / time.Millisecond)

func comparisonPortions(f comparisonObservation, z int, visit func(mapCellID, comparisonObservation, hypothesisContext)) {
	comparisonGridPortions(f, mapViewGrid{z: z}, visit)
}

func comparisonGridPortions(f comparisonObservation, grid mapViewGrid, visit func(mapCellID, comparisonObservation, hypothesisContext)) {
	grid.visit(f.mapFragment, func(id mapCellID, lo, hi float64) {
		within := sliceFragment(f.mapFragment, lo, hi)
		for start := within.start; start < within.end; {
			end := min(within.end, (math.Floor(start/comparisonSlotMs)+1)*comparisonSlotMs)
			piece := f
			piece.mapFragment = sliceFragment(within, (start-within.start)/(within.end-within.start), (end-within.start)/(within.end-within.start))
			piece.start, piece.end = start, end
			context := hypothesisContext{operator: f.operator, slot: int(math.Floor(start/comparisonSlotMs)) % 6, motion: f.motion}
			if context.motion >= 2 {
				box := id.box()
				point := interpolateMap(piece.a, piece.b, .5)
				cellCenter := id.center()
				if id.hex() {
					point.x += math.Round(cellCenter.x - point.x)
				}
				width := (box.maxX - box.minX) * 40075017 * math.Cos(geographic(cellCenter)[0]*math.Pi/180)
				subdivisions := min(4, max(1, int(width/50)))
				across := (point.y - box.minY) / (box.maxY - box.minY)
				if context.motion%2 == 1 {
					across = (point.x - box.minX) / (box.maxX - box.minX)
				}
				context.corridor = min(subdivisions-1, max(0, int(across*float64(subdivisions))))
			}
			visit(id, piece, context)
			start = end
		}
	})
}

func readComparisonObservations(ctx context.Context, tx *sql.Tx, q comparisonQuery, box mercatorBox,
	accountID string, reference bool, visit func(comparisonObservation)) error {
	condition := "m.account_id=? AND m.device_id=?"
	args := []any{accountID, q.device}
	if reference && q.community {
		condition = "m.account_id<>? AND m.device_id<>'' AND " + publicCommunitySegment
		args = []any{accountID}
	} else if reference {
		args[1] = q.reference
	}
	if reference {
		condition += " AND (" + knownCommunityOperator + ")"
	} else {
		switch q.operator {
		case "":
		case "unknown":
			condition += " AND NOT (" + knownCommunityOperator + ")"
		default:
			condition += " AND m.operator_id=?"
			args = append(args, q.operator)
		}
	}
	condition += " AND m.start_ms<? AND m.end_ms>?"
	args = append(args, q.to, q.from)
	scan := spatialMapScan(box)
	if !reference || !q.community {
		var err error
		scan, err = privateSpatialMapScan(ctx, tx, box, accountID)
		if err != nil {
			return err
		}
	}
	args = append(args, scan.args...)
	order := ""
	if !reference {
		order = " ORDER BY m.uuid,m.start_ms,m.id"
	}
	rows, err := tx.QueryContext(ctx, `SELECT m.account_id,m.uuid,m.device_id,m.device_label,
		CASE WHEN `+knownCommunityOperator+` THEN m.operator_id ELSE 'unknown' END,
		m.start_ms,m.end_ms,m.x0,m.y0,m.x1,m.y1,m.outage
		FROM `+scan.from+` WHERE `+condition+scan.condition+order, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var f comparisonObservation
		if err := rows.Scan(&f.account, &f.uuid, &f.device, &f.model, &f.operator, &f.start, &f.end,
			&f.a.x, &f.a.y, &f.b.x, &f.b.y, &f.outage); err != nil {
			return err
		}
		if f.a.x == f.b.x && f.a.x == box.maxX && box.maxX < 1 || f.a.y == f.b.y && f.a.y == box.maxY && box.maxY < 1 {
			continue
		}
		if f.end <= f.start {
			continue
		}
		f.motion = hypothesisContextFor(f).motion
		if piece, ok := f.clip(box, float64(q.from), float64(q.to)); ok {
			f.mapFragment = piece
			f.model = strings.ToLower(strings.TrimSpace(f.model))
			visit(f)
		}
	}
	return rows.Err()
}

type comparisonCellResponse struct {
	Geometry mapCellGeometry `json:"geometry,omitempty"`
	ID       string          `json:"id"`
	Bounds   [4]float64      `json:"bounds"`
	comparisonMetrics
}

type comparisonResponse struct {
	Grid               string                   `json:"grid"`
	Resolution         int                      `json:"resolution"`
	Summary            comparisonMetrics        `json:"summary"`
	Cells              []comparisonCellResponse `json:"cells"`
	Threshold          int                      `json:"threshold"`
	Diagnostic         comparisonDiagnostic     `json:"diagnostic"`
	diagnosticsPending bool
}

type diagnosticZone struct {
	Geometry       mapCellGeometry `json:"geometry,omitempty"`
	ID             string          `json:"id"`
	Bounds         [4]float64      `json:"bounds"`
	ObservedMs     int64           `json:"observedMs"`
	OutageMs       int64           `json:"outageMs"`
	ExcessOutageMs *float64        `json:"excessOutageMs"`
	Trips          int             `json:"trips"`
	AffectedTrips  int             `json:"affectedTrips"`
}

type comparisonDiagnostic struct {
	Mode               string           `json:"mode"`
	ComparableMs       int64            `json:"comparableMs"`
	WithoutReferenceMs int64            `json:"withoutReferenceMs"`
	Coverage           *float64         `json:"coverage"`
	Zones              []diagnosticZone `json:"zones"`
}

func summarizeDiagnostic(summary comparisonMetrics, cells []comparisonCellResponse, details map[mapCellID]*comparisonCellData) comparisonDiagnostic {
	result := comparisonDiagnostic{Mode: "private", ComparableMs: summary.ComparableMs, WithoutReferenceMs: summary.NonComparableMs, Coverage: summary.Coverage, Zones: []diagnosticZone{}}
	if summary.ExcessOutageMs != nil {
		result.Mode = "relative"
	}
	for _, cell := range cells {
		var excess *float64
		if result.Mode == "relative" {
			excess = cell.ExcessOutageMs
			if excess == nil || *excess < 0.5 {
				continue
			}
		} else if cell.OutageMs == 0 {
			continue
		}
		id, _ := parseCellID(cell.ID)
		trips := details[id].trips
		affected := 0
		for _, down := range trips {
			if down {
				affected++
			}
		}
		result.Zones = append(result.Zones, diagnosticZone{cell.Geometry, cell.ID, cell.Bounds, cell.ObservedMs, cell.OutageMs, excess, len(trips), affected})
	}
	sort.Slice(result.Zones, func(i, j int) bool {
		a, b := result.Zones[i], result.Zones[j]
		if a.ExcessOutageMs != nil && *a.ExcessOutageMs != *b.ExcessOutageMs {
			return *a.ExcessOutageMs > *b.ExcessOutageMs
		}
		if a.OutageMs != b.OutageMs {
			return a.OutageMs > b.OutageMs
		}
		if a.AffectedTrips != b.AffectedTrips {
			return a.AffectedTrips > b.AffectedTrips
		}
		return a.ID < b.ID
	})
	result.Zones = result.Zones[:min(len(result.Zones), 12)]
	return result
}

func collectComparison(ctx context.Context, tx *sql.Tx, q comparisonQuery, accountID string, threshold int) (comparisonResponse, error) {
	view := []mercatorBox{{0, 0, 1, 1}}
	if q.bbox != nil {
		view = q.bbox.project()
	}
	grid, err := newMapViewGrid(q.mapQuery, view, view)
	if err != nil {
		return comparisonResponse{}, err
	}
	result := comparisonResponse{Threshold: threshold, Cells: make([]comparisonCellResponse, 0)}
	details, err := newPersonalDiagnostics(ctx, tx, accountID, q.mapQuery)
	if err != nil {
		return result, err
	}
	cells := make(map[mapCellID]*comparisonCellData)
	observe := func(f comparisonObservation, reference bool) {
		comparisonGridPortions(f, grid, func(id mapCellID, portion comparisonObservation, matching hypothesisContext) {
			cell := cells[id]
			if cell == nil {
				if reference {
					return
				}
				cell = &comparisonCellData{trips: make(map[string]bool)}
				cells[id] = cell
			}
			if !reference {
				details.add(id, portion)
				duration := portion.end - portion.start
				cell.add(duration, portion.outage)
				cell.trips[portion.uuid] = cell.trips[portion.uuid] || portion.outage
				if portion.operator == "unknown" {
					cell.unknownOperator += duration
				}
			}
			cell.matching.observeContext(portion, matching, reference, false)
			if q.community {
				if recent, ok := portion.clip(mercatorBox{0, 0, 1, 1}, float64(q.hypothesisFrom), float64(q.hypothesisTo)); ok {
					portion.mapFragment = recent
					cell.hypothesis.observeContext(portion, matching, reference, true)
				}
			}
		})
	}
	readSubject := func() error {
		for _, box := range grid.fetched {
			if err := readComparisonObservations(ctx, tx, q, box, accountID, false, func(f comparisonObservation) {
				observe(f, false)
			}); err != nil {
				return err
			}
		}
		return nil
	}
	if err := readSubject(); err != nil {
		return result, err
	}
	if q.adaptive {
		var density mapDensity
		for _, cell := range cells {
			density.observe(cell.observed, len(cell.trips))
		}
		if density.refine(q.mapQuery, grid, view) {
			grid = gridAt(grid.z+1, grid.hex, view)
			clear(cells)
			clear(details.cells)
			clear(details.quality.cells)
			details.total = newDiagnosticArea()
			if err := readSubject(); err != nil {
				return result, err
			}
		}
	}
	result.Grid, result.Resolution = grid.name(), grid.z
	if err := details.quality.readSamples(ctx, tx, accountID, q.mapQuery, grid.z, grid.fetched); err != nil {
		return result, err
	}
	if err := details.readEvents(ctx, tx, accountID, q.mapQuery, grid.z); err != nil {
		return result, err
	}
	var summary comparisonRollup
	var hypothesis hypothesisEvidence
	if len(cells) > 0 && (q.community || q.reference != "") {
		for _, box := range grid.fetched {
			if err := readComparisonObservations(ctx, tx, q, box, accountID, true, func(f comparisonObservation) {
				observe(f, true)
			}); err != nil {
				return result, err
			}
		}
	}
	cellQuality := make(map[mapCellID]*mapQualitySummary, len(cells))
	for id, cell := range cells {
		totals := compareCell(cell, threshold, q.community)
		summary.merge(totals)
		entry := comparisonCellResponse{ID: id.String(), Bounds: id.bounds(), Geometry: id.geometry(), comparisonMetrics: totals.metrics()}
		quality := details.quality.summarizeDevice(id, q.device, details.quality.cells[id][q.device])
		cellQuality[id] = &quality
		entry.Quality = &quality
		entry.DiagnosticDetails = details.cells[id].details(&quality)
		if q.community {
			evidence := cell.hypothesis.evidence(threshold)
			entry.Hypothesis = evidence.response()
			hypothesis.merge(evidence)
		}
		result.Cells = append(result.Cells, entry)
	}
	sort.Slice(result.Cells, func(i, j int) bool { return result.Cells[i].ID < result.Cells[j].ID })
	result.Summary = summary.metrics()
	result.Summary.Quality = details.globalQuality(q.device, cellQuality)
	result.Summary.DiagnosticDetails = details.total.details(result.Summary.Quality)
	result.diagnosticsPending = details.pending
	result.Diagnostic = summarizeDiagnostic(result.Summary, result.Cells, cells)
	if q.community {
		result.Summary.Hypothesis = hypothesis.response()
	}
	return result, nil
}

func (s *service) compareMap(w http.ResponseWriter, r *http.Request, auth credential) {
	query, err := parseComparisonQuery(r, time.Now())
	if err != nil {
		reject(w, r, 400, err.Error())
		return
	}
	if err := parseMapTransport(r, &query.mapQuery, false, true); err != nil {
		reject(w, r, http.StatusBadRequest, err.Error())
		return
	}
	select {
	case s.communitySlots <- struct{}{}:
		defer func() { <-s.communitySlots }()
	default:
		reject(w, r, 503, "la carte est occupée")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer tx.Rollback()
	threshold := 1
	var thresholds communityThresholds
	if query.community {
		state, err := s.communityState(ctx, tx, auth)
		if err != nil {
			s.storageError(w, err)
			return
		}
		if !state.Access {
			reject(w, r, 403, "une contribution communautaire active est requise")
			return
		}
		thresholds = state.Thresholds
		threshold = max(thresholds.selected(query.operator != "", query.customPeriod), thresholds.selected(true, query.customPeriod))
	}
	var hasTarget, hasReference bool
	err = tx.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM map_segments WHERE account_id=? AND device_id=?),
		EXISTS(SELECT 1 FROM map_segments WHERE account_id=? AND device_id=?)`,
		auth.ID, query.device, auth.ID, query.reference).Scan(&hasTarget, &hasReference)
	if err != nil {
		s.storageError(w, err)
		return
	}
	if !hasTarget || (!query.community && query.reference != "" && !hasReference) {
		reject(w, r, 404, "appareil indisponible")
		return
	}
	pending := false
	build := func() (compressedMapResponse, error) {
		result, err := collectComparison(ctx, tx, query, auth.ID, threshold)
		if err != nil {
			return nil, err
		}
		pending = result.diagnosticsPending
		return s.encodeComparisonMap(query, auth.ID, result)
	}
	var data compressedMapResponse
	if query.community {
		key := newSharedMapCacheKey(query.mapQuery, auth.ID, "community-compare", query.reference,
			thresholds, query.customPeriod, query.hypothesisTo)
		if err = key.readSnapshotVersion(ctx, tx); err != nil {
			s.storageError(w, err)
			return
		}
		data, err = s.sharedMapResult(ctx, key, build)
	} else {
		data, err = build()
	}
	if errors.Is(err, errMapResolution) {
		reject(w, r, http.StatusBadRequest, err.Error())
		return
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		s.storageError(w, err)
		return
	}
	if pending {
		s.requestMapIndex(auth.ID)
	}
	data, err = data.withKnown(query.transport)
	if err != nil {
		s.storageError(w, err)
		return
	}
	s.publishSharedMap(w, r, data)
}

func (s *service) encodeComparisonMap(query comparisonQuery, accountID string, result comparisonResponse) (compressedMapResponse, error) {
	var response any = result
	if query.transport != nil {
		mode := "personal-compare"
		if query.community {
			mode = "community-compare"
		}
		if query.transport.compute {
			result.Summary.forClient()
			for i := range result.Cells {
				result.Cells[i].forClient()
			}
			mode += "-input-v1"
		}
		scope := transportScope(query.mapQuery, result.Grid, result.Resolution, accountID, mode, query.reference)
		tiles, err := buildMapTiles(s.tileSecret, scope, &mapTransportQuery{}, query.bbox.project(), result.Cells,
			func(cell comparisonCellResponse) string { return cell.ID })
		if err != nil {
			return nil, err
		}
		if query.transport.compute {
			tiles.Compute = "client"
			tiles.InputVersion = workerInputVersion
		}
		response = struct {
			comparisonResponse
			*mapTileTransport
			Cells []comparisonCellResponse `json:"cells,omitempty"`
		}{comparisonResponse: result, mapTileTransport: tiles}
	}
	data, err := json.Marshal(response)
	return compressedMapResponse(data), err
}

func (s *service) compareFilters(w http.ResponseWriter, r *http.Request, auth credential) {
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer tx.Rollback()
	state, err := s.communityState(ctx, tx, auth)
	if err != nil {
		s.storageError(w, err)
		return
	}
	devices, err := readMapFacets(ctx, tx, `SELECT device_id, max(device_label) FROM map_segments WHERE account_id=? AND device_id<>''
		GROUP BY device_id ORDER BY max(device_label),device_id`, auth.ID)
	if err != nil {
		s.storageError(w, err)
		return
	}
	for i := range devices {
		devices[i].Label = deviceLabel(devices[i].ID, devices[i].Label)
	}
	operators, err := readMapFacets(ctx, tx, `SELECT CASE WHEN `+knownCommunityOperator+` THEN m.operator_id ELSE 'unknown' END code, ''
		FROM map_segments m WHERE m.account_id=? AND m.device_id<>'' GROUP BY code ORDER BY code`, auth.ID)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		s.storageError(w, err)
		return
	}
	for i := range operators {
		operators[i].Label = communityOperatorLabel(operators[i].ID)
	}
	s.publishCommunity(w, r, struct {
		Devices         []mapFacet `json:"devices"`
		Operators       []mapFacet `json:"operators"`
		CommunityAccess bool       `json:"communityAccess"`
	}{devices, operators, state.Access})
}
