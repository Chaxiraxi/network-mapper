package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestIndependentSharedCacheKeysIncludeDayAndPrivacyScope(t *testing.T) {
	box := mapBox{6, 46, 7, 47}
	q := mapQuery{bbox: &box, resolution: 12, grid: "square"}
	thresholds := communityThresholds{Unfiltered: 2, Operator: 3, Period: 4, OperatorPeriod: 5}
	base := newSharedMapCacheKey(q, "alice", "community", "", thresholds, false, 100)
	variants := []sharedMapCacheKey{
		newSharedMapCacheKey(q, "bob", "community", "", thresholds, false, 100),
		newSharedMapCacheKey(q, "alice", "comparison", "", thresholds, false, 100),
		newSharedMapCacheKey(q, "alice", "community", "", thresholds, false, 101),
		newSharedMapCacheKey(q, "alice", "community", "", communityThresholds{Unfiltered: 3, Operator: 3, Period: 4, OperatorPeriod: 5}, false, 100),
	}
	for _, value := range variants {
		if value == base {
			t.Fatal("privacy, day or threshold scopes collided")
		}
	}
}

func TestIndependentSharedCachedAccessAndInvalidation(t *testing.T) {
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
	start := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour).UnixMilli()
	ids := []string{"a1160100-0000-4000-8000-000000000001", "a1160100-0000-4000-8000-000000000002"}
	for i, f := range []struct{ token, device string }{{alice, testDeviceOne}, {bob, testDeviceTwo}} {
		archive := mapFixture(t, ids[i], "synthetic", "22801", 60, 10, start)
		requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", f.token, archive, authDevice(f.device)), 201)
	}
	for _, id := range []string{aa.ID, bb.ID} {
		deadline := time.Now().Add(30 * time.Second)
		for {
			var pending int
			if err := db.QueryRow(`SELECT count(*) FROM trips t LEFT JOIN map_projections p ON p.account_id=t.account_id AND p.uuid=t.uuid WHERE t.account_id=? AND p.uuid IS NULL`, id).Scan(&pending); err != nil {
				t.Fatal(err)
			}
			if pending == 0 {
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
	threshold := func(n int) {
		t.Helper()
		body := []byte(fmt.Sprintf(`{"unfiltered":%d,"operator":2,"period":2,"operatorPeriod":2}`, n))
		requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/thresholds", "application/json", "", body, browserSession(alice)), 200)
	}
	threshold(2)
	base := "/api/v1/community/map?resolution=12&adaptive=0&bbox=6.55,46.78,6.65,46.82&transport=tiles"
	type view struct {
		Tiles []struct {
			ID, Key string
			Cells   []struct{ Accounts int }
		}
	}
	read := func(token, known string) view {
		t.Helper()
		r := serviceRequest(s, "GET", base+known, "", token, nil)
		requireStatus(t, r, 200)
		var result view
		if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	first := read(alice, "")
	if len(first.Tiles) == 0 || len(first.Tiles[0].Cells) == 0 || first.Tiles[0].Cells[0].Accounts != 2 {
		t.Fatal("two synthetic accounts must publish")
	}
	s.sharedMaps.mu.Lock()
	cached := s.sharedMaps.order.Len()
	var cachedKey sharedMapCacheKey
	var expiry time.Time
	if cached > 0 {
		entry := s.sharedMaps.order.Front().Value.(sharedMapCacheEntry)
		cachedKey, expiry = entry.key, entry.expires
	}
	s.sharedMaps.mu.Unlock()
	if cached == 0 {
		t.Fatal("expected shared result cached")
	}
	known := "&known=" + url.QueryEscape(first.Tiles[0].ID+"."+first.Tiles[0].Key)
	again := read(alice, known)
	if len(again.Tiles) == 0 || len(again.Tiles[0].Cells) != 0 {
		t.Fatal("known tile was not revalidated")
	}
	s.sharedMaps.mu.Lock()
	entry := s.sharedMaps.byKey[cachedKey]
	unchangedExpiry := entry != nil && entry.Value.(sharedMapCacheEntry).expires.Equal(expiry)
	s.sharedMaps.mu.Unlock()
	if !unchangedExpiry {
		t.Fatal("second GET rebuilt rather than hit the cache")
	}
	threshold(3)
	hidden := read(alice, known)
	if len(hidden.Tiles) != 0 {
		t.Fatal("cached tile bypassed raised threshold")
	}
	threshold(2)
	requireStatus(t, serviceRequest(s, "PATCH", "/api/v1/portability/trips/"+ids[1]+"/device", "application/json", "", []byte(`{"deviceId":null}`), browserSession(bob)), 200)
	if got := read(alice, known); len(got.Tiles) != 0 {
		t.Fatal("detached device retained contribution")
	}
	requireStatus(t, serviceRequest(s, "PATCH", "/api/v1/portability/trips/"+ids[1]+"/device", "application/json", "", []byte(`{"deviceId":"`+testDeviceTwo+`"}`), browserSession(bob)), 200)
	deadline := time.Now().Add(30 * time.Second)
	for {
		var count int
		if err := db.QueryRow(`SELECT count(*) FROM map_segments WHERE account_id=? AND uuid=? AND device_id=?`, bb.ID, ids[1], testDeviceTwo).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("reattached device indexing timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := read(alice, ""); len(got.Tiles) == 0 {
		t.Fatal("restored synthetic device absent")
	}
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"action":"suspend"}`), browserSession(bob)), 200)
	requireStatus(t, serviceRequest(s, "GET", base, "", bob, nil), 403)
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"action":"withdraw"}`), browserSession(bob)), 200)
	if got := read(alice, known); len(got.Tiles) != 0 {
		t.Fatal("withdrawn account retained cached contribution")
	}
	requireStatus(t, serviceRequest(s, "GET", base, "", "", nil), 401)
}

