package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestConsentThresholdsIndependentStaleAndStateChanges(t *testing.T) {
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
	_, alice := testLogin(t, s, "alice")
	bobAccount, bob := testLogin(t, s, "bob")
	personal, err := issueCredential(t.Context(), db, bobAccount, "personal", "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	const old = `{"unfiltered":2,"operator":3,"period":4,"operatorPeriod":5}`
	const next = `{"unfiltered":6,"operator":7,"period":8,"operatorPeriod":9}`
	setThresholds := func(raw string) {
		t.Helper()
		requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/thresholds", "application/json", "", []byte(raw), browserSession(alice)), 200)
	}
	act := func(action, thresholds string) *http.Response {
		t.Helper()
		body := fmt.Sprintf(`{"action":%q`, action)
		if thresholds != "" {
			body += `,"expectedThresholds":` + thresholds
		}
		body += `}`
		return serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(body), browserSession(bob)).Result()
	}
	read := func() struct {
		Enabled       bool
		Participation string
		Thresholds    communityThresholds
	} {
		t.Helper()
		r := serviceRequest(s, "GET", "/api/v1/community/settings", "", bob, nil)
		requireStatus(t, r, 200)
		var state struct {
			Enabled       bool
			Participation string
			Thresholds    communityThresholds
		}
		if err := json.Unmarshal(r.Body.Bytes(), &state); err != nil {
			t.Fatal(err)
		}
		return state
	}
	setThresholds(old)
	if status := act("enable", old).StatusCode; status != 200 {
		t.Fatalf("initial activation: %d", status)
	}
	setThresholds(next)
	if state := read(); !state.Enabled || state.Thresholds.Unfiltered != 6 || state.Thresholds.OperatorPeriod != 9 {
		t.Fatalf("admin change must preserve existing consent: %+v", state)
	}
	if status := act("enable", old).StatusCode; status != 200 {
		t.Fatalf("already active must be idempotent: %d", status)
	}
	if status := act("suspend", old).StatusCode; status != 200 {
		t.Fatalf("suspend: %d", status)
	}
	if status := act("enable", old).StatusCode; status != 409 {
		t.Fatalf("stale resume must conflict: %d", status)
	}
	if state := read(); state.Enabled || state.Participation != "suspended" || state.Thresholds.OperatorPeriod != 9 {
		t.Fatalf("stale resume changed state or thresholds: %+v", state)
	}
	if status := act("enable", next).StatusCode; status != 200 {
		t.Fatalf("resume after review: %d", status)
	}
	if status := act("withdraw", `{"unfiltered":9999,"operator":9999,"period":9999,"operatorPeriod":9999}`).StatusCode; status != 200 {
		t.Fatalf("withdraw: %d", status)
	}
	if status := act("enable", old).StatusCode; status != 409 {
		t.Fatalf("stale activation from off must conflict: %d", status)
	}
	if state := read(); state.Enabled || state.Participation != "off" || state.Thresholds.Unfiltered != 6 || state.Thresholds.OperatorPeriod != 9 {
		t.Fatalf("stale activation changed state or overwritten admin update: %+v", state)
	}
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", personal,
		[]byte(`{"action":"enable","expectedThresholds":`+next+`}`)), 403)
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "",
		[]byte(`{"enabled":true}`), browserSession(bob)), 200)
}

func TestPrivacyPageIndependentPublicAndPrefix(t *testing.T) {
	for _, prefix := range []string{"", "/synthetic"} {
		t.Run(fmt.Sprintf("prefix-%d", len(prefix)), func(t *testing.T) {
			dir := t.TempDir()
			db, err := openStore(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			s := newService(db, config{basePath: prefix}, dir, true)
			defer s.stopMapIndex()
			r := serviceRequest(s, "GET", prefix+"/confidentialite", "", "", nil)
			requireStatus(t, r, 200)
			if !strings.Contains(strings.ToLower(r.Header().Get("Cache-Control")), "no-store") || r.Header().Get("Content-Security-Policy") == "" {
				t.Fatalf("missing private-cache or CSP protections: %v", r.Header())
			}
			text := r.Body.String()
			for _, want := range []string{"Politique de confidentialité", "Chaxiraxi", "1er janvier 2027", "administrateur"} {
				if !strings.Contains(text, want) {
					t.Errorf("public page lacks %q", want)
				}
			}
			for _, forbidden := range []string{"tile.openstreetmap.org", "https://fonts.googleapis.com", "<iframe"} {
				if strings.Contains(text, forbidden) {
					t.Errorf("privacy page embeds third-party resource %q", forbidden)
				}
			}
			alias := serviceRequest(s, "GET", prefix+"/assets/confidentialite.html", "", "", nil)
			requireStatus(t, alias, http.StatusPermanentRedirect)
			if got := alias.Header().Get("Location"); got != prefix+"/confidentialite" {
				t.Fatalf("privacy alias redirect = %q", got)
			}
		})
	}
}

func TestConsentThresholdsIndependentConcurrentAdminChange(t *testing.T) {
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
	_, alice := testLogin(t, s, "alice")
	_, bob := testLogin(t, s, "bob")
	const a = `{"unfiltered":2,"operator":3,"period":4,"operatorPeriod":5}`
	const b = `{"unfiltered":6,"operator":7,"period":8,"operatorPeriod":9}`
	for run := 0; run < 10; run++ {
		requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"action":"withdraw"}`), browserSession(bob)), 200)
		requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/thresholds", "application/json", "", []byte(a), browserSession(alice)), 200)
		start := make(chan struct{})
		activation, update := make(chan int, 1), make(chan int, 1)
		go func() {
			<-start
			r := serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"action":"enable","expectedThresholds":`+a+`}`), browserSession(bob))
			activation <- r.Code
		}()
		go func() {
			<-start
			r := serviceRequest(s, "PUT", "/api/v1/community/thresholds", "application/json", "", []byte(b), browserSession(alice))
			update <- r.Code
		}()
		close(start)
		activationStatus, updateStatus := <-activation, <-update
		if updateStatus != 200 || (activationStatus != 200 && activationStatus != 409) {
			t.Fatalf("run %d concurrent update=%d activation=%d", run, updateStatus, activationStatus)
		}
		r := serviceRequest(s, "GET", "/api/v1/community/settings", "", bob, nil)
		requireStatus(t, r, 200)
		var state struct {
			Enabled    bool
			Thresholds communityThresholds
		}
		if err := json.Unmarshal(r.Body.Bytes(), &state); err != nil {
			t.Fatal(err)
		}
		if state.Thresholds.Unfiltered != 6 || state.Thresholds.OperatorPeriod != 9 || state.Enabled != (activationStatus == 200) {
			t.Fatalf("run %d lost update or mutated rejected consent: %+v activation=%d", run, state, activationStatus)
		}
	}
}
