package main

import (
	"fmt"
	"math"
	"testing"
)

func TestMapExtentWholeHistoryPreservesClippingAndMeridian(t *testing.T) {
	db, err := openStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`PRAGMA defer_foreign_keys=ON`); err != nil {
		t.Fatal(err)
	}
	add := func(device string, start, end int64, x0, x1 float64) {
		t.Helper()
		_, err := tx.Exec(`INSERT INTO map_segments
			(account_id,uuid,device_id,device_label,operator_id,operator_label,start_ms,end_ms,x0,y0,x1,y1,outage)
			VALUES ('account','trip',?,'','operator','',?,?,?,.5,?,.5,0)`, device, start, end, x0, x1)
		if err != nil {
			t.Fatal(err)
		}
	}
	add("phone", 10, 30, .98, .99)
	add("phone", 10, 30, .01, .02)
	check := func(q mapQuery, west, east float64) {
		t.Helper()
		extent, err := mapExtent(ctx, tx, q, "account")
		if err != nil || extent == nil || math.Abs(extent[0]-west) > 1e-9 ||
			math.Abs(extent[2]-east) > 1e-9 || extent[1] != 0 || extent[3] != 0 {
			t.Fatalf("extent %v, error %v, expected longitudes %v to %v", extent, err, west, east)
		}
	}
	check(mapQuery{to: maxMapTime, device: "phone", operator: "operator"}, 172.8, 187.2)
	check(mapQuery{from: 20, to: 25, device: "phone"}, 174.6, 186.3)
	add("boundary", -10, 10, .15, .35)
	add("boundary", maxMapTime-10, maxMapTime+10, .7, .9)
	check(mapQuery{to: maxMapTime, device: "boundary"}, -90, 108)
	empty, err := mapExtent(ctx, tx, mapQuery{to: maxMapTime, device: "other"}, "account")
	if err != nil || empty != nil {
		t.Fatalf("empty extent %v, error %v", empty, err)
	}
}

func TestPrivateSpatialMapScanBypassesCrowdedBoxForSmallScope(t *testing.T) {
	db, err := openStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	// Simulate spatial candidates belonging mostly to other accounts. The
	// scoped map segment lookup is empty for the account in this fixture.
	if _, err := tx.Exec(fmt.Sprintf(`INSERT INTO map_segment_boxes
		WITH RECURSIVE cells(n) AS (
			VALUES(1) UNION ALL SELECT n+1 FROM cells WHERE n<=%d
		) SELECT n,.4,.5,.4,.5 FROM cells`, mapSpatialProbeLimit)); err != nil {
		t.Fatal(err)
	}
	accountID := "fixture-account"
	dense := mercatorBox{.41, .41, .49, .49}
	scan, err := privateSpatialMapScan(t.Context(), tx, dense, accountID)
	if err != nil {
		t.Fatal(err)
	}
	if scan.from != "map_segments m" || len(scan.args) != 4 {
		t.Fatal("dense viewport should use the small private scope")
	}
	if spatialMapScan(dense).from != "map_segment_boxes b CROSS JOIN map_segments m ON m.id=b.id" {
		t.Fatal("shared viewport should retain the spatial plan")
	}
	sparse := mercatorBox{.1, .1, .2, .2}
	scan, err = privateSpatialMapScan(t.Context(), tx, sparse, accountID)
	if err != nil {
		t.Fatal(err)
	}
	if scan.from != spatialMapScan(sparse).from {
		t.Fatal("sparse viewport should retain the spatial plan")
	}
}
