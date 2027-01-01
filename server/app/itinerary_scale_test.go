package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestItineraryProjectionFiveHundredTrips(t *testing.T) {
	db, err := openStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	if _, err := db.ExecContext(ctx, `INSERT INTO accounts(id,username,salt,password) VALUES ('synthetic','synthetic',X'00',X'00')`); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	for i := range 500 {
		trip := tripDetail{tripSummary: tripSummary{UUID: fmt.Sprintf("ded00000-0000-4000-8000-%012x", i), Status: "completed", StartedMs: int64(1000000 + i*600000), ObservedMs: 300000}}
		trip.EndedMs = trip.StartedMs + 300000
		for j := range 31 {
			progress := float64(j) / 30
			if i%2 == 1 {
				progress = 1 - progress
			}
			trip.Points = append(trip.Points, [3]float64{float64(j * 10000), 46 + float64(i/10)*.01 + float64(i%10)*.00001, 6 + progress*.03})
		}
		summary, err := json.Marshal(trip.tripSummary)
		if err != nil {
			t.Fatal(err)
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO trips(account_id,uuid,digest,started_ms,summary,detail) VALUES ('synthetic',?,X'00',?,?,X'00')`, trip.UUID, trip.StartedMs, summary); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		if err = storeItineraryProjection(ctx, tx, "synthetic", trip); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("500 synthetic projections: %s", time.Since(started))
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	started = time.Now()
	groups, err := readItineraryGroups(ctx, tx, "synthetic", itineraryQuery{mapQuery: mapQuery{to: maxMapTime}, limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("50-group catalogue: %s", time.Since(started))
	if len(groups) != 50 {
		t.Fatalf("want 50 groups, got %d", len(groups))
	}
	for _, group := range groups {
		if group.Trips != 10 || group.ForwardTrips != 5 || group.ReverseTrips != 5 {
			t.Fatal("unexpected aggregation")
		}
	}
}
