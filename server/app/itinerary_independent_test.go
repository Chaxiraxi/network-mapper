package main

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func itineraryFixture(t *testing.T, uuid string, start int64, kind string, reverse bool, points int) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	meta, err := z.Create("session-1/metadata.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(meta).Encode(map[string]any{"formatVersion": 1, "uuid": uuid, "id": 1, "status": "completed", "startedUtcMs": start, "endedUtcMs": start + int64(points-1)*1000, "profile": map[string]any{"device": "synthetic"}}); err != nil {
		t.Fatal(err)
	}
	data, err := z.Create("session-1/observations.csv")
	if err != nil {
		t.Fatal(err)
	}
	w := csv.NewWriter(data)
	if err := w.Write([]string{"id", "utcMs", "elapsedNanos", "kind", "json"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < points; i++ {
		u := float64(i) / float64(points-1)
		if kind == "slow-start" {
			u = u * u
		}
		if reverse {
			u = 1 - u
		}
		lat := 46.8
		lon := 6.6 + .04*u
		if kind == "offset" {
			lat += .00008
		}
		if kind == "detour" {
			lat += .015 * math.Sin(math.Pi*u)
		}
		payload := map[string]any{"status": "online", "operator": "22801"}
		if kind != "unknown" {
			payload["latitude"] = lat
			payload["longitude"] = lon
			payload["accuracy"] = 5
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		row := []string{strconv.Itoa(i + 1), strconv.FormatInt(start+int64(i)*1000, 10), strconv.FormatInt(int64(i)*1000000000, 10), "sample", string(raw)}
		if err := w.Write(row); err != nil {
			t.Fatal(err)
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

var _ = fmt.Sprintf

func TestItinerariesIndependentShapeDirectionIsolationAndDeletion(t *testing.T) {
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
	a, alice := testLogin(t, s, "alice")
	b, bob := testLogin(t, s, "bob")
	start := time.Now().UTC().Add(-24 * time.Hour).UnixMilli()
	fixtures := []struct {
		token, uuid, kind string
		reverse           bool
		points            int
	}{
		{alice, "a8000000-0000-4000-8000-000000000001", "regular", false, 100},
		{alice, "a8000000-0000-4000-8000-000000000002", "offset", false, 160},
		{alice, "a8000000-0000-4000-8000-000000000003", "slow-start", true, 120},
		{alice, "a8000000-0000-4000-8000-000000000004", "detour", false, 180},
		{alice, "a8000000-0000-4000-8000-000000000005", "detour", true, 180},
		{alice, "a8000000-0000-4000-8000-000000000006", "unknown", false, 100},
		{alice, "a8000000-0000-4000-8000-000000000007", "regular", false, 2},
		{bob, "a8000000-0000-4000-8000-000000000008", "regular", false, 100},
		{bob, "a8000000-0000-4000-8000-000000000009", "offset", false, 160}}
	for i, f := range fixtures {
		archive := itineraryFixture(t, f.uuid, start+int64(i)*3600000, f.kind, f.reverse, f.points)
		requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", f.token, archive, authDevice(testDeviceOne)), http.StatusCreated)
	}
	for _, id := range []string{a.ID, b.ID} {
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
	type group struct {
		ID                                string
		Trips, ForwardTrips, ReverseTrips int
	}
	type response struct {
		Groups          []group
		UnassignedTrips int
		Indexing        bool
	}
	read := func(tok string) response {
		t.Helper()
		r := serviceRequest(s, "GET", "/api/v1/itineraries", "", tok, nil)
		requireStatus(t, r, 200)
		var v response
		if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	var got response
	for deadline := time.Now().Add(15 * time.Second); ; {
		got = read(alice)
		if !got.Indexing {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("itinerary indexing timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(got.Groups) != 2 {
		t.Fatalf("expected distinct regular and detour groups: %+v", got)
	}
	var regular, detour group
	for _, g := range got.Groups {
		if g.Trips == 3 {
			regular = g
		}
		if g.Trips == 2 {
			detour = g
		}
	}
	if regular.ID == "" || detour.ID == "" || regular.ForwardTrips+regular.ReverseTrips != 3 || regular.ForwardTrips == 0 || regular.ReverseTrips == 0 || detour.ForwardTrips == 0 || detour.ReverseTrips == 0 || got.UnassignedTrips != 2 {
		t.Fatalf("wrong grouping/sense/unassigned: %+v", got)
	}
	page := serviceRequest(s, "GET", "/api/v1/itineraries?limit=1", "", alice, nil)
	requireStatus(t, page, 200)
	var first struct {
		Groups     []group
		NextOffset *int
	}
	if err := json.Unmarshal(page.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	if len(first.Groups) != 1 || first.NextOffset == nil {
		t.Fatalf("missing next page: %+v", first)
	}
	page = serviceRequest(s, "GET", fmt.Sprintf("/api/v1/itineraries?limit=1&offset=%d", *first.NextOffset), "", alice, nil)
	requireStatus(t, page, 200)
	var second struct{ Groups []group }
	if err := json.Unmarshal(page.Body.Bytes(), &second); err != nil {
		t.Fatal(err)
	}
	if len(second.Groups) != 1 || second.Groups[0].ID == first.Groups[0].ID {
		t.Fatalf("invalid second page: %+v", second)
	}
	repeated := read(alice)
	if len(repeated.Groups) != 2 || repeated.Groups[0].ID != got.Groups[0].ID || repeated.Groups[1].ID != got.Groups[1].ID {
		t.Fatalf("stable list IDs changed: %+v", repeated)
	}
	detail := serviceRequest(s, "GET", "/api/v1/itineraries/"+regular.ID, "", alice, nil)
	requireStatus(t, detail, 200)
	for _, secret := range []string{fixtures[7].uuid, fixtures[8].uuid, b.ID} {
		if strings.Contains(detail.Body.String(), secret) {
			t.Fatalf("other account leaked: %s", secret)
		}
	}
	requireStatus(t, serviceRequest(s, "GET", "/api/v1/itineraries/"+regular.ID, "", bob, nil), http.StatusNotFound)
	if bobGroups := read(bob); len(bobGroups.Groups) != 1 || bobGroups.Groups[0].Trips != 2 {
		t.Fatalf("bob sees own trips only: %+v", bobGroups)
	}
	requireStatus(t, serviceRequest(s, "DELETE", "/api/v1/trips/"+fixtures[2].uuid, "application/json", "", []byte(`{"confirm":true}`), browserSession(alice)), 204)
	after := read(alice)
	if len(after.Groups) != 2 {
		t.Fatalf("deleting a member must retain remaining groups: %+v", after)
	}
	stable := false
	for _, g := range after.Groups {
		if g.ID == regular.ID && g.Trips == 2 {
			stable = true
		}
	}
	if !stable {
		t.Fatalf("surviving itinerary ID changed after member deletion: %+v", after.Groups)
	}
	for _, g := range after.Groups {
		d := serviceRequest(s, "GET", "/api/v1/itineraries/"+g.ID, "", alice, nil)
		requireStatus(t, d, 200)
		if strings.Contains(d.Body.String(), fixtures[2].uuid) {
			t.Fatal("deleted trip remains visible")
		}
	}
}
