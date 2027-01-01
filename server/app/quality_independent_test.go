package main

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Add real-format synthetic measurement events to a standard synthetic archive.
func qualityFixture(t *testing.T, uuid string, start int64, seconds, down int, events ...map[string]any) []byte {
	t.Helper()
	src := mapFixture(t, uuid, "synthetic-model", "22801", seconds, down, start)
	zr, err := zip.NewReader(bytes.NewReader(src), int64(len(src)))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, entry := range zr.File {
		r, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(entry.Name, "observations.csv") {
			records, err := csv.NewReader(bytes.NewReader(body)).ReadAll()
			if err != nil {
				t.Fatal(err)
			}
			for i, event := range events {
				kind := event["kind"].(string)
				elapsed := event["elapsedMs"].(int64)
				data := event["data"]
				encoded, err := json.Marshal(data)
				if err != nil {
					t.Fatal(err)
				}
				records = append(records, []string{strconv.Itoa(10000 + i), strconv.FormatInt(start+elapsed, 10), strconv.FormatInt(elapsed*1000000, 10), kind, string(encoded)})
			}
			sort.SliceStable(records[1:], func(i, j int) bool {
				a, _ := strconv.ParseInt(records[i+1][2], 10, 64)
				b, _ := strconv.ParseInt(records[j+1][2], 10, 64)
				return a < b
			})
			var csvbuf bytes.Buffer
			w := csv.NewWriter(&csvbuf)
			for i, row := range records {
				if i > 0 {
					row[0] = strconv.Itoa(i)
				}
				if err := w.Write(row); err != nil {
					t.Fatal(err)
				}
			}
			w.Flush()
			if err := w.Error(); err != nil {
				t.Fatal(err)
			}
			body = csvbuf.Bytes()
		}
		dst, err := zw.Create(entry.Name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = dst.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func qualityMovedFixture(t *testing.T, archive []byte) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, entry := range zr.File {
		r, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(entry.Name, "observations.csv") {
			rows, err := csv.NewReader(bytes.NewReader(body)).ReadAll()
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range rows[1:] {
				elapsed, _ := strconv.ParseInt(row[2], 10, 64)
				if row[3] == "sample" && elapsed >= 50_000_000_000 {
					var data map[string]any
					if err := json.Unmarshal([]byte(row[4]), &data); err != nil {
						t.Fatal(err)
					}
					data["latitude"] = 46.805
					encoded, err := json.Marshal(data)
					if err != nil {
						t.Fatal(err)
					}
					row[4] = string(encoded)
				}
			}
			var b bytes.Buffer
			w := csv.NewWriter(&b)
			if err := w.WriteAll(rows); err != nil {
				t.Fatal(err)
			}
			body = b.Bytes()
		}
		w, err := zw.Create(entry.Name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestQualityIndependentAvailabilityAndLatency(t *testing.T) {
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
	start := time.Now().UTC().Add(-24 * time.Hour).UnixMilli()
	probe := map[string]any{"kind": "probe", "elapsedMs": int64(50000), "data": map[string]any{"target": "nuc", "success": true, "cancelled": false, "underLoad": false, "phase": "idle", "phaseAtEnd": "idle", "attemptStartElapsedMs": int64(49950), "attemptEndElapsedMs": int64(50000), "durationMs": 50}}
	archive := qualityFixture(t, "d0000000-0000-4000-8000-000000000001", start, 100, 40, probe)
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", token, archive, authDevice(testDeviceOne)), http.StatusCreated)
	deadline := time.Now().Add(15 * time.Second)
	for {
		var count int
		err := db.QueryRow("SELECT count(*) FROM map_projections WHERE account_id=?", account.ID).Scan(&count)
		if err != nil {
			t.Fatal(err)
		}
		if count > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("index timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	path := fmt.Sprintf("/api/v1/map?quality=1&resolution=12&bbox=6.5,46.75,6.7,46.85&deviceId=%s", testDeviceOne)
	r := serviceRequest(s, "GET", path, "", token, nil)
	requireStatus(t, r, 200)
	var v struct {
		Cells []struct {
			Quality struct {
				Score, Availability, LatencyScore *float64
				Partial                           bool
			}
		}
	}
	if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Cells) != 1 {
		t.Fatalf("expected one cell, got %d", len(v.Cells))
	}
	q := v.Cells[0].Quality
	if q.Availability == nil || math.Abs(*q.Availability-.6) > .0001 || q.Score == nil || !q.Partial {
		t.Fatalf("quality must reflect availability and partial inputs: %+v", q)
	}
	wantLatency := 100 * (math.Log(300) - math.Log(50)) / (math.Log(300) - math.Log(30))
	if q.LatencyScore == nil || math.Abs(*q.LatencyScore-wantLatency) > .02 {
		t.Fatalf("latency score: got %v want %.4f", q.LatencyScore, wantLatency)
	}
}

func TestQualityIndependentDoesNotEstimateLatencyAcrossCells(t *testing.T) {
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
	start := time.Now().UTC().Add(-24 * time.Hour).UnixMilli()
	probe := map[string]any{"kind": "probe", "elapsedMs": int64(20000), "data": map[string]any{"target": "nuc", "success": true, "cancelled": false, "underLoad": false, "phase": "idle", "phaseAtEnd": "idle", "attemptStartElapsedMs": int64(19950), "attemptEndElapsedMs": int64(20000), "durationMs": 50}}
	archive := qualityMovedFixture(t, qualityFixture(t, "d0000000-0000-4000-8000-000000000002", start, 100, 0, probe))
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", token, archive, authDevice(testDeviceOne)), 201)
	deadline := time.Now().Add(15 * time.Second)
	for {
		var count int
		if err := db.QueryRow("SELECT count(*) FROM map_projections WHERE account_id=?", account.ID).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("index timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	path := fmt.Sprintf("/api/v1/map?quality=1&resolution=16&bbox=6.599,46.8045,6.601,46.8055&deviceId=%s", testDeviceOne)
	r := serviceRequest(s, "GET", path, "", token, nil)
	requireStatus(t, r, 200)
	var v struct {
		Cells []struct {
			Quality struct{ LatencyScore, IdleLatencyMs *float64 }
		}
	}
	if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Cells) == 0 {
		t.Fatal("expected destination cell")
	}
	for _, cell := range v.Cells {
		if cell.Quality.LatencyScore != nil || cell.Quality.IdleLatencyMs != nil {
			t.Fatalf("latency from another cell must never be estimated: %+v", cell.Quality)
		}
	}
}

func TestQualityIndependentWeightedFormulaAndMissingValues(t *testing.T) {
	download, upload, latency, count := 50.0, 10.0, 30.0, 1
	q := scoreQualityDevice(.6, &download, &upload, &latency, &count, 3600000, false)
	want := .6 * (50.0 + 30.0 + 20.0*(6.0/7.0))
	if q.Score == nil || math.Abs(*q.Score-want) > 1e-9 || q.Partial {
		t.Fatalf("weighted score: got %+v want %.6f", q, want)
	}
	partial := scoreQualityDevice(.6, nil, nil, &latency, nil, 10000, false)
	if partial.Score == nil || math.Abs(*partial.Score-60) > 1e-9 || !partial.Partial {
		t.Fatalf("partial weights must renormalize: %+v", partial)
	}
	availabilityOnly := scoreQualityDevice(.6, nil, nil, nil, nil, 10000, false)
	if availabilityOnly.Score == nil || math.Abs(*availabilityOnly.Score-60) > 1e-9 || !availabilityOnly.AvailabilityOnly || !availabilityOnly.Partial {
		t.Fatalf("availability-only score: %+v", availabilityOnly)
	}
	cut := scoreQualityDevice(0, &download, &upload, &latency, &count, 3600000, false)
	if cut.Score == nil || *cut.Score != 0 {
		t.Fatalf("fully offline score must be zero: %+v", cut)
	}
}
