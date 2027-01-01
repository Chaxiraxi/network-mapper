package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestIndependentMapPreferencesPersistenceAndIsolation(t *testing.T) {
	dir := t.TempDir()
	db, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"alice", "bob"} {
		if err := createAccount(t.Context(), db, name, "synthetic-password"); err != nil {
			t.Fatal(err)
		}
	}
	s := newService(db, config{}, dir, true)
	_, alice := testLogin(t, s, "alice")
	_, bob := testLogin(t, s, "bob")
	type prefs struct{ Indicator, MissingStyle string }
	read := func(token string) prefs {
		t.Helper()
		r := serviceRequest(s, "GET", "/api/v1/map/preferences", "", token, nil)
		requireStatus(t, r, 200)
		if !strings.Contains(r.Header().Get("Cache-Control"), "no-store") {
			t.Fatal("private preferences must not be cached")
		}
		var p prefs
		if err := json.Unmarshal(r.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	defaults := prefs{"cumulative", "gray"}
	if p := read(alice); p != defaults {
		t.Fatalf("defaults %+v", p)
	}
	path := "/api/v1/map/preferences"
	requireStatus(t, serviceRequest(s, "GET", path, "", "", nil), http.StatusUnauthorized)
	for _, body := range []string{`{}`, `{"indicator":"invalid","missingStyle":"gray"}`, `{"indicator":"quality","missingStyle":"invalid"}`, `{"indicator":"quality"}`, `{"indicator":null,"missingStyle":"gray"}`} {
		r := serviceRequest(s, "PUT", path, "application/json", alice, []byte(body))
		if r.Code < 400 || r.Code >= 500 {
			t.Fatalf("invalid preference %s status %d", body, r.Code)
		}
		if got := read(alice); got != defaults {
			t.Fatalf("invalid preference mutated state: %+v", got)
		}
	}
	for _, p := range []prefs{{"meanTripRate", "transparent"}, {"quality", "hatched"}} {
		body, _ := json.Marshal(p)
		requireStatus(t, serviceRequest(s, "PUT", path, "application/json", alice, body), 200)
		if got := read(alice); got != p {
			t.Fatalf("persist %+v want %+v", got, p)
		}
		if got := read(bob); got != defaults {
			t.Fatalf("cross-account preferences %+v", got)
		}
	}
	s.stopMapIndex()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s = newService(db, config{}, dir, true)
	defer s.stopMapIndex()
	_, alice = testLogin(t, s, "alice")
	_, bob = testLogin(t, s, "bob")
	if p := read(alice); p != (prefs{"quality", "hatched"}) {
		t.Fatalf("restart lost preferences %+v", p)
	}
	if p := read(bob); p != defaults {
		t.Fatalf("restart mixed accounts %+v", p)
	}
}

func TestIndependentPersonalMapMultipleDevices(t *testing.T) {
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
	account, alice := testLogin(t, s, "alice")
	_, bob := testLogin(t, s, "bob")
	start := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour).UnixMilli()
	ids := []string{"a1100000-0000-4000-8000-000000000001", "a1100000-0000-4000-8000-000000000002", "a1100000-0000-4000-8000-000000000003", "a1100000-0000-4000-8000-000000000004", "a1100000-0000-4000-8000-000000000005"}
	const deviceThree = "a1100000-0000-4000-8000-000000000099"
	const foreignDevice = "a1100000-0000-4000-8000-000000000098"
	for i, f := range []struct {
		token, device, operator string
		sec, down               int
	}{{alice, testDeviceOne, "22801", 10, 10}, {alice, testDeviceTwo, "22801", 90, 0}, {alice, deviceThree, "22802", 100, 90}, {alice, "", "22801", 30, 30}, {bob, foreignDevice, "22801", 50, 50}} {
		archive := mapFixture(t, ids[i], "synthetic", f.operator, f.sec, f.down, start+int64(i)*200000)
		requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", f.token, archive, authDevice(f.device)), 201)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM trips t LEFT JOIN map_projections p ON p.account_id=t.account_id AND p.uuid=t.uuid WHERE t.account_id=? AND p.uuid IS NULL`, account.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("synthetic index timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	path := "/api/v1/map?resolution=12&bbox=6.59,46.79,6.67,46.81&paths=1&quality=1"
	type cell struct {
		ID                   string
		ObservedMs, OutageMs int64
		Devices, Trips       int
		Rate, MeanTripRate   *float64
		Quality              *struct{ Score *float64 }
	}
	read := func(query string) struct {
		Cells  []cell
		Paths  []struct{ UUID string }
		Extent *[4]float64
	} {
		t.Helper()
		r := serviceRequest(s, "GET", path+query, "", alice, nil)
		requireStatus(t, r, 200)
		if strings.Contains(r.Body.String(), ids[4]) {
			t.Fatal("other account leaked")
		}
		var v struct {
			Cells  []cell
			Paths  []struct{ UUID string }
			Extent *[4]float64
		}
		if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	closeTo := func(v *float64, want float64) bool { return v != nil && math.Abs(*v-want) < 1e-9 }
	query := "&deviceId=" + url.QueryEscape(testDeviceOne) + "&deviceId=" + url.QueryEscape(testDeviceTwo)
	result := read(query)
	if len(result.Cells) != 1 || result.Cells[0].ObservedMs != 100000 || result.Cells[0].Devices != 2 || !closeTo(result.Cells[0].Rate, .5) || !closeTo(result.Cells[0].MeanTripRate, .5) || len(result.Paths) != 2 || result.Extent == nil {
		t.Fatalf("selected devices result %+v", result)
	}
	if result.Cells[0].Quality == nil || !closeTo(result.Cells[0].Quality.Score, 50) {
		t.Fatalf("equal-device quality: %+v", result.Cells[0].Quality)
	}
	result = read(query + "&deviceId=unknown")
	if len(result.Cells) != 1 || result.Cells[0].ObservedMs != 130000 || !closeTo(result.Cells[0].Rate, .5) || len(result.Paths) != 3 {
		t.Fatalf("unknown duration/rate result %+v", result)
	}
	result = read("&deviceId=unknown")
	if len(result.Cells) != 1 || result.Cells[0].Rate != nil || result.Cells[0].MeanTripRate != nil || result.Cells[0].ObservedMs != 30000 {
		t.Fatalf("unknown only %+v", result)
	}
	if result.Cells[0].Quality == nil || result.Cells[0].Quality.Score != nil {
		t.Fatalf("unassigned cannot create quality: %+v", result.Cells[0].Quality)
	}
	result = read("&deviceId=" + deviceThree)
	if len(result.Cells) != 1 || !closeTo(result.Cells[0].Rate, .9) || len(result.Paths) != 1 {
		t.Fatalf("third device %+v", result)
	}
	result = read("&deviceId=00000000-0000-4000-8000-000000000099")
	if len(result.Cells) != 0 || len(result.Paths) != 0 {
		t.Fatal("unknown device broadened query")
	}
	result = read(query + "&deviceId=" + foreignDevice)
	if len(result.Cells) != 1 || result.Cells[0].ObservedMs != 100000 || !closeTo(result.Cells[0].Rate, .5) || len(result.Paths) != 2 {
		t.Fatal("foreign device broadened mixed query")
	}
	result = read(query + "&operator=22802")
	if len(result.Cells) != 0 || len(result.Paths) != 0 {
		t.Fatal("operator filter broadened query")
	}
	cellID := read(query).Cells[0].ID
	detail := serviceRequest(s, "GET", fmt.Sprintf("/api/v1/map/cell?cell=%s%s", cellID, query), "", alice, nil)
	requireStatus(t, detail, 200)
	var data struct {
		Cell    cell
		Devices []struct{ ID string }
	}
	if err := json.Unmarshal(detail.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if len(data.Devices) != 2 || !closeTo(data.Cell.Rate, .5) {
		t.Fatalf("detail devices %+v", data)
	}
	for _, suffix := range []string{"&deviceId=", "&deviceId=invalid", strings.Repeat("&deviceId="+testDeviceOne, 17)} {
		r := serviceRequest(s, "GET", path+suffix, "", alice, nil)
		if r.Code != http.StatusBadRequest {
			t.Fatalf("invalid device selector status=%d", r.Code)
		}
	}
	compare := serviceRequest(s, "GET", fmt.Sprintf("/api/v1/compare/map?resolution=12&deviceId=%s&deviceId=%s&mode=personal", testDeviceOne, testDeviceTwo), "", alice, nil)
	if compare.Code != http.StatusBadRequest {
		t.Fatalf("comparison repeated device selector status=%d", compare.Code)
	}
}
