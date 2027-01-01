package main

import (
	"encoding/json"
	"math"
	"slices"
	"sort"
)

type interval [2]int64

type tripRecovery struct {
	OutageEnd int64 `json:"outageEnd"`
	Time      int64 `json:"time"`
}

type connectivityState struct {
	observedAt, expiresAt                int64
	outageStart, outageEnd, firstFailure int64
	state                                string
}

type tripAnalytics struct {
	first, last, lastSample                                                  int64
	sampleState                                                              string
	sampleOperator                                                           operatorIdentity
	sampleOperatorFallback                                                   operatorIdentity
	lastOperator                                                             operatorIdentity
	operatorSubscription                                                     int64
	operatorWindows                                                          []operatorWindow
	sampleOnline                                                             []int64
	collection, sampleKnown, sampleDown, sampleService, gaps, collectionGaps []interval
	states                                                                   []connectivityState
	fixes                                                                    []gpsFix
}

type gpsFix struct {
	nanos                         int64
	latitude, longitude, accuracy float64
}

func newTripAnalytics() *tripAnalytics {
	return &tripAnalytics{first: -1, lastSample: -1, operatorSubscription: -1}
}

func number(values map[string]any, key string, fallback int64) int64 {
	n, ok := values[key].(json.Number)
	if !ok {
		return fallback
	}
	value, err := n.Int64()
	if err != nil {
		return fallback
	}
	return value
}

func decimal(values map[string]any, key string) float64 {
	n, ok := values[key].(json.Number)
	if !ok {
		return math.NaN()
	}
	value, err := n.Float64()
	if err != nil {
		return math.NaN()
	}
	return value
}

func downState(state string) bool { return state == "outage" || state == "no_cellular" }

func knownState(state string) bool {
	return downState(state) || state == "online" || state == "partial" || state == "suspected_outage"
}

func (a *tripAnalytics) add(nanos int64, kind string, values map[string]any) {
	ms := nanos / 1e6
	if a.first < 0 {
		a.first = ms
	}
	a.last = ms
	switch kind {
	case "sample":
		if a.lastSample >= 0 && ms > a.lastSample && ms-a.lastSample <= freshness {
			frame := interval{a.lastSample, ms}
			a.collection = append(a.collection, frame)
			a.addOperatorWindow(frame, a.sampleOperator, a.sampleOperatorFallback)
			if a.sampleState == "online" {
				a.sampleOnline = append(a.sampleOnline, frame[0])
				a.sampleService = append(a.sampleService, frame)
			}
			if knownState(a.sampleState) {
				a.sampleKnown = append(a.sampleKnown, frame)
			}
			if downState(a.sampleState) {
				a.sampleDown = append(a.sampleDown, frame)
			}
		}
		a.trackOperator(ms, values)
		a.lastSample = ms
		a.sampleState, _ = values["status"].(string)
	case "connectivity":
		state, _ := values["state"].(string)
		observedAt := number(values, "observationElapsedMs", ms)
		if observedAt < 0 || observedAt > ms {
			observedAt = ms
		}
		validity := min(max(freshness, number(values, "validForMs", freshness)), math.MaxInt64-observedAt)
		start := number(values, "outageStartElapsedMs", -1)
		a.states = append(a.states, connectivityState{
			observedAt: observedAt, expiresAt: observedAt + validity, outageStart: start,
			outageEnd:    number(values, "outageEndElapsedMs", -1),
			firstFailure: number(values, "firstFailureElapsedMs", start), state: state,
		})
	case "measurement_gap":
		start := number(values, "startElapsedMs", number(values, "fromElapsedMs", ms))
		end := number(values, "endElapsedMs", number(values, "toElapsedMs", ms))
		if start >= 0 && end > start {
			gap := interval{start, end}
			a.gaps = append(a.gaps, gap)
			if values["kind"] != "probes" {
				a.collectionGaps = append(a.collectionGaps, gap)
			}
		}
	}
	if kind == "location" || kind == "sample" {
		lat, lon := decimal(values, "latitude"), decimal(values, "longitude")
		accuracy := decimal(values, "accuracy")
		age := number(values, "locationAgeMs", number(values, "ageMs", 0))
		if lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 && accuracy >= 0 && accuracy <= 50 && age >= 0 && age <= 3000 {
			fix := nanos - age*1e6
			if kind == "location" {
				fix = number(values, "measuredElapsedNanos", nanos)
			}
			if fix >= 0 && fix <= nanos {
				a.fixes = append(a.fixes, gpsFix{fix, lat, lon, accuracy})
			}
		}
	}
}

