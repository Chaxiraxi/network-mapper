package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDiagnosticIndependentRankingPrivacyAndTime(t *testing.T) {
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
	s := newService(db, config{}, dir, true)
	a, alice := testLogin(t, s, "alice")
	b, bob := testLogin(t, s, "bob")
	c, carol := testLogin(t, s, "carol")
	start := time.Now().UTC().Truncate(24 * time.Hour).Add(-22 * time.Hour).UnixMilli()
	fixtures := []struct {
		token, uuid, lat string
		down             int
	}{
		{alice, "e0000000-0000-4000-8000-000000000001", "46.5", 9}, {alice, "e0000000-0000-4000-8000-000000000002", "46.5", 9},
		{alice, "e0000000-0000-4000-8000-000000000003", "46.6", 5}, {bob, "e0000000-0000-4000-8000-000000000004", "46.5", 1},
		{bob, "e0000000-0000-4000-8000-000000000005", "46.6", 1}, {carol, "e0000000-0000-4000-8000-000000000006", "46.5", 10}}
	for _, f := range fixtures {
		requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", f.token, communityFixture(t, f.uuid, "private-model", "22801", 10, f.down, start, f.lat), authDevice(testDeviceOne)), http.StatusCreated)
	}
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", alice, communityFixture(t, "e0000000-0000-4000-8000-000000000007", "private-model", "", 10, 5, start, "46.5"), authDevice(testDeviceOne)), http.StatusCreated)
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
	type zone struct {
		ID                                         string
		ObservedMs, OutageMs, Trips, AffectedTrips int64
		ExcessOutageMs                             *float64
	}
	type diagnostic struct {
		Mode                             string
		ComparableMs, WithoutReferenceMs int64
		Coverage                         *float64
		Zones                            []zone
	}
	base := fmt.Sprintf("/api/v1/compare/map?resolution=12&bbox=6.5,46.48,6.7,46.62&deviceId=%s", testDeviceOne)
	read := func(path string) diagnostic {
		t.Helper()
		r := serviceRequest(s, "GET", path, "", alice, nil)
		requireStatus(t, r, 200)
		for _, secret := range []string{b.ID, c.ID, "private-model", fixtures[3].uuid, fixtures[4].uuid, fixtures[5].uuid} {
			if strings.Contains(r.Body.String(), secret) {
				t.Fatalf("reference leak: %s", secret)
			}
		}
		var out struct{ Diagnostic diagnostic }
		if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Diagnostic
	}
	priv := read(base + "&mode=personal")
	if priv.Mode != "private" || len(priv.Zones) != 2 || priv.Zones[0].OutageMs != 23000 || priv.Zones[0].Trips != 3 || priv.Zones[0].AffectedTrips != 3 || priv.Zones[1].OutageMs != 5000 {
		t.Fatalf("private ranking/recurrence: %+v", priv)
	}
	enable := func(token string, on bool) {
		t.Helper()
		r := serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(fmt.Sprintf(`{"enabled":%t}`, on)), browserSession(token))
		requireStatus(t, r, 200)
	}
	enable(alice, true)
	enable(bob, true)
	rel := read(base + "&mode=community")
	if rel.Mode != "relative" || len(rel.Zones) != 2 || rel.ComparableMs != 30000 || rel.WithoutReferenceMs != 10000 || rel.Zones[0].ExcessOutageMs == nil || *rel.Zones[0].ExcessOutageMs != 16000 || rel.Zones[0].Trips != 3 || rel.Zones[1].ExcessOutageMs == nil || *rel.Zones[1].ExcessOutageMs != 4000 {
		t.Fatalf("relative ranking: %+v", rel)
	}
	day := time.Now().UTC().Truncate(24 * time.Hour)
	old := fmt.Sprintf("&fromMs=%d&toMs=%d", day.Add(-5*24*time.Hour).UnixMilli(), day.Add(-4*24*time.Hour).UnixMilli())
	if empty := read(base + "&mode=community" + old); len(empty.Zones) != 0 || empty.ComparableMs != 0 {
		t.Fatalf("outside time: %+v", empty)
	}
	enable(bob, false)
	fallback := read(base + "&mode=community")
	if fallback.Mode != "private" || fallback.ComparableMs != 0 || len(fallback.Zones) != 2 {
		t.Fatalf("revocation reference: %+v", fallback)
	}
	enable(alice, false)
	requireStatus(t, serviceRequest(s, "GET", base+"&mode=community", "", alice, nil), http.StatusForbidden)
}
