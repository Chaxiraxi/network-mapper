package main

import (
	"math"
	"testing"
)

func TestMapProjectionSplitsAntimeridianAndExcludesGPSGap(t *testing.T) {
	detail := tripDetail{
		TimeOriginMs:  100000,
		mapTimeOrigin: 1750000000000,
		Points:        [][3]float64{{0, 10, 179}, {4000, 10, -179}, {15000, 10, -178}},
		Observed:      []interval{{0, 15000}},
		Outages:       []interval{{1000, 3000}, {5000, 14000}},
		operatorWindows: []operatorWindow{
			{span: interval{100000, 102500}, operator: operatorIdentity{"22801", "Opérateur A"}},
			{span: interval{102500, 115000}, operator: operatorIdentity{"22802", "Opérateur B"}},
		},
	}
	var observed, outage, opA, opB float64
	var cellsWest, cellsEast bool
	err := overlapObserved(detail, func(fragment mapFragment) error {
		duration := fragment.end - fragment.start
		if fragment.a.x < 0 || fragment.a.x > 1 || fragment.b.x < 0 || fragment.b.x > 1 || math.Abs(fragment.b.x-fragment.a.x) > .005 {
			t.Fatalf("fragment traversed the world instead of crossing the antimeridian: %+v", fragment)
		}
		observed += duration
		if fragment.outage {
			outage += duration
		}
		if fragment.operator.ID == "22801" {
			opA += duration
		} else if fragment.operator.ID == "22802" {
			opB += duration
		}
		fragment.splitCells(7, func(cell mapCellID, milliseconds float64) {
			cellsWest = cellsWest || cell.x == 0
			cellsEast = cellsEast || cell.x == 127
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(observed-4000) > .01 || math.Abs(outage-2000) > .01 || math.Abs(opA-2500) > .01 || math.Abs(opB-1500) > .01 || !cellsWest || !cellsEast {
		t.Fatalf("incorrect fragments: observed=%v outage=%v A=%v B=%v halves=%v/%v", observed, outage, opA, opB, cellsWest, cellsEast)
	}
}

func TestMapCellSplittingAndClippingRetainTime(t *testing.T) {
	fragment := mapFragment{a: mapPoint{.11, .11}, b: mapPoint{.89, .89}, start: 1000, end: 9000}
	clipped, ok := fragment.clip(mercatorBox{.25, .25, .75, .75}, 3000, 7000)
	if !ok {
		t.Fatal("valid fragment rejected")
	}
	var sum float64
	voxels := map[mapCellID]bool{}
	clipped.splitCells(3, func(id mapCellID, duration float64) {
		sum += duration
		voxels[id] = true
	})
	if math.Abs(sum-4000) > .001 || len(voxels) != 4 {
		t.Fatalf("cell splitting changed the elapsed time: %v in %v cells", sum, len(voxels))
	}
}

func TestMapCoverageDoesNotDoubleAntimeridianCells(t *testing.T) {
	boxes := mapBox{179, 40, -179, 42}.project()
	if len(boxes) != 2 {
		t.Fatal("expected two viewports at the antimeridian")
	}
	if coverage := coveringCells(boxes, 0); len(coverage) != 1 || coverage[0].minX != 0 || coverage[0].maxX != 1 {
		t.Fatalf("world cell duplicated: %+v", coverage)
	}
	if coverage := coveringCells(boxes, 5); len(coverage) != 2 {
		t.Fatalf("expected distinct zones at resolution 5: %+v", coverage)
	}
	if resolution := adaptiveResolution(22, []mercatorBox{{0, 0, 1, 1}}); resolution >= 10 {
		t.Fatalf("unexpectedly excessive worldwide resolution %d", resolution)
	}
}

func TestEqualWeightDoesNotTreatAnUnassignedTripAsDevice(t *testing.T) {
	cell := mapCellTotals{devices: make(map[string]*mapDeviceTotals)}
	cell.addPiece(mapTripFragment{uuid: "known", deviceID: "identified"}, 100)
	cell.addPiece(mapTripFragment{mapFragment: mapFragment{outage: true}, uuid: "unknown"}, 900)
	result, devices := cell.summarize(mapCellID{})
	if result.Rate == nil || *result.Rate != 0 || result.Trips != 2 || result.AffectedTrips != 1 ||
		result.ObservedMs != 1000 || result.OutageMs != 900 || len(devices) != 2 || devices[1].Rate != nil {
		t.Fatalf("unexpected unassigned device aggregation %+v / %+v", result, devices)
	}
}

func TestMapRetainsMissingOperatorOnlyDuringSameSubscriptionOutage(t *testing.T) {
	a := newTripAnalytics()
	observation(t, a, 1000, "sample", `{"status":"online","operator":"22801","operatorName":"A","subscriptionId":3,"latitude":46,"longitude":7,"accuracy":5}`)
	observation(t, a, 2000, "sample", `{"status":"no_cellular","operator":"","subscriptionId":3,"latitude":46,"longitude":7.001,"accuracy":5}`)
	observation(t, a, 3000, "sample", `{"status":"no_cellular","operator":"","subscriptionId":4,"latitude":46,"longitude":7.002,"accuracy":5}`)
	observation(t, a, 4000, "sample", `{"status":"online","operator":"","subscriptionId":4,"latitude":46,"longitude":7.003,"accuracy":5}`)
	var result []string
	err := overlapObserved(a.detail(tripSummary{}), func(fragment mapFragment) error {
		if fragment.outage {
			result = append(result, fragment.operator.ID)
		}
		return nil
	})
	if err != nil || len(result) != 2 || result[0] != "22801" || result[1] != "unknown" {
		t.Fatalf("lost outage attribution or guessed across SIM switch: %v %v", result, err)
	}
}

func TestMapFullDesktopKeepsFineResolution(t *testing.T) {
	const z = 18
	const n = float64(1 << z)
	// The layout caps the map's outer dimensions at 1536×670 CSS pixels.
	// Include four more cells per axis for padding and outward rounding.
	box := mercatorBox{
		minX: 0.4, minY: 0.4,
		maxX: 0.4 + (1536.0/32+4)/n,
		maxY: 0.4 + (670.0/32+4)/n,
	}
	if result := adaptiveResolution(z, []mercatorBox{box}); result != z {
		t.Fatalf("fine desktop grid coarsened to %d", result)
	}
	box.maxX, box.maxY = 0.4+100/n, 0.4+100/n
	if result := adaptiveResolution(z, []mercatorBox{box}); result >= z {
		t.Fatalf("large request bypassed the cell budget at %d", result)
	}
}
