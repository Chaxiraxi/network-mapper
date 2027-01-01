package main

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
)

func observation(t *testing.T, a *tripAnalytics, ms int64, kind, raw string) {
	t.Helper()
	object, err := decodeObject(raw)
	if err != nil {
		t.Fatal(err)
	}
	a.add(ms*1e6, kind, object)
}

func TestRecoveryUsesObservedOnlineTimeAfterGap(t *testing.T) {
	a := newTripAnalytics()
	observation(t, a, 1000, "sample", `{"status":"online"}`)
	observation(t, a, 1100, "connectivity", `{"state":"online","observationElapsedMs":1000}`)
	observation(t, a, 2000, "sample", `{"status":"outage"}`)
	observation(t, a, 2200, "connectivity", `{"state":"outage","observationElapsedMs":2000,"firstFailureElapsedMs":2000}`)
	observation(t, a, 3000, "sample", `{"status":"outage"}`)
	observation(t, a, 3300, "connectivity", `{"state":"unknown","observationElapsedMs":3200,"outageStartElapsedMs":2000,"outageEndElapsedMs":3000}`)
	observation(t, a, 4000, "sample", `{"status":"unknown"}`)
	observation(t, a, 4200, "connectivity", `{"state":"partial","observationElapsedMs":4000}`)
	observation(t, a, 5000, "sample", `{"status":"online"}`)
	observation(t, a, 5400, "connectivity", `{"state":"online","observationElapsedMs":5100}`)
	observation(t, a, 6000, "sample", `{"status":"online"}`)
	detail := a.detail(tripSummary{Status: "completed"})
	if expected := []interval{{1000, 2000}}; !reflect.DeepEqual(expected, detail.Outages) {
		t.Fatalf("outage changed: %v", detail.Outages)
	}
	if expected := []tripRecovery{{OutageEnd: 2000, Time: 4100}}; !reflect.DeepEqual(expected, detail.Recoveries) {
		t.Fatalf("expected observed recovery at 4100 after the gap: %v", detail.Recoveries)
	}
}

func TestNoRecoveryFromUnknownOrInterruptedTail(t *testing.T) {
	observed := []interval{{0, 2000}, {2500, 4000}, {4500, 6000}}
	outages := []interval{{1000, 2000}, {3000, 4000}, {5000, 6000}}
	// A successful observation in an excluded gap is not usable, and an observation
	// belonging to the following outage does not terminate the previous outage.
	got := findRecoveries(observed, outages, []int64{2100, 4200, 5600, 6000}, 0)
	if len(got) != 0 {
		t.Fatalf("false recovery: %+v", got)
	}
	a := newTripAnalytics()
	observation(t, a, 1000, "sample", `{"status":"outage"}`)
	observation(t, a, 2000, "sample", `{"status":"outage"}`)
	observation(t, a, 3000, "sample", `{"status":"unknown"}`)
	detail := a.detail(tripSummary{Status: "interrupted"})
	if detail.OutageMs != 2000 || len(detail.Recoveries) != 0 {
		t.Fatalf("interruption synthesized a recovery: %+v", detail)
	}
}

func TestHistoricalRecoveryProjectionPreservesArchiveAndCaches(t *testing.T) {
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
	archive := fixtureArchive(t, "completed", "Synthetic phone", 1)
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", token, archive, authDevice(testDeviceOne)), 201)
	if _, err := db.Exec("UPDATE trips SET detail=json_remove(detail,'$.recoveries') WHERE account_id=?", account.ID); err != nil {
		t.Fatal(err)
	}
	route := "/api/v1/trips/" + fixtureUUID
	read := func() tripDetail {
		t.Helper()
		result := serviceRequest(s, "GET", route, "", token, nil)
		requireStatus(t, result, 200)
		var detail tripDetail
		if err := json.Unmarshal(result.Body.Bytes(), &detail); err != nil {
			t.Fatal(err)
		}
		return detail
	}
	first := read()
	if !reflect.DeepEqual(first.Recoveries, []tripRecovery{{OutageEnd: 2000, Time: 2000}}) || first.OutageMs != 1000 {
		t.Fatalf("incorrect historical detail: %+v", first)
	}
	download := serviceRequest(s, "GET", route+"/archive", "", token, nil, authDevice(testDeviceOne))
	requireStatus(t, download, 200)
	if !bytes.Equal(download.Body.Bytes(), archive) || download.Header().Get("X-Trip-Revision") != "1" {
		t.Fatal("projection changed archive or revision")
	}
	// Simulate an unavailable archive and verify the second request uses the persisted result.
	if _, err := db.Exec("DELETE FROM archive_chunks WHERE account_id=?", account.ID); err != nil {
		t.Fatal(err)
	}
	if second := read(); !reflect.DeepEqual(first, second) {
		t.Fatal("recovery projection was not cached")
	}
}
