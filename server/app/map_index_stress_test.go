package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"
)

// Each archive is generated locally; the fixture contains no real locations or observations.
// Several viewers poll while the background projection indexes historical archives.
func TestMapIndexesMultipleHistoricalArchivesUnderConcurrentReads(t *testing.T) {
	dir := t.TempDir()
	db, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := createAccount(t.Context(), db, "alice", "synthetic-password"); err != nil {
		t.Fatal(err)
	}
	s := newService(db, config{}, dir, true)
	account, token := testLogin(t, s, "alice")
	for i := 0; i < 25; i++ {
		uuid := fmt.Sprintf("a0000000-0000-4000-8000-%012x", i+1)
		data := mapFixture(t, uuid, "Synthetic", "22801", 500, i%10, 1750000000000+int64(i)*1000000)
		response := serviceRequest(s, "POST", "/api/v1/trips", "application/zip", token, data, authDevice(testDeviceOne))
		requireStatus(t, response, http.StatusCreated)
	}
	const endpoint = "/api/v1/map?resolution=8&bbox=6,46,7,47"
	deadline := time.Now().Add(90 * time.Second)
	var wg sync.WaitGroup
	var stop = make(chan struct{})
	var errors = make(chan string, 4)
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				response := serviceRequest(s, "GET", endpoint, "", token, nil)
				if response.Code != http.StatusOK {
					errors <- fmt.Sprintf("concurrent map HTTP %d", response.Code)
					return
				}
				time.Sleep(30 * time.Millisecond)
			}
		}()
	}
	defer func() { close(stop); wg.Wait() }()
	for {
		select {
		case message := <-errors:
			t.Fatal(message)
		default:
		}
		response := serviceRequest(s, "GET", endpoint, "", token, nil)
		requireStatus(t, response, http.StatusOK)
		var result struct {
			Indexing     bool
			PendingTrips int
			Cells        []struct{ Trips int }
		}
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if !result.Indexing && result.PendingTrips == 0 {
			if len(result.Cells) != 1 || result.Cells[0].Trips != 25 {
				t.Fatalf("expected 25 trips in one cell: %+v", result)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("indexing stalled: pending=%d indexing=%t", result.PendingTrips, result.Indexing)
		}
		time.Sleep(50 * time.Millisecond)
	}
	var projections, failed, segments, boxes int
	if err := db.QueryRow("SELECT count(*), coalesce(sum(failed),0) FROM map_projections WHERE account_id=?", account.ID).Scan(&projections, &failed); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT count(*) FROM map_segments WHERE account_id=?", account.ID).Scan(&segments); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT count(*) FROM map_segment_boxes").Scan(&boxes); err != nil {
		t.Fatal(err)
	}
	if projections != 25 || failed != 0 || segments != 12500 || boxes != segments {
		t.Fatalf("incomplete projection: trips=%d failed=%d segments=%d spatial=%d", projections, failed, segments, boxes)
	}
}
