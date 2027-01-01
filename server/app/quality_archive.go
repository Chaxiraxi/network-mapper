package main

import (
	"math"
	"sort"
)

const (
	qualityDownload  = "download"
	qualityUpload    = "upload"
	qualityLatency   = "latency"
	maxQualityEvents = 24000
)

type qualityWindow struct {
	span           interval
	kind           string
	value          float64
	localized      bool
	accuracyMeters float64
	nominalStartMs int64
	phaseTest      string
}

type qualityTick struct {
	at, elapsed, bytes int64
}

type qualityLoad struct {
	span       interval
	kind, test string
}

type qualityArchiveData struct {
	probes, speeds []qualityWindow
	loads          []qualityLoad
	ticks          map[string]map[int64][]qualityTick
	localizedTests map[qualityPhaseKey]bool
	signals        []diagnosticSignal
}

func validQualityValue(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0 && value <= 100000
}

func validMeasurementSpan(first, last, at int64) bool {
	return first >= 0 && last > first && last <= at && last-first <= 30000
}

func (q *qualityArchiveData) read(kind string, at int64, values map[string]any) {
	switch kind {
	case "sample":
		q.readRadio(at, values)
	case "probe":
		success, _ := values["success"].(bool)
		cancelled, _ := values["cancelled"].(bool)
		underLoad, _ := values["underLoad"].(bool)
		phase, _ := values["phase"].(string)
		phaseEnd, _ := values["phaseAtEnd"].(string)
		first := number(values, "attemptStartElapsedMs", -1)
		last := number(values, "attemptEndElapsedMs", -1)
		value := decimal(values, "durationMs")
		if len(q.probes) < maxQualityEvents && values["target"] == "nuc" && success && !cancelled && !underLoad &&
			(phase == "" || phase == "idle") && (phaseEnd == "" || phaseEnd == "idle") &&
			validMeasurementSpan(first, last, at) && validQualityValue(value) {
			q.probes = append(q.probes, qualityWindow{span: interval{first, last}, kind: qualityLatency, value: value})
		}
	case "throughput_tick":
		if values["direction"] != qualityDownload || values["counterType"] != "client_received" {
			return
		}
		test, _ := values["testId"].(string)
		stream := number(values, "streamId", -1)
		tick := qualityTick{at, number(values, "elapsedMs", -1), number(values, "bytes", -1)}
		if len(test) == 0 || len(test) > 128 || stream < 0 || stream >= 16 || tick.elapsed < 0 || tick.elapsed > 30000 || tick.bytes < 0 {
			return
		}
		if q.ticks == nil {
			q.ticks = make(map[string]map[int64][]qualityTick)
		}
		streams := q.ticks[test]
		if streams == nil {
			if len(q.ticks) >= maxQualityEvents/16 {
				return
			}
			streams = make(map[int64][]qualityTick)
			q.ticks[test] = streams
		}
		if len(streams[stream]) < 40 {
			streams[stream] = append(streams[stream], tick)
		}
	case "speed_phase":
		if values["state"] != "started" || len(q.loads) >= maxQualityEvents {
			return
		}
		start := number(values, "startElapsedMs", at)
		if start < 0 || start > at || start > math.MaxInt64-21000 {
			return
		}
		test, _ := values["testId"].(string)
		direction, _ := values["direction"].(string)
		q.loads = append(q.loads, qualityLoad{interval{start, start + 21000}, direction, test})
	case "throughput":
		q.readThroughput(at, values)
	}
}

