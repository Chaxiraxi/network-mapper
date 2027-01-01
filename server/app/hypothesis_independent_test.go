package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestHypothesisIndependentHierarchicalPrivacy(t *testing.T) {
	cases := []struct {
		name                                                     string
		target, same, other, otherNetworkSame, otherNetworkOther int
		expected                                                 string
	}{
		{"phone", 70, 10, 20, 0, 0, "phone"},
		{"model", 60, 50, 10, 0, 0, "phone_model"},
		{"operator", 70, 50, 60, 10, 10, "operator"},
		{"local", 70, 50, 60, 40, 40, "local_coverage"},
		{"uncertain", 70, 50, 60, 0, 0, "undetermined"},
		{"different_time", 70, 10, 20, 0, 0, "undetermined"},
		{"historical", 70, 10, 20, 0, 0, "undetermined"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			db, err := openStore(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			names := []string{"alice", "bob", "carol", "dave", "eve"}
			for _, name := range names {
				if err := createAccount(t.Context(), db, name, "synthetic-password"); err != nil {
					t.Fatal(err)
				}
			}
			var adminID string
			if err := db.QueryRow("SELECT id FROM accounts WHERE username='alice'").Scan(&adminID); err != nil {
				t.Fatal(err)
			}
			s := newService(db, config{communityAdminAccountID: adminID}, dir, true)
			tokens := make([]string, 5)
			ids := make([]string, 5)
			for i, name := range names {
				a, tok := testLogin(t, s, name)
				tokens[i] = tok
				ids[i] = a.ID
			}
			start := time.Now().UTC().Truncate(4 * time.Hour).Add(-30 * time.Minute).UnixMilli()
			if tc.name == "historical" {
				start -= int64(101 * 24 * time.Hour / time.Millisecond)
			}
			groups := []struct {
				model, operator string
				down            int
			}{{"shared-model", "22801", tc.target}, {"shared-model", "22801", tc.same}, {"other-model", "22801", tc.other}, {"shared-model", "22802", tc.otherNetworkSame}, {"other-model", "22802", tc.otherNetworkOther}}
			for i, g := range groups {
				if i >= 3 && (tc.name == "phone" || tc.name == "model" || tc.name == "uncertain" || tc.name == "different_time" || tc.name == "historical") {
					continue
				}
				uuid := fmt.Sprintf("f0000000-0000-4000-8000-%012d", i+1)
				tripStart := start
				if tc.name == "different_time" && i > 0 {
					tripStart -= int64(4 * time.Hour / time.Millisecond)
				}
				fixture := communityFixture(t, uuid, g.model, g.operator, 100, g.down, tripStart, "46.8")
				requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", tokens[i], fixture, authDevice(testDeviceOne)), http.StatusCreated)
			}
			for _, id := range ids {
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
						t.Fatal("projection timeout")
					}
					time.Sleep(20 * time.Millisecond)
				}
			}
			for _, token := range tokens {
				requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"enabled":true}`), browserSession(token)), 200)
			}
			path := fmt.Sprintf("/api/v1/compare/map?resolution=12&bbox=6.5,46.75,6.7,46.85&deviceId=%s&mode=community", testDeviceOne)
			if tc.name == "historical" {
				day := time.UnixMilli(start).UTC().Truncate(24 * time.Hour)
				path += fmt.Sprintf("&fromMs=%d&toMs=%d", day.UnixMilli(), day.Add(24*time.Hour).UnixMilli())
			}
			r := serviceRequest(s, "GET", path, "", tokens[0], nil)
			requireStatus(t, r, 200)
			for _, secret := range append(ids[1:], "shared-model", "other-model") {
				if strings.Contains(r.Body.String(), secret) {
					t.Fatalf("reference detail leaked: %q", secret)
				}
			}
			var out struct {
				Summary struct {
					Hypothesis *struct {
						Kind         string
						RecentOnly   bool
						ComparableMs int64
					}
				}
				Cells []struct {
					Hypothesis *struct {
						Kind         string
						RecentOnly   bool
						ComparableMs int64
					}
				}
			}
			if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			if out.Summary.Hypothesis == nil || out.Summary.Hypothesis.Kind != tc.expected || !out.Summary.Hypothesis.RecentOnly {
				t.Fatalf("summary hypothesis = %+v, want %s", out.Summary.Hypothesis, tc.expected)
			}
			if len(out.Cells) != 1 || out.Cells[0].Hypothesis == nil || out.Cells[0].Hypothesis.Kind != tc.expected {
				t.Fatalf("cell hypothesis %+v, want %s", out.Cells, tc.expected)
			}
			thresholds := []byte(`{"unfiltered":2,"operator":2,"period":2,"operatorPeriod":2}`)
			requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/thresholds", "application/json", "", thresholds, browserSession(tokens[0])), 200)
			limited := serviceRequest(s, "GET", path, "", tokens[0], nil)
			requireStatus(t, limited, 200)
			var restricted struct {
				Summary struct{ Hypothesis *struct{ Kind string } }
			}
			if err := json.Unmarshal(limited.Body.Bytes(), &restricted); err != nil {
				t.Fatal(err)
			}
			if restricted.Summary.Hypothesis == nil || restricted.Summary.Hypothesis.Kind != "undetermined" {
				t.Fatalf("individual subgroups under threshold must not support a hypothesis: %+v", restricted)
			}
			personal := strings.Replace(path, "mode=community", "mode=personal", 1)
			pr := serviceRequest(s, "GET", personal, "", tokens[0], nil)
			requireStatus(t, pr, 200)
			var p struct{ Summary struct{ Hypothesis any } }
			if err := json.Unmarshal(pr.Body.Bytes(), &p); err != nil {
				t.Fatal(err)
			}
			if p.Summary.Hypothesis != nil {
				t.Fatal("private comparison must not report hypothesis")
			}
		})
	}
}

func TestHypothesisIndependentTimeMotionDirection(t *testing.T) {
	p := mercator(46.8, 6.6)
	east := mercator(46.8, 6.601)
	west := mercator(46.8, 6.599)
	at := float64(time.Date(2026, 12, 29, 2, 0, 0, 0, time.UTC).UnixMilli())
	makeObs := func(a, b mapPoint, start float64) comparisonObservation {
		return comparisonObservation{operator: "22801", mapFragment: mapFragment{a: a, b: b, start: start, end: start + 1000}}
	}
	stationary := hypothesisContextFor(makeObs(p, p, at))
	otherTime := hypothesisContextFor(makeObs(p, p, at+float64(4*time.Hour/time.Millisecond)))
	movingEast := hypothesisContextFor(makeObs(p, east, at))
	movingWest := hypothesisContextFor(makeObs(p, west, at))
	if stationary == otherTime || stationary == movingEast || movingEast == movingWest {
		t.Fatalf("contexts must separate UTC slot, motion, and direction: %+v %+v %+v %+v", stationary, otherTime, movingEast, movingWest)
	}
}
