package main

import (
	"maps"
	"math"
	"time"
)

type hypothesisContext struct {
	operator     string
	slot, motion int
	corridor     int
}

type hypothesisTarget struct {
	context hypothesisContext
	model   string
}

type hypothesisPersonalKey struct {
	trip string
	day  int64
}

type hypothesisPersonal struct {
	comparisonTotals
	byTripDay map[hypothesisPersonalKey]*comparisonTotals
}

type hypothesisCell struct {
	target    map[hypothesisTarget]*hypothesisPersonal
	reference map[hypothesisContext]map[string]*comparisonDevice
}

type comparisonHypothesis struct {
	Kind          string   `json:"kind"`
	ComparableMs  int64    `json:"comparableMs"`
	RecentOnly    bool     `json:"recentOnly"`
	Matching      []string `json:"matching"`
	Confidence    string   `json:"confidence"`
	Supporting    []string `json:"supporting"`
	Contradicting []string `json:"contradicting"`
	Days          int      `json:"days"`
	Trips         int      `json:"trips"`
	Accounts      int      `json:"accounts"`
}

type hypothesisSources struct {
	days            map[int64]struct{}
	trips, accounts map[string]struct{}
}

func (s *hypothesisSources) merge(other hypothesisSources) {
	if len(other.accounts) == 0 {
		return
	}
	if s.accounts == nil {
		s.days = make(map[int64]struct{})
		s.trips = make(map[string]struct{})
		s.accounts = make(map[string]struct{})
	}
	maps.Copy(s.days, other.days)
	maps.Copy(s.trips, other.trips)
	maps.Copy(s.accounts, other.accounts)
}

func (s *hypothesisSources) add(devices map[string]*comparisonDevice, include func(*comparisonDevice) bool) {
	if s.accounts == nil {
		s.days = make(map[int64]struct{})
		s.trips = make(map[string]struct{})
		s.accounts = make(map[string]struct{})
	}
	for _, device := range devices {
		if !include(device) {
			continue
		}
		s.accounts[device.account] = struct{}{}
		maps.Copy(s.days, device.hypothesisDays)
		for trip := range device.trips {
			s.trips[device.account+"/"+trip] = struct{}{}
		}
	}
}

type hypothesisEvidence struct {
	comparable float64
	votes      map[string]float64
	direction  bool
	incomplete bool
	sources    map[string]hypothesisSources
	personal   map[string]map[hypothesisPersonalKey]struct{}
}

const (
	hypothesisUndetermined = "undetermined"
	hypothesisPhone        = "phone"
	hypothesisPhoneModel   = "phone_model"
	hypothesisOperator     = "operator"
	hypothesisLocal        = "local_coverage"
)

func hypothesisContextFor(f comparisonObservation) hypothesisContext {
	// Mercator deltas have a common local scale; retain coarse motion to avoid claiming an exact direction.
	latitude := geographic(interpolateMap(f.a, f.b, .5))[0]
	scale := 40075017 * math.Cos(latitude*math.Pi/180)
	dx, dy := (f.b.x-f.a.x)*scale, (f.a.y-f.b.y)*scale
	distance := math.Hypot(dx, dy)
	speed := distance * 1000 / (f.end - f.start)
	motion := 0
	switch {
	case speed < 1:
	case speed < 2 || distance < 5:
		motion = 1
	default:
		motion = 2 + int(math.Floor((math.Atan2(dy, dx)+math.Pi/4+2*math.Pi)/(math.Pi/2)))%4
	}
	t := time.UnixMilli(int64(f.start + (f.end-f.start)/2)).UTC()
	return hypothesisContext{operator: f.operator, slot: t.Hour() / 4, motion: motion}
}

func (c *hypothesisCell) observeContext(f comparisonObservation, context hypothesisContext, reference, recurrence bool) {
	if f.operator == "unknown" || context.motion == 1 {
		return
	}
	duration := f.end - f.start
	if !reference {
		key := hypothesisTarget{context, f.model}
		if c.target == nil {
			c.target = make(map[hypothesisTarget]*hypothesisPersonal)
		}
		totals := c.target[key]
		if totals == nil {
			totals = &hypothesisPersonal{}
			c.target[key] = totals
		}
		totals.add(duration, f.outage)
		if !recurrence {
			return
		}
		if totals.byTripDay == nil {
			totals.byTripDay = make(map[hypothesisPersonalKey]*comparisonTotals)
		}
		when := hypothesisPersonalKey{f.uuid, int64(f.start+(f.end-f.start)/2) / communityDayMs}
		part := totals.byTripDay[when]
		if part == nil {
			part = &comparisonTotals{}
			totals.byTripDay[when] = part
		}
		part.add(duration, f.outage)
		return
	}
	if c.reference == nil {
		c.reference = make(map[hypothesisContext]map[string]*comparisonDevice)
	}
	devices := c.reference[context]
	if devices == nil {
		devices = make(map[string]*comparisonDevice)
		c.reference[context] = devices
	}
	key := f.account + "/" + f.device
	device := devices[key]
	if device == nil {
		device = &comparisonDevice{account: f.account, model: f.model, trips: make(map[string]comparisonTotals), hypothesisDays: make(map[int64]struct{})}
		devices[key] = device
	}
	device.observe(f, duration)
	device.hypothesisDays[int64(f.start)/communityDayMs] = struct{}{}
	device.hypothesisDays[int64(math.Ceil(f.end)-1)/communityDayMs] = struct{}{}
}

