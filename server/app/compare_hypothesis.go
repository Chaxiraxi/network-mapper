package main

import (
	"math"
	"time"
)

type hypothesisContext struct {
	operator     string
	slot, motion int
}

type hypothesisTarget struct {
	context hypothesisContext
	model   string
}

type hypothesisCell struct {
	target    map[hypothesisTarget]*comparisonTotals
	reference map[hypothesisContext]map[string]*comparisonDevice
}

type comparisonHypothesis struct {
	Kind         string   `json:"kind"`
	ComparableMs int64    `json:"comparableMs"`
	RecentOnly   bool     `json:"recentOnly"`
	Matching     []string `json:"matching"`
}

type hypothesisEvidence struct {
	comparable float64
	votes      map[string]float64
	direction  bool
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
	return hypothesisContext{f.operator, t.Hour() / 4, motion}
}

func (c *hypothesisCell) observe(f comparisonObservation, duration float64, reference bool) {
	if f.operator == "unknown" {
		return
	}
	context := hypothesisContextFor(f)
	if !reference {
		key := hypothesisTarget{context, f.model}
		if c.target == nil {
			c.target = make(map[hypothesisTarget]*comparisonTotals)
		}
		totals := c.target[key]
		if totals == nil {
			totals = &comparisonTotals{}
			c.target[key] = totals
		}
		totals.add(duration, f.outage)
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
		device = &comparisonDevice{account: f.account, model: f.model, trips: make(map[string]struct{})}
		devices[key] = device
	}
	device.observe(f, duration)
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

func (c *hypothesisCell) elsewhere(key hypothesisContext) map[string]*comparisonDevice {
	result := make(map[string]*comparisonDevice)
	for context, devices := range c.reference {
		if context.operator == key.operator || context.slot != key.slot || context.motion != key.motion {
			continue
		}
		for id, device := range devices {
			combined := result[id]
			if combined == nil {
				copyDevice := *device
				result[id] = &copyDevice
				continue
			}
			combined.observed += device.observed
			combined.outage += device.outage
			if combined.model != device.model {
				combined.model = ""
			}
		}
	}
	return result
}

func (c *hypothesisCell) evidence(threshold int) hypothesisEvidence {
	out := hypothesisEvidence{votes: make(map[string]float64)}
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
			continue
		}
		elsewhere := c.elsewhere(target.context)
		kind := classifyHypothesis(totals.outage/totals.observed, same, other, rate(elsewhere, sameModel), rate(elsewhere, anyComparisonDevice))
		out.votes[kind] += totals.observed
	}
	return out
}

func (e *hypothesisEvidence) merge(other hypothesisEvidence) {
	e.comparable += other.comparable
	e.direction = e.direction || other.direction
	if e.votes == nil {
		e.votes = make(map[string]float64)
	}
	for kind, duration := range other.votes {
		e.votes[kind] += duration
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
	return &comparisonHypothesis{kind, int64(math.Round(e.comparable)), true, matching}
}
