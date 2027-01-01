package main

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

const fixtureUUID = "02e8832a-8211-401a-be53-3f81f5388a55"

func fixtureArchive(t *testing.T, status, device string, localID int) []byte {
	t.Helper()
	var result bytes.Buffer
	z := zip.NewWriter(&result)
	prefix := fmt.Sprintf("session-%d/", localID)
	metadata, err := z.Create(prefix + "metadata.json")
	if err != nil {
		t.Fatal(err)
	}
	err = json.NewEncoder(metadata).Encode(map[string]any{
		"formatVersion": 1, "uuid": fixtureUUID, "id": localID,
		"startedUtcMs": 1750000000000, "endedUtcMs": 1750000004000,
		"status": status, "profile": map[string]string{"device": device},
	})
	if err != nil {
		t.Fatal(err)
	}
	observations, err := z.Create(prefix + "observations.csv")
	if err != nil {
		t.Fatal(err)
	}
	records := csv.NewWriter(observations)
	if err := records.Write([]string{"id", "utcMs", "elapsedNanos", "kind", "json"}); err != nil {
		t.Fatal(err)
	}
	var seq int
	add := func(ms int64, kind, values string) {
		seq++
		err := records.Write([]string{strconv.Itoa(localID + seq), strconv.FormatInt(1750000000000+ms-1000, 10), strconv.FormatInt(ms*1000000, 10), kind, values})
		if err != nil {
			t.Fatal(err)
		}
	}
	for i, state := range []string{"online", "outage", "online", "online", "online"} {
		add(int64(i+1)*1000, "sample", fmt.Sprintf(`{"status":%q,"latitude":46.%d,"longitude":7.13,"accuracy":5}`, state, i))
		if i == 3 {
			add(4000, "measurement_gap", `{"startElapsedMs":3500,"endElapsedMs":4500,"kind":"probes"}`)
		}
	}
	records.Flush()
	if err := records.Error(); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return result.Bytes()
}

func serviceRequest(s *service, method, path, media, token string, input []byte, options ...func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(input))
	if media != "" {
		req.Header.Set("Content-Type", media)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for _, apply := range options {
		apply(req)
	}
	recorder := httptest.NewRecorder()
	s.ServeHTTP(recorder, req)
	return recorder
}

func requireStatus(t *testing.T, response *httptest.ResponseRecorder, expected int) {
	t.Helper()
	if response.Code != expected {
		t.Fatalf("HTTP %d, expected %d: %s", response.Code, expected, response.Body.String())
	}
}

func testLogin(t *testing.T, s *service, username string) (account, string) {
	t.Helper()
	response := serviceRequest(s, "POST", "/api/v1/auth/login", "application/json", "", []byte(fmt.Sprintf(`{"username":%q,"password":"synthetic-password"}`, username)))
	requireStatus(t, response, 200)
	var body struct {
		account
		Token string
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || !validUUID(body.ID) || body.Token == "" {
		t.Fatalf("invalid login response: %v", err)
	}
	return body.account, body.Token
}

func TestTripUploadAtomicIsolationAndPersistence(t *testing.T) {
	dir := t.TempDir()
	db, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if db != nil {
			db.Close()
		}
	})
	for _, username := range []string{"alice", "bob"} {
		if err := createAccount(t.Context(), db, username, "synthetic-password"); err != nil {
			t.Fatal(err)
		}
	}
	config := config{serverID: "integration"}
	s := newService(db, config, dir, true)
	alice, aliceToken := testLogin(t, s, "alice")
	_, bobToken := testLogin(t, s, "bob")
	upload := func(token string, archive []byte) *httptest.ResponseRecorder {
		return serviceRequest(s, "POST", "/api/v1/trips", "application/zip", token, archive)
	}
	detailPath := "/api/v1/trips/" + fixtureUUID
	archive := fixtureArchive(t, "interrupted", "Synthetic phone", 1)
	requireStatus(t, upload("", archive), 401)
	requireStatus(t, upload(aliceToken, archive[:len(archive)-10]), 422)
	requireStatus(t, upload(aliceToken, fixtureArchive(t, "active", "Synthetic phone", 1)), 422)
	requireStatus(t, serviceRequest(s, "GET", detailPath, "", aliceToken, nil), 404)
	requireStatus(t, upload(aliceToken, archive), 201)
	response := upload(aliceToken, fixtureArchive(t, "interrupted", "Synthetic phone", 99))
	requireStatus(t, response, 200)
	if !strings.Contains(response.Body.String(), "already_exists") {
		t.Fatal("missing idempotent acknowledgement")
	}
	requireStatus(t, upload(aliceToken, fixtureArchive(t, "completed", "Synthetic phone", 1)), 409)
	requireStatus(t, serviceRequest(s, "GET", detailPath, "", bobToken, nil), 404)
	requireStatus(t, upload(bobToken, fixtureArchive(t, "completed", "Second phone", 1)), 201)

	s.stopMapIndex()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	s = newService(db, config, dir, true)
	t.Cleanup(s.stopMapIndex)
	response = serviceRequest(s, "GET", detailPath, "", aliceToken, nil)
	requireStatus(t, response, 200)
	var trip tripDetail
	if err := json.Unmarshal(response.Body.Bytes(), &trip); err != nil {
		t.Fatal(err)
	}
	if trip.Status != "interrupted" || trip.ObservedMs != 3000 || trip.OutageMs != 1000 ||
		trip.OutageCount != 1 || len(trip.Points) != 5 || trip.Outages[0] != (interval{1000, 2000}) {
		t.Fatalf("unexpected analytics: %+v", trip)
	}
	var raw []byte
	if err := db.QueryRow("SELECT content FROM archive_chunks WHERE account_id=? AND uuid=? AND chunk=0", alice.ID, fixtureUUID).
		Scan(&raw); err != nil || !bytes.Equal(archive, raw) {
		t.Fatalf("raw ZIP not preserved: %v", err)
	}
	response = serviceRequest(s, "GET", "/api/v1/trips", "", aliceToken, nil)
	requireStatus(t, response, 200)
	var history struct{ Trips []tripSummary }
	if err := json.Unmarshal(response.Body.Bytes(), &history); err != nil || len(history.Trips) != 1 {
		t.Fatalf("history has duplicates: %v", err)
	}
}

