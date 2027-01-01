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

func TestCompareIndependentPersonalCommunityAndPrivacy(t *testing.T) {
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
	var adminID string
	if err := db.QueryRow("SELECT id FROM accounts WHERE username='alice'").Scan(&adminID); err != nil {
		t.Fatal(err)
	}
	s := newService(db, config{communityAdminAccountID: adminID}, dir, true)
	a, alice := testLogin(t, s, "alice")
	b, bob := testLogin(t, s, "bob")
	c, carol := testLogin(t, s, "carol")
	token, err := issueCredential(t.Context(), db, a, "personal", "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Add(-24 * time.Hour).UnixMilli()
	fixtures := []struct {
		token, device, uuid, model string
		seconds, down              int
	}{
		{alice, testDeviceOne, "c0000000-0000-4000-8000-000000000001", "private-target", 100, 40},
		{alice, testDeviceTwo, "c0000000-0000-4000-8000-000000000002", "private-reference", 10, 1},
		{bob, testDeviceOne, "c0000000-0000-4000-8000-000000000003", "private-target", 10, 1},
		{bob, testDeviceTwo, "c0000000-0000-4000-8000-000000000004", "secret-bob-two", 100, 90},
		{carol, testDeviceOne, "c0000000-0000-4000-8000-000000000005", "secret-carol", 10, 10},
	}
	for _, f := range fixtures {
		r := serviceRequest(s, "POST", "/api/v1/trips", "application/zip", f.token, communityFixture(t, f.uuid, f.model, "22801", f.seconds, f.down, start, "46.8"), authDevice(f.device))
		requireStatus(t, r, http.StatusCreated)
	}
	for _, f := range []struct {
		tok, uuid, operator, lat string
		started                  int64
	}{
		{alice, "c0000000-0000-4000-8000-000000000006", "22801", "46.2", start - int64(100*24*time.Hour/time.Millisecond)},
		{bob, "c0000000-0000-4000-8000-000000000007", "22801", "46.2", start - int64(100*24*time.Hour/time.Millisecond)},
		{alice, "c0000000-0000-4000-8000-000000000008", "", "46.3", start},
		{bob, "c0000000-0000-4000-8000-000000000009", "22802", "46.8", start},
		{alice, "c0000000-0000-4000-8000-000000000010", "22801", "46.4", start},
		{bob, "c0000000-0000-4000-8000-000000000011", "22801", "46.4", start},
	} {
		requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", f.tok, communityFixture(t, f.uuid, "synthetic", f.operator, 10, 5, f.started, f.lat), authDevice(testDeviceOne)), http.StatusCreated)
	}
	for _, f := range []struct {
		tok, uuid, lat string
		seconds, down  int
	}{
		{alice, "c0000000-0000-4000-8000-000000000012", "46.5", 10, 1},
		{bob, "c0000000-0000-4000-8000-000000000013", "46.5", 10, 9},
		{alice, "c0000000-0000-4000-8000-000000000014", "46.6", 100, 90},
		{bob, "c0000000-0000-4000-8000-000000000015", "46.6", 10, 1},
	} {
		requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", f.tok, communityFixture(t, f.uuid, "synthetic", "22801", f.seconds, f.down, start, f.lat), authDevice(testDeviceOne)), http.StatusCreated)
	}
	for _, id := range []string{a.ID, b.ID, c.ID} {
		deadline := time.Now().Add(15 * time.Second)
		for {
			var n int
			err := db.QueryRow(`SELECT count(*) FROM trips t LEFT JOIN map_projections p ON p.account_id=t.account_id AND p.uuid=t.uuid WHERE t.account_id=? AND p.uuid IS NULL`, id).Scan(&n)
			if err != nil {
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
	}
	base := fmt.Sprintf("/api/v1/compare/map?resolution=12&bbox=6.5,46.75,6.7,46.85&deviceId=%s", testDeviceOne)
	community := base + "&mode=community"
	private := base + "&mode=personal&referenceDeviceId=" + testDeviceTwo
	requireStatus(t, serviceRequest(s, "GET", community, "", alice, nil), http.StatusForbidden)
	type metrics struct {
		ObservedMs, OutageMs, ComparableMs, UnknownOperatorMs                          int64
		ExpectedOutageMs, ExcessOutageMs, ExcessPoints, ExcessMinutesPerHour, Coverage *float64
		PerformancePercentile                                                          *float64
		SameModel, OtherModels                                                         *struct{ ExpectedOutageMs, ExcessPoints float64 }
	}
	read := func(tok, path string) metrics {
		t.Helper()
		r := serviceRequest(s, "GET", path, "", tok, nil)
		requireStatus(t, r, 200)
		var v struct{ Summary metrics }
		if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v.Summary
	}
	closeTo := func(label string, p *float64, want float64) {
		t.Helper()
		if p == nil || math.Abs(*p-want) > 0.02 {
			t.Fatalf("%s: got %v, want %v", label, p, want)
		}
	}
	personal := read(token, private)
	closeTo("private expected", personal.ExpectedOutageMs, 10000)
	closeTo("private excess", personal.ExcessOutageMs, 30000)
	closeTo("private points", personal.ExcessPoints, 30)
	closeTo("private min/h", personal.ExcessMinutesPerHour, 18)
	closeTo("coverage", personal.Coverage, 1)
	setEnabled := func(tok string, on bool) {
		t.Helper()
		r := serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(fmt.Sprintf(`{"enabled":%t}`, on)), browserSession(tok))
		requireStatus(t, r, 200)
	}
	setEnabled(alice, true)
	setEnabled(bob, true)
	r := serviceRequest(s, "GET", community, "", token, nil)
	requireStatus(t, r, 200)
	for _, secret := range []string{"secret-bob", "secret-carol", "private-target", "private-reference", b.ID, c.ID, fixtures[2].uuid, fixtures[3].uuid} {
		if strings.Contains(r.Body.String(), secret) {
			t.Fatalf("private reference exposed: %s", secret)
		}
	}
	got := read(token, community)
	closeTo("community expected", got.ExpectedOutageMs, 50000)
	closeTo("community excess", got.ExcessOutageMs, -10000)
	closeTo("community points", got.ExcessPoints, -10)
	closeTo("community min/h", got.ExcessMinutesPerHour, -6)
	closeTo("community percentile", got.PerformancePercentile, 50)
	tiePath := fmt.Sprintf("/api/v1/compare/map?resolution=12&bbox=6.5,46.38,6.7,46.42&deviceId=%s&mode=community", testDeviceOne)
	closeTo("all-equal percentile", read(token, tiePath).PerformancePercentile, 50)
	betterPath := fmt.Sprintf("/api/v1/compare/map?resolution=12&bbox=6.5,46.48,6.7,46.52&deviceId=%s&mode=community", testDeviceOne)
	worsePath := fmt.Sprintf("/api/v1/compare/map?resolution=12&bbox=6.5,46.58,6.7,46.62&deviceId=%s&mode=community", testDeviceOne)
	closeTo("better than reference percentile", read(token, betterPath).PerformancePercentile, 100)
	closeTo("worse than reference percentile", read(token, worsePath).PerformancePercentile, 0)
	weightedPath := fmt.Sprintf("/api/v1/compare/map?resolution=12&bbox=6.5,46.48,6.7,46.62&deviceId=%s&mode=community", testDeviceOne)
	closeTo("duration-weighted percentile", read(token, weightedPath).PerformancePercentile, 100.0/11.0)
	if got.SameModel == nil || got.OtherModels == nil || math.Abs(got.SameModel.ExpectedOutageMs-10000) > .02 || math.Abs(got.OtherModels.ExpectedOutageMs-90000) > .02 {
		t.Fatalf("model groups must have independent rates without changing main comparison: %+v", got)
	}
	var decoded struct {
		Cells []struct {
			OtherOperators []struct {
				ID   string
				Rate float64
			}
		}
	}
	if err := json.Unmarshal(r.Body.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Cells) != 1 || len(decoded.Cells[0].OtherOperators) != 1 || decoded.Cells[0].OtherOperators[0].ID != "22802" {
		t.Fatalf("other operator should be aggregate context only: %+v", decoded.Cells)
	}
	// Alice is excluded before counting accounts: Bob's two devices are one account.
	thresholds := []byte(`{"unfiltered":1,"operator":2,"period":1,"operatorPeriod":1}`)
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/thresholds", "application/json", "", thresholds, browserSession(alice)), 200)
	below := read(token, community)
	if below.ExcessPoints != nil || below.PerformancePercentile != nil || below.ComparableMs != 0 {
		t.Fatalf("own account or two devices must not meet two-account threshold: %+v", below)
	}
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/thresholds", "application/json", "", []byte(`{"unfiltered":1,"operator":1,"period":1,"operatorPeriod":1}`), browserSession(alice)), 200)
	filtered := read(token, community+"&operator=22801")
	closeTo("operator filter", filtered.ExcessPoints, -10)
	unknown := read(token, community+"&operator=unknown")
	if unknown.ComparableMs != 0 || unknown.ExcessPoints != nil {
		t.Fatalf("unknown operator filter must not invent a reference: %+v", unknown)
	}
	unknownPath := fmt.Sprintf("/api/v1/compare/map?resolution=12&bbox=6.5,46.28,6.7,46.32&deviceId=%s&mode=community", testDeviceOne)
	unknownTarget := read(token, unknownPath)
	if unknownTarget.UnknownOperatorMs != 10000 || unknownTarget.ComparableMs != 0 || unknownTarget.ExcessPoints != nil {
		t.Fatalf("unknown target operator must stay non-comparable: %+v", unknownTarget)
	}
	historicalPath := fmt.Sprintf("/api/v1/compare/map?resolution=12&bbox=6.5,46.18,6.7,46.22&deviceId=%s&mode=community", testDeviceOne)
	if historical := read(token, historicalPath); historical.ObservedMs != 0 || historical.ComparableMs != 0 || historical.ExcessPoints != nil {
		t.Fatalf("default window must not fall back to historical data: %+v", historical)
	}
	day := time.Now().UTC().Truncate(24 * time.Hour)
	period := fmt.Sprintf("&fromMs=%d&toMs=%d", day.Add(-2*24*time.Hour).UnixMilli(), day.UnixMilli())
	closeTo("explicit UTC period", read(token, community+period).ExcessPoints, -10)
	oldPeriod := fmt.Sprintf("&fromMs=%d&toMs=%d", day.Add(-101*24*time.Hour).UnixMilli(), day.Add(-100*24*time.Hour).UnixMilli())
	if old := read(token, community+oldPeriod); old.ComparableMs != 0 || old.ExcessPoints != nil {
		t.Fatalf("empty period must not fabricate a reference: %+v", old)
	}
	setEnabled(bob, false)
	got = read(token, community)
	if got.ExcessPoints != nil || got.PerformancePercentile != nil || got.ComparableMs != 0 {
		t.Fatalf("revoked reference used: %+v", got)
	}
	setEnabled(alice, false)
	requireStatus(t, serviceRequest(s, "GET", community, "", token, nil), http.StatusForbidden)
}
