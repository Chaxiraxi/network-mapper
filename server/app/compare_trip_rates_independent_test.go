package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestIndependentComparisonReferenceTripRates(t *testing.T) {
	for _, tc := range []struct {
		name  string
		split bool
		mean  float64
	}{{"two-reference-trips", true, .2375}, {"one-reference-trip", false, .0875}} {
		t.Run(tc.name, func(t *testing.T) {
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
			var admin string
			if err := db.QueryRow("SELECT id FROM accounts WHERE username='alice'").Scan(&admin); err != nil {
				t.Fatal(err)
			}
			s := newService(db, config{communityAdminAccountID: admin}, dir, true)
			defer s.stopMapIndex()
			aa, alice := testLogin(t, s, "alice")
			bb, bob := testLogin(t, s, "bob")
			cc, carol := testLogin(t, s, "carol")
			start := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour).UnixMilli()
			hour := int64(time.Hour / time.Millisecond)
			type fixture struct {
				token, device, id, model, operator string
				sec, down                          int
				offset                             int64
			}
			fixtures := []fixture{
				{alice, testDeviceOne, "a1070000-0000-4000-8000-000000000001", "same", "22801", 10, 10, 0},
				{alice, testDeviceOne, "a1070000-0000-4000-8000-000000000002", "same", "22801", 290, 0, 30000},
				{alice, testDeviceOne, "a1070000-0000-4000-8000-000000000003", "same", "22801", 100, 10, 4 * hour},
				{alice, testDeviceTwo, "a1070000-0000-4000-8000-000000000004", "private-own", "22801", 100, 100, 0},
				{carol, testDeviceOne, "a1070000-0000-4000-8000-000000000005", "other", "22801", 3600, 0, 0},
				{bob, testDeviceOne, "a1070000-0000-4000-8000-000000000006", "same", "22801", 100, 20, 4 * hour},
				{carol, testDeviceOne, "a1070000-0000-4000-8000-000000000007", "other", "22801", 100, 20, 4 * hour},
				{bob, testDeviceTwo, "a1070000-0000-4000-8000-000000000008", "same", "22802", 100, 40, 0},
				{carol, testDeviceTwo, "a1070000-0000-4000-8000-000000000009", "other", "22802", 100, 60, 0},
			}
			if tc.split {
				fixtures = append(fixtures, fixture{bob, testDeviceOne, "a1070000-0000-4000-8000-000000000010", "same", "22801", 10, 10, 0}, fixture{bob, testDeviceOne, "a1070000-0000-4000-8000-000000000011", "same", "22801", 90, 0, 30000})
			} else {
				fixtures = append(fixtures, fixture{bob, testDeviceOne, "a1070000-0000-4000-8000-000000000010", "same", "22801", 100, 10, 0})
			}
			for _, f := range fixtures {
				archive := communityFixture(t, f.id, f.model, f.operator, f.sec, f.down, start+f.offset, "46.8")
				requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", f.token, archive, authDevice(f.device)), http.StatusCreated)
			}
			for _, id := range []string{aa.ID, bb.ID, cc.ID} {
				deadline := time.Now().Add(20 * time.Second)
				for {
					var n int
					if err := db.QueryRow(`SELECT count(*) FROM trips t LEFT JOIN map_projections p ON p.account_id=t.account_id AND p.uuid=t.uuid WHERE t.account_id=? AND p.uuid IS NULL`, id).Scan(&n); err != nil {
						t.Fatal(err)
					}
					if n == 0 {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("synthetic index timeout")
					}
					time.Sleep(20 * time.Millisecond)
				}
			}
			for _, token := range []string{alice, bob, carol} {
				requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"enabled":true}`), browserSession(token)), 200)
			}
			requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/thresholds", "application/json", "", []byte(`{"unfiltered":2,"operator":2,"period":2,"operatorPeriod":2}`), browserSession(alice)), 200)
			path := fmt.Sprintf("/api/v1/compare/map?resolution=12&bbox=6.59,46.79,6.67,46.81&deviceId=%s&mode=community", testDeviceOne)
			type group struct{ ReferenceRate, ReferenceMeanTripRate *float64 }
			type metrics struct {
				ObservedMs, OutageMs                                        int64
				ReferenceRate, ReferenceMeanTripRate                        *float64
				DiagnosticDetails                                           struct{ Rate, MeanTripRate *float64 }
				SameModel, OtherModels, SameModelOtherNetworks, AllNetworks *group
				OtherOperators                                              []struct {
					ID                          string
					Rate, ReferenceMeanTripRate float64
				}
			}
			read := func() struct {
				Summary metrics
				Cells   []metrics
			} {
				t.Helper()
				r := serviceRequest(s, "GET", path, "", alice, nil)
				requireStatus(t, r, 200)
				for _, x := range []string{bb.ID, cc.ID, "a1070000-", "private-own"} {
					if strings.Contains(r.Body.String(), x) {
						t.Fatal("private reference detail leaked")
					}
				}
				var v struct {
					Summary metrics
					Cells   []metrics
				}
				if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
					t.Fatal(err)
				}
				return v
			}
			result := read()
			if len(result.Cells) != 1 {
				t.Fatalf("one target cell expected: %d", len(result.Cells))
			}
			near := func(v *float64, want float64) bool { return v != nil && math.Abs(*v-want) < 1e-8 }
			for name, m := range map[string]metrics{"summary": result.Summary, "cell": result.Cells[0]} {
				if m.ObservedMs != 400000 || m.OutageMs != 20000 || !near(m.DiagnosticDetails.Rate, .05) || !near(m.DiagnosticDetails.MeanTripRate, 1.1/3) || !near(m.ReferenceRate, .0875) || !near(m.ReferenceMeanTripRate, tc.mean) {
					t.Fatalf("%s unequal rates: %+v", name, m)
				}
			}
			requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/thresholds", "application/json", "", []byte(`{"unfiltered":1,"operator":1,"period":1,"operatorPeriod":1}`), browserSession(alice)), 200)
			result = read()
			sameMean, allMean := .125, .275
			if tc.split {
				sameMean, allMean = .425, .375
			}
			for name, m := range map[string]metrics{"summary": result.Summary, "cell": result.Cells[0]} {
				for label, item := range map[string]struct {
					g          *group
					rate, mean float64
				}{
					"same": {m.SameModel, .125, sameMean}, "other": {m.OtherModels, .05, .05},
					"other-network": {m.SameModelOtherNetworks, .4, .4}, "all-networks": {m.AllNetworks, .275, allMean},
				} {
					if item.g == nil || !near(item.g.ReferenceRate, item.rate) || !near(item.g.ReferenceMeanTripRate, item.mean) {
						t.Fatalf("%s %s unexpected group: %+v", name, label, item.g)
					}
				}
				if len(m.OtherOperators) != 1 || m.OtherOperators[0].ID != "22802" || math.Abs(m.OtherOperators[0].Rate-.5) > 1e-8 || math.Abs(m.OtherOperators[0].ReferenceMeanTripRate-.5) > 1e-8 {
					t.Fatalf("%s other operators: %+v", name, m.OtherOperators)
				}
			}
			requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/thresholds", "application/json", "", []byte(`{"unfiltered":3,"operator":3,"period":3,"operatorPeriod":3}`), browserSession(alice)), 200)
			result = read()
			if result.Summary.ReferenceRate != nil || result.Summary.ReferenceMeanTripRate != nil {
				t.Fatal("two foreign accounts must not cross three-account threshold")
			}
		})
	}
}

func TestIndependentAcrossNetworksDeduplicatesTripAfterOperatorChange(t *testing.T) {
	same := hypothesisContext{operator: "22801", slot: 1, motion: 0, corridor: 0}
	other := hypothesisContext{operator: "22802", slot: 1, motion: 0, corridor: 0}
	makeDevice := func(account string, observed, outage float64, trip string) *comparisonDevice {
		return &comparisonDevice{account: account, model: "synthetic", comparisonTotals: comparisonTotals{observed: observed, outage: outage}, trips: map[string]comparisonTotals{trip: {observed: observed, outage: outage}}, hypothesisDays: map[int64]struct{}{1: {}}}
	}
	cell := hypothesisCell{reference: map[hypothesisContext]map[string]*comparisonDevice{
		same:  {"bob/device-a": makeDevice("bob", 10000, 10000, "same-trip"), "carol/device-b": makeDevice("carol", 3600000, 0, "other-trip")},
		other: {"bob/device-a": makeDevice("bob", 90000, 0, "same-trip")},
	}}
	merged := cell.acrossNetworks(same, true)
	baseline, ok := compareBaseline(merged, 2, true, anyComparisonDevice)
	if !ok || math.Abs(baseline.rate-.05) > 1e-9 || math.Abs(baseline.meanTripRate-.05) > 1e-9 {
		t.Fatalf("same trip switching operators must count once per device: %+v ok=%v", baseline, ok)
	}
	if len(merged["bob/device-a"].trips) != 1 || len(cell.reference[same]["bob/device-a"].trips) != 1 || cell.reference[same]["bob/device-a"].observed != 10000 {
		t.Fatal("merge mutated original source or duplicated trip")
	}
}