func TestIndependentSharedCacheBoundsAndStalePublication(t *testing.T) {
	now := time.Unix(1000, 0)
	cache := newSharedMapCache(2, 10)
	a, b, c := sharedMapCacheKey{account: "a"}, sharedMapCacheKey{account: "b"}, sharedMapCacheKey{account: "c"}
	cache.put(a, []byte("aaaa"), now)
	cache.put(b, []byte("bbbb"), now)
	if _, ok := cache.get(a, now); !ok {
		t.Fatal("entry a missing")
	}
	cache.put(c, []byte("cccc"), now)
	if _, ok := cache.get(b, now); ok {
		t.Fatal("least recently used entry retained")
	}
	if _, ok := cache.get(a, now); !ok {
		t.Fatal("recent entry evicted")
	}
	cache.put(b, []byte("01234567890"), now)
	if _, ok := cache.get(b, now); ok {
		t.Fatal("oversized entry cached")
	}
	if _, ok := cache.get(a, now.Add(sharedMapCacheAge)); ok {
		t.Fatal("expired entry reused")
	}
	cache.clear()
	if cache.order.Len() != 0 || cache.bytes != 0 {
		t.Fatal("cache clear failed")
	}

	s := &service{communityGeneration: 1, sharedMaps: newSharedMapCache(2, 100)}
	ctx := context.WithValue(context.Background(), communityGenerationKey{}, uint64(1))
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		_, err := s.sharedMapResult(ctx, a, func() (compressedMapResponse, error) { close(started); <-release; return []byte("obsolete"), nil })
		done <- err
	}()
	<-started
	s.communityPublication.Lock()
	s.communityGeneration++
	s.sharedMaps.clear()
	s.communityPublication.Unlock()
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	a.generation = 1
	if _, ok := s.sharedMaps.get(a, time.Now()); ok {
		t.Fatal("stale work repopulated cache after revocation")
	}
}

