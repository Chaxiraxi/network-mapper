package main

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"
)

func TestIndependentWorkerInputBudgets(t *testing.T) {
	newCollector := func() *mapWorkerCollector {
		return newMapWorkerCollector([32]byte{1}, "synthetic-account", &qualityAreas{})
	}
	cell := mapCellID{12, 100, 100}
	t.Run("pieces", func(t *testing.T) {
		collector := newCollector()
		for i := 0; i < 16000; i++ {
			fragment := mapTripFragment{uuid: "synthetic-trip", deviceID: "synthetic-device",
				mapFragment: mapFragment{start: float64(2 * i), end: float64(2*i + 1)}}
			collector.add(cell, fragment, 1)
		}
		if collector.rejected {
			t.Fatal("16000 valid pieces must fit")
		}
		collector.add(cell, mapTripFragment{uuid: "synthetic-trip", deviceID: "synthetic-device",
			mapFragment: mapFragment{start: 32000, end: 32001}}, 1)
		if !collector.rejected || collector.cells != nil {
			t.Fatal("piece overflow must discard all inputs")
		}
	})
	t.Run("scanned", func(t *testing.T) {
		collector := newCollector()
		for i := 0; i < 32000; i++ {
			fragment := mapTripFragment{uuid: "synthetic-trip", deviceID: "synthetic-device",
				mapFragment: mapFragment{start: float64(i), end: float64(i + 1)}}
			collector.add(cell, fragment, 1)
		}
		if collector.rejected {
			t.Fatal("32000 coalesced fragments must fit")
		}
		collector.add(cell, mapTripFragment{uuid: "synthetic-trip", deviceID: "synthetic-device",
			mapFragment: mapFragment{start: 32000, end: 32001}}, 1)
		if !collector.rejected || collector.cells != nil {
			t.Fatal("scan overflow must discard all inputs")
		}
	})
}

