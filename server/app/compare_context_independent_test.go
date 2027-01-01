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

func TestCompareContextIndependentFiftyMinutesAndPrivacy(t *testing.T) {
	dir := t.TempDir()
	db, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, name := range []string{"alice", "bob", "carol"} {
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
	a, alice := testLogin(t, s, "alice")
	b, bob := testLogin(t, s, "bob")
	c, carol := testLogin(t, s, "carol")
	start := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour).UnixMilli()
	const hour = int64(time.Hour / time.Millisecond)
	fixtures := []struct {
		token, device, uuid, model string
		seconds, down              int
		offset                     int64
	}{
		{alice, testDeviceOne, "a1040000-0000-4000-8000-000000000001", "target", 1800, 180, 0},
		{alice, testDeviceOne, "a1040000-0000-4000-8000-000000000002", "target", 600, 120, 4 * hour},
		{alice, testDeviceOne, "a1040000-0000-4000-8000-000000000003", "target", 600, 0, 8 * hour},
		{alice, testDeviceTwo, "a1040000-0000-4000-8000-000000000004", "own-reference-must-exclude", 1800, 1800, 0},
		{bob, testDeviceOne, "a1040000-0000-4000-8000-000000000005", "target", 1800, 0, 0},
		{bob, testDeviceTwo, "a1040000-0000-4000-8000-000000000006", "other", 1800, 72, 0},
		{bob, testDeviceOne, "a1040000-0000-4000-8000-000000000007", "target", 600, 120, 4 * hour},
		{bob, testDeviceTwo, "a1040000-0000-4000-8000-000000000008", "other", 600, 120, 4 * hour},
		{carol, testDeviceOne, "a1040000-0000-4000-8000-000000000009", "target", 1800, 36, 0},
		{carol, testDeviceOne, "a1040000-0000-4000-8000-000000000010", "target", 600, 120, 4 * hour},
	}
	for _, f := range fixtures {
		archive := communityFixture(t, f.uuid, f.model, "22801", f.seconds, f.down, start+f.offset, "46.8")
		requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", f.token, archive, authDevice(f.device)), http.StatusCreated)
	}
	for _, id := range []string{a.ID, b.ID, c.ID} {
		deadline := time.Now().Add(20 * time.Second)
		for {
			var missing int
			if err := db.QueryRow(`SELECT count(*) FROM trips t LEFT JOIN map_projections p ON p.account_id=t.account_id AND p.uuid=t.uuid WHERE t.account_id=? AND p.uuid IS NULL`, id).Scan(&missing); err != nil {
				t.Fatal(err)
			}
			if missing == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("synthetic indexing timeout")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	for _, token := range []string{alice, bob, carol} {
		requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"enabled":true}`), browserSession(token)), 200)
	}
	path := fmt.Sprintf("/api/v1/compare/map?resolution=12&bbox=6.5,46.75,6.7,46.85&deviceId=%s&mode=community", testDeviceOne)
	read := func() struct {
		ObservedMs, OutageMs, ComparableMs, WithoutMatchingContextMs int64
		ExpectedOutageMs, ExcessOutageMs, PerformancePercentile      *float64
	} {
		t.Helper()
		r := serviceRequest(s, "GET", path, "", alice, nil)
		requireStatus(t, r, 200)
		for _, forbidden := range []string{b.ID, c.ID, "own-reference-must-exclude", fixtures[4].uuid, fixtures[8].uuid} {
			if strings.Contains(r.Body.String(), forbidden) {
				t.Fatal("private reference detail leaked")
			}
		}
		var result struct {
			Summary struct {
				ObservedMs, OutageMs, ComparableMs, WithoutMatchingContextMs int64
				ExpectedOutageMs, ExcessOutageMs, PerformancePercentile      *float64
			}
		}
		if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result.Summary
	}
	result := read()
	if result.ObservedMs != 3_000_000 || result.OutageMs != 300_000 || result.ComparableMs != 2_400_000 || result.WithoutMatchingContextMs != 600_000 {
		t.Fatalf("observed, lost or unmatched durations: %+v", result)
	}
	for _, item := range []struct {
		name string
		got  *float64
		want float64
	}{
		{"expected", result.ExpectedOutageMs, 156_000}, {"excess", result.ExcessOutageMs, 144_000}, {"percentile", result.PerformancePercentile, 12.5},
	} {
		if item.got == nil || math.Abs(*item.got-item.want) > .03 {
			t.Fatalf("%s: got %v want %.3f", item.name, item.got, item.want)
		}
	}
	thresholds := []byte(`{"unfiltered":3,"operator":3,"period":3,"operatorPeriod":3}`)
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/thresholds", "application/json", "", thresholds, browserSession(alice)), 200)
	below := read()
	if below.ComparableMs != 0 || below.ExpectedOutageMs != nil || below.PerformancePercentile != nil {
		t.Fatalf("two external accounts must not meet a three-account threshold: %+v", below)
	}
}

func TestCompareContextIndependentUTCAndCorridors(t *testing.T) {
	day := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour).UnixMilli()
	coarse := mapCellID{12, 2100, 1450}
	box := coarse.box()
	point := func(x, y float64) mapPoint {
		return mapPoint{box.minX + (box.maxX-box.minX)*x, box.minY + (box.maxY-box.minY)*y}
	}
	fragment := comparisonObservation{operator: "22801", mapFragment: mapFragment{
		a: point(.3, .15), b: point(.7, .15), start: float64(day + 10000), end: float64(day + 70000),
	}}
	fragment.motion = hypothesisContextFor(fragment).motion
	contexts := func(f comparisonObservation, zoom int) []hypothesisContext {
		var result []hypothesisContext
		comparisonPortions(f, zoom, func(_ mapCellID, _ comparisonObservation, c hypothesisContext) { result = append(result, c) })
		return result
	}
	first := contexts(fragment, coarse.z)
	parallel := fragment
	parallel.a, parallel.b = point(.3, .85), point(.7, .85)
	parallel.motion = hypothesisContextFor(parallel).motion
	second := contexts(parallel, coarse.z)
	if len(first) != 1 || len(second) != 1 || first[0].motion != second[0].motion || first[0].corridor == second[0].corridor {
		t.Fatalf("parallel tracks in separate coarse corridors: %+v / %+v", first, second)
	}
	reverse := fragment
	reverse.a, reverse.b = reverse.b, reverse.a
	reverse.motion = hypothesisContextFor(reverse).motion
	back := contexts(reverse, coarse.z)
	if len(back) != 1 || back[0].motion == first[0].motion {
		t.Fatalf("opposite direction must not match: %+v / %+v", first, back)
	}
	fine := mapCellID{18, 134400, 92800}
	box = fine.box()
	fineOne := fragment
	fineOne.a, fineOne.b = point(.3, .3), point(.7, .3)
	fineOne.motion = hypothesisContextFor(fineOne).motion
	fineTwo := fineOne
	fineTwo.a, fineTwo.b = point(.3, .7), point(.7, .7)
	fineTwo.motion = hypothesisContextFor(fineTwo).motion
	fa, fb := contexts(fineOne, fine.z), contexts(fineTwo, fine.z)
	if len(fa) != 1 || len(fb) != 1 || fa[0].corridor != fb[0].corridor || fa[0].motion != fb[0].motion {
		t.Fatalf("fine cell should not be split into undersized bands: %+v / %+v", fa, fb)
	}
	border := comparisonObservation{operator: "22801", mapFragment: mapFragment{
		a: point(.5, .5), b: point(.5, .5), start: float64(day + 4*int64(time.Hour/time.Millisecond) - 5000), end: float64(day + 4*int64(time.Hour/time.Millisecond) + 5000),
	}}
	var slots []int
	var spans []float64
	comparisonPortions(border, fine.z, func(_ mapCellID, piece comparisonObservation, context hypothesisContext) {
		slots = append(slots, context.slot)
		spans = append(spans, piece.end-piece.start)
	})
	if len(slots) != 2 || slots[0] != 0 || slots[1] != 1 || spans[0] != 5000 || spans[1] != 5000 {
		t.Fatalf("four-hour UTC boundary should divide the passage evenly: slots=%v spans=%v", slots, spans)
	}
}
