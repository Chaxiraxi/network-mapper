package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestIndependentPrivatePathBandsCoverageAndIsolation(t *testing.T) {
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
	aa, alice := testLogin(t, s, "alice")
	_, bob := testLogin(t, s, "bob")
	started := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour).UnixMilli()
	for i, lon := range []float64{6.50, 6.55, 6.60} {
		id := fmt.Sprintf("a1200000-0000-4000-8000-%012d", i+1)
		data := hexPositionArchive(t, id, started+int64(i)*120000, 60, 0, 46.8, lon)
		requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", alice, data, authDevice(testDeviceOne)), 201)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		var pending int
		if err := db.QueryRow(`SELECT count(*) FROM trips t LEFT JOIN map_projections p ON p.account_id=t.account_id AND p.uuid=t.uuid WHERE t.account_id=? AND p.uuid IS NULL`, aa.ID).Scan(&pending); err != nil {
			t.Fatal(err)
		}
		if pending == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("indexing fixture timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	base := "/api/v1/map?transport=tiles&paths=1&resolution=12&adaptive=0&bbox=6.48,46.78,6.62,46.82"
	type response struct {
		PathVersion   string           `json:"pathVersion"`
		PathCoverage  [][4]float64     `json:"pathCoverage"`
		EmptyCoverage [][4]float64     `json:"emptyCoverage"`
		Paths         []mapPath        `json:"paths"`
		Tiles         []map[string]any `json:"tiles"`
	}
	read := func(token, query string) response {
		t.Helper()
		r := serviceRequest(s, "GET", base+query, "", token, nil)
		requireStatus(t, r, 200)
		var out response
		if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	full := read(alice, "")
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).MatchString(full.PathVersion) || len(full.PathCoverage) != 0 || len(full.Paths) != 3 {
		t.Fatalf("full viewport or version invalid: %+v", full)
	}
	band := "&pathVersion=" + url.QueryEscape(full.PathVersion) + "&pathBox=6.49,46.79,6.51,46.81&pathBox=6.59,46.79,6.61,46.81"
	partial := read(alice, band)
	if len(partial.PathCoverage) != 2 || len(partial.Paths) != 2 || !reflect.DeepEqual(full.Tiles, partial.Tiles) {
		t.Fatalf("partial paths, coverage or cells incorrect: %+v", partial)
	}
	for _, path := range partial.Paths {
		if strings.HasSuffix(path.UUID, "000000000002") {
			t.Fatal("path from uncovered middle area leaked into partial response")
		}
		for _, segment := range path.Segments {
			for _, point := range segment.Coordinates {
				if point[1] > 6.51 && point[1] < 6.59 {
					t.Fatalf("out-of-band point: %v", point)
				}
			}
		}
	}
	stale := read(alice, "&pathVersion="+strings.Repeat("A", 43)+"&pathBox=6.49,46.79,6.51,46.81")
	if len(stale.PathCoverage) != 0 || len(stale.Paths) != 3 {
		t.Fatal("stale version must return full paths")
	}
	other := read(bob, band)
	if len(other.PathCoverage) != 0 || len(other.Paths) != 0 || other.PathVersion == full.PathVersion {
		t.Fatal("account scope must not reuse another account's coverage")
	}
	filtered := read(alice, band+"&operator=22801")
	if len(filtered.PathCoverage) != 0 || len(filtered.Paths) != 3 || filtered.PathVersion == full.PathVersion {
		t.Fatal("a changed operator must invalidate old path coverage")
	}
	newID := "a1200000-0000-4000-8000-000000000004"
	newData := hexPositionArchive(t, newID, started+480000, 60, 0, 46.8, 6.58)
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", alice, newData, authDevice(testDeviceOne)), 201)
	for {
		var count int
		if err := db.QueryRow(`SELECT count(*) FROM map_projections WHERE account_id=? AND uuid=?`, aa.ID, newID).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("new fixture indexing timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	changed := read(alice, band)
	if len(changed.PathCoverage) != 0 || len(changed.Paths) != 4 || changed.PathVersion == full.PathVersion {
		t.Fatal("newly indexed trip must invalidate old path coverage")
	}
	proof := read(alice, "&emptyProof=1")
	if len(proof.EmptyCoverage) == 0 || len(proof.EmptyCoverage) > 16 {
		t.Fatal("expected bounded empty coverage")
	}
	for _, box := range proof.EmptyCoverage {
		if box[0] < 6.62 && box[2] > 6.48 && box[1] < 46.82 && box[3] > 46.78 {
			t.Fatalf("empty coverage overlaps viewport: %v", box)
		}
	}
	foreignID := "a1200000-0000-4000-8000-000000000005"
	foreign := hexPositionArchive(t, foreignID, started+600000, 60, 0, 46.8, 6.63)
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", bob, foreign, authDevice(testDeviceTwo)), 201)
	for {
		var count int
		if err := db.QueryRow(`SELECT count(*) FROM map_projections WHERE uuid=?`, foreignID).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("foreign fixture indexing timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := read(alice, "&emptyProof=1"); !reflect.DeepEqual(proof.EmptyCoverage, got.EmptyCoverage) {
		t.Fatal("another account changed the private empty coverage")
	}
	for _, suffix := range []string{
		"&pathBox=6.49,46.79,6.51,46.81", "&pathVersion=bad&pathBox=6.49,46.79,6.51,46.81",
		"&pathVersion=" + full.PathVersion, "&pathVersion=" + full.PathVersion + "&pathBox=6.40,46.79,6.51,46.81",
		"&pathVersion=" + full.PathVersion + "&pathBox=6.49,46.79,6.55,46.81&pathBox=6.54,46.79,6.60,46.81",
		"&pathVersion=" + full.PathVersion + strings.Repeat("&pathBox=6.49,46.79,6.51,46.81", 5),
	} {
		requireStatus(t, serviceRequest(s, "GET", base+suffix, "", alice, nil), 400)
	}
	requireStatus(t, serviceRequest(s, "GET", base+band, "", "", nil), 401)
	legacy := serviceRequest(s, "GET", "/api/v1/map?paths=1&resolution=12&bbox=6.48,46.78,6.62,46.82", "", alice, nil)
	requireStatus(t, legacy, 200)
	var old map[string]any
	if err := json.Unmarshal(legacy.Body.Bytes(), &old); err != nil {
		t.Fatal(err)
	}
	if _, found := old["pathVersion"]; found {
		t.Fatal("legacy must omit pathVersion")
	}
}

func TestIndependentPrivatePathBandsAcrossAntimeridian(t *testing.T) {
	version := strings.Repeat("A", 43)
	viewport := mapBox{170, -10, -170, 10}
	for _, example := range []struct {
		boxes []string
		valid bool
	}{
		{[]string{"175,-5,-175,5"}, true},
		{[]string{"175,-5,180,5", "-180,-5,-175,5"}, true},
		{[]string{"175,-5,-175,5", "178,-4,179,4"}, false},
		{[]string{"160,-5,175,5"}, false},
	} {
		values := url.Values{"pathVersion": {version}, "pathBox": example.boxes}
		var query mapTransportQuery
		err := query.parsePathBoxes(values, viewport)
		if (err == nil) != example.valid {
			t.Fatalf("bands %v: valid=%v err=%v", example.boxes, example.valid, err)
		}
	}
}