// These archives contain fictional trajectories only. Compare the compact
// client inputs with the independent legacy API rather than deriving expected
// numbers from the new implementation.
func TestIndependentClientMapInputsAndAccountIsolation(t *testing.T) {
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
	for _, f := range []struct {
		token, device, uuid string
		seconds, outage     int
	}{
		{alice, testDeviceOne, "a1150000-0000-4000-8000-000000000001", 10, 10},
		{alice, testDeviceOne, "a1150000-0000-4000-8000-000000000002", 90, 0},
		{alice, "", "a1150000-0000-4000-8000-000000000003", 10, 10},
		{bob, testDeviceTwo, "a1150000-0000-4000-8000-000000000004", 30, 30},
	} {
		archive := mapFixture(t, f.uuid, "synthetic", "22801", f.seconds, f.outage, start)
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
				t.Fatal("synthetic indexing timeout")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	base := "/api/v1/map?resolution=12&adaptive=0&bbox=6.55,46.78,6.65,46.82&quality=1"
	legacy := serviceRequest(s, "GET", base, "", alice, nil)
	requireStatus(t, legacy, 200)
	var old struct {
		Cells []struct {
			ObservedMs, OutageMs int64
			Rate, MeanTripRate   *float64
		}
	}
	if err := json.Unmarshal(legacy.Body.Bytes(), &old); err != nil {
		t.Fatal(err)
	}
	if len(old.Cells) != 1 || old.Cells[0].ObservedMs != 110000 || old.Cells[0].OutageMs != 20000 || old.Cells[0].Rate == nil || math.Abs(*old.Cells[0].Rate-.1) > 1e-8 || old.Cells[0].MeanTripRate == nil || math.Abs(*old.Cells[0].MeanTripRate-.5) > 1e-8 {
		t.Fatalf("fixture legacy result %+v", old.Cells)
	}
	response := serviceRequest(s, "GET", base+"&transport=tiles&compute=client", "", alice, nil)
	requireStatus(t, response, 200)
	if strings.Contains(response.Body.String(), "a1150000-0000-4000-8000-") || strings.Contains(response.Body.String(), testDeviceOne) || strings.Contains(response.Body.String(), testDeviceTwo) {
		t.Fatal("raw identifiers exposed in client payload")
	}
	var payload struct {
		Compute      string `json:"compute"`
		InputVersion int    `json:"inputVersion"`
		Tiles        []struct {
			Cells []struct {
				ID    string `json:"id"`
				Input struct {
					Pieces    [][]any `json:"pieces"`
					Incidents [][]any `json:"incidents"`
				} `json:"input"`
			} `json:"cells"`
		} `json:"tiles"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Compute != "client" || payload.InputVersion != 1 {
		t.Fatalf("missing client contract %+v", payload)
	}
	var observed, outage float64
	identified, unknown := map[string]bool{}, false
	for _, tile := range payload.Tiles {
		for _, cell := range tile.Cells {
			for _, piece := range cell.Input.Pieces {
				if len(piece) != 6 {
					t.Fatalf("invalid synthetic piece %+v", piece)
				}
				duration, ok := piece[4].(float64)
				if !ok {
					t.Fatal("missing duration")
				}
				observed += duration
				if value, ok := piece[5].(float64); ok {
					outage += duration * value
				} else {
					t.Fatal("missing outage flag")
				}
				if piece[1] == nil {
					unknown = true
				} else if id, ok := piece[1].(string); ok {
					identified[id] = true
				} else {
					t.Fatal("invalid opaque device")
				}
			}
		}
	}
	if math.Abs(observed-110000) > 1e-6 || math.Abs(outage-20000) > 1e-6 || len(identified) != 1 || !unknown {
		t.Fatalf("bad inputs observed=%v outage=%v devices=%d unknown=%v", observed, outage, len(identified), unknown)
	}
	cellID := payload.Tiles[0].Cells[0].ID
	detail := serviceRequest(s, "GET", "/api/v1/map/cell?quality=1&cell="+cellID, "", alice, nil)
	requireStatus(t, detail, 200)
	var detailBody struct {
		Cell struct {
			Rate *float64 `json:"rate"`
			Mean *float64 `json:"meanTripRate"`
		} `json:"cell"`
		Devices []json.RawMessage `json:"devices"`
	}
	if err := json.Unmarshal(detail.Body.Bytes(), &detailBody); err != nil {
		t.Fatal(err)
	}
	if detailBody.Cell.Rate == nil || math.Abs(*detailBody.Cell.Rate-.1) > 1e-8 || detailBody.Cell.Mean == nil || math.Abs(*detailBody.Cell.Mean-.5) > 1e-8 || len(detailBody.Devices) != 2 {
		t.Fatalf("legacy device detail must remain available: %+v", detailBody)
	}
	requireStatus(t, serviceRequest(s, "GET", base+"&transport=tiles&compute=client", "", "", nil), 401)
	other := serviceRequest(s, "GET", base+"&transport=tiles&compute=client", "", bob, nil)
	requireStatus(t, other, 200)
	var bobPayload struct {
		Tiles []struct {
			Cells []struct {
				Input struct {
					Pieces [][]any `json:"pieces"`
				} `json:"input"`
			} `json:"cells"`
		} `json:"tiles"`
	}
	if err := json.Unmarshal(other.Body.Bytes(), &bobPayload); err != nil {
		t.Fatal(err)
	}
	var bobObserved float64
	for _, tile := range bobPayload.Tiles {
		for _, cell := range tile.Cells {
			for _, piece := range cell.Input.Pieces {
				bobObserved += piece[4].(float64)
			}
		}
	}
	if math.Abs(bobObserved-30000) > 1e-6 {
		t.Fatalf("other account observed duration %v, want 30000", bobObserved)
	}
	wide := serviceRequest(s, "GET", "/api/v1/map?resolution=0&bbox=-180,-85,180,85&transport=tiles&compute=client", "", alice, nil)
	requireStatus(t, wide, 200)
	var fallback struct {
		Compute string `json:"compute"`
	}
	if err := json.Unmarshal(wide.Body.Bytes(), &fallback); err != nil {
		t.Fatal(err)
	}
	if fallback.Compute != "server" || strings.Contains(wide.Body.String(), `"pieces"`) {
		t.Fatal("wide viewport must return bounded server summary")
	}
	community := "/api/v1/community/map?resolution=12&bbox=6.55,46.78,6.65,46.82&transport=tiles&compute=client"
	requireStatus(t, serviceRequest(s, "GET", community, "", alice, nil), 403)
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"enabled":true}`), browserSession(alice)), 200)
	requireStatus(t, serviceRequest(s, "GET", community, "", alice, nil), 400)
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"enabled":true}`), browserSession(bob)), 200)
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/thresholds", "application/json", "", []byte(`{"unfiltered":1,"operator":1,"period":1,"operatorPeriod":1}`), browserSession(alice)), 200)
	compare := "/api/v1/compare/map?resolution=12&adaptive=0&bbox=6.55,46.78,6.65,46.82&deviceId=" + testDeviceOne + "&mode=community"
	legacyComparison := serviceRequest(s, "GET", compare, "", alice, nil)
	requireStatus(t, legacyComparison, 200)
	clientComparison := serviceRequest(s, "GET", compare+"&transport=tiles&compute=client", "", alice, nil)
	requireStatus(t, clientComparison, 200)
	if strings.Contains(clientComparison.Body.String(), "a1150000-0000-4000-8000-000000000004") || strings.Contains(clientComparison.Body.String(), testDeviceTwo) {
		t.Fatal("comparison exposed another account's raw identifiers")
	}
	var before, after struct {
		Compute      string `json:"compute"`
		InputVersion int    `json:"inputVersion"`
		Summary      struct {
			ReferenceRate *float64 `json:"referenceRate"`
			Expected      *float64 `json:"expectedOutageMs"`
			Excess        *float64 `json:"excessOutageMs"`
			Input         *struct {
				ComparableMs       float64 `json:"comparableMs"`
				ComparableOutageMs float64 `json:"comparableOutageMs"`
			} `json:"comparisonInput"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(legacyComparison.Body.Bytes(), &before); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(clientComparison.Body.Bytes(), &after); err != nil {
		t.Fatal(err)
	}
	if after.Compute != "client" || after.InputVersion != 1 || after.Summary.Input == nil || after.Summary.Expected != nil || after.Summary.Excess != nil {
		t.Fatal("invalid comparison client contract")
	}
	if after.Summary.ReferenceRate == nil || before.Summary.Expected == nil || before.Summary.Excess == nil {
		t.Fatal("synthetic comparison must have a publishable reference")
	}
	{
		expected := after.Summary.Input.ComparableMs * *after.Summary.ReferenceRate
		if math.Abs(expected-*before.Summary.Expected) > 1e-6 || math.Abs(after.Summary.Input.ComparableOutageMs-expected-*before.Summary.Excess) > 1e-6 {
			t.Fatal("comparison input does not reproduce legacy result")
		}
	}
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"enabled":false}`), browserSession(alice)), 200)
	requireStatus(t, serviceRequest(s, "GET", compare+"&transport=tiles&compute=client", "", alice, nil), 403)
}
