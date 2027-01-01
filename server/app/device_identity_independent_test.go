package main

import (
	"encoding/json"
	"testing"
	"time"
)

func TestDeviceIdentityIndependentExplicitAliasesAndIsolation(t *testing.T) {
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
	_, alice := testLogin(t, s, "alice")
	_, bob := testLogin(t, s, "bob")
	old := testDeviceOne
	reset := "a9200000-0000-4000-8000-000000000011"
	other := "a9200000-0000-4000-8000-000000000012"
	unknown := "a9200000-0000-4000-8000-000000000013"
	trip := "a9200000-0000-4000-8000-000000000001"
	archive := mapFixture(t, trip, "same-model", "22801", 10, 1, time.Now().UTC().Add(-time.Hour).UnixMilli())
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", alice, archive, authDevice(old)), 201)
	type resolved struct {
		DeviceID *string
		Devices  []struct{ ID string }
	}
	get := func(tok, id string) resolved {
		t.Helper()
		r := serviceRequest(s, "GET", "/api/v1/devices/resolve", "", tok, nil, authDevice(id))
		requireStatus(t, r, 200)
		var v resolved
		if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if got := get(alice, old); got.DeviceID == nil || *got.DeviceID != old {
		t.Fatalf("historical installation unresolved: %+v", got)
	}
	if got := get(alice, reset); got.DeviceID != nil {
		t.Fatalf("unknown installation auto-bound: %+v", got)
	}
	if got := get(bob, old); got.DeviceID != nil || len(got.Devices) != 0 {
		t.Fatalf("cross-account identity leak: %+v", got)
	}
	put := func(tok, id string, target any, status int) resolved {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"deviceId": target, "profile": map[string]any{"manufacturer": "Synthetic", "model": "same-model", "systemVersion": "test", "firstInstallAtMs": 1700000000000, "uptimeMs": 12345, "profileObservedAtMs": 1700000012345}})
		r := serviceRequest(s, "PUT", "/api/v1/devices/resolve", "application/json", tok, body, authDevice(id))
		requireStatus(t, r, status)
		var v resolved
		if status == 200 {
			if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
				t.Fatal(err)
			}
		}
		return v
	}
	if got := put(bob, reset, old, 404); got.DeviceID != nil {
		t.Fatal("foreign device accepted")
	}
	bound := put(alice, reset, old, 200)
	if bound.DeviceID == nil || *bound.DeviceID != old {
		t.Fatalf("explicit attachment lost canonical ID: %+v", bound)
	}
	again := get(alice, reset)
	if again.DeviceID == nil || *again.DeviceID != old {
		t.Fatalf("alias not persisted: %+v", again)
	}
	put(alice, reset, unknown, 409)
	created := put(alice, other, nil, 200)
	if created.DeviceID == nil || *created.DeviceID == old {
		t.Fatalf("same model incorrectly merged: %+v", created)
	}
	sync := serviceRequest(s, "GET", "/api/v1/sync?since=0", "", alice, nil, authDevice(reset))
	requireStatus(t, sync, 200)
	var page struct {
		Changes []struct{ UUID, DeviceID string }
	}
	if err := json.Unmarshal(sync.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range page.Changes {
		if c.UUID == trip && c.DeviceID == old {
			found = true
		}
	}
	if !found {
		t.Fatalf("historical trip absent after explicit link: %+v", page)
	}
	newTrip := "a9200000-0000-4000-8000-000000000002"
	newArchive := mapFixture(t, newTrip, "same-model", "22801", 10, 2, time.Now().UTC().Add(-time.Hour).UnixMilli())
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", alice, newArchive, authDevice(reset)), 201)
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", alice, newArchive, authDevice(old)), 200)
	requireStatus(t, serviceRequest(s, "GET", "/api/v1/trips/"+newTrip+"/archive", "", alice, nil, authDevice(old)), 200)
	requireStatus(t, serviceRequest(s, "GET", "/api/v1/trips/"+newTrip+"/archive", "", alice, nil, authDevice(reset)), 200)
	requireStatus(t, serviceRequest(s, "GET", "/api/v1/trips/"+newTrip+"/archive", "", bob, nil, authDevice(reset)), 404)
	missing := serviceRequest(s, "GET", "/api/v1/sync?since=0", "", alice, nil, authDevice(unknown))
	requireStatus(t, missing, 200)
	var unbound struct{ Changes []struct{ UUID string } }
	if err := json.Unmarshal(missing.Body.Bytes(), &unbound); err != nil {
		t.Fatal(err)
	}
	for _, c := range unbound.Changes {
		if c.UUID == trip {
			t.Fatal("unbound installation saw history")
		}
	}
	legacyTrip := "a9200000-0000-4000-8000-000000000003"
	legacyArchive := mapFixture(t, legacyTrip, "same-model", "22801", 10, 0, time.Now().UTC().Add(-time.Hour).UnixMilli())
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", alice, legacyArchive, authDevice(unknown)), 201)
	if got := get(alice, unknown); got.DeviceID == nil || *got.DeviceID != unknown {
		t.Fatalf("legacy upload did not preserve identity: %+v", got)
	}
	put(alice, unknown, old, 409)
}
