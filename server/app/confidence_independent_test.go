package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestConfidenceIndependentDeduplicatesAcrossCellsAndDays(t *testing.T) {
	dir := t.TempDir()
	db, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	names := []string{"alice", "bob", "carol", "dave"}
	for _, name := range names {
		if err := createAccount(t.Context(), db, name, "synthetic-password"); err != nil {
			t.Fatal(err)
		}
	}
	s := newService(db, config{}, dir, true)
	tokens := make([]string, 4)
	ids := make([]string, 4)
	for i, n := range names {
		a, tok := testLogin(t, s, n)
		tokens[i] = tok
		ids[i] = a.ID
	}
	for day := 1; day <= 3; day++ {
		start := time.Now().UTC().Truncate(24 * time.Hour).Add(-time.Duration(day) * 24 * time.Hour).Add(2 * time.Hour).UnixMilli()
		for i := range names {
			model := "shared-model"
			down := 30
			if i == 0 {
				down = 210
			}
			if i == 2 {
				model = "other-model"
				down = 60
			}
			uuid := fmt.Sprintf("a1000000-0000-4000-8000-%012d", day*10+i)
			fixture := communityFixture(t, uuid, model, "22801", 300, down, start, "46.8")
			fixture = qualityMovedFixture(t, fixture)
			requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", tokens[i], fixture, authDevice(testDeviceOne)), http.StatusCreated)
		}
	}
	for _, id := range ids {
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
	for _, tok := range tokens {
		requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"enabled":true}`), browserSession(tok)), 200)
	}
	path := fmt.Sprintf("/api/v1/compare/map?resolution=16&bbox=6.599,46.799,6.601,46.806&deviceId=%s&mode=community", testDeviceOne)
	r := serviceRequest(s, "GET", path, "", tokens[0], nil)
	requireStatus(t, r, 200)
	type hypothesis struct {
		Kind, Confidence          string
		Days, Trips, Accounts     int
		Supporting, Contradicting []string
	}
	var out struct {
		Summary struct{ Hypothesis *hypothesis }
		Cells   []struct{ Hypothesis *hypothesis }
	}
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	h := out.Summary.Hypothesis
	if h == nil || h.Kind != "phone" || h.Confidence != "moderate" || h.Days != 3 || h.Trips != 9 || h.Accounts != 3 {
		t.Fatalf("expected unique 3 days, 9 ref trips, 3 accounts and moderate confidence, got %+v", h)
	}
	if len(out.Cells) < 2 {
		t.Fatalf("expected multiple cells, got %d", len(out.Cells))
	}
	found := false
	for _, code := range h.Supporting {
		if code == "individual_gap" {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing supporting evidence: %+v", h)
	}
	// Many reference days cannot turn one personal trip/day into strong confidence.
	for _, day := range []int{2, 3} {
		uuid := fmt.Sprintf("a1000000-0000-4000-8000-%012d", day*10)
		requireStatus(t, serviceRequest(s, "DELETE", "/api/v1/trips/"+uuid, "application/json", "", []byte(`{"confirm":true}`), browserSession(tokens[0])), 204)
	}
	oneTrip := serviceRequest(s, "GET", path, "", tokens[0], nil)
	requireStatus(t, oneTrip, 200)
	var limited struct {
		Summary struct{ Hypothesis *hypothesis }
	}
	if err := json.Unmarshal(oneTrip.Body.Bytes(), &limited); err != nil {
		t.Fatal(err)
	}
	if limited.Summary.Hypothesis == nil || limited.Summary.Hypothesis.Confidence != "low" {
		t.Fatalf("one personal trip must cap confidence: %+v", limited.Summary.Hypothesis)
	}
	limitation := false
	for _, code := range limited.Summary.Hypothesis.Contradicting {
		if code == "personal_recurrence_limited" {
			limitation = true
		}
	}
	if !limitation {
		t.Fatalf("missing personal recurrence explanation: %+v", limited.Summary.Hypothesis)
	}
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"enabled":false}`), browserSession(tokens[2])), 200)
	response := serviceRequest(s, "GET", path, "", tokens[0], nil)
	requireStatus(t, response, 200)
	var revoked struct {
		Summary struct{ Hypothesis *hypothesis }
	}
	if err := json.Unmarshal(response.Body.Bytes(), &revoked); err != nil {
		t.Fatal(err)
	}
	if revoked.Summary.Hypothesis == nil || revoked.Summary.Hypothesis.Kind != "undetermined" || revoked.Summary.Hypothesis.Confidence != "none" {
		t.Fatalf("revoked other-model group must remove confidence: %+v", revoked.Summary.Hypothesis)
	}
}

func TestConfidenceIndependentThresholdsAndContradictions(t *testing.T) {
	sources := hypothesisSources{days: map[int64]struct{}{}, trips: map[string]struct{}{}, accounts: map[string]struct{}{}}
	for i := 0; i < 7; i++ {
		sources.days[int64(i)] = struct{}{}
	}
	for i := 0; i < 14; i++ {
		sources.trips[fmt.Sprint(i)] = struct{}{}
	}
	for i := 0; i < 5; i++ {
		sources.accounts[fmt.Sprint(i)] = struct{}{}
	}
	for _, tc := range []struct {
		share, ms float64
		want      string
	}{{.85, 600000, "high"}, {.849, 600000, "moderate"}, {.85, 599999, "moderate"}, {.75, 180000, "moderate"}, {.749, 180000, "low"}, {.75, 179999, "low"}} {
		if got := hypothesisConfidence(tc.share, tc.ms, sources); got != tc.want {
			t.Fatalf("share %v duration %v: got %s, want %s", tc.share, tc.ms, got, tc.want)
		}
	}
	res := (hypothesisEvidence{comparable: 100000, votes: map[string]float64{hypothesisPhone: 70000, hypothesisOperator: 20000}, incomplete: true, sources: map[string]hypothesisSources{hypothesisPhone: sources}}).response()
	if res.Confidence != "low" || res.Kind != "phone" {
		t.Fatalf("mixed evidence should lower confidence: %+v", res)
	}
	need := map[string]bool{"conflicting_patterns": false, "mixed_comparable_evidence": false, "same_network_groups_unavailable": false}
	for _, code := range res.Contradicting {
		if _, ok := need[code]; ok {
			need[code] = true
		}
	}
	for code, seen := range need {
		if !seen {
			t.Fatalf("missing contradiction %s: %+v", code, res)
		}
	}
	noReference := (hypothesisEvidence{}).response()
	if noReference.Confidence != "none" || noReference.Kind != "undetermined" || len(noReference.Contradicting) != 1 || noReference.Contradicting[0] != "no_comparable_reference" {
		t.Fatalf("no reference: %+v", noReference)
	}
}
