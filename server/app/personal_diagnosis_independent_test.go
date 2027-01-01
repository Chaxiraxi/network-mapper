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
	"strings"
	"testing"
	"time"
)

// Samples describe only synthetic positions and connectivity. The transition
// lands exactly on a z12 cell boundary at 60 seconds.
func personalDiagnosisArchive(t *testing.T, id string, start int64, seconds int, crossing bool, outages [][2]int) []byte {
	t.Helper()
	src := mapFixture(t, id, "synthetic", "22801", seconds, 0, start)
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
			rows, err := csv.NewReader(bytes.NewReader(body)).ReadAll()
			if err != nil {
				t.Fatal(err)
			}
			for i, row := range rows[1:] {
				var v map[string]any
				if err := json.Unmarshal([]byte(row[4]), &v); err != nil {
					t.Fatal(err)
				}
				if i == 20 {
					v["signalDbm"] = -90
					v["signalAgeMs"] = 3000
				}
				if i == 21 {
					v["signalDbm"] = -30
					v["signalAgeMs"] = 3001
				}
				if crossing && i == 110 {
					v["signalDbm"] = -100
					v["signalAgeMs"] = 0
				}
				for _, span := range outages {
					if i >= span[0] && i < span[1] {
						v["status"] = "outage"
					}
				}
				if crossing {
					if i == 60 {
						v["longitude"] = 6.6796875
					}
					if i > 60 {
						v["longitude"] = 6.68
					}
				}
				b, err := json.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				row[4] = string(b)
			}
			var buf bytes.Buffer
			w := csv.NewWriter(&buf)
			if err := w.WriteAll(rows); err != nil {
				t.Fatal(err)
			}
			body = buf.Bytes()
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

func TestPersonalDiagnosisIndependentTwoCells(t *testing.T) {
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
	defer s.stopMapIndex()
	account, token := testLogin(t, s, "alice")
	_, bob := testLogin(t, s, "bob")
	start := time.Now().UTC().Truncate(24 * time.Hour).Add(-4 * 24 * time.Hour).UnixMilli()
	fixtures := []struct {
		id       string
		seconds  int
		crossing bool
		outages  [][2]int
	}{
		{"a1050000-0000-4000-8000-000000000001", 180, true, [][2]int{{50, 100}, {150, 180}}},
		{"a1050000-0000-4000-8000-000000000002", 120, false, [][2]int{{60, 80}}},
		{"a1050000-0000-4000-8000-000000000003", 60, false, nil},
	}
	for i, f := range fixtures {
		a := personalDiagnosisArchive(t, f.id, start+int64(i)*86400000, f.seconds, f.crossing, f.outages)
		requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", token, a, authDevice(testDeviceOne)), http.StatusCreated)
	}
	// A different account's outage must not affect this private diagnosis.
	foreign := personalDiagnosisArchive(t, "a1050000-0000-4000-8000-000000000004", start, 60, false, [][2]int{{0, 60}})
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", bob, foreign, authDevice(testDeviceOne)), http.StatusCreated)
	deadline := time.Now().Add(20 * time.Second)
	for {
		var n int
		if err := db.QueryRow("SELECT count(*) FROM map_projections WHERE account_id=?", account.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("index timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Inject pre-indexed measurements with known values: this isolates the
	// score aggregation from the separate archive measurement parser tests.
	for _, sample := range []struct {
		offset    int64
		longitude float64
	}{{20000, 6.6}, {110000, 6.68}} {
		point := mercator(46.8, sample.longitude)
		for _, measure := range []struct {
			kind  string
			value float64
		}{{qualityDownload, 50}, {qualityUpload, 10}, {qualityLatency, 30}} {
			_, err := db.Exec(`INSERT INTO map_quality_samples(account_id,uuid,device_id,operator_id,start_ms,end_ms,min_x,min_y,max_x,max_y,kind,value) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, account.ID, fixtures[0].id, testDeviceOne, "22801", start+sample.offset, start+sample.offset+1000, point.x, point.y, point.x, point.y, measure.kind, measure.value)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	path := fmt.Sprintf("/api/v1/compare/map?resolution=12&bbox=6.59,46.79,6.70,46.81&deviceId=%s&mode=personal", testDeviceOne)
	r := serviceRequest(s, "GET", path, "", token, nil)
	requireStatus(t, r, 200)
	var result struct {
		Summary struct {
			ObservedMs, OutageMs  int64
			PerformancePercentile *float64
			Quality               struct{ Score *float64 }
			DiagnosticDetails     struct {
				OutageCount, Trips, AffectedTrips, ConfirmedRecoveries int
				OutagesPerHour, MedianOutageMs, P95OutageMs, SignalDbm *float64
			}
		}
		Cells []struct {
			ObservedMs, OutageMs int64
			Quality              struct{ Score *float64 }
			DiagnosticDetails    struct {
				OutageCount, Trips, AffectedTrips, ConfirmedRecoveries int
				OutagesPerHour, MedianOutageMs, P95OutageMs, SignalDbm *float64
			}
		}
	}
	if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	near := func(got *float64, want float64) bool { return got != nil && math.Abs(*got-want) < 0.01 }
	if !near(result.Summary.Quality.Score, 60.185185) {
		t.Fatalf("summary quality=%v want 60.185185", result.Summary.Quality.Score)
	}
	d := result.Summary.DiagnosticDetails
	if !near(d.SignalDbm, -90) {
		t.Fatalf("summary signal=%v", d.SignalDbm)
	}
	if result.Summary.ObservedMs != 360000 || result.Summary.OutageMs != 100000 || d.Trips != 3 || d.AffectedTrips != 2 || d.OutageCount != 3 || d.ConfirmedRecoveries != 2 || !near(d.OutagesPerHour, 30) || !near(d.MedianOutageMs, 30000) || !near(d.P95OutageMs, 50000) {
		t.Fatalf("summary incorrect: %+v", result.Summary)
	}
	if result.Summary.PerformancePercentile != nil {
		t.Fatal("private comparison without reference must not invent a percentile")
	}
	filtered := serviceRequest(s, "GET", fmt.Sprintf("%s&fromMs=%d&toMs=%d", path, start+86400000, start+2*86400000), "", token, nil)
	requireStatus(t, filtered, 200)
	var subset struct {
		Summary struct {
			ObservedMs, OutageMs int64
			DiagnosticDetails    struct{ Trips, OutageCount int }
		}
	}
	if err := json.Unmarshal(filtered.Body.Bytes(), &subset); err != nil {
		t.Fatal(err)
	}
	if subset.Summary.ObservedMs != 120000 || subset.Summary.OutageMs != 20000 || subset.Summary.DiagnosticDetails.Trips != 1 || subset.Summary.DiagnosticDetails.OutageCount != 1 {
		t.Fatalf("filter mismatch: %+v", subset.Summary)
	}
	if len(result.Cells) != 2 {
		t.Fatalf("want two cells, got %d", len(result.Cells))
	}
	for _, c := range result.Cells {
		d := c.DiagnosticDetails
		switch c.ObservedMs {
		case 240000:
			if !near(d.SignalDbm, -90) {
				t.Fatalf("cell 1 signal=%v", d.SignalDbm)
			}
			if !near(c.Quality.Score, 72.916667) {
				t.Fatalf("cell 1 quality=%v", c.Quality.Score)
			}
			if c.OutageMs != 30000 || d.OutageCount != 2 || d.ConfirmedRecoveries != 1 || !near(d.MedianOutageMs, 15000) || !near(d.P95OutageMs, 20000) {
				t.Fatalf("cell 1 incorrect: %+v", c)
			}
		case 120000:
			if !near(d.SignalDbm, -100) {
				t.Fatalf("cell 2 signal=%v", d.SignalDbm)
			}
			if !near(c.Quality.Score, 34.090909) {
				t.Fatalf("cell 2 quality=%v", c.Quality.Score)
			}
			if c.OutageMs != 70000 || d.OutageCount != 2 || d.ConfirmedRecoveries != 1 || !near(d.MedianOutageMs, 35000) || !near(d.P95OutageMs, 40000) {
				t.Fatalf("cell 2 incorrect: %+v", c)
			}
		default:
			t.Fatalf("unexpected cell: %+v", c)
		}
	}
}

func TestIndependentLatencySamplesEqualWeightAndThroughputByDuration(t *testing.T) {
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
	defer s.stopMapIndex()
	account, token := testLogin(t, s, "alice")
	start := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour).UnixMilli()
	id := "a1050000-0000-4000-8000-000000000005"
	archive := personalDiagnosisArchive(t, id, start, 120, false, nil)
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", token, archive, authDevice(testDeviceOne)), 201)
	deadline := time.Now().Add(20 * time.Second)
	for {
		var n int
		if err := db.QueryRow("SELECT count(*) FROM map_projections WHERE account_id=?", account.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("index timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	point := mercator(46.8, 6.6)
	for _, sample := range []struct {
		kind             string
		value            float64
		offset, duration int64
	}{{qualityLatency, 30, 10000, 30}, {qualityLatency, 270, 20000, 270}, {qualityDownload, 10, 30000, 1000}, {qualityDownload, 50, 40000, 3000}} {
		_, err := db.Exec(`INSERT INTO map_quality_samples(account_id,uuid,device_id,operator_id,start_ms,end_ms,min_x,min_y,max_x,max_y,kind,value) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, account.ID, id, testDeviceOne, "22801", start+sample.offset, start+sample.offset+sample.duration, point.x, point.y, point.x, point.y, sample.kind, sample.value)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{fmt.Sprintf("/api/v1/map?quality=1&resolution=12&bbox=6.59,46.79,6.67,46.81&deviceId=%s", testDeviceOne), fmt.Sprintf("/api/v1/compare/map?resolution=12&bbox=6.59,46.79,6.67,46.81&deviceId=%s&mode=personal", testDeviceOne)} {
		r := serviceRequest(s, "GET", path, "", token, nil)
		requireStatus(t, r, 200)
		var result struct {
			Cells []struct {
				Quality           struct{ IdleLatencyMs, DownloadMbps *float64 }
				DiagnosticDetails struct{ IdleLatencyMs *float64 }
			}
		}
		if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if len(result.Cells) != 1 {
			t.Fatalf("%s got %d cells", path, len(result.Cells))
		}
		q := result.Cells[0].Quality
		if q.IdleLatencyMs == nil || math.Abs(*q.IdleLatencyMs-150) > .01 {
			t.Fatalf("%s mean latency=%v want 150", path, q.IdleLatencyMs)
		}
		if q.DownloadMbps == nil || math.Abs(*q.DownloadMbps-40) > .01 {
			t.Fatalf("%s duration-weighted download=%v want 40", path, q.DownloadMbps)
		}
		if strings.Contains(path, "compare/map") {
			v := result.Cells[0].DiagnosticDetails.IdleLatencyMs
			if v == nil || math.Abs(*v-150) > .01 {
				t.Fatalf("comparison detail mean latency=%v", v)
			}
		}
	}
}