func (q *qualityArchiveData) readThroughput(at int64, values map[string]any) {
	test, _ := values["testId"].(string)
	direction, _ := values["direction"].(string)
	first, last := number(values, "startElapsedMs", -1), number(values, "endElapsedMs", -1)
	if !validMeasurementSpan(first, last, at) || (direction != qualityDownload && direction != qualityUpload) {
		return
	}
	load := qualityLoad{interval{first, last}, direction, test}
	// Replace the conservative unfinished load window with its confirmed interval.
	loads := q.loads
	for i := len(loads) - 1; i >= 0; i-- {
		if loads[i].span[0] < first-30000 {
			break
		}
		if loads[i].test == test && loads[i].kind == direction && loads[i].span[0] == first {
			loads[i].span[1] = last
			load.span = interval{}
			break
		}
	}
	if load.span[1] > 0 && len(q.loads) < maxQualityEvents {
		q.loads = append(q.loads, load)
	}
	if raw, localized := values["localizedWindows"]; localized {
		q.readLocalizedThroughput(test, direction, first, last, values, raw)
		return
	}
	complete, _ := values["complete"].(bool)
	flows, _ := values["flows"].([]any)
	if !complete || len(test) == 0 || len(test) > 128 || len(flows) < 1 || len(flows) > 16 || len(q.speeds) >= maxQualityEvents {
		return
	}
	rate := 0.0
	streamIDs := make(map[int64]bool)
	for _, raw := range flows {
		flow, ok := raw.(map[string]any)
		if !ok || flow["complete"] != true {
			return
		}
		id := number(flow, "streamId", -1)
		if direction == qualityUpload {
			var valid bool
			id, valid = validUploadEvidence(flow, test)
			if !valid {
				return
			}
		}
		if id < 0 || id >= 16 || streamIDs[id] {
			return
		}
		streamIDs[id] = true
		measurement := flow
		if direction == qualityUpload {
			measurement = flow["server"].(map[string]any)
		}
		bytes := number(measurement, "measuredBytes", -1)
		duration := number(measurement, "measuredDurationNs", -1)
		if bytes < 0 || duration < 7500000000 || duration > 30000000000 {
			return
		}
		rate += float64(bytes) * 8000 / float64(duration)
	}
	if !validQualityValue(rate) {
		return
	}
	if direction == qualityDownload {
		warmup := number(values, "warmupMs", 2000)
		target := number(values, "targetDurationMs", 10000)
		windows := synchronizedDownloadTicks(q.ticks[test], streamIDs, interval{first, last}, warmup, target)
		if len(windows) > 0 {
			for i := range windows {
				windows[i].phaseTest = test
			}
			q.speeds = append(q.speeds, windows...)
			return
		}
	}
	q.speeds = append(q.speeds, qualityWindow{span: interval{first, last}, kind: direction, value: rate, phaseTest: test})
}

func validUploadEvidence(flow map[string]any, test string) (int64, bool) {
	ack, ok := flow["server"].(map[string]any)
	if !ok || ack["testId"] != test || ack["complete"] != true {
		return 0, false
	}
	streamID := number(ack, "streamId", -1)
	if own := number(flow, "streamId", streamID); own != streamID {
		return 0, false
	}
	received, measured := number(ack, "receivedBytes", -1), number(ack, "measuredBytes", -1)
	duration, measuredDuration := number(ack, "receiveDurationNs", -1), number(ack, "measuredDurationNs", -1)
	return streamID, received >= 0 && received == number(flow, "sentBytes", -1) && measured >= 0 && measured <= received &&
		measuredDuration > 0 && duration >= measuredDuration
}

func synchronizedDownloadTicks(streams map[int64][]qualityTick, ids map[int64]bool, phase interval, warmup, target int64) []qualityWindow {
	if warmup < 0 || target <= warmup || target > 30000 {
		return nil
	}
	firstStream := int64(16)
	for id := range ids {
		firstStream = min(firstStream, id)
	}
	all := make(map[int64][]qualityWindow)
	for id := range ids {
		ticks := streams[id]
		for i := 1; i < len(ticks); i++ {
			a, b := ticks[i-1], ticks[i]
			dt := b.elapsed - a.elapsed
			if a.elapsed < warmup || b.elapsed > target || b.bytes < a.bytes || dt < 750 || dt > 1500 ||
				a.at < phase[0] || b.at > phase[1] || b.at <= a.at {
				continue
			}
			value := float64(b.bytes-a.bytes) * .008 / float64(dt)
			if validQualityValue(value) {
				all[id] = append(all[id], qualityWindow{span: interval{a.at, b.at}, kind: qualityDownload, value: value})
			}
		}
		if len(all[id]) == 0 {
			return nil
		}
	}
	windows := make([]qualityWindow, 0, len(all[firstStream]))
	for _, first := range all[firstStream] {
		matched := 0
		combined := first
		for id := int64(0); id < 16; id++ {
			if id == firstStream {
				continue
			}
			candidates := all[id]
			for _, other := range candidates {
				if intDistance(first.span[0], other.span[0]) > 250 || intDistance(first.span[1], other.span[1]) > 250 {
					continue
				}
				combined.span[0] = min(combined.span[0], other.span[0])
				combined.span[1] = max(combined.span[1], other.span[1])
				combined.value += other.value
				matched++
				break
			}
		}
		if matched == len(ids)-1 && validQualityValue(combined.value) {
			windows = append(windows, combined)
		}
	}
	return windows
}

