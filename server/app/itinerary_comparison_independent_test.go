package main

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Synthetic >500m route at one-second intervals, preserving a common shape.
func itineraryStatisticsFixture(t *testing.T, uuid string, started int64, seconds, outageSeconds int, reverse bool, unknown bool) []byte {
	t.Helper()
	source := itineraryFixture(t, uuid, started, "regular", reverse, seconds+1)
	z, err := zip.NewReader(bytes.NewReader(source), int64(len(source)))
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	writer := zip.NewWriter(&output)
	for _, entry := range z.File {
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
				i, err := strconv.Atoi(row[0])
				if err != nil {
					t.Fatal(err)
				}
				var d map[string]any
				if err := json.Unmarshal([]byte(row[4]), &d); err != nil {
					t.Fatal(err)
				}
				d["longitude"] = 6.6 + (d["longitude"].(float64)-6.6)*.2
				if unknown {
					d["status"] = "unknown"
				} else if i-1 < outageSeconds {
					d["status"] = "outage"
				} else {
					d["status"] = "online"
				}
				v, err := json.Marshal(d)
				if err != nil {
					t.Fatal(err)
				}
				row[4] = string(v)
			}
			var b bytes.Buffer
			w := csv.NewWriter(&b)
			if err := w.WriteAll(rows); err != nil {
				t.Fatal(err)
			}
			body = b.Bytes()
		}
		dst, err := writer.Create(entry.Name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := dst.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func TestItineraryComparisonIndependentRatesAndPrivacy(t *testing.T) {
	dir := t.TempDir()
	db, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, n := range []string{"alice", "bob"} {
		if err := createAccount(t.Context(), db, n, "synthetic-password"); err != nil {
			t.Fatal(err)
		}
	}
	s := newService(db, config{}, dir, true)
	defer s.stopMapIndex()
	a, alice := testLogin(t, s, "alice")
	_, bob := testLogin(t, s, "bob")
	today := time.Now().UTC().Truncate(24 * time.Hour)
	primaryDay := today.Add(-24 * time.Hour)
	referenceDay := today.Add(-72 * time.Hour)
	fixtures := []struct {
		uuid             string
		start            time.Time
		seconds, outage  int
		reverse, unknown bool
	}{
		{"a8200000-0000-4000-8000-000000000001", primaryDay.Add(4 * time.Hour), 10, 10, false, false},
		{"a8200000-0000-4000-8000-000000000002", primaryDay.Add(5 * time.Hour), 90, 0, false, false},
		{"a8200000-0000-4000-8000-000000000003", referenceDay.Add(4 * time.Hour), 20, 5, false, false},
		{"a8200000-0000-4000-8000-000000000004", primaryDay.Add(6 * time.Hour), 30, 0, true, true},
		{"a8200000-0000-4000-8000-000000000005", primaryDay.Add(7 * time.Hour), 20, 10, false, false},
		{"a8200000-0000-4000-8000-000000000006", referenceDay.Add(5 * time.Hour), 30, 15, false, false}}
	for i, f := range fixtures {
		device := testDeviceOne
		if i == 4 {
			device = testDeviceTwo
		}
		requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", alice, itineraryStatisticsFixture(t, f.uuid, f.start.UnixMilli(), f.seconds, f.outage, f.reverse, f.unknown), authDevice(device)), 201)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM trips t LEFT JOIN map_projections p ON p.account_id=t.account_id AND p.uuid=t.uuid WHERE t.account_id=? AND p.uuid IS NULL`, a.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("projection timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	l := serviceRequest(s, "GET", "/api/v1/itineraries", "", alice, nil)
	requireStatus(t, l, 200)
	var list struct {
		Groups []struct {
			ID    string
			Trips int
		}
	}
	if err := json.Unmarshal(l.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Groups) != 1 {
		t.Fatalf("expected one itinerary, got %+v", list.Groups)
	}
	groupID := list.Groups[0].ID
	query := fmt.Sprintf("/api/v1/itineraries/%s/comparison?deviceId=%s&fromMs=%d&toMs=%d&referenceFromMs=%d&referenceToMs=%d", groupID, testDeviceOne, primaryDay.UnixMilli(), today.UnixMilli(), referenceDay.UnixMilli(), referenceDay.Add(24*time.Hour).UnixMilli())
	type period struct {
		TripCount, Outages, AffectedTrips, ConfirmedRecoveries                    int
		ObservedMs, OutageMs, UnknownMs                                           int64
		CumulativeRate, MeanTripRate, OutagesPerHour, MedianOutageMs, P95OutageMs *float64
	}
	read := func(path string) struct{ Primary, Reference period } {
		t.Helper()
		r := serviceRequest(s, "GET", path, "", alice, nil)
		requireStatus(t, r, 200)
		var v struct{ Primary, Reference period }
		if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	v := read(query)
	closeTo := func(label string, p *float64, want float64) {
		t.Helper()
		if p == nil || math.Abs(*p-want) > .001 {
			t.Fatalf("%s = %v, want %v", label, p, want)
		}
	}
	if v.Primary.ObservedMs != 100000 || v.Primary.OutageMs != 10000 || v.Primary.UnknownMs != 30000 || v.Primary.Outages != 1 || v.Primary.AffectedTrips != 1 || v.Primary.ConfirmedRecoveries != 0 {
		t.Fatalf("primary metrics %+v", v.Primary)
	}
	closeTo("cumulative", v.Primary.CumulativeRate, .1)
	closeTo("mean trip", v.Primary.MeanTripRate, .5)
	closeTo("outages/hour", v.Primary.OutagesPerHour, 36)
	closeTo("median", v.Primary.MedianOutageMs, 10000)
	closeTo("p95", v.Primary.P95OutageMs, 10000)
	closeTo("reference cumulative", v.Reference.CumulativeRate, .4)
	closeTo("reference median", v.Reference.MedianOutageMs, 10000)
	closeTo("reference p95", v.Reference.P95OutageMs, 15000)
	if v.Reference.ConfirmedRecoveries != 2 {
		t.Fatalf("confirmed recovery %+v", v.Reference)
	}
	devicesQuery := fmt.Sprintf("/api/v1/itineraries/%s/comparison?deviceId=%s&referenceDeviceId=%s&fromMs=%d&toMs=%d&referenceFromMs=%d&referenceToMs=%d", groupID, testDeviceOne, testDeviceTwo, primaryDay.UnixMilli(), today.UnixMilli(), primaryDay.UnixMilli(), today.UnixMilli())
	devices := read(devicesQuery)
	closeTo("same-period primary device", devices.Primary.CumulativeRate, .1)
	closeTo("same-period reference device", devices.Reference.CumulativeRate, .5)
	reverse := read(query + "&direction=reverse")
	if reverse.Primary.ObservedMs != 0 || reverse.Primary.CumulativeRate != nil || reverse.Primary.MedianOutageMs != nil {
		t.Fatalf("unknown-only reverse must have no fabricated rate: %+v", reverse.Primary)
	}
	requireStatus(t, serviceRequest(s, "GET", query, "", bob, nil), 404)
}
