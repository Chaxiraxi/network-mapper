package main

import (
	"math"
	"sort"
	"strings"
	"unicode"
)

const mercatorLimit = 85.0511287798066

type operatorIdentity struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

var unknownOperator = operatorIdentity{"unknown", "Opérateur inconnu"}

type operatorWindow struct {
	span     interval
	operator operatorIdentity
	fallback operatorIdentity
}

func identifyOperator(values map[string]any) operatorIdentity {
	code, _ := values["operator"].(string)
	label, _ := values["operatorName"].(string)
	code, label = strings.TrimSpace(code), strings.TrimSpace(label)
	if len(label) > 120 || strings.IndexFunc(label, unicode.IsControl) >= 0 {
		label = ""
	}
	if len(code) >= 5 && len(code) <= 6 && strings.IndexFunc(code, func(r rune) bool { return r < '0' || r > '9' }) < 0 {
		if label == "" {
			label = code
		}
		return operatorIdentity{code, label}
	}
	if label != "" && !strings.EqualFold(label, "inconnu") && !strings.EqualFold(label, "unknown") && !strings.EqualFold(label, "opérateur inconnu") {
		return operatorIdentity{strings.ToLower(label), label}
	}
	return unknownOperator
}

func (a *tripAnalytics) trackOperator(ms int64, values map[string]any) {
	subscription := number(values, "subscriptionId", -1)
	if subscription < 0 || subscription != a.operatorSubscription || ms-a.lastSample > freshness {
		a.lastOperator = operatorIdentity{}
	}
	operator := identifyOperator(values)
	if operator.ID != unknownOperator.ID && subscription >= 0 {
		// A carrier name can remain available when Android temporarily clears its PLMN.
		if a.lastOperator.ID != "" && operator.ID == strings.ToLower(operator.Label) &&
			strings.EqualFold(operator.Label, a.lastOperator.Label) {
			operator = a.lastOperator
		}
		a.lastOperator = operator
	}
	a.sampleOperator, a.sampleOperatorFallback = operator, a.lastOperator
	a.operatorSubscription = subscription
}

func (a *tripAnalytics) addOperatorWindow(span interval, operator, fallback operatorIdentity) {
	if operator.ID == "" {
		operator = unknownOperator
	}
	if length := len(a.operatorWindows); length > 0 {
		last := &a.operatorWindows[length-1]
		if last.operator == operator && last.fallback == fallback && last.span[1] == span[0] {
			last.span[1] = span[1]
			return
		}
	}
	a.operatorWindows = append(a.operatorWindows, operatorWindow{span, operator, fallback})
}

type mapPoint struct{ x, y float64 }

type mapFragment struct {
	a, b       mapPoint
	start, end float64
	operator   operatorIdentity
	outage     bool
}

func mercator(latitude, longitude float64) mapPoint {
	angle := min(max(latitude, -mercatorLimit), mercatorLimit) * math.Pi / 180
	return mapPoint{(longitude + 180) / 360, min(max((1-math.Asinh(math.Tan(angle))/math.Pi)/2, 0), 1)}
}

func geographic(p mapPoint) [2]float64 {
	return [2]float64{math.Atan(math.Sinh(math.Pi*(1-2*p.y))) * 180 / math.Pi, p.x*360 - 180}
}

func interpolateMap(a, b mapPoint, fraction float64) mapPoint {
	return mapPoint{a.x + (b.x-a.x)*fraction, a.y + (b.y-a.y)*fraction}
}

func sliceFragment(fragment mapFragment, start, end float64) mapFragment {
	return mapFragment{
		a: interpolateMap(fragment.a, fragment.b, start), b: interpolateMap(fragment.a, fragment.b, end),
		start: fragment.start + (fragment.end-fragment.start)*start, end: fragment.start + (fragment.end-fragment.start)*end,
		operator: fragment.operator, outage: fragment.outage,
	}
}

func splitAntimeridian(fragment mapFragment, add func(mapFragment) error) error {
	if fragment.b.x >= 0 && fragment.b.x <= 1 {
		return add(fragment)
	}
	boundary, offset := 1.0, -1.0
	if fragment.b.x < 0 {
		boundary, offset = 0, 1
	}
	fraction := (boundary - fragment.a.x) / (fragment.b.x - fragment.a.x)
	if fraction > 0 {
		first := sliceFragment(fragment, 0, fraction)
		first.b.x = boundary
		if err := add(first); err != nil {
			return err
		}
	}
	if fraction < 1 {
		second := sliceFragment(fragment, fraction, 1)
		second.a.x = boundary + offset
		second.b.x += offset
		return add(second)
	}
	return nil
}

func overlapObserved(detail tripDetail, add func(mapFragment) error) error {
	for i := 1; i < len(detail.Points); i++ {
		p, q := detail.Points[i-1], detail.Points[i]
		start, end := p[0], q[0]
		if end <= start || end-start > freshness {
			continue
		}
		a, b := mercator(p[1], p[2]), mercator(q[1], q[2])
		b.x += math.Round(a.x - b.x)
		index := sort.Search(len(detail.Observed), func(i int) bool { return float64(detail.Observed[i][1]) > start })
		for ; index < len(detail.Observed) && float64(detail.Observed[index][0]) < end; index++ {
			window := detail.Observed[index]
			lo, hi := max(start, float64(window[0])), min(end, float64(window[1]))
			for lo < hi {
				next, operator, outage := segmentContext(detail, lo, hi)
				base := mapFragment{a: a, b: b, start: float64(detail.mapTimeOrigin) + start, end: float64(detail.mapTimeOrigin) + end, operator: operator, outage: outage}
				segment := sliceFragment(base, (lo-start)/(end-start), (next-start)/(end-start))
				// An observed slice can begin after the antimeridian crossing.
				shift := math.Floor(segment.a.x)
				if segment.a.x == 1 && segment.b.x <= 1 {
					shift = 0
				}
				segment.a.x -= shift
				segment.b.x -= shift
				if err := splitAntimeridian(segment, add); err != nil {
					return err
				}
				lo = next
			}
		}
	}
	return nil
}

func segmentContext(detail tripDetail, start, end float64) (float64, operatorIdentity, bool) {
	operator := unknownOperator
	var fallback operatorIdentity
	absolute := start + float64(detail.TimeOriginMs)
	index := sort.Search(len(detail.operatorWindows), func(i int) bool { return float64(detail.operatorWindows[i].span[1]) > absolute })
	if index < len(detail.operatorWindows) {
		window := detail.operatorWindows[index]
		if float64(window.span[0]) <= absolute {
			operator, fallback = window.operator, window.fallback
			end = min(end, float64(window.span[1]-detail.TimeOriginMs))
		} else {
			end = min(end, float64(window.span[0]-detail.TimeOriginMs))
		}
	}
	outage := false
	index = sort.Search(len(detail.Outages), func(i int) bool { return float64(detail.Outages[i][1]) > start })
	if index < len(detail.Outages) {
		window := detail.Outages[index]
		if float64(window[0]) <= start {
			outage = true
			end = min(end, float64(window[1]))
		} else {
			end = min(end, float64(window[0]))
		}
	}
	if outage && operator.ID == unknownOperator.ID && fallback.ID != "" {
		operator = fallback
	}
	return end, operator, outage
}
