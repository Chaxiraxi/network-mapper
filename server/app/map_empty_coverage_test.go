package main

import (
	"os"
	"reflect"
	"testing"
	"time"
)

func TestPrivateEmptyCoverageScopeAndMeridian(t *testing.T) {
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
	view := mapBox{179.998, -.002, 180.001, .002}
	grid := gridAt(17, true, view.project())
	query := mapQuery{to: maxMapTime, bbox: &view, transport: &mapTransportQuery{emptyProof: true}}
	read := func() [][4]float64 {
		t.Helper()
		bands, err := privateEmptyCoverage(ctx, tx, query, "subject", grid)
		if err != nil {
			t.Fatal(err)
		}
		return bands
	}
	add := func(account string, point mapPoint) {
		t.Helper()
		_, err := tx.Exec(`INSERT INTO map_segments
			(account_id,uuid,device_id,device_label,operator_id,operator_label,start_ms,end_ms,x0,y0,x1,y1,outage)
			VALUES (?,'trip','device','','50501','',10,20,?,?,?,?,0)`, account, point.x, point.y, point.x, point.y)
		if err != nil {
			t.Fatal(err)
		}
	}

	add("subject", mercator(0, 100))
	before := read()
	if len(before) != 16 {
		t.Fatalf("expected all 16 proofs for an empty perimeter, got %d", len(before))
	}
	near := mercator(0, -179.997)
	for range maxEmptySpatialProbe + 1 {
		add("other", near)
	}
	if foreign := read(); !reflect.DeepEqual(foreign, before) {
		t.Fatal("other-account geometry changed an empty-area proof")
	}
	add("subject", near)
	after := read()
	if len(after) == 0 || len(after) >= len(before) {
		t.Fatalf("a same-account segment across the meridian must suppress relevant proofs only: %d", len(after))
	}
	for _, box := range after {
		if box[0] <= 180.003 && box[2] >= 180.003 && box[1] <= 0 && box[3] >= 0 {
			t.Fatal("certificate includes the subject's segment across the meridian")
		}
	}
	query.operator = "50502"
	if filtered := read(); !reflect.DeepEqual(filtered, before) {
		t.Fatal("a segment for another operator blocked an empty-area proof")
	}
	query.operator, query.from = "", 20
	if filtered := read(); !reflect.DeepEqual(filtered, before) {
		t.Fatal("exclusive time boundary blocked an empty-area proof")
	}
}

func TestPrivateEmptyCoverageScanBudget(t *testing.T) {
	if os.Getenv("NM_RUN_MAP_WORKLOAD") != "1" {
		t.Skip("set NM_RUN_MAP_WORKLOAD=1 for the scan budget measurement")
	}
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
	if _, err := tx.Exec(`WITH RECURSIVE i(n) AS (
		VALUES(1) UNION ALL SELECT n+1 FROM i WHERE n<?
	) INSERT INTO map_segments
		(account_id,uuid,device_id,device_label,operator_id,operator_label,start_ms,end_ms,x0,y0,x1,y1,outage)
		SELECT 'subject','trip','device','','50501','',n,n+1,.8,.2,.8,.2,0 FROM i`, maxEmptyCoverageScan+1); err != nil {
		t.Fatal(err)
	}
	box := mapBox{-.002, -.002, .002, .002}
	query := mapQuery{to: maxMapTime, bbox: &box, transport: &mapTransportQuery{emptyProof: true}}
	start := time.Now()
	proofs, err := privateEmptyCoverage(ctx, tx, query, "subject", gridAt(17, false, box.project()))
	if err != nil || len(proofs) != 0 {
		t.Fatalf("an over-budget account must omit optional proofs, got %d (%v)", len(proofs), err)
	}
	t.Logf("segments=%d proofs=0 elapsed=%s", maxEmptyCoverageScan+1, time.Since(start))
}
