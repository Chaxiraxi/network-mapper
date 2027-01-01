package main

import (
	"context"
	"database/sql"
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
	if !validUUID(query.device) || values.Has("paths") {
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

type comparisonObservation struct {
	account, uuid, device, model, operator string
	mapFragment
}

type comparisonTargetKey struct {
	operator, model string
}

type comparisonDevice struct {
	comparisonTotals
	account, model string
	trips          map[string]struct{}
	hypothesisDays map[int64]struct{}
}

func (d *comparisonDevice) observe(f comparisonObservation, duration float64) {
	if d.model != f.model {
		d.model = ""
	}
	d.trips[f.uuid] = struct{}{}
	d.add(duration, f.outage)
}

type comparisonCellData struct {
	target     map[comparisonTargetKey]*comparisonTotals
	baselines  map[string]map[string]*comparisonDevice
	trips      map[string]bool
	hypothesis hypothesisCell
}

type comparisonBaseline struct {
	rate           float64
	lowReliability bool
}

func compareBaseline(devices map[string]*comparisonDevice, threshold int, community bool,
	include func(*comparisonDevice) bool) (comparisonBaseline, bool) {
	accounts := make(map[string]struct{})
	trips := 0
	sum := 0.0
	count := 0
	for _, device := range devices {
		if !include(device) || device.observed <= 0 {
			continue
		}
		accounts[device.account] = struct{}{}
		trips += len(device.trips)
		sum += device.outage / device.observed
		count++
	}
	if len(accounts) < threshold {
		return comparisonBaseline{}, false
	}
	return comparisonBaseline{sum / float64(count), trips < 3 || (community && len(accounts) < 3)}, true
}

func anyComparisonDevice(*comparisonDevice) bool { return true }

type comparisonGroup struct {
	comparable, actual, expected float64
}

func (g *comparisonGroup) add(target *comparisonTotals, rate float64) {
	g.comparable += target.observed
	g.actual += target.outage
	g.expected += target.observed * rate
}

type comparisonGroupResponse struct {
	ComparableMs     int64   `json:"comparableMs"`
	ExpectedOutageMs float64 `json:"expectedOutageMs"`
	ExcessPoints     float64 `json:"excessPoints"`
}

func (g comparisonGroup) response() *comparisonGroupResponse {
	if g.comparable == 0 {
		return nil
	}
	return &comparisonGroupResponse{int64(math.Round(g.comparable)), g.expected, 100 * (g.actual - g.expected) / g.comparable}
}

type comparisonMetrics struct {
	Hypothesis              *comparisonHypothesis    `json:"hypothesis"`
	ObservedMs              int64                    `json:"observedMs"`
	OutageMs                int64                    `json:"outageMs"`
	ComparableMs            int64                    `json:"comparableMs"`
	ComparableOutageMs      int64                    `json:"comparableOutageMs"`
	NonComparableMs         int64                    `json:"nonComparableMs"`
	UnknownOperatorMs       int64                    `json:"unknownOperatorMs"`
	OutageOnNonComparableMs int64                    `json:"outageOnNonComparableMs"`
	ExpectedOutageMs        *float64                 `json:"expectedOutageMs"`
	ExcessOutageMs          *float64                 `json:"excessOutageMs"`
	ExcessPoints            *float64                 `json:"excessPoints"`
	ExcessMinutesPerHour    *float64                 `json:"excessMinutesPerHour"`
	Coverage                *float64                 `json:"coverage"`
	LowReliability          bool                     `json:"lowReliability"`
	SameModel               *comparisonGroupResponse `json:"sameModel"`
	OtherModels             *comparisonGroupResponse `json:"otherModels"`
	PerformancePercentile   *float64                 `json:"performancePercentile"`
}

type comparisonOperatorContext struct {
	ID         string  `json:"id"`
	Label      string  `json:"label"`
	Rate       float64 `json:"rate"`
	ObservedMs int64   `json:"observedMs"`
}

type comparisonRollup struct {
	comparisonTotals
	main, sameModel, otherModels comparisonGroup
	unknownOperator              float64
	lowReliability               bool
	percentileSum, percentileMs  float64
}

func (r *comparisonRollup) merge(cell comparisonRollup) {
	r.observed += cell.observed
	r.outage += cell.outage
	r.unknownOperator += cell.unknownOperator
	r.lowReliability = r.lowReliability || cell.lowReliability
	r.percentileSum += cell.percentileSum
	r.percentileMs += cell.percentileMs
	for _, groups := range [][2]*comparisonGroup{{&r.main, &cell.main}, {&r.sameModel, &cell.sameModel}, {&r.otherModels, &cell.otherModels}} {
		dst, src := groups[0], groups[1]
		dst.comparable += src.comparable
		dst.actual += src.actual
		dst.expected += src.expected
	}
}

func (r comparisonRollup) metrics() comparisonMetrics {
	out := comparisonMetrics{
		ObservedMs: int64(math.Round(r.observed)), OutageMs: int64(math.Round(r.outage)),
		ComparableMs: int64(math.Round(r.main.comparable)), ComparableOutageMs: int64(math.Round(r.main.actual)),
		UnknownOperatorMs: int64(math.Round(r.unknownOperator)), SameModel: r.sameModel.response(), OtherModels: r.otherModels.response(),
	}
	out.NonComparableMs = max(0, out.ObservedMs-out.ComparableMs)
	out.OutageOnNonComparableMs = max(0, out.OutageMs-out.ComparableOutageMs)
	if r.observed > 0 {
		coverage := min(1, r.main.comparable/r.observed)
		out.Coverage = &coverage
		out.LowReliability = r.lowReliability || coverage < .5
	}
	if r.main.comparable > 0 {
		excess := r.main.actual - r.main.expected
		points, minutes := excess/r.main.comparable*100, excess/r.main.comparable*60
		out.ExpectedOutageMs = &r.main.expected
		out.ExcessOutageMs = &excess
		out.ExcessPoints = &points
		out.ExcessMinutesPerHour = &minutes
	}
	if r.percentileMs > 0 {
		rank := r.percentileSum / r.percentileMs
		out.PerformancePercentile = &rank
	}
	return out
}

func outagePercentile(target comparisonTotals, references map[string]*comparisonDevice) float64 {
	rate := target.outage / target.observed
	var rank float64
	for _, other := range references {
		delta := other.outage/other.observed - rate
		if math.Abs(delta) <= 1e-9 {
			rank += .5
		} else if delta > 0 {
			rank++
		}
	}
	return 100 * rank / float64(len(references))
}

func compareCell(cell *comparisonCellData, threshold int, community bool) (comparisonRollup, []comparisonOperatorContext) {
	var rollup comparisonRollup
	targetOperators := make(map[string]comparisonTotals)
	for key, target := range cell.target {
		rollup.observed += target.observed
		rollup.outage += target.outage
		if key.operator == "unknown" {
			rollup.unknownOperator += target.observed
			continue
		}
		total := targetOperators[key.operator]
		total.observed += target.observed
		total.outage += target.outage
		targetOperators[key.operator] = total
		devices := cell.baselines[key.operator]
		if baseline, ok := compareBaseline(devices, threshold, community, anyComparisonDevice); ok {
			rollup.main.add(target, baseline.rate)
			rollup.lowReliability = rollup.lowReliability || baseline.lowReliability
		}
		if key.model == "" {
			continue
		}
		if baseline, ok := compareBaseline(devices, threshold, community, func(d *comparisonDevice) bool { return d.model == key.model }); ok {
			rollup.sameModel.add(target, baseline.rate)
		}
		if baseline, ok := compareBaseline(devices, threshold, community, func(d *comparisonDevice) bool { return d.model != "" && d.model != key.model }); ok {
			rollup.otherModels.add(target, baseline.rate)
		}
	}
	if community {
		for operator, target := range targetOperators {
			references := cell.baselines[operator]
			if _, ok := compareBaseline(references, threshold, true, anyComparisonDevice); ok {
				rollup.percentileSum += outagePercentile(target, references) * target.observed
				rollup.percentileMs += target.observed
			}
		}
	}
	contextRows := make([]comparisonOperatorContext, 0)
	for operator, devices := range cell.baselines {
		if _, observed := targetOperators[operator]; observed {
			continue
		}
		baseline, ok := compareBaseline(devices, threshold, community, anyComparisonDevice)
		if !ok {
			continue
		}
		var duration float64
		for _, d := range devices {
			duration += d.observed
		}
		contextRows = append(contextRows, comparisonOperatorContext{operator, communityOperatorLabel(operator), baseline.rate, int64(math.Round(duration))})
	}
	sort.Slice(contextRows, func(i, j int) bool { return contextRows[i].ID < contextRows[j].ID })
	return rollup, contextRows
}

func readComparisonObservations(ctx context.Context, tx *sql.Tx, q comparisonQuery, box mercatorBox,
	accountID string, reference bool, visit func(comparisonObservation)) error {
	condition := "m.account_id=? AND m.device_id=?"
	args := []any{accountID, q.device}
	if reference && q.community {
		condition = "m.account_id<>? AND m.device_id<>'' AND EXISTS(SELECT 1 FROM community_consent c WHERE c.account_id=m.account_id)"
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
	args = append(args, q.to, q.from, box.maxX, box.minX, box.maxY, box.minY)
	rows, err := tx.QueryContext(ctx, `SELECT m.account_id,m.uuid,m.device_id,m.device_label,
		CASE WHEN `+knownCommunityOperator+` THEN m.operator_id ELSE 'unknown' END,
		m.start_ms,m.end_ms,m.x0,m.y0,m.x1,m.y1,m.outage
		FROM map_segments m JOIN map_segment_boxes b ON b.id=m.id WHERE `+condition+`
		AND m.start_ms<? AND m.end_ms>? AND b.min_x<=? AND b.max_x>=? AND b.min_y<=? AND b.max_y>=?`, args...)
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
		if piece, ok := f.clip(box, float64(q.from), float64(q.to)); ok {
			f.mapFragment = piece
			f.model = strings.ToLower(strings.TrimSpace(f.model))
			visit(f)
		}
	}
	return rows.Err()
}

type comparisonCellResponse struct {
	ID     string     `json:"id"`
	Bounds [4]float64 `json:"bounds"`
	comparisonMetrics
	OtherOperators []comparisonOperatorContext `json:"otherOperators"`
}

type comparisonResponse struct {
	Resolution int                      `json:"resolution"`
	Summary    comparisonMetrics        `json:"summary"`
	Cells      []comparisonCellResponse `json:"cells"`
	Threshold  int                      `json:"threshold"`
	Diagnostic comparisonDiagnostic     `json:"diagnostic"`
}

type diagnosticZone struct {
	ID             string     `json:"id"`
	Bounds         [4]float64 `json:"bounds"`
	ObservedMs     int64      `json:"observedMs"`
	OutageMs       int64      `json:"outageMs"`
	ExcessOutageMs *float64   `json:"excessOutageMs"`
	Trips          int        `json:"trips"`
	AffectedTrips  int        `json:"affectedTrips"`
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
		result.Zones = append(result.Zones, diagnosticZone{cell.ID, cell.Bounds, cell.ObservedMs, cell.OutageMs, excess, len(trips), affected})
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
	z := adaptiveResolution(q.resolution, view)
	result := comparisonResponse{Resolution: z, Threshold: threshold, Cells: make([]comparisonCellResponse, 0)}
	cells := make(map[mapCellID]*comparisonCellData)
	observeHypothesis := func(f comparisonObservation, box mercatorBox, reference bool) {
		if !q.community {
			return
		}
		piece, ok := f.clip(box, float64(q.hypothesisFrom), float64(q.hypothesisTo))
		if !ok {
			return
		}
		f.mapFragment = piece
		f.splitCells(z, func(id mapCellID, duration float64) {
			if cell := cells[id]; cell != nil {
				cell.hypothesis.observe(f, duration, reference)
			}
		})
	}
	for _, box := range coveringCells(view, z) {
		err := readComparisonObservations(ctx, tx, q, box, accountID, false, func(f comparisonObservation) {
			f.splitCells(z, func(id mapCellID, duration float64) {
				cell := cells[id]
				if cell == nil {
					cell = &comparisonCellData{target: make(map[comparisonTargetKey]*comparisonTotals), baselines: make(map[string]map[string]*comparisonDevice), trips: make(map[string]bool)}
					cells[id] = cell
				}
				key := comparisonTargetKey{f.operator, f.model}
				target := cell.target[key]
				if target == nil {
					target = &comparisonTotals{}
					cell.target[key] = target
				}
				target.add(duration, f.outage)
				cell.trips[f.uuid] = cell.trips[f.uuid] || f.outage
			})
			observeHypothesis(f, box, false)
		})
		if err != nil {
			return result, err
		}
	}
	var summary comparisonRollup
	var hypothesis hypothesisEvidence
	if len(cells) == 0 {
		result.Summary = summary.metrics()
		result.Diagnostic = summarizeDiagnostic(result.Summary, nil, cells)
		if q.community {
			result.Summary.Hypothesis = hypothesis.response()
		}
		return result, nil
	}
	for _, box := range coveringCells(view, z) {
		if !q.community && q.reference == "" {
			break
		}
		err := readComparisonObservations(ctx, tx, q, box, accountID, true, func(f comparisonObservation) {
			f.splitCells(z, func(id mapCellID, duration float64) {
				cell := cells[id]
				if cell == nil {
					return
				}
				devices := cell.baselines[f.operator]
				if devices == nil {
					devices = make(map[string]*comparisonDevice)
					cell.baselines[f.operator] = devices
				}
				key := f.account + "/" + f.device
				d := devices[key]
				if d == nil {
					d = &comparisonDevice{account: f.account, model: f.model, trips: make(map[string]struct{})}
					devices[key] = d
				}
				d.observe(f, duration)
			})
			observeHypothesis(f, box, true)
		})
		if err != nil {
			return result, err
		}
	}
	for id, cell := range cells {
		totals, other := compareCell(cell, threshold, q.community)
		summary.merge(totals)
		entry := comparisonCellResponse{ID: id.String(), Bounds: id.bounds(), comparisonMetrics: totals.metrics(), OtherOperators: other}
		if q.community {
			evidence := cell.hypothesis.evidence(threshold)
			entry.Hypothesis = evidence.response()
			hypothesis.merge(evidence)
		}
		result.Cells = append(result.Cells, entry)
	}
	sort.Slice(result.Cells, func(i, j int) bool { return result.Cells[i].ID < result.Cells[j].ID })
	result.Summary = summary.metrics()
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
		threshold = max(state.Thresholds.selected(query.operator != "", query.customPeriod), state.Thresholds.selected(true, query.customPeriod))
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
	result, err := collectComparison(ctx, tx, query, auth.ID, threshold)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		s.storageError(w, err)
		return
	}
	writeJSON(w, 200, result)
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
	writeJSON(w, 200, struct {
		Devices         []mapFacet `json:"devices"`
		Operators       []mapFacet `json:"operators"`
		CommunityAccess bool       `json:"communityAccess"`
	}{devices, operators, state.Access})
}
