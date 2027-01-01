package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type blockedParticipationBody struct {
	input   io.Reader
	started chan struct{}
	resume  chan struct{}
}

func (b *blockedParticipationBody) Read(p []byte) (int, error) {
	if b.started != nil {
		close(b.started)
		b.started = nil
		<-b.resume
	}
	return b.input.Read(p)
}

func TestParticipationRevocationDuringSlowBodyAndRead(t *testing.T) {
	db, err := openStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := newService(db, config{}, t.TempDir(), true)
	defer s.stopMapIndex()
	if err := createAccount(t.Context(), db, "alice", "synthetic-password"); err != nil {
		t.Fatal(err)
	}
	_, token := testLogin(t, s, "alice")
	started := make(chan struct{})
	resume := make(chan struct{})
	body := &blockedParticipationBody{input: strings.NewReader(`{"action":"withdraw"}`), started: started, resume: resume}
	slow := httptest.NewRequest("PUT", "/api/v1/community/settings", body)
	slow.Header.Set("Content-Type", "application/json")
	browserSession(token)(slow)
	slowDone := make(chan struct{})
	go func() {
		s.ServeHTTP(httptest.NewRecorder(), slow)
		close(slowDone)
	}()
	t.Cleanup(func() { close(resume); <-slowDone })
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("slow body was never read")
	}
	reader := make(chan *http.Request, 1)
	capture := s.communityRead(func(_ http.ResponseWriter, r *http.Request, _ credential) {
		reader <- r
	})
	capture(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/v1/community/map", nil), credential{})
	revokeDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		revokeDone <- serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "",
			[]byte(`{"action":"withdraw"}`), browserSession(token))
	}()
	select {
	case response := <-revokeDone:
		requireStatus(t, response, http.StatusOK)
	case <-time.After(3 * time.Second):
		t.Fatal("withdrawal blocked by a request still reading its body")
	}
	outdated := httptest.NewRecorder()
	s.publishCommunity(outdated, <-reader, map[string]bool{"obsolete": true})
	requireStatus(t, outdated, http.StatusConflict)
}

