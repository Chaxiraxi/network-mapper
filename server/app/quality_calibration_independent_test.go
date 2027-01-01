package main

import (
	"math"
	"testing"
)

func TestQualityCalibrationIndependentMedianPriorityAndNoCascade(t *testing.T) {
	id := mapCellID{16, 33970, 23300}
	neighbor := mapCellID{id.z, id.x + 1, id.y}
	box := neighbor.box()
	point := interpolateMap(mapPoint{box.minX, box.minY}, mapPoint{box.maxX, box.maxY}, .5)
	at := int64(1750000000000)
	area := &qualityDeviceArea{observed: 100000, windows: map[qualityScope][][2]float64{
		{uuid: "current", operator: "22801"}: {{float64(at), float64(at + 100000)}},
	}}
	sample := func(uuid, operator, kind string, value float64, mid int64) qualitySample {
		return qualitySample{uuid: uuid, operator: operator, kind: kind, start: mid - 500, end: mid + 500, point: point, value: value}
	}
	readings := []qualitySample{
		sample("current", "22801", qualityDownload, 0, at),
		sample("current", "22801", qualityDownload, 2, at),
		sample("current", "22801", qualityDownload, 8, at),
		sample("current", "22801", qualityDownload, 20, at),
		sample("other-trip", "22801", qualityDownload, 999, at),
		sample("current", "22802", qualityDownload, 999, at),
		sample("current", "unknown", qualityDownload, 999, at),
		sample("current", "22801", qualityDownload, 999, at-qualitySameTripAgeMs-1),
		sample("current", "22801", qualityLatency, 999, at),
		sample("current", "22801", qualityUpload, 6, at),
	}
	a := qualityAreas{samples: map[mapCellID]map[string][]qualitySample{
		neighbor: {"phone": readings, "another-phone": {sample("current", "22801", qualityDownload, 999, at)}},
	}}
	quality := a.summarizeDevice(id, "phone", area)
	if quality.DownloadMbps == nil || *quality.DownloadMbps != 5 || !quality.EstimatedDownload {
		t.Fatalf("same-trip median of 0,2,8,20 must be 5, independent of other levels: %+v", quality)
	}
	if quality.UploadMbps == nil || *quality.UploadMbps != 6 || !quality.EstimatedUpload || quality.IdleLatencyMs != nil {
		t.Fatalf("upload remains separately estimated; latency must stay local: %+v", quality)
	}
	if _, exists := a.samples[id]; exists {
		t.Fatal("an estimated value was inserted as a fresh observation")
	}
	a.samples[neighbor]["phone"] = []qualitySample{
		sample("other-a", "22801", qualityDownload, 1, at),
		sample("other-b", "22801", qualityDownload, 3, at),
		sample("other-c", "22801", qualityDownload, 100, at),
		sample("other-stale", "22801", qualityDownload, 999, at-qualityOtherTripAgeMs-1),
	}
	value := a.estimate(id, "phone", qualityDownload, area)
	if value == nil || *value != 3 {
		t.Fatalf("fallback median of 1,3,100 must be 3: %v", value)
	}
	a.samples[neighbor]["phone"] = []qualitySample{sample("current", "22801", qualityDownload, 12, at-qualitySameTripAgeMs)}
	if got := a.estimate(id, "phone", qualityDownload, area); got == nil || *got != 12 {
		t.Fatalf("exactly 30 minutes is eligible: %v", got)
	}
	a.samples[neighbor]["phone"] = []qualitySample{sample("other", "22801", qualityDownload, 14, at-qualityOtherTripAgeMs)}
	if got := a.estimate(id, "phone", qualityDownload, area); got == nil || *got != 14 {
		t.Fatalf("exactly seven days is eligible: %v", got)
	}
	a.samples[neighbor]["phone"] = []qualitySample{sample("current", "unknown", qualityDownload, 12, at)}
	if got := a.estimate(id, "phone", qualityDownload, area); got != nil {
		t.Fatalf("unknown operator must not create an estimate: %v", *got)
	}
	if q := scoreQualityDevice(.5, nil, nil, nil, nil, 1000, false); q.Score == nil || math.Abs(*q.Score-50) > 1e-9 {
		t.Fatalf("absolute availability-only scoring changed: %+v", q)
	}
}

func TestQualityCalibrationIndependentDistanceAndTimeBounds(t *testing.T) {
	id := mapCellID{15, 17000, 11650}
	neighbor := mapCellID{id.z, id.x, id.y - 1}
	box := id.box()
	center := interpolateMap(mapPoint{box.minX, box.minY}, mapPoint{box.maxX, box.maxY}, .5)
	coords := geographic(center)
	pointAt := func(meters float64) mapPoint {
		return mercator(coords[0]+meters/6371000*180/math.Pi, coords[1])
	}
	neighborBox := neighbor.box()
	for _, meters := range []float64{999.99, 1000.01} {
		p := pointAt(meters)
		if p.x < neighborBox.minX || p.x > neighborBox.maxX || p.y < neighborBox.minY || p.y > neighborBox.maxY {
			t.Fatal("fixture must stay inside the immediately neighboring cell")
		}
	}
	at := int64(1750000000000)
	area := &qualityDeviceArea{observed: 100000, windows: map[qualityScope][][2]float64{
		{uuid: "current", operator: "22801"}: {{float64(at), float64(at + 1000)}},
	}}
	sample := qualitySample{uuid: "current", operator: "22801", kind: qualityDownload,
		start: at - 500, end: at + 500, point: pointAt(999.99), value: 17}
	a := qualityAreas{samples: map[mapCellID]map[string][]qualitySample{neighbor: {"phone": {sample}}}}
	if got := a.estimate(id, "phone", qualityDownload, area); got == nil || *got != 17 {
		t.Fatalf("999.99 m must be included: %v", got)
	}
	sample.point = pointAt(1000.01)
	a.samples[neighbor]["phone"] = []qualitySample{sample}
	if got := a.estimate(id, "phone", qualityDownload, area); got != nil {
		t.Fatalf("1000.01 m must be excluded: %v", *got)
	}
	sample.point = pointAt(999.99)
	sample.uuid = "another-trip"
	sample.start = at + 1000 + qualityOtherTripAgeMs - 500
	sample.end = sample.start + 1000
	a.samples[neighbor]["phone"] = []qualitySample{sample}
	if got := a.estimate(id, "phone", qualityDownload, area); got == nil || *got != 17 {
		t.Fatalf("future sample exactly seven days from observation must be eligible: %v", got)
	}
	sample.start++
	sample.end++
	a.samples[neighbor]["phone"] = []qualitySample{sample}
	if got := a.estimate(id, "phone", qualityDownload, area); got != nil {
		t.Fatalf("future sample beyond seven days must be excluded: %v", *got)
	}
}