func (a *tripAnalytics) connectivity() (known, down, service []interval, online []int64) {
	if len(a.states) == 0 {
		return a.sampleKnown, a.sampleDown, a.sampleService, a.sampleOnline
	}
	sort.SliceStable(a.states, func(i, j int) bool { return a.states[i].observedAt < a.states[j].observedAt })
	latestUnknown := int64(-1)
	for i, current := range a.states {
		t := current.observedAt
		if i > 0 && t > a.states[i-1].expiresAt {
			latestUnknown = max(latestUnknown, a.states[i-1].expiresAt)
		}
		next := a.last
		downEnd := a.last
		if i+1 < len(a.states) {
			next = a.states[i+1].observedAt
			if recoveredAt := a.states[i+1].outageEnd; recoveredAt >= 0 {
				downEnd = recoveredAt
			}
		}
		end := min(next, a.last, current.expiresAt)
		if downState(current.state) {
			end = min(end, downEnd)
		}
		explicitEnd := min(t, current.outageEnd)
		if current.outageStart >= max(latestUnknown, 0) && explicitEnd > current.outageStart {
			explicit := interval{current.outageStart, explicitEnd}
			down, known = append(down, explicit), append(known, explicit)
		}
		if !knownState(current.state) {
			latestUnknown = t
			continue
		}
		if end > t {
			known = append(known, interval{t, end})
			if current.state == "online" {
				online = append(online, t)
				service = append(service, interval{t, end})
			}
		}
		if downState(current.state) {
			start := current.firstFailure
			if start < max(latestUnknown, 0) || start > t {
				start = t
			}
			if end > start {
				outage := interval{start, end}
				down, known = append(down, outage), append(known, outage)
			}
		}
	}
	return known, down, service, online
}

func (a *tripAnalytics) detail(summary tripSummary) tripDetail {
	known, down, service, online := a.connectivity()
	available := subtractIntervals(mergeIntervals(a.collection), mergeIntervals(a.collectionGaps))
	exclusions := mergeIntervals(a.gaps)
	observed := intersectIntervals(available, subtractIntervals(mergeIntervals(known), exclusions))
	outages := intersectIntervals(observed, subtractIntervals(mergeIntervals(down), exclusions))
	confirmedService := intersectIntervals(observed, mergeIntervals(service))
	for _, span := range observed {
		summary.ObservedMs += span[1] - span[0]
	}
	for _, span := range outages {
		summary.OutageMs += span[1] - span[0]
	}
	summary.OutageCount = len(outages)

	origin := max(a.first, 0)
	recoveries := findRecoveries(observed, outages, online, origin)
	slices.SortStableFunc(a.fixes, func(f, g gpsFix) int {
		switch {
		case f.nanos < g.nanos:
			return -1
		case f.nanos > g.nanos:
			return 1
		default:
			return 0
		}
	})
	points := make([][3]float64, 0, len(a.fixes))
	gpsAccuracy := make([]float64, 0, len(a.fixes))
	previous := int64(-1)
	for _, fix := range a.fixes {
		if fix.nanos == previous {
			continue
		}
		previous = fix.nanos
		points = append(points, [3]float64{float64(fix.nanos)/1e6 - float64(origin), fix.latitude, fix.longitude})
		gpsAccuracy = append(gpsAccuracy, fix.accuracy)
	}
	for _, spans := range [][]interval{observed, outages, confirmedService} {
		for i := range spans {
			spans[i][0] -= origin
			spans[i][1] -= origin
		}
	}
	return tripDetail{tripSummary: summary, TimeOriginMs: origin, Observed: observed, Outages: outages, Points: points, Recoveries: recoveries, operatorWindows: a.operatorWindows, confirmedService: confirmedService, gpsAccuracy: gpsAccuracy}
}

func findRecoveries(observed, outages []interval, online []int64, origin int64) []tripRecovery {
	recoveries := []tripRecovery{}
	for i, outage := range outages {
		nextOutage := int64(math.MaxInt64)
		if i+1 < len(outages) {
			nextOutage = outages[i+1][0]
		}
		// A measured online state is evidence. The mere end of an outage is not.
		for j := sort.Search(len(online), func(j int) bool { return online[j] >= outage[1] }); j < len(online) && online[j] < nextOutage; j++ {
			time := online[j]
			k := sort.Search(len(observed), func(k int) bool { return observed[k][1] > time })
			if k < len(observed) && observed[k][0] <= time {
				recoveries = append(recoveries, tripRecovery{OutageEnd: outage[1] - origin, Time: time - origin})
				break
			}
		}
	}
	return recoveries
}

func mergeIntervals(spans []interval) []interval {
	slices.SortFunc(spans, func(a, b interval) int {
		switch {
		case a[0] < b[0]:
			return -1
		case a[0] > b[0]:
			return 1
		default:
			return 0
		}
	})
	result := spans[:0]
	for _, span := range spans {
		if n := len(result); n > 0 && span[0] <= result[n-1][1] {
			result[n-1][1] = max(span[1], result[n-1][1])
		} else {
			result = append(result, span)
		}
	}
	return result
}

func subtractIntervals(spans, exclusions []interval) []interval {
	result := []interval{}
	cursor := 0
	for _, span := range spans {
		start, end := span[0], span[1]
		for cursor < len(exclusions) && exclusions[cursor][1] <= start {
			cursor++
		}
		for i := cursor; i < len(exclusions) && exclusions[i][0] < end && start < end; i++ {
			if exclusions[i][0] > start {
				result = append(result, interval{start, exclusions[i][0]})
			}
			start = max(start, exclusions[i][1])
		}
		if start < end {
			result = append(result, interval{start, end})
		}
	}
	return result
}

func intersectIntervals(a, b []interval) []interval {
	result := []interval{}
	for i, j := 0, 0; i < len(a) && j < len(b); {
		lo, hi := max(a[i][0], b[j][0]), min(a[i][1], b[j][1])
		if lo < hi {
			result = append(result, interval{lo, hi})
		}
		if a[i][1] < b[j][1] {
			i++
		} else {
			j++
		}
	}
	return result
}