func intDistance(a, b int64) int64 { return max(a, b) - min(a, b) }

func (q qualityArchiveData) windows() []qualityWindow {
	loads := make([]interval, 0, len(q.loads))
	for _, load := range q.loads {
		loads = append(loads, load.span)
	}
	loads = mergeIntervals(loads)
	result := q.speeds[:0]
	for _, sample := range q.speeds {
		if sample.localized || !q.localizedTests[qualityPhaseKey{sample.phaseTest, sample.kind}] {
			result = append(result, sample)
		}
	}
	for _, probe := range q.probes {
		next := sort.Search(len(loads), func(i int) bool { return loads[i][1] > probe.span[0] })
		if next == len(loads) || loads[next][0] >= probe.span[1] {
			result = append(result, probe)
		}
	}
	return result
}

// Require the complete evidence window on a continuous route in observed service.
func localizeQualityWindow(detail tripDetail, w qualityWindow) (mercatorBox, string, bool) {
	span := interval{w.span[0] - detail.TimeOriginMs, w.span[1] - detail.TimeOriginMs}
	start, end := float64(span[0]), float64(span[1])
	i := sort.Search(len(detail.Observed), func(i int) bool { return detail.Observed[i][1] > span[0] })
	if i == len(detail.Observed) || detail.Observed[i][0] > span[0] || detail.Observed[i][1] < span[1] {
		return mercatorBox{}, "", false
	}
	i = sort.Search(len(detail.Outages), func(i int) bool { return detail.Outages[i][1] > span[0] })
	if i < len(detail.Outages) && detail.Outages[i][0] < span[1] {
		return mercatorBox{}, "", false
	}
	_, firstOperator, _ := segmentContext(detail, start, end)
	if w.localized {
		if !publicOperatorCode.MatchString(firstOperator.ID) {
			return mercatorBox{}, "", false
		}
		j := sort.Search(len(detail.confirmedService), func(j int) bool { return detail.confirmedService[j][1] > span[0] })
		if j == len(detail.confirmedService) || detail.confirmedService[j][0] > span[0] || detail.confirmedService[j][1] < span[1] {
			return mercatorBox{}, "", false
		}
	}
	for at := start; at < end; {
		next, operator, _ := segmentContext(detail, at, end)
		if next <= at || operator.ID != firstOperator.ID {
			return mercatorBox{}, "", false
		}
		at = next
	}
	points := detail.Points
	i = sort.Search(len(points), func(i int) bool { return points[i][0] > start })
	if i == 0 || i == len(points) {
		return mercatorBox{}, "", false
	}
	box := mercatorBox{1, 1, 0, 0}
	accuracy := w.accuracyMeters
	add := func(p mapPoint) {
		box.minX, box.minY = min(box.minX, p.x), min(box.minY, p.y)
		box.maxX, box.maxY = max(box.maxX, p.x), max(box.maxY, p.y)
	}
	for ; i < len(points); i++ {
		a, b := points[i-1], points[i]
		if b[0] <= a[0] || b[0]-a[0] > freshness || math.Abs(a[2]-b[2]) > 180 {
			return mercatorBox{}, "", false
		}
		if w.localized {
			if i >= len(detail.gpsAccuracy) || min(detail.gpsAccuracy[i-1], detail.gpsAccuracy[i]) <= 0 {
				return mercatorBox{}, "", false
			}
			accuracy = max(accuracy, detail.gpsAccuracy[i-1], detail.gpsAccuracy[i])
		}
		from, to := mercator(a[1], a[2]), mercator(b[1], b[2])
		add(interpolateMap(from, to, (max(a[0], start)-a[0])/(b[0]-a[0])))
		add(interpolateMap(from, to, (min(b[0], end)-a[0])/(b[0]-a[0])))
		if b[0] >= end {
			if w.localized {
				box, ok := qualityGPSMargin(box, accuracy)
				return box, firstOperator.ID, ok
			}
			return box, firstOperator.ID, true
		}
	}
	return mercatorBox{}, "", false
}
