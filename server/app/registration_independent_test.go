package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestRegistrationIndependentPolicyAndInvitationAtomicity(t *testing.T) {
	dir := t.TempDir()
	db, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"admin", "member"} {
		if err := createAccount(t.Context(), db, name, "synthetic-password"); err != nil {
			t.Fatal(err)
		}
	}
	var adminID string
	if err := db.QueryRow("SELECT id FROM accounts WHERE username='admin'").Scan(&adminID); err != nil {
		t.Fatal(err)
	}
	s := newService(db, config{communityAdminAccountID: adminID}, dir, true)
	_, admin := testLogin(t, s, "admin")
	_, member := testLogin(t, s, "member")
	registration := func() string {
		t.Helper()
		r := serviceRequest(s, "GET", "/api/v1/auth/registration", "", "", nil)
		requireStatus(t, r, 200)
		var v struct{ Mode string }
		if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v.Mode
	}
	if mode := registration(); mode != "closed" {
		t.Fatalf("initial mode %q", mode)
	}
	requireStatus(t, serviceRequest(s, "GET", "/api/v1/admin/registration", "", member, nil), 403)
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/admin/registration", "application/json", "", []byte(`{"mode":"open"}`), browserSession(member)), 403)
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/admin/registration", "application/json", admin, []byte(`{"mode":"open"}`)), 403)
	register := func(name, code string) *httptest.ResponseRecorder {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"username": name, "password": "synthetic-password", "invitation": code})
		return serviceRequest(s, "POST", "/api/v1/auth/register", "application/json", "", body, func(r *http.Request) { r.Header.Set(webHeader, "1") })
	}
	requireStatus(t, register("closed-user", ""), 403)
	setMode := func(mode string) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"mode": mode})
		requireStatus(t, serviceRequest(s, "PUT", "/api/v1/admin/registration", "application/json", "", body, browserSession(admin)), 200)
	}
	setMode("invite")
	if registration() != "invite" {
		t.Fatal("invite mode not applied")
	}
	invite := func() (string, string) {
		t.Helper()
		r := serviceRequest(s, "POST", "/api/v1/admin/invitations", "application/json", "", []byte(`{"expiresInHours":24}`), browserSession(admin))
		requireStatus(t, r, 201)
		var v struct{ ID, Code string }
		if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		if v.ID == "" || v.Code == "" {
			t.Fatal("missing synthetic invitation")
		}
		return v.ID, v.Code
	}
	id, code := invite()
	requireStatus(t, register("member", code), 409)
	var wg sync.WaitGroup
	results := make(chan int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) { defer wg.Done(); results <- register(fmt.Sprintf("synthetic-user-%d", i), code).Code }(i)
	}
	wg.Wait()
	close(results)
	counts := map[int]int{}
	for status := range results {
		counts[status]++
	}
	if counts[201] != 1 || counts[403] != 1 {
		t.Fatalf("invitation concurrency counts: %+v", counts)
	}
	requireStatus(t, register("reused", code), 403)
	invitations := serviceRequest(s, "GET", "/api/v1/admin/invitations", "", "", nil, browserSession(admin))
	requireStatus(t, invitations, 200)
	if bytes.Contains(invitations.Body.Bytes(), []byte(code)) {
		t.Fatal("invitation code exposed after creation")
	}
	revokedID, revoked := invite()
	requireStatus(t, serviceRequest(s, "DELETE", "/api/v1/admin/invitations/"+revokedID, "", "", nil, browserSession(admin)), 204)
	requireStatus(t, register("revoked-user", revoked), 403)
	expiredID, expired := invite()
	if _, err := db.Exec(`UPDATE registration_invitations SET created_ms=1,expires_ms=2 WHERE id=?`, expiredID); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, register("expired-user", expired), 403)
	var used any
	if err := db.QueryRow(`SELECT used_ms FROM registration_invitations WHERE id=?`, expiredID).Scan(&used); err != nil {
		t.Fatal(err)
	}
	if used != nil {
		t.Fatal("expired code consumed")
	}
	_, failureCode := invite()
	if _, err := db.Exec(`CREATE TRIGGER synthetic_registration_failure BEFORE INSERT ON accounts WHEN NEW.username='failure-user' BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`); err != nil {
		t.Fatal(err)
	}
	if failed := register("failure-user", failureCode); failed.Code < 500 {
		t.Fatalf("expected failed transaction, got %d", failed.Code)
	}
	if _, err := db.Exec(`DROP TRIGGER synthetic_registration_failure`); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, register("retry-user", failureCode), 201)
	_, openCode := invite()
	_ = id
	s.stopMapIndex()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s = newService(db, config{communityAdminAccountID: adminID}, dir, true)
	defer s.stopMapIndex()
	if registration() != "invite" {
		t.Fatal("mode not persisted across reopen")
	}
	setMode("open")
	newUser := register("open-user", openCode)
	requireStatus(t, newUser, 201)
	if newUser.Header().Get("Set-Cookie") != "" {
		t.Fatal("registration created a session without login")
	}
	_, newToken := testLogin(t, s, "open-user")
	settings := serviceRequest(s, "GET", "/api/v1/community/settings", "", newToken, nil)
	requireStatus(t, settings, 200)
	var state struct{ Enabled, Eligible, Access, Admin bool }
	if err := json.Unmarshal(settings.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.Enabled || state.Eligible || state.Access || state.Admin {
		t.Fatalf("new account has unexpected access: %+v", state)
	}
	requireStatus(t, serviceRequest(s, "GET", "/api/v1/community/map?resolution=8&bbox=6,46,7,47", "", newToken, nil), 403)
	setMode("invite")
	requireStatus(t, register("code-still-valid", openCode), 201)
}