func TestCredentialLifecycleAndSpeedCompatibility(t *testing.T) {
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
	s := newService(db, config{serverID: "integration", token: "legacy-test-credential"}, dir, true)
	requireStatus(t, serviceRequest(s, "GET", "/v1/ping", "", "legacy-test-credential", nil), 204)
	requireStatus(t, serviceRequest(s, "GET", "/api/v1/auth/me", "", "legacy-test-credential", nil), 401)
	requireStatus(t, serviceRequest(s, "GET", "/api/v1/trips", "", "legacy-test-credential", nil), 401)
	a, token := testLogin(t, s, "alice")
	_, bobToken := testLogin(t, s, "bob")
	paths := []string{"/api/v1/auth/me", "/v1/capabilities", "/v1/ping"}
	for _, route := range paths {
		requireStatus(t, serviceRequest(s, "GET", route, "", "", nil), 401)
		response := serviceRequest(s, "GET", route, "", token, nil)
		if route == "/v1/ping" {
			requireStatus(t, response, 204)
		} else {
			requireStatus(t, response, 200)
		}
	}
	withCookie := func(value string, header bool) func(*http.Request) {
		return func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: value})
			if header {
				r.Header.Set(webHeader, "1")
			}
		}
	}
	tokens := "/api/v1/auth/tokens"
	body := []byte(`{"label":"Test phone"}`)
	requireStatus(t, serviceRequest(s, "POST", tokens, "application/json", "", body, withCookie(token, false)), 403)
	result := serviceRequest(s, "POST", tokens, "application/json", "", body, withCookie(token, true))
	requireStatus(t, result, 201)
	var issued map[string]string
	if err := json.Unmarshal(result.Body.Bytes(), &issued); err != nil {
		t.Fatal(err)
	}
	personal := issued["token"]
	requireStatus(t, serviceRequest(s, "GET", "/v1/ping", "", personal, nil), 204)
	requireStatus(t, serviceRequest(s, "POST", tokens, "application/json", personal, body), 403)
	var id string
	if err := db.QueryRow("SELECT id FROM credentials WHERE account_id=? AND kind='personal'", a.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, serviceRequest(s, "DELETE", tokens+"/"+id, "", "", nil, withCookie(bobToken, true)), 404)
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/auth/logout", "", personal, nil), 204)
	requireStatus(t, serviceRequest(s, "GET", "/v1/ping", "", personal, nil), 204)
	requireStatus(t, serviceRequest(s, "DELETE", tokens+"/"+id, "", "", nil, withCookie(token, true)), 204)
	requireStatus(t, serviceRequest(s, "GET", "/v1/ping", "", personal, nil), 401)
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/auth/logout", "", token, nil), 204)
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/auth/logout", "", token, nil), 204)
	requireStatus(t, serviceRequest(s, "GET", "/api/v1/auth/me", "", token, nil), 401)
}

type failingArchive struct{ done bool }

func (s *failingArchive) Read(p []byte) (int, error) {
	if s.done {
		return 0, errors.New("synthetic read failure")
	}
	s.done = true
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

func TestTripRollbackOnArchiveWriteFailure(t *testing.T) {
	dir := t.TempDir()
	db, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := createAccount(t.Context(), db, "alice", "synthetic-password"); err != nil {
		t.Fatal(err)
	}
	a, ok, err := checkPassword(t.Context(), db, "alice", "synthetic-password")
	if !ok || err != nil {
		t.Fatal("password could not be verified")
	}
	s := newService(db, config{}, dir, false)
	archive := fixtureArchive(t, "completed", "Synthetic phone", 1)
	trip, digest, err := parseArchive(t.Context(), bytes.NewReader(archive), int64(len(archive)), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.saveTrip(context.Background(), a.ID, trip, digest, &failingArchive{}); err == nil || err == io.EOF {
		t.Fatal("expected write failure")
	}
	var id string
	if err := db.QueryRow("SELECT uuid FROM trips").Scan(&id); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("partial trip committed")
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM archive_chunks").Scan(&count); err != nil || count != 0 {
		t.Fatal("partial archive committed")
	}
}
