package main

import (
	"math"
	"time"
)

const qualityWindowNs = int64(time.Second)

type qualityPhaseKey struct{ test, kind string }

type qualityRawWindow struct {
	offset, duration, bytes int64
}

type qualityWindowStream struct {
	earliestOrigin, latestOrigin int64
	windows                      []qualityRawWindow
}

func (q *qualityArchiveData) readLocalizedThroughput(test, direction string, first, last int64, event map[string]any, raw any) {
	key := qualityPhaseKey{test, direction}
	if q.localizedTests[key] || len(q.localizedTests) >= maxQualityEvents {
		return
	}
	if q.localizedTests == nil {
		q.localizedTests = make(map[qualityPhaseKey]bool)
	}
	q.localizedTests[key] = true
	windows, _ := raw.([]any)
	flows, _ := event["flows"].([]any)
	if event["complete"] != true || !validUUID(test) || len(windows) == 0 || len(windows) > maxReceiveWindows ||
		len(flows) == 0 || len(flows) > maxStreams || number(event, "parallelStreams", int64(len(flows))) != int64(len(flows)) ||
		last >= math.MaxInt64/int64(time.Millisecond) {
		return
	}
	warmup := number(event, "warmupMs", -1)
	if warmup < 0 || warmup > maxDuration.Milliseconds() {
		return
	}
	innerPhase := interval{first * int64(time.Millisecond), (last+1)*int64(time.Millisecond) - 1}
	streams := make(map[int64]qualityWindowStream, len(flows))
	for _, rawFlow := range flows {
		flow, _ := rawFlow.(map[string]any)
		id := number(flow, "streamId", -1)
		if id < 0 || id >= maxStreams || streams[id].windows != nil {
			return
		}
		stream, ok := readQualityWindowStream(flow, test, direction, innerPhase, warmup*int64(time.Millisecond))
		if !ok {
			return
		}
		streams[id] = stream
	}
	used := make(map[[2]int64]bool)
	for _, rawWindow := range windows {
		window, _ := rawWindow.(map[string]any)
		sample, references, ok := verifyQualityWindow(window, direction, innerPhase, streams, used)
		if !ok {
			continue
		}
		if len(q.speeds) >= maxQualityEvents {
			return
		}
		for _, reference := range references {
			used[reference] = true
		}
		q.speeds = append(q.speeds, sample)
	}
}

func readQualityWindowStream(flow map[string]any, test, direction string, phase interval, warmup int64) (qualityWindowStream, bool) {
	var stream qualityWindowStream
	raw, _ := flow["receiveWindows"].([]any)
	if flow["complete"] != true || len(raw) == 0 || len(raw) > maxReceiveWindows {
		return stream, false
	}
	var duration, measured, bytes int64
	if direction == qualityUpload {
		_, valid := validUploadEvidence(flow, test)
		if !valid || flow["receiveWindowSource"] != "nuc" {
			return stream, false
		}
		ack := flow["server"].(map[string]any)
		duration = number(ack, "receiveDurationNs", -1)
		measured = number(ack, "measuredDurationNs", -1)
		bytes = number(ack, "measuredBytes", -1)
		first := number(flow, "firstSendElapsedNs", -1)
		last := number(flow, "lastSendElapsedNs", -1)
		ackAt := number(flow, "uploadAckElapsedNs", -1)
		available, supplied := ack["receiveWindowsAvailable"]
		if first < phase[0] || last < first || ackAt < last || ackAt > phase[1] || duration <= 0 || ackAt-first < duration ||
			ackAt-first-duration > qualityWindowNs || (supplied && available != true) {
			return stream, false
		}
		stream.earliestOrigin, stream.latestOrigin = first, ackAt-duration
	} else {
		if flow["receiveWindowSource"] != "android" {
			return stream, false
		}
		first := number(flow, "receiveStartElapsedNs", -1)
		last := number(flow, "lastReceiveElapsedNs", -1)
		until := number(flow, "receiveObservedUntilElapsedNs", -1)
		if first < phase[0] || until < first || last < until || last > phase[1] {
			return stream, false
		}
		stream.earliestOrigin, stream.latestOrigin = first, first
		duration = until - first
		measured = duration - warmup
		bytes = number(flow, "measuredBytes", -1)
		if bytes > number(flow, "bytes", -1) {
			return stream, false
		}
	}
	if measured <= 0 || duration > int64(transferLimit) || measured != duration-warmup || bytes < 0 ||
		len(raw) != receiveWindowIndex(time.Duration(measured))+1 {
		return stream, false
	}
	stream.windows = make([]qualityRawWindow, 0, len(raw))
	remaining := bytes
	for i, entry := range raw {
		values, _ := entry.(map[string]any)
		w := qualityRawWindow{number(values, "offsetNs", -1), number(values, "durationNs", -1), number(values, "receivedBytes", -1)}
		offset := int64(i) * qualityWindowNs
		if w.offset != warmup+offset || w.duration != min(qualityWindowNs, measured-offset) || w.bytes < 0 || w.bytes > remaining {
			return stream, false
		}
		remaining -= w.bytes
		stream.windows = append(stream.windows, w)
	}
	return stream, remaining == 0
}

