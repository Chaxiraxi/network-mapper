package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"
)

func TestItineraryCorrectionsIndependentPersistenceAndPrivacy(t *testing.T) {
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
	account, alice := testLogin(t, s, "alice")
	_, bob := testLogin(t, s, "bob")
	start := time.Now().UTC().Add(-24 * time.Hour).UnixMilli()
	ids := []string{"a8100000-0000-4000-8000-000000000001", "a8100000-0000-4000-8000-000000000002", "a8100000-0000-4000-8000-000000000003", "a8100000-0000-4000-8000-000000000004", "a8100000-0000-4000-8000-000000000005"}
	for i, id := range ids {
		kind := "regular"
		if i == 2 || i == 3 {
			kind = "detour"
		}
		if i == 4 {
			kind = "unknown"
		}
		archive := itineraryFixture(t, id, start+int64(i)*3600000, kind, i == 1 || i == 3, 180)
		requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", alice, archive, authDevice(testDeviceOne)), 201)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM trips t LEFT JOIN map_projections p ON p.account_id=t.account_id AND p.uuid=t.uuid WHERE t.account_id=? AND p.uuid IS NULL`, account.ID).Scan(&n); err != nil {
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
	type group struct {
		ID, Name                          string
		Trips, ForwardTrips, ReverseTrips int
	}
	type list struct {
		Revision        int64
		Groups          []group
		UnassignedTrips int
		Indexing        bool
	}
	read := func() list {
		t.Helper()
		r := serviceRequest(s, "GET", "/api/v1/itineraries", "", alice, nil)
		requireStatus(t, r, 200)
		var v list
		if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	before := read()
	if len(before.Groups) != 2 || before.UnassignedTrips != 1 {
		t.Fatalf("synthetic groups missing: %+v", before)
	}
	var destination, source string
	for _, g := range before.Groups {
		d := serviceRequest(s, "GET", "/api/v1/itineraries/"+g.ID, "", alice, nil)
		requireStatus(t, d, 200)
		if bytes.Contains(d.Body.Bytes(), []byte(ids[0])) {
			destination = g.ID
		} else {
			source = g.ID
		}
	}
	if destination == "" || source == "" {
		t.Fatal("groups not identified")
	}
	directions := func(groupID string) map[string]string {
		t.Helper()
		r := serviceRequest(s, "GET", "/api/v1/itineraries/"+groupID, "", alice, nil)
		requireStatus(t, r, 200)
		var v struct {
			Trips []struct{ UUID, Direction string }
		}
		if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, trip := range v.Trips {
			out[trip.UUID] = trip.Direction
		}
		return out
	}
	sourceDirections := directions(source)
	originals := map[string][]byte{}
	for _, id := range ids {
		r := serviceRequest(s, "GET", "/api/v1/trips/"+id+"/archive", "", alice, nil, authDevice(testDeviceOne))
		requireStatus(t, r, 200)
		originals[id] = append([]byte(nil), r.Body.Bytes()...)
	}
	action := func(token string, payload map[string]any, web bool, status int) map[string]any {
		t.Helper()
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		var r *httptest.ResponseRecorder
		if web {
			r = serviceRequest(s, "POST", "/api/v1/itineraries/actions", "application/json", "", body, browserSession(token))
		} else {
			r = serviceRequest(s, "POST", "/api/v1/itineraries/actions", "application/json", token, body)
		}
		requireStatus(t, r, status)
		var result map[string]any
		if r.Body.Len() > 0 {
			_ = json.Unmarshal(r.Body.Bytes(), &result)
		}
		return result
	}
	action(alice, map[string]any{"action": "rename", "revision": before.Revision, "groupId": destination, "name": "Trajet test"}, false, 403)
	bobList := serviceRequest(s, "GET", "/api/v1/itineraries", "", bob, nil)
	requireStatus(t, bobList, 200)
	var bobState list
	if err := json.Unmarshal(bobList.Body.Bytes(), &bobState); err != nil {
		t.Fatal(err)
	}
	action(bob, map[string]any{"action": "rename", "revision": bobState.Revision, "groupId": destination, "name": "Intrus"}, true, 404)
	action(alice, map[string]any{"action": "rename", "revision": before.Revision, "groupId": destination, "name": "Trajet test"}, true, 200)
	action(alice, map[string]any{"action": "rename", "revision": before.Revision, "groupId": destination, "name": "Obsolète"}, true, 409)
	now := read()
	action(alice, map[string]any{"action": "merge", "revision": now.Revision, "groupId": destination, "sourceGroupId": "00000000-0000-4000-8000-000000000000", "reverse": true}, true, 404)
	if afterError := read(); afterError.Revision != now.Revision || len(afterError.Groups) != len(now.Groups) {
		t.Fatalf("failed merge changed state: %+v", afterError)
	}
	action(alice, map[string]any{"action": "merge", "revision": now.Revision, "groupId": destination, "sourceGroupId": source, "reverse": true}, true, 200)
	merged := read()
	if len(merged.Groups) != 1 || merged.Groups[0].Trips != 4 || merged.Groups[0].Name != "Trajet test" {
		t.Fatalf("merge: %+v", merged)
	}
	mergedDirections := directions(destination)
	for id, old := range sourceDirections {
		want := "forward"
		if old == "forward" {
			want = "reverse"
		}
		if mergedDirections[id] != want {
			t.Fatalf("reverse merge direction for %s: got %s, want %s", id, mergedDirections[id], want)
		}
	}
	action(alice, map[string]any{"action": "split", "revision": merged.Revision, "groupId": destination, "name": "Invalid", "trips": []any{map[string]any{"uuid": ids[2], "direction": "forward"}, map[string]any{"uuid": "00000000-0000-4000-8000-000000000000", "direction": "forward"}}}, true, 404)
	if afterError := read(); afterError.Revision != merged.Revision || len(afterError.Groups) != 1 || afterError.Groups[0].Trips != 4 {
		t.Fatalf("failed split changed state: %+v", afterError)
	}
	split := action(alice, map[string]any{"action": "split", "revision": merged.Revision, "groupId": destination, "name": "Séparé", "trips": []any{map[string]any{"uuid": ids[2], "direction": "forward"}}}, true, 200)
	splitID, _ := split["groupId"].(string)
	if splitID == "" || splitID == destination {
		t.Fatalf("split ID: %+v", split)
	}
	now = read()
	action(alice, map[string]any{"action": "reassign", "revision": now.Revision, "groupId": splitID, "trips": []any{map[string]any{"uuid": ids[4], "direction": "reverse"}}}, true, 200)
	detail := serviceRequest(s, "GET", "/api/v1/itineraries/"+splitID, "", alice, nil)
	requireStatus(t, detail, 200)
	if !bytes.Contains(detail.Body.Bytes(), []byte(ids[4])) {
		t.Fatal("missing reassigned no-GPS trip")
	}
	now = read()
	action(alice, map[string]any{"action": "reassign", "revision": now.Revision, "groupId": "", "trips": []any{map[string]any{"uuid": ids[4], "direction": "forward"}}}, true, 200)
	now = read()
	created := action(alice, map[string]any{"action": "create", "revision": now.Revision, "name": "Sans GPS", "trips": []any{map[string]any{"uuid": ids[4], "direction": "forward"}}}, true, 200)
	noGPS, _ := created["groupId"].(string)
	detail = serviceRequest(s, "GET", "/api/v1/itineraries/"+noGPS, "", alice, nil)
	requireStatus(t, detail, 200)
	var shape struct{ Paths []any }
	if err := json.Unmarshal(detail.Body.Bytes(), &shape); err != nil {
		t.Fatal(err)
	}
	if len(shape.Paths) != 0 {
		t.Fatal("no-GPS trip acquired invented geometry")
	}
	for id, want := range originals {
		r := serviceRequest(s, "GET", "/api/v1/trips/"+id+"/archive", "", alice, nil, authDevice(testDeviceOne))
		requireStatus(t, r, 200)
		if !bytes.Equal(r.Body.Bytes(), want) {
			t.Fatal("archive changed after itinerary correction")
		}
	}
	if err := s.indexMapTrip(t.Context(), account.ID, ids[4], testDeviceOne); err != nil {
		t.Fatal(err)
	}
	if recalc := read(); len(recalc.Groups) != 3 {
		t.Fatalf("reindex lost manual decisions: %+v", recalc)
	}
	replay := serviceRequest(s, "POST", "/api/v1/trips", "application/zip", alice, originals[ids[4]], authDevice(testDeviceOne))
	requireStatus(t, replay, 200)
	if replayed := read(); len(replayed.Groups) != 3 {
		t.Fatalf("sync replay lost manual decisions: %+v", replayed)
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
	persisted := read()
	if len(persisted.Groups) != 3 {
		t.Fatalf("corrections not persisted across reopen: %+v", persisted)
	}
	kept := false
	for _, g := range persisted.Groups {
		if g.ID == destination && g.Name == "Trajet test" {
			kept = true
		}
	}
	if !kept {
		t.Fatalf("renamed group missing after reopen: %+v", persisted)
	}
	if got := directions(noGPS)[ids[4]]; got != "forward" {
		t.Fatalf("no-GPS assignment not persisted: %q", got)
	}
}
