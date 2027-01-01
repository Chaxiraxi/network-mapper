package main

import (
	"fmt"
	"testing"
)

func TestQualityDownloadTicksAndAcknowledgedUpload(t *testing.T) {
	var archive qualityArchiveData
	event := func(kind string, at int64, body string) {
		t.Helper()
		values, err := decodeObject(body)
		if err != nil {
			t.Fatal(err)
		}
		archive.read(kind, at, values)
	}
	for stream := range 2 {
		for i := range 3 {
			at := int64(12000 + i*1000 + stream*100)
			elapsed := 1500 + i*1000
			bytes := int64(i) * (int64(stream) + 1) * 2000000
			event("throughput_tick", at, fmt.Sprintf(`{"testId":"download","streamId":%d,"direction":"download","counterType":"client_received","elapsedMs":%d,"bytes":%d}`, stream, elapsed, bytes))
		}
	}
	event("throughput", 21000, `{"testId":"download","direction":"download","complete":true,"startElapsedMs":10000,"endElapsedMs":21000,"warmupMs":2000,"targetDurationMs":10000,"flows":[{"streamId":0,"complete":true,"measuredBytes":40000000,"measuredDurationNs":8000000000},{"streamId":1,"complete":true,"measuredBytes":50000000,"measuredDurationNs":8000000000}]}`)
	event("throughput_tick", 23000, `{"testId":"upload","streamId":0,"direction":"upload","counterType":"client_sent","elapsedMs":3000,"bytes":10000000}`)
	event("throughput", 32000, `{"testId":"upload","direction":"upload","complete":true,"startElapsedMs":22000,"endElapsedMs":32000,"flows":[{"streamId":0,"complete":true,"sentBytes":12500000,"measuredBytes":10000000,"measuredDurationNs":8000000000}]}`)
	event("throughput", 43000, `{"testId":"wrong-ack","direction":"upload","complete":true,"startElapsedMs":33000,"endElapsedMs":43000,"flows":[{"streamId":0,"complete":true,"sentBytes":12500000,"server":{"testId":"other","streamId":0,"complete":true,"receivedBytes":12500000,"measuredBytes":10000000,"receiveDurationNs":10000000000,"measuredDurationNs":8000000000}}]}`)
	event("throughput", 54000, `{"testId":"accepted","direction":"upload","complete":true,"startElapsedMs":44000,"endElapsedMs":54000,"flows":[{"streamId":0,"complete":true,"sentBytes":12500000,"server":{"testId":"accepted","streamId":0,"complete":true,"receivedBytes":12500000,"measuredBytes":10000000,"receiveDurationNs":10000000000,"measuredDurationNs":8000000000}}]}`)
	windows := archive.windows()
	if len(windows) != 2 || windows[0].kind != qualityDownload || windows[0].span != (interval{13000, 14100}) ||
		windows[0].value != 48 || windows[1].kind != qualityUpload || windows[1].value != 10 {
		t.Fatalf("incorrect localized evidence: %+v", windows)
	}
}

func TestQualityEstimatesUseRawNearbySameDeviceAndOperator(t *testing.T) {
	id := mapCellID{16, 33970, 23300}
	neighbor := mapCellID{id.z, id.x + 1, id.y}
	box := neighbor.box()
	point := interpolateMap(mapPoint{box.minX, box.minY}, mapPoint{box.maxX, box.maxY}, .5)
	at := int64(1750000000000)
	area := &qualityDeviceArea{observed: 100000, windows: map[qualityScope][][2]float64{
		{uuid: "same", operator: "22801"}: {{float64(at), float64(at + 100000)}},
	}}
	values := []qualitySample{
		{uuid: "same", operator: "22802", kind: qualityDownload, start: at, end: at + 1000, point: point, value: 99},
		{uuid: "same", operator: "22801", kind: qualityDownload, start: at - 7200000, end: at - 7199000, point: point, value: 80},
		{uuid: "same", operator: "22801", kind: qualityDownload, start: at - 1000, end: at, point: point, value: 25},
		{uuid: "other", operator: "22801", kind: qualityDownload, start: at, end: at + 1000, point: point, value: 50},
		{uuid: "same", operator: "22801", kind: qualityLatency, start: at, end: at + 1000, point: point, value: 80},
	}
	a := qualityAreas{samples: map[mapCellID]map[string][]qualitySample{
		neighbor: {"phone": values, "other-phone": {{uuid: "same", operator: "22801", kind: qualityUpload, start: at, end: at + 1000, point: point, value: 10}}},
	}}
	quality := a.summarizeDevice(id, "phone", area)
	if !quality.EstimatedDownload || quality.EstimatedUpload || quality.DownloadMbps == nil || *quality.DownloadMbps != 25 ||
		quality.IdleLatencyMs != nil || quality.UploadMbps != nil {
		t.Fatalf("incorrect estimated evidence: %+v", quality)
	}
	a.samples[neighbor]["phone"] = append(append([]qualitySample{}, values[:2]...), values[3:]...)
	quality = a.summarizeDevice(id, "phone", area)
	if quality.DownloadMbps == nil || *quality.DownloadMbps != 50 {
		t.Fatalf("same-trip measurement outside the time window was reused: %+v", quality)
	}
	if _, exists := a.samples[id]; exists {
		t.Fatal("an estimate was reused as direct evidence")
	}
}

func TestQualityCountsAnOutageOncePerCellAndPhone(t *testing.T) {
	a := qualityAreas{
		cells:    make(map[mapCellID]map[string]*qualityDeviceArea),
		episodes: map[string][]interval{"trip": {{10000, 30000}}},
		indexed:  map[string]bool{"trip": true},
	}
	cell := mapCellID{z: 12, x: 2000, y: 1500}
	for _, span := range []interval{{10000, 14000}, {27000, 30000}} {
		// A single outage can visit the same cell twice or cross an operator boundary.
		a.add(cell, mapTripFragment{uuid: "trip", deviceID: "phone",
			mapFragment: mapFragment{start: float64(span[0]), end: float64(span[1]), outage: true}},
			float64(span[1]-span[0]))
	}
	a.add(cell, mapTripFragment{uuid: "trip", deviceID: "phone",
		mapFragment: mapFragment{start: 30000, end: 90000}}, 60000)
	summary, _ := a.summarize(cell)
	if summary.OutageCount == nil || *summary.OutageCount != 1 || summary.StabilityScore == nil {
		t.Fatalf("continuous outage was counted incorrectly: %+v", summary)
	}
}
func TestHistoricalDownloadTickAggregationIsDeterministic(t *testing.T) {
	streams := make(map[int64][]qualityTick)
	ids := make(map[int64]bool)
	var want float64
	for id, bytes := range []int64{9_000_000_000, 11, 103, 7} {
		ids[int64(id)] = true
		streams[int64(id)] = []qualityTick{{10000, 2000, 0}, {11000, 3000, bytes}}
		want += float64(bytes) * .008 / 1000
	}
	for range 128 {
		samples := synchronizedDownloadTicks(streams, ids, interval{10000, 12000}, 2000, 10000)
		if len(samples) != 1 || samples[0].value != want {
			t.Fatalf("non-deterministic sample: %+v, expected %g", samples, want)
		}
	}
}
