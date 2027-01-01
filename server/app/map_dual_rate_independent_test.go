package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"
)

type dualRateResponse struct {
	Cells []struct {
		ID                         string
		Rate, MeanTripRate         *float64
		ObservedMs, OutageMs       int64
		Accounts                   int
		Historical                 bool
		WindowStartMs, WindowEndMs *int64
	}
}

func rateNear(v *float64, want float64) bool { return v != nil && math.Abs(*v-want) < 1e-9 }

func TestIndependentTripAndDurationRates(t *testing.T) {
	for _, tc := range []struct {
		name  string
		trips [][2]int
		mean  float64
	}{{"one-trip", [][2]int{{100, 10}}, .1}, {"two-trips", [][2]int{{10, 10}, {90, 0}}, .5}} {
		t.Run(tc.name, func(t *testing.T) {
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
			var admin string
			if err := db.QueryRow("SELECT id FROM accounts WHERE username='alice'").Scan(&admin); err != nil {
				t.Fatal(err)
			}
			s := newService(db, config{communityAdminAccountID: admin}, dir, true)
			defer s.stopMapIndex()
			aliceAccount, alice := testLogin(t, s, "alice")
			bobAccount, bob := testLogin(t, s, "bob")
			started := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour).UnixMilli()
			for i, trip := range tc.trips {
				id := fmt.Sprintf("a1060000-0000-4000-8000-%012d", i+1)
				requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", alice, mapFixture(t, id, "A", "22801", trip[0], trip[1], started+int64(i)*200000), authDevice(testDeviceOne)), http.StatusCreated)
			}
			// A second telephone owned by Alice must not satisfy a two-account threshold.
			requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", alice, mapFixture(t, "a1060000-0000-4000-8000-000000000010", "A2", "22802", 1, 0, started), authDevice(testDeviceTwo)), 201)
			requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", alice, mapFixture(t, "a1060000-0000-4000-8000-000000000013", "unassigned-A", "22801", 30, 30, started), authDevice("")), 201)
			requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", bob, mapFixture(t, "a1060000-0000-4000-8000-000000000011", "B", "22801", 3600, 0, started), authDevice(testDeviceOne)), 201)
			requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", bob, mapFixture(t, "a1060000-0000-4000-8000-000000000012", "unassigned", "22801", 30, 30, started), authDevice("")), 201)
			for _, account := range []string{aliceAccount.ID, bobAccount.ID} {
				deadline := time.Now().Add(20 * time.Second)
				for {
					var n int
					if err := db.QueryRow(`SELECT count(*) FROM trips t LEFT JOIN map_projections p ON p.account_id=t.account_id AND p.uuid=t.uuid WHERE t.account_id=? AND p.uuid IS NULL`, account).Scan(&n); err != nil {
						t.Fatal(err)
					}
					if n == 0 {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("index timeout")
					}
					time.Sleep(20 * time.Millisecond)
				}
			}
			get := func(path, token string) dualRateResponse {
				t.Helper()
				r := serviceRequest(s, "GET", path, "", token, nil)
				requireStatus(t, r, 200)
				if strings.Contains(path, "/community/") && (strings.Contains(r.Body.String(), testDeviceOne) || strings.Contains(r.Body.String(), "a1060000-")) {
					t.Fatal("community result reveals individual identifier")
				}
				var v dualRateResponse
				if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
					t.Fatal(err)
				}
				return v
			}
			personal := "/api/v1/map?resolution=12&bbox=6.59,46.79,6.67,46.81&deviceId=" + testDeviceOne + "&operator=22801"
			own := get(personal, alice)
			if len(own.Cells) != 1 || !rateNear(own.Cells[0].Rate, .1) || !rateNear(own.Cells[0].MeanTripRate, tc.mean) {
				t.Fatalf("personal rate: %+v", own.Cells)
			}
			allOwn := get("/api/v1/map?resolution=12&bbox=6.59,46.79,6.67,46.81", alice)
			if len(allOwn.Cells) != 1 || allOwn.Cells[0].ObservedMs != 131000 || allOwn.Cells[0].OutageMs != 40000 || !rateNear(allOwn.Cells[0].Rate, .05) || !rateNear(allOwn.Cells[0].MeanTripRate, tc.mean/2) {
				t.Fatalf("unassigned personal duration/rate: %+v", allOwn.Cells)
			}
			detail := serviceRequest(s, "GET", "/api/v1/map/cell?cell="+own.Cells[0].ID+"&deviceId="+testDeviceOne+"&operator=22801", "", alice, nil)
			requireStatus(t, detail, 200)
			var d struct {
				Cell    struct{ Rate, MeanTripRate *float64 }
				Devices []struct{ Rate, MeanTripRate *float64 }
			}
			if err := json.Unmarshal(detail.Body.Bytes(), &d); err != nil {
				t.Fatal(err)
			}
			if !rateNear(d.Cell.Rate, .1) || !rateNear(d.Cell.MeanTripRate, tc.mean) || len(d.Devices) != 1 || !rateNear(d.Devices[0].Rate, .1) || !rateNear(d.Devices[0].MeanTripRate, tc.mean) {
				t.Fatalf("cell/device: %+v", d)
			}
			for _, token := range []string{alice, bob} {
				requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"enabled":true}`), browserSession(token)), 200)
			}
			requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/thresholds", "application/json", "", []byte(`{"unfiltered":2,"operator":2,"period":2,"operatorPeriod":2}`), browserSession(alice)), 200)
			query := "/api/v1/community/map?resolution=12&bbox=6.59,46.79,6.67,46.81&operator=22801"
			got := get(query, alice)
			if len(got.Cells) != 1 || got.Cells[0].Accounts != 2 || !rateNear(got.Cells[0].Rate, .05) || !rateNear(got.Cells[0].MeanTripRate, tc.mean/2) {
				t.Fatalf("community equal-weight or unassigned leak: %+v", got.Cells)
			}
			requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"enabled":false}`), browserSession(bob)), 200)
			if left := get("/api/v1/community/map?resolution=12&bbox=6.59,46.79,6.67,46.81", alice); len(left.Cells) != 0 {
				t.Fatalf("two devices in one account satisfy threshold: %+v", left.Cells)
			}
		})
	}
}

