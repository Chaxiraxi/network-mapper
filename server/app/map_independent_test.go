package main

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"testing"
	"time"
)

// This independent fixture gives one device ten seconds and another one hundred.
// Their outage rates are 10% and 90% respectively, so equal device weight is 50%.
func mapFixture(t *testing.T, uuid, model, operator string, seconds, down int, started int64, revisit ...bool) []byte {
	t.Helper()
	var buffer bytes.Buffer
	z := zip.NewWriter(&buffer)
	meta, err := z.Create("session-1/metadata.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(meta).Encode(map[string]any{
		"formatVersion": 1, "uuid": uuid, "id": 1, "status": "completed",
		"startedUtcMs": started, "endedUtcMs": started + int64(seconds)*1000,
		"profile": map[string]any{"device": model},
	}); err != nil {
		t.Fatal(err)
	}
	data, err := z.Create("session-1/observations.csv")
	if err != nil {
		t.Fatal(err)
	}
	w := csv.NewWriter(data)
	if err := w.Write([]string{"id", "utcMs", "elapsedNanos", "kind", "json"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= seconds; i++ {
		state := "online"
		if i < down {
			state = "outage"
		}
		longitude := 6.6
		if len(revisit) != 0 && revisit[0] && i == 2 {
			longitude = 8.1
		}
		values, err := json.Marshal(map[string]any{"status": state, "latitude": 46.8, "longitude": longitude, "accuracy": 5, "operator": operator})
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Write([]string{strconv.Itoa(i + 1), strconv.FormatInt(started+int64(i)*1000, 10), strconv.FormatInt(int64(i)*1_000_000_000, 10), "sample", string(values)}); err != nil {
			t.Fatal(err)
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestMapIndependentEqualDeviceWeightAndIsolation(t *testing.T) {
	dir := t.TempDir()
	db, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, name := range []string{"alice", "bob"} {
		if err := createAccount(t.Context(), db, name, "synthetic-password"); err != nil {
			t.Fatal(err)
		}
	}
	s := newService(db, config{}, dir, true)
	_, alice := testLogin(t, s, "alice")
	_, bob := testLogin(t, s, "bob")
	start := int64(1750000000000)
	for _, f := range []struct {
		token, device, uuid, model, operator string
		seconds, down                        int
	}{
		{alice, testDeviceOne, "a0000000-0000-4000-8000-000000000001", "A", "22801", 10, 1},
		{alice, testDeviceTwo, "a0000000-0000-4000-8000-000000000002", "B", "22802", 100, 90},
		{bob, testDeviceOne, "a0000000-0000-4000-8000-000000000003", "C", "22801", 10, 10},
	} {
		response := serviceRequest(s, "POST", "/api/v1/trips", "application/zip", f.token,
			mapFixture(t, f.uuid, f.model, f.operator, f.seconds, f.down, start), authDevice(f.device))
		requireStatus(t, response, http.StatusCreated)
	}
	read := func(token, query string) struct {
		Indexing bool
		Cells    []struct {
			ID                   string
			Trips, Devices       int
			ObservedMs, OutageMs int64
			Rate                 *float64
		}
	} {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			response := serviceRequest(s, "GET", "/api/v1/map?resolution=8&bbox=6,46,7,47"+query, "", token, nil)
			requireStatus(t, response, http.StatusOK)
			var result struct {
				Indexing bool
				Cells    []struct {
					ID                   string
					Trips, Devices       int
					ObservedMs, OutageMs int64
					Rate                 *float64
				}
			}
			if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if !result.Indexing {
				return result
			}
			if time.Now().After(deadline) {
				t.Fatal("synthetic map indexing timed out")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	a := read(alice, "")
	if len(a.Cells) != 1 {
		t.Fatalf("expected one synthetic cell, got %d", len(a.Cells))
	}
	c := a.Cells[0]
	if c.Trips != 2 || c.Devices != 2 || c.ObservedMs != 110000 || c.OutageMs != 91000 || c.Rate == nil || math.Abs(*c.Rate-.5) > 1e-9 {
		t.Fatalf("equal-weight result incorrect: %+v", c)
	}
	for _, f := range []struct {
		device string
		rate   float64
	}{{testDeviceOne, .1}, {testDeviceTwo, .9}} {
		filtered := read(alice, "&deviceId="+f.device)
		if len(filtered.Cells) != 1 || filtered.Cells[0].Rate == nil || math.Abs(*filtered.Cells[0].Rate-f.rate) > 1e-9 || filtered.Cells[0].Trips != 1 {
			t.Fatalf("device filter %s: %+v", f.device, filtered.Cells)
		}
	}
	operator := read(alice, "&operator=22801")
	if len(operator.Cells) != 1 || operator.Cells[0].Rate == nil || math.Abs(*operator.Cells[0].Rate-.1) > 1e-9 {
		t.Fatalf("operator filter: %+v", operator.Cells)
	}
	period := read(alice, fmt.Sprintf("&deviceId=%s&fromMs=%d&toMs=%d", testDeviceOne, start+2000, start+5000))
	if len(period.Cells) != 1 || period.Cells[0].ObservedMs != 3000 || period.Cells[0].Rate == nil || *period.Cells[0].Rate != 0 {
		t.Fatalf("half-open period filter: %+v", period.Cells)
	}
	cell := serviceRequest(s, "GET", "/api/v1/map/cell?cell="+c.ID, "", alice, nil)
	requireStatus(t, cell, http.StatusOK)
	var detail struct {
		Devices []struct {
			ID    string
			Rate  *float64
			Trips int
		}
	}
	if err := json.Unmarshal(cell.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if len(detail.Devices) != 2 {
		t.Fatalf("cell device detail: %+v", detail.Devices)
	}
	other := read(bob, "")
	if len(other.Cells) != 1 || other.Cells[0].Trips != 1 || other.Cells[0].Rate == nil || *other.Cells[0].Rate != 1 {
		t.Fatalf("account isolation: %+v", other.Cells)
	}
	revisiting := mapFixture(t, "a0000000-0000-4000-8000-000000000004", "A", "22801", 4, 2, start+200000, true)
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", alice, revisiting, authDevice(testDeviceOne)), http.StatusCreated)
	revisited := read(alice, "")
	if len(revisited.Cells) != 1 || revisited.Cells[0].Trips != 3 {
		t.Fatalf("a trip returning to a cell must be counted once: %+v", revisited.Cells)
	}
	requireStatus(t, serviceRequest(s, "GET", "/api/v1/map?resolution=8&bbox=6,46,7,47", "", "", nil), http.StatusUnauthorized)
	for _, query := range []string{"resolution=-1&bbox=6,46,7,47", "resolution=8&bbox=7,46,6,47", "resolution=8&bbox=6,46,7,47&fromMs=2&toMs=1"} {
		response := serviceRequest(s, "GET", "/api/v1/map?"+query, "", alice, nil)
		if response.Code != http.StatusBadRequest {
			t.Errorf("invalid query %q returned %d", query, response.Code)
		}
	}
}