func TestSuspensionIndependentFrozenShareAndAccess(t *testing.T) {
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
	a, alice := testLogin(t, s, "alice")
	b, bob := testLogin(t, s, "bob")
	personal, err := issueCredential(t.Context(), db, a, "personal", "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Add(-24 * time.Hour).UnixMilli()
	ids := []string{"a9100000-0000-4000-8000-000000000001", "a9100000-0000-4000-8000-000000000002", "a9100000-0000-4000-8000-000000000003"}
	upload := func(tok, id string, down int, device string) {
		t.Helper()
		archive := mapFixture(t, id, "synthetic", "22801", 10, down, start)
		requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", tok, archive, authDevice(device)), http.StatusCreated)
	}
	upload(alice, ids[0], 1, testDeviceOne)
	upload(bob, ids[1], 9, testDeviceOne)
	indexed := func(account string) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for {
			var n int
			if err := db.QueryRow(`SELECT count(*) FROM trips t LEFT JOIN map_projections p ON p.account_id=t.account_id AND p.uuid=t.uuid WHERE t.account_id=? AND p.uuid IS NULL`, account).Scan(&n); err != nil {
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
	indexed(a.ID)
	indexed(b.ID)
	enabled := func(tok string, on bool) {
		t.Helper()
		body, _ := json.Marshal(map[string]bool{"enabled": on})
		requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", body, browserSession(tok)), 200)
	}
	enabled(alice, true)
	enabled(bob, true)
	path := "/api/v1/community/map?resolution=12&bbox=6.5,46.75,6.7,46.85"
	rate := func() float64 {
		t.Helper()
		r := serviceRequest(s, "GET", path, "", bob, nil)
		requireStatus(t, r, 200)
		var v struct {
			Cells []struct {
				Rate     *float64
				Accounts int
			}
		}
		if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		if len(v.Cells) != 1 || v.Cells[0].Rate == nil {
			t.Fatalf("unexpected aggregate %+v", v.Cells)
		}
		return *v.Cells[0].Rate
	}
	closeTo := func(got, want float64) {
		t.Helper()
		if math.Abs(got-want) > 1e-9 {
			t.Fatalf("rate %v want %v", got, want)
		}
	}
	closeTo(rate(), .5)
	action := func(tok, what string) *httptest.ResponseRecorder {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"action": what})
		return serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", body, browserSession(tok))
	}
	r := action(alice, "suspend")
	requireStatus(t, r, 200)
	var state struct {
		Participation   string
		SuspendedAtMs   *int64
		Enabled, Access bool
	}
	if err := json.Unmarshal(r.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.Participation != "suspended" || state.SuspendedAtMs == nil || state.Enabled || state.Access {
		t.Fatalf("suspended state %+v", state)
	}
	again := action(alice, "suspend")
	requireStatus(t, again, 200)
	var repeat struct{ SuspendedAtMs *int64 }
	if err := json.Unmarshal(again.Body.Bytes(), &repeat); err != nil {
		t.Fatal(err)
	}
	if repeat.SuspendedAtMs == nil || *repeat.SuspendedAtMs != *state.SuspendedAtMs {
		t.Fatal("repeat suspension shifted snapshot")
	}
	// Move only the synthetic cutoff to deterministic observation boundaries.
	if _, err := db.Exec(`UPDATE community_suspensions SET cutoff_ms=? WHERE account_id=?`, start+5000, a.ID); err != nil {
		t.Fatal(err)
	}
	closeTo(rate(), .55) // Alice 1/5 + Bob 9/10, equal device weight.
	if _, err := db.Exec(`UPDATE community_suspensions SET cutoff_ms=? WHERE account_id=?`, start+4999, a.ID); err != nil {
		t.Fatal(err)
	}
	closeTo(rate(), .575) // The segment ending at exactly +5s is excluded.
	if _, err := db.Exec(`UPDATE community_suspensions SET cutoff_ms=? WHERE account_id=?`, *state.SuspendedAtMs, a.ID); err != nil {
		t.Fatal(err)
	}
	closeTo(rate(), .5)
	for _, token := range []string{alice, personal} {
		requireStatus(t, serviceRequest(s, "GET", path, "", token, nil), 403)
		requireStatus(t, serviceRequest(s, "GET", "/api/v1/community/map/filters", "", token, nil), 403)
		compare := fmt.Sprintf("/api/v1/compare/map?resolution=12&bbox=6.5,46.75,6.7,46.85&deviceId=%s&mode=community", testDeviceOne)
		requireStatus(t, serviceRequest(s, "GET", compare, "", token, nil), 403)
	}
	upload(alice, ids[2], 10, testDeviceOne)
	indexed(a.ID)
	closeTo(rate(), .5)
	lateID := "a9100000-0000-4000-8000-000000000004"
	lateArchive := mapFixture(t, lateID, "synthetic", "22801", 10, 0, start-int64(10*24*time.Hour/time.Millisecond))
	var form bytes.Buffer
	mw := multipart.NewWriter(&form)
	part, err := mw.CreateFormFile("archive", "synthetic.zip")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write(lateArchive); err != nil {
		t.Fatal(err)
	}
	if err := mw.WriteField("assignments", fmt.Sprintf(`{"%s":%q}`, lateID, testDeviceOne)); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/portability/import", mw.FormDataContentType(), "", form.Bytes(), browserSession(alice)), 200)
	indexed(a.ID)
	closeTo(rate(), .5)
	requireStatus(t, serviceRequest(s, "DELETE", "/api/v1/trips/"+lateID, "application/json", "", []byte(`{"confirm":true}`), browserSession(alice)), 204)
	requireStatus(t, serviceRequest(s, "PATCH", "/api/v1/portability/trips/"+ids[0]+"/device", "application/json", "", []byte(`{"deviceId":null}`), browserSession(alice)), 200)
	closeTo(rate(), .9)
	requireStatus(t, serviceRequest(s, "PATCH", "/api/v1/portability/trips/"+ids[0]+"/device", "application/json", "", []byte(fmt.Sprintf(`{"deviceId":%q}`, testDeviceOne)), browserSession(alice)), 200)
	indexed(a.ID)
	closeTo(rate(), .9)
	requireStatus(t, action(alice, "enable"), 200)
	closeTo(rate(), .725)
	requireStatus(t, action(alice, "suspend"), 200)
	requireStatus(t, serviceRequest(s, "DELETE", "/api/v1/trips/"+ids[0], "application/json", "", []byte(`{"confirm":true}`), browserSession(alice)), 204)
	closeTo(rate(), .95)
	requireStatus(t, serviceRequest(s, "DELETE", "/api/v1/trips/"+ids[2], "application/json", "", []byte(`{"confirm":true}`), browserSession(alice)), 204)
	closeTo(rate(), .9)
	requireStatus(t, action(alice, "withdraw"), 200)
	closeTo(rate(), .9)
}

func TestSuspensionIndependentDifferencingRiskWithTwoAccountThreshold(t *testing.T) {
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
	defer s.stopMapIndex()
	accounts := make([]string, 3)
	tokens := make([]string, 3)
	for i, name := range []string{"alice", "bob", "carol"} {
		a, tok := testLogin(t, s, name)
		accounts[i] = a.ID
		tokens[i] = tok
	}
	day := time.Now().UTC().Truncate(24 * time.Hour)
	for i := 0; i < 3; i++ {
		start := day.Add(-24 * time.Hour).Add(3 * time.Hour)
		if i == 2 {
			start = day.Add(-72 * time.Hour).Add(3 * time.Hour)
		}
		id := fmt.Sprintf("a9200000-0000-4000-8000-%012d", i+1)
		down := []int{1, 9, 2}[i]
		requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", tokens[i], mapFixture(t, id, "synthetic", "22801", 10, down, start.UnixMilli()), authDevice(testDeviceOne)), 201)
	}
	for _, id := range accounts {
		deadline := time.Now().Add(15 * time.Second)
		for {
			var n int
			if err := db.QueryRow(`SELECT count(*) FROM trips t LEFT JOIN map_projections p ON p.account_id=t.account_id AND p.uuid=t.uuid WHERE t.account_id=? AND p.uuid IS NULL`, id).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("index timeout")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	for _, tok := range tokens {
		requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"enabled":true}`), browserSession(tok)), 200)
	}
	thresholds := []byte(`{"unfiltered":2,"operator":2,"period":2,"operatorPeriod":2}`)
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/thresholds", "application/json", "", thresholds, browserSession(tokens[0])), 200)
	base := "/api/v1/community/map?resolution=12&bbox=6.5,46.75,6.7,46.85"
	get := func(path string) (float64, int) {
		t.Helper()
		r := serviceRequest(s, "GET", path, "", tokens[0], nil)
		requireStatus(t, r, 200)
		var v struct {
			Cells []struct {
				Rate     *float64
				Accounts int
			}
		}
		if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		if len(v.Cells) != 1 || v.Cells[0].Rate == nil {
			t.Fatalf("expected publishable aggregate %+v", v.Cells)
		}
		return *v.Cells[0].Rate, v.Cells[0].Accounts
	}
	broad, nBroad := get(base)
	narrow, nNarrow := get(fmt.Sprintf("%s&fromMs=%d&toMs=%d", base, day.Add(-48*time.Hour).UnixMilli(), day.UnixMilli()))
	if math.Abs(broad-.4) > 1e-9 || math.Abs(narrow-.5) > 1e-9 || nBroad != 3 || nNarrow != 2 {
		t.Fatalf("unexpected overlap: broad %v/%d narrow %v/%d", broad, nBroad, narrow, nNarrow)
	}
	// Two individually publishable overlapping groups differ by one account; document residual inference risk.
}

func TestSuspensionIndependentLegacyConsentDoesNotResurrectSnapshot(t *testing.T) {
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
	defer s.stopMapIndex()
	account, token := testLogin(t, s, "alice")
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"enabled":true}`), browserSession(token)), 200)
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"action":"suspend"}`), browserSession(token)), 200)
	if _, err := db.Exec("INSERT INTO community_consent(account_id) VALUES(?)", account.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DELETE FROM community_consent WHERE account_id=?", account.ID); err != nil {
		t.Fatal(err)
	}
	var suspended, frozen int
	if err := db.QueryRow("SELECT count(*) FROM community_suspensions WHERE account_id=?", account.ID).Scan(&suspended); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT count(*) FROM community_frozen_trips WHERE account_id=?", account.ID).Scan(&frozen); err != nil {
		t.Fatal(err)
	}
	if suspended != 0 || frozen != 0 {
		t.Fatalf("legacy enable/disable left suspension %d or frozen rows %d", suspended, frozen)
	}
	result := serviceRequest(s, "GET", "/api/v1/community/settings", "", token, nil)
	requireStatus(t, result, 200)
	var state struct{ Participation string }
	if err := json.Unmarshal(result.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.Participation != "off" {
		t.Fatalf("legacy state %q", state.Participation)
	}
}