func TestIndependentCommunityNinetyDayWindowsAndThreshold(t *testing.T) {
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
	var admin string
	if err := db.QueryRow("SELECT id FROM accounts WHERE username='alice'").Scan(&admin); err != nil {
		t.Fatal(err)
	}
	s := newService(db, config{communityAdminAccountID: admin}, dir, true)
	defer s.stopMapIndex()
	aa, alice := testLogin(t, s, "alice")
	bb, bob := testLogin(t, s, "bob")
	end := time.Now().UTC().Truncate(24 * time.Hour).Add(24 * time.Hour).UnixMilli()
	day := int64(24 * time.Hour / time.Millisecond)
	fixtures := []struct {
		token, id, lat, operator string
		at                       int64
		seconds, down            int
	}{
		{alice, "a1061000-0000-4000-8000-000000000001", "46.8", "22801", end - day, 10, 1}, {bob, "a1061000-0000-4000-8000-000000000002", "46.8", "22801", end - day, 10, 2},
		{alice, "a1061000-0000-4000-8000-000000000003", "46.4", "22801", end - 95*day, 10, 3}, {bob, "a1061000-0000-4000-8000-000000000004", "46.4", "22801", end - 95*day, 10, 4},
		{alice, "a1061000-0000-4000-8000-000000000005", "46.0", "22801", end - 370*day, 10, 5}, {bob, "a1061000-0000-4000-8000-000000000006", "46.0", "22801", end - 370*day, 10, 6},
		// First nonempty old window has only one contributor; an older publishable window cannot be used instead.
		{alice, "a1061000-0000-4000-8000-000000000007", "45.7", "22801", end - 95*day, 10, 1},
		{alice, "a1061000-0000-4000-8000-000000000008", "45.7", "22801", end - 185*day, 10, 1}, {bob, "a1061000-0000-4000-8000-000000000009", "45.7", "22801", end - 185*day, 10, 1},
		// The 90-day UTC boundary bisects this observation; no duration may leak between windows.
		{alice, "a1061000-0000-4000-8000-000000000010", "45.4", "22802", end - 90*day - 5000, 10, 10}, {bob, "a1061000-0000-4000-8000-000000000011", "45.4", "22802", end - 90*day - 5000, 10, 10},
		{alice, "a1061000-0000-4000-8000-000000000012", "45.1", "22801", end - day, 10, 1},
		{alice, "a1061000-0000-4000-8000-000000000013", "45.1", "22801", end - 95*day, 10, 1},
		{bob, "a1061000-0000-4000-8000-000000000014", "45.1", "22801", end - 95*day, 10, 1},
	}
	for _, f := range fixtures {
		archive := communityFixture(t, f.id, "synthetic", f.operator, f.seconds, f.down, f.at, f.lat)
		requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", f.token, archive, authDevice(testDeviceOne)), 201)
	}
	for _, id := range []string{aa.ID, bb.ID} {
		deadline := time.Now().Add(20 * time.Second)
		for {
			var n int
			if err := db.QueryRow(`SELECT count(*) FROM trips t LEFT JOIN map_projections p ON p.account_id=t.account_id AND p.uuid=t.uuid WHERE t.account_id=? AND p.uuid IS NULL`, id).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("index timeout")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	for _, token := range []string{alice, bob} {
		requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"enabled":true}`), browserSession(token)), 200)
	}
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/thresholds", "application/json", "", []byte(`{"unfiltered":2,"operator":2,"period":2,"operatorPeriod":2}`), browserSession(alice)), 200)
	get := func(lat float64, operator, period string) dualRateResponse {
		t.Helper()
		path := fmt.Sprintf("/api/v1/community/map?resolution=12&bbox=6.59,%.3f,6.67,%.3f%s%s", lat-.01, lat+.01, operator, period)
		r := serviceRequest(s, "GET", path, "", alice, nil)
		requireStatus(t, r, 200)
		var result dualRateResponse
		if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	for _, c := range []struct {
		lat        float64
		offset     int64
		historical bool
	}{{46.8, 90, false}, {46.4, 180, true}, {46.0, 450, true}} {
		r := get(c.lat, "&operator=22801", "")
		if len(r.Cells) != 1 {
			t.Fatalf("latitude %.1f: %+v", c.lat, r.Cells)
		}
		cell := r.Cells[0]
		if cell.WindowStartMs == nil || cell.WindowEndMs == nil || *cell.WindowStartMs != end-c.offset*day || *cell.WindowEndMs != end-(c.offset-90)*day || cell.Historical != c.historical {
			t.Fatalf("window %.1f: %+v", c.lat, cell)
		}
	}
	if r := get(45.7, "&operator=22801", ""); len(r.Cells) != 0 {
		t.Fatalf("must not fall back past first nonempty below-threshold window: %+v", r.Cells)
	}
	if r := get(45.1, "&operator=22801", ""); len(r.Cells) != 0 {
		t.Fatalf("recent below threshold leaked older publishable window: %+v", r.Cells)
	}
	if r := get(46.4, "&operator=22802", ""); len(r.Cells) != 0 {
		t.Fatalf("operator filter leaked: %+v", r.Cells)
	}
	if r := get(46.4, "&operator=22801", fmt.Sprintf("&fromMs=%d&toMs=%d", end-90*day, end)); len(r.Cells) != 0 {
		t.Fatalf("explicit recent period leaked old data: %+v", r.Cells)
	}
	if r := get(45.4, "&operator=22802", ""); len(r.Cells) != 1 || r.Cells[0].ObservedMs != 10000 || r.Cells[0].OutageMs != 10000 {
		t.Fatalf("boundary clipping: %+v", r.Cells)
	}
	compare := fmt.Sprintf("/api/v1/compare/map?resolution=12&bbox=6.59,46.39,6.67,46.41&deviceId=%s&mode=personal", testDeviceOne)
	r := serviceRequest(s, "GET", compare, "", alice, nil)
	requireStatus(t, r, 200)
	var c struct{ Cells []json.RawMessage }
	if err := json.Unmarshal(r.Body.Bytes(), &c); err != nil {
		t.Fatal(err)
	}
	if len(c.Cells) != 0 {
		t.Fatalf("comparison must not include historical fallback: %d cells", len(c.Cells))
	}
}

func TestIndependentReturnToCellCountsOneTrip(t *testing.T) {
	cell := mapCellTotals{devices: make(map[string]*mapDeviceTotals)}
	cell.addPiece(mapTripFragment{uuid: "synthetic-A", deviceID: testDeviceOne, mapFragment: mapFragment{outage: true}}, 10000)
	// A separate fragment outside this cell is not added here; the same trip returns.
	cell.addPiece(mapTripFragment{uuid: "synthetic-A", deviceID: testDeviceOne, mapFragment: mapFragment{outage: false}}, 90000)
	summary, devices := cell.summarize(mapCellID{12, 2123, 1440})
	if summary.Trips != 1 || !rateNear(summary.Rate, .1) || !rateNear(summary.MeanTripRate, .1) || len(devices) != 1 || devices[0].Trips != 1 {
		t.Fatalf("same trip revisiting cell: %+v %+v", summary, devices)
	}
}