func classifyHypothesis(target float64, same, other, sameElsewhere, allElsewhere *float64) string {
	if target < .20 || same == nil || other == nil {
		return hypothesisUndetermined
	}
	atLeast15 := func(a, b float64) bool { return a-b >= .15-1e-9 }
	if atLeast15(target, *same) && atLeast15(target, *other) {
		return hypothesisPhone
	}
	if *same >= .20 && atLeast15(target, *other) && atLeast15(*same, *other) {
		return hypothesisPhoneModel
	}
	if *same < .20 || *other < .20 || sameElsewhere == nil {
		return hypothesisUndetermined
	}
	if atLeast15(*same, *sameElsewhere) && atLeast15(*other, *sameElsewhere) {
		return hypothesisOperator
	}
	if *sameElsewhere >= .20 && allElsewhere != nil && *allElsewhere >= .20 {
		return hypothesisLocal
	}
	return hypothesisUndetermined
}

func (c *hypothesisCell) acrossNetworks(key hypothesisContext, includeSameNetwork bool) map[string]*comparisonDevice {
	result := make(map[string]*comparisonDevice)
	for context, devices := range c.reference {
		if (!includeSameNetwork && context.operator == key.operator) || context.slot != key.slot ||
			context.motion != key.motion || context.corridor != key.corridor {
			continue
		}
		for id, device := range devices {
			combined := result[id]
			if combined == nil {
				copyDevice := *device
				copyDevice.trips = maps.Clone(device.trips)
				copyDevice.hypothesisDays = maps.Clone(device.hypothesisDays)
				result[id] = &copyDevice
				continue
			}
			combined.observed += device.observed
			combined.outage += device.outage
			for uuid, part := range device.trips {
				trip := combined.trips[uuid]
				trip.observed += part.observed
				trip.outage += part.outage
				combined.trips[uuid] = trip
			}
			maps.Copy(combined.hypothesisDays, device.hypothesisDays)
			if combined.model != device.model {
				combined.model = ""
			}
		}
	}
	return result
}

func (c *hypothesisCell) elsewhere(key hypothesisContext) map[string]*comparisonDevice {
	return c.acrossNetworks(key, false)
}

func (c *hypothesisCell) evidence(threshold int) hypothesisEvidence {
	out := hypothesisEvidence{votes: make(map[string]float64), sources: make(map[string]hypothesisSources), personal: make(map[string]map[hypothesisPersonalKey]struct{})}
	rate := func(devices map[string]*comparisonDevice, include func(*comparisonDevice) bool) *float64 {
		base, ok := compareBaseline(devices, threshold, true, include)
		if !ok {
			return nil
		}
		return &base.rate
	}
	for target, totals := range c.target {
		reference := c.reference[target.context]
		if rate(reference, anyComparisonDevice) == nil {
			continue
		}
		out.comparable += totals.observed
		out.direction = out.direction || target.context.motion >= 2
		if target.model == "" || target.context.motion == 1 {
			continue
		}
		sameModel := func(d *comparisonDevice) bool { return d.model == target.model }
		otherModel := func(d *comparisonDevice) bool { return d.model != "" && d.model != target.model }
		same, other := rate(reference, sameModel), rate(reference, otherModel)
		if same == nil || other == nil {
			out.incomplete = true
			continue
		}
		elsewhere := c.elsewhere(target.context)
		sameElsewhere, allElsewhere := rate(elsewhere, sameModel), rate(elsewhere, anyComparisonDevice)
		kind := classifyHypothesis(totals.outage/totals.observed, same, other, sameElsewhere, allElsewhere)
		out.votes[kind] += totals.observed
		if kind != hypothesisUndetermined {
			personal := out.personal[kind]
			if personal == nil {
				personal = make(map[hypothesisPersonalKey]struct{})
				out.personal[kind] = personal
			}
			for key, part := range totals.byTripDay {
				if classifyHypothesis(part.outage/part.observed, same, other, sameElsewhere, allElsewhere) == kind {
					personal[key] = struct{}{}
				}
			}
		}
		sources := out.sources[kind]
		sources.add(reference, func(d *comparisonDevice) bool { return d.model != "" })
		switch kind {
		case hypothesisOperator:
			sources.add(elsewhere, sameModel)
		case hypothesisLocal:
			sources.add(elsewhere, anyComparisonDevice)
		case hypothesisUndetermined:
			if totals.outage/totals.observed >= .20 && *same >= .20 && *other >= .20 && sameElsewhere != nil {
				if *sameElsewhere >= .20 && allElsewhere != nil {
					sources.add(elsewhere, anyComparisonDevice)
				} else {
					sources.add(elsewhere, sameModel)
				}
			}
		}
		out.sources[kind] = sources
	}
	return out
}