func TestIndependentPersonalMapVersionTracksIndexAndMutations(t *testing.T) {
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
	read := func(token, query string) mapIndexResponse {
		t.Helper()
		r := serviceRequest(s, "GET", "/api/v1/map/version"+query, "", token, nil)
		requireStatus(t, r, 200)
		if !strings.Contains(r.Header().Get("Cache-Control"), "no-store") {
			t.Fatal("version must not be cached")
		}
		var result mapIndexResponse
		if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	requireStatus(t, serviceRequest(s, "GET", "/api/v1/map/version", "", "", nil), 401)
	requireStatus(t, serviceRequest(s, "GET", "/api/v1/map/version?quality=invalid", "", alice, nil), 400)
	before := read(alice, "")
	bobBefore := read(bob, "")
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{22}$`).MatchString(before.CacheScope) || before.CacheScope == bobBefore.CacheScope {
		t.Fatal("cache scopes must be opaque and distinct per account")
	}
	otherService := newService(db, config{}, dir, true)
	otherResponse := serviceRequest(otherService, "GET", "/api/v1/map/version", "", alice, nil)
	requireStatus(t, otherResponse, 200)
	var otherState mapIndexResponse
	if err := json.Unmarshal(otherResponse.Body.Bytes(), &otherState); err != nil {
		t.Fatal(err)
	}
	otherService.stopMapIndex()
	if otherState.CacheScope == before.CacheScope || otherState.Revision != before.Revision {
		t.Fatal("a new process scope must differ even when revision is identical")
	}
	uuid := "a1160000-0000-4000-8000-000000000001"
	archive := mapFixture(t, uuid, "synthetic", "22801", 30, 10, time.Now().Add(-time.Hour).UnixMilli())
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", alice, archive, authDevice(testDeviceOne)), 201)
	deadline := time.Now().Add(30 * time.Second)
	var indexed mapIndexResponse
	for {
		indexed = read(alice, "?quality=1")
		if !indexed.Indexing {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("synthetic indexing timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if indexed.Revision <= before.Revision {
		t.Fatal("upload did not change account revision")
	}
	if got := read(bob, ""); got != bobBefore {
		t.Fatalf("other account changed: %+v", got)
	}
	r := serviceRequest(s, "GET", "/api/v1/map?quality=1&resolution=12&bbox=6.55,46.78,6.65,46.82", "", alice, nil)
	requireStatus(t, r, 200)
	var mapState mapIndexResponse
	if err := json.Unmarshal(r.Body.Bytes(), &mapState); err != nil {
		t.Fatal(err)
	}
	legacyState := indexed
	legacyState.CacheScope = ""
	if mapState != legacyState {
		t.Fatalf("version and map differ: %+v %+v", mapState, indexed)
	}
	transportMap := serviceRequest(s, "GET", "/api/v1/map?quality=1&resolution=12&bbox=6.55,46.78,6.65,46.82&transport=tiles", "", alice, nil)
	requireStatus(t, transportMap, 200)
	var transportState mapIndexResponse
	if err := json.Unmarshal(transportMap.Body.Bytes(), &transportState); err != nil {
		t.Fatal(err)
	}
	if transportState.CacheScope != indexed.CacheScope {
		t.Fatal("map and version scopes differ")
	}
	// Stop only this test service's worker to deterministically exercise the
	// states seen between an indexing failure, a retry and completion.
	s.stopMapIndex()
	if _, err := db.Exec(`UPDATE map_quality_index SET failed=1 WHERE account_id=? AND uuid=?`, account.ID, uuid); err != nil {
		t.Fatal(err)
	}
	if got := read(alice, "?quality=1"); got.IndexFailures != 1 {
		t.Fatalf("quality failure not reported: %+v", got)
	}
	if got := read(alice, "?quality=0"); got.IndexFailures != 0 {
		t.Fatalf("quality failure leaked into plain map: %+v", got)
	}
	if _, err := db.Exec(`DELETE FROM map_quality_index WHERE account_id=? AND uuid=?`, account.ID, uuid); err != nil {
		t.Fatal(err)
	}
	if got := read(alice, "?quality=1"); !got.Indexing || got.PendingTrips != 1 {
		t.Fatalf("quality retry not reported: %+v", got)
	}
	if got := read(alice, "?quality=0"); got.Indexing || got.PendingTrips != 0 {
		t.Fatalf("plain map should be complete: %+v", got)
	}
	if _, err := db.Exec(`UPDATE map_projections SET failed=1 WHERE account_id=? AND uuid=?`, account.ID, uuid); err != nil {
		t.Fatal(err)
	}
	if got := read(alice, ""); got.IndexFailures != 1 {
		t.Fatalf("projection failure not reported: %+v", got)
	}
	if _, err := db.Exec(`DELETE FROM map_projections WHERE account_id=? AND uuid=?`, account.ID, uuid); err != nil {
		t.Fatal(err)
	}
	if got := read(alice, ""); !got.Indexing || got.PendingTrips != 1 {
		t.Fatalf("projection retry not reported: %+v", got)
	}
	requireStatus(t, serviceRequest(s, "PATCH", "/api/v1/portability/trips/"+uuid+"/device", "application/json", "", []byte(`{"deviceId":null}`), browserSession(alice)), 200)
	moved := read(alice, "")
	if moved.Revision <= indexed.Revision {
		t.Fatal("device reassignment did not advance revision")
	}
	requireStatus(t, serviceRequest(s, "DELETE", "/api/v1/trips/"+uuid, "application/json", "", []byte(`{"confirm":true}`), browserSession(alice)), http.StatusNoContent)
	deleted := read(alice, "")
	if deleted.Revision <= moved.Revision {
		t.Fatal("deletion did not advance revision")
	}
	importID := "a1160000-0000-4000-8000-000000000002"
	importArchive := mapFixture(t, importID, "synthetic", "22801", 20, 0, time.Now().Add(-time.Hour).UnixMilli())
	var body bytes.Buffer
	multipartBody := multipart.NewWriter(&body)
	part, err := multipartBody.CreateFormFile("archive", "synthetic.zip")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(importArchive); err != nil {
		t.Fatal(err)
	}
	if err := multipartBody.WriteField("assignments", fmt.Sprintf(`{"%s":null}`, importID)); err != nil {
		t.Fatal(err)
	}
	if err := multipartBody.Close(); err != nil {
		t.Fatal(err)
	}
	s.communityPublication.RLock()
	generation := s.communityGeneration
	s.communityPublication.RUnlock()
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/portability/import", multipartBody.FormDataContentType(), "", body.Bytes(), browserSession(alice)), 200)
	imported := read(alice, "")
	s.communityPublication.RLock()
	afterGeneration := s.communityGeneration
	s.communityPublication.RUnlock()
	if imported.Revision <= deleted.Revision || afterGeneration <= generation {
		t.Fatal("import must advance private revision and shared invalidation generation")
	}
}