func verifyQualityWindow(values map[string]any, direction string, phase interval, streams map[int64]qualityWindowStream,
	used map[[2]int64]bool) (qualityWindow, [][2]int64, bool) {
	var sample qualityWindow
	parts, _ := values["flows"].([]any)
	first := number(values, "startElapsedNanos", -1)
	last := number(values, "endElapsedNanos", -1)
	bytes := number(values, "receivedBytes", -1)
	if first < phase[0] || last <= first || last > phase[1] || last-first > 3*qualityWindowNs ||
		len(parts) != len(streams) || number(values, "streamCount", -1) != int64(len(streams)) || bytes < 0 {
		return sample, nil, false
	}
	accuracy := decimal(values, "accuracyMeters")
	if math.IsNaN(accuracy) || accuracy <= 0 || accuracy > 50 {
		return sample, nil, false
	}
	ids := make(map[int64]bool, len(parts))
	refs := make([][2]int64, 0, len(parts))
	commonStart, commonEnd := int64(0), int64(math.MaxInt64)
	totalBytes := bytes
	for _, raw := range parts {
		part, _ := raw.(map[string]any)
		id := number(part, "streamId", -1)
		index := number(part, "windowIndex", -1)
		stream, exists := streams[id]
		ref := [2]int64{id, index}
		if !exists || ids[id] || index < 0 || index >= int64(len(stream.windows)) || used[ref] {
			return sample, nil, false
		}
		w := stream.windows[index]
		earliest := stream.earliestOrigin + w.offset
		latest := stream.latestOrigin + w.offset
		nominal := earliest + (latest-earliest)/2
		partStart := number(part, "startElapsedNanos", -1)
		partEnd := number(part, "endElapsedNanos", -1)
		if w.duration != qualityWindowNs || earliest < first || latest+w.duration > last ||
			partStart != nominal || partEnd != nominal+w.duration || w.bytes > bytes {
			return sample, nil, false
		}
		bytes -= w.bytes
		ids[id] = true
		refs = append(refs, ref)
		commonStart, commonEnd = max(commonStart, partStart), min(commonEnd, partEnd)
	}
	sample.value = float64(totalBytes) * 8000 / float64(qualityWindowNs)
	if bytes != 0 || commonEnd-commonStart < qualityWindowNs*3/4 || !validQualityValue(sample.value) {
		return qualityWindow{}, nil, false
	}
	sample.span = interval{first / int64(time.Millisecond), (last + int64(time.Millisecond) - 1) / int64(time.Millisecond)}
	sample.kind = direction
	sample.localized = true
	sample.accuracyMeters = accuracy
	sample.nominalStartMs = commonStart / int64(time.Millisecond)
	return sample, refs, true
}

// Expand the route's spatial envelope by the horizontal GPS uncertainty.
// Keep the result unassigned near world boundaries instead of folding it
// into a different cell.
func qualityGPSMargin(box mercatorBox, meters float64) (mercatorBox, bool) {
	if meters == 0 {
		return box, true
	}
	const equator = 40075016.686
	north := math.Abs(geographic(mapPoint{box.minX, box.minY})[0])
	south := math.Abs(geographic(mapPoint{box.maxX, box.maxY})[0])
	padding := meters / (equator * math.Cos(max(north, south)*math.Pi/180))
	box.minX, box.maxX = box.minX-padding, box.maxX+padding
	box.minY, box.maxY = box.minY-padding, box.maxY+padding
	return box, box.minX >= 0 && box.maxX <= 1 && box.minY >= 0 && box.maxY <= 1
}