func (e *hypothesisEvidence) merge(other hypothesisEvidence) {
	e.comparable += other.comparable
	e.direction = e.direction || other.direction
	e.incomplete = e.incomplete || other.incomplete
	if e.votes == nil {
		e.votes = make(map[string]float64)
	}
	if e.sources == nil {
		e.sources = make(map[string]hypothesisSources)
	}
	if e.personal == nil {
		e.personal = make(map[string]map[hypothesisPersonalKey]struct{})
	}
	for kind, duration := range other.votes {
		e.votes[kind] += duration
	}
	for kind, otherSource := range other.sources {
		sources := e.sources[kind]
		sources.merge(otherSource)
		e.sources[kind] = sources
	}
	for kind, otherPersonal := range other.personal {
		if e.personal[kind] == nil {
			e.personal[kind] = make(map[hypothesisPersonalKey]struct{})
		}
		maps.Copy(e.personal[kind], otherPersonal)
	}
}

func (e hypothesisEvidence) response() *comparisonHypothesis {
	kind := hypothesisUndetermined
	for _, candidate := range []string{hypothesisPhone, hypothesisPhoneModel, hypothesisOperator, hypothesisLocal} {
		if e.comparable > 0 && e.votes[candidate] >= .60*e.comparable {
			kind = candidate
			break
		}
	}
	matching := []string{}
	if e.comparable > 0 {
		matching = append(matching, "utc_slot", "movement")
	}
	if e.direction {
		matching = append(matching, "direction")
	}
	result := &comparisonHypothesis{Kind: kind, ComparableMs: int64(math.Round(e.comparable)), RecentOnly: true, Matching: matching,
		Confidence: "none", Supporting: []string{}, Contradicting: []string{}}
	sources := e.sources[kind]
	if kind == hypothesisUndetermined {
		sources = hypothesisSources{}
		for _, source := range e.sources {
			sources.merge(source)
		}
	}
	result.Days, result.Trips, result.Accounts = len(sources.days), len(sources.trips), len(sources.accounts)
	if e.comparable <= 0 {
		result.Contradicting = append(result.Contradicting, "no_comparable_reference")
		return result
	}
	support := map[string]string{
		hypothesisPhone: "individual_gap", hypothesisPhoneModel: "shared_model_gap",
		hypothesisOperator: "same_network_gap", hypothesisLocal: "cross_network_outages",
	}
	if code := support[kind]; code != "" {
		result.Supporting = append(result.Supporting, code)
		base := hypothesisConfidence(e.votes[kind]/e.comparable, e.votes[kind], sources)
		result.Confidence = limitHypothesisConfidence(base, e.personal[kind])
		if result.Confidence != base {
			result.Contradicting = append(result.Contradicting, "personal_recurrence_limited")
		}
	}
	alternatives, determined := 0, 0.0
	for candidate := range support {
		if e.votes[candidate] > 0 {
			determined += e.votes[candidate]
			if candidate != kind {
				alternatives++
			}
		}
	}
	if (kind == hypothesisUndetermined && alternatives > 1) || (kind != hypothesisUndetermined && alternatives > 0) {
		result.Contradicting = append(result.Contradicting, "conflicting_patterns")
	}
	if e.comparable-determined > 1e-6 {
		result.Contradicting = append(result.Contradicting, "mixed_comparable_evidence")
	}
	if e.incomplete {
		result.Contradicting = append(result.Contradicting, "same_network_groups_unavailable")
	}
	return result
}

func limitHypothesisConfidence(base string, personal map[hypothesisPersonalKey]struct{}) string {
	if base != "moderate" && base != "high" {
		return base
	}
	days := make(map[int64]struct{})
	trips := make(map[string]struct{})
	for key := range personal {
		days[key.day] = struct{}{}
		trips[key.trip] = struct{}{}
	}
	recurrence := min(len(days), len(trips))
	if recurrence < 2 {
		return "low"
	}
	if recurrence < 3 && base == "high" {
		return "moderate"
	}
	return base
}

func hypothesisConfidence(share, supportMs float64, sources hypothesisSources) string {
	switch {
	case share >= .85 && supportMs >= 600000 && len(sources.days) >= 7 && len(sources.trips) >= 14 && len(sources.accounts) >= 5:
		return "high"
	case share >= .75 && supportMs >= 180000 && len(sources.days) >= 3 && len(sources.trips) >= 6 && len(sources.accounts) >= 3:
		return "moderate"
	default:
		return "low"
	}
}
