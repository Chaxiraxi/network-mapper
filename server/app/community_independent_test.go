package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"
)

// All accounts, devices and locations in this test are synthetic.
func communityFixture(t *testing.T, uuid, model, operator string, seconds, down int, started int64, latitude string) []byte {
	t.Helper()
	original := mapFixture(t, uuid, model, operator, seconds, down, started)
	reader, err := zip.NewReader(bytes.NewReader(original), int64(len(original)))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	writer := zip.NewWriter(&out)
	for _, entry := range reader.File {
		in, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(in)
		_ = in.Close()
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(entry.Name, "observations.csv") {
			body = bytes.ReplaceAll(body, []byte("46.8"), []byte(latitude))
		}
		file, err := writer.Create(entry.Name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestCommunityIndependentConsentThresholdsAndIsolation(t *testing.T) {
	dir := t.TempDir()
	db, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, name := range []string{"alice", "bob", "carol", "dave"} {
		if err := createAccount(t.Context(), db, name, "synthetic-password"); err != nil {
			t.Fatal(err)
		}
	}
	var adminID string
	if err := db.QueryRow("SELECT id FROM accounts WHERE username='alice'").Scan(&adminID); err != nil {
		t.Fatal(err)
	}
	s := newService(db, config{communityAdminAccountID: adminID}, dir, true)
	aliceAccount, alice := testLogin(t, s, "alice")
	bobAccount, bob := testLogin(t, s, "bob")
	carolAccount, carol := testLogin(t, s, "carol")
	daveAccount, dave := testLogin(t, s, "dave")
	if aliceAccount.ID != adminID {
		t.Fatal("wrong synthetic administrator")
	}
	personal, err := issueCredential(t.Context(), db, bobAccount, "personal", "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	community := "/api/v1/community/map?resolution=8&bbox=6,46.7,7,47"
	for _, token := range []string{alice, bob, carol, personal} {
		requireStatus(t, serviceRequest(s, "GET", community, "", token, nil), http.StatusForbidden)
	}
	var initial struct{ Enabled, Eligible, Access bool }
	response := serviceRequest(s, "GET", "/api/v1/community/settings", "", alice, nil)
	requireStatus(t, response, 200)
	if err := json.Unmarshal(response.Body.Bytes(), &initial); err != nil {
		t.Fatal(err)
	}
	if initial.Enabled || initial.Eligible || initial.Access {
		t.Fatalf("community must start private: %+v", initial)
	}

	now := time.Now().UnixMilli()
	newStart := now - int64(24*time.Hour/time.Millisecond)
	oldStart := now - int64(100*24*time.Hour/time.Millisecond)
	uuidA := "b0000000-0000-4000-8000-000000000001"
	uuidB := "b0000000-0000-4000-8000-000000000002"
	uuidC := "b0000000-0000-4000-8000-000000000003"
	uuidPrivate := "b0000000-0000-4000-8000-000000000004"
	uuidOldA := "b0000000-0000-4000-8000-000000000005"
	uuidOldB := "b0000000-0000-4000-8000-000000000006"
	uuidUnknown := "b0000000-0000-4000-8000-000000000007"
	for _, f := range []struct {
		token, device, uuid, model, operator, lat string
		sec, down                                 int
		start                                     int64
	}{
		{alice, testDeviceOne, uuidA, "private-model-a", "22801", "46.8", 10, 1, newStart},
		{alice, testDeviceTwo, uuidB, "private-model-b", "22801", "46.8", 100, 90, newStart},
		{bob, testDeviceOne, uuidC, "private-model-c", "22801", "46.8", 10, 5, newStart},
		{carol, testDeviceOne, uuidPrivate, "private-model-secret", "22802", "46.8", 10, 10, newStart},
		{alice, testDeviceOne, uuidOldA, "private-model-a", "22801", "46.2", 10, 2, oldStart},
		{bob, testDeviceOne, uuidOldB, "private-model-c", "22801", "46.2", 10, 4, oldStart},
		{dave, "", uuidUnknown, "unassigned-model", "22801", "46.8", 10, 10, newStart},
	} {
		upload := serviceRequest(s, "POST", "/api/v1/trips", "application/zip", f.token,
			communityFixture(t, f.uuid, f.model, f.operator, f.sec, f.down, f.start, f.lat), authDevice(f.device))
		requireStatus(t, upload, http.StatusCreated)
	}
	// Uploads must schedule indexing without requiring a personal-map request.
	indexAccount := func(accountID string) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for {
			var pending int
			err := db.QueryRow(`SELECT count(*) FROM trips t LEFT JOIN map_projections p
				ON p.account_id=t.account_id AND p.uuid=t.uuid WHERE t.account_id=? AND p.uuid IS NULL`, accountID).Scan(&pending)
			if err != nil {
				t.Fatal(err)
			}
			if pending == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("indexing synthetic trips timed out")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	for _, accountID := range []string{aliceAccount.ID, bobAccount.ID, carolAccount.ID, daveAccount.ID} {
		indexAccount(accountID)
	}
	setEnabled := func(token string, enabled bool) {
		t.Helper()
		r := serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(fmt.Sprintf(`{"enabled":%t}`, enabled)), browserSession(token))
		requireStatus(t, r, 200)
	}
	setThreshold := func(token string, value int, expected int) {
		t.Helper()
		body := []byte(fmt.Sprintf(`{"unfiltered":%d,"operator":%d,"period":%d,"operatorPeriod":%d}`, value, value, value, value))
		requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/thresholds", "application/json", "", body, browserSession(token)), expected)
	}
	setEnabled(alice, true)
	setEnabled(dave, true)
	response = serviceRequest(s, "GET", "/api/v1/community/settings", "", dave, nil)
	requireStatus(t, response, 200)
	var unassigned struct{ Enabled, Eligible, Access bool }
	if err := json.Unmarshal(response.Body.Bytes(), &unassigned); err != nil {
		t.Fatal(err)
	}
	if !unassigned.Enabled || unassigned.Eligible || unassigned.Access {
		t.Fatalf("unassigned device cannot confer eligibility: %+v", unassigned)
	}
	requireStatus(t, serviceRequest(s, "GET", community, "", dave, nil), http.StatusForbidden)
	setThreshold(bob, 2, http.StatusForbidden)
	setThreshold(alice, 2, http.StatusOK)
	readAt := func(token, path string) struct {
		Cells []struct {
			Rate            *float64
			Trips, Accounts int
			Historical      bool
			LowReliability  bool
		}
	} {
		t.Helper()
		r := serviceRequest(s, "GET", path, "", token, nil)
		requireStatus(t, r, 200)
		for _, secret := range []string{uuidA, uuidB, uuidC, uuidPrivate, uuidUnknown, testDeviceOne, testDeviceTwo, "private-model", "unassigned-model", "alice", "bob", "carol", "dave"} {
			if strings.Contains(r.Body.String(), secret) {
				t.Fatalf("individual data exposed: %q", secret)
			}
		}
		var value struct {
			Cells []struct {
				Rate            *float64
				Trips, Accounts int
				Historical      bool
				LowReliability  bool
			}
		}
		if err := json.Unmarshal(r.Body.Bytes(), &value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	read := func(token, query string) struct {
		Cells []struct {
			Rate            *float64
			Trips, Accounts int
			Historical      bool
			LowReliability  bool
		}
	} {
		return readAt(token, community+query)
	}
	if got := read(alice, ""); len(got.Cells) != 0 {
		t.Fatalf("two devices from one account must not meet threshold: %+v", got.Cells)
	}
	setEnabled(bob, true)
	got := read(personal, "")
	if len(got.Cells) != 1 || got.Cells[0].Accounts != 2 || got.Cells[0].Trips != 3 || got.Cells[0].Rate == nil || math.Abs(*got.Cells[0].Rate-.5) > 1e-9 {
		t.Fatalf("wrong per-device weighted community result: %+v", got.Cells)
	}
	if !got.Cells[0].LowReliability {
		t.Fatal("two accounts must be marked low reliability")
	}
	old := readAt(alice, "/api/v1/community/map?resolution=12&bbox=6.5,46.15,6.7,46.25")
	if len(old.Cells) != 1 || !old.Cells[0].Historical || old.Cells[0].Rate == nil || math.Abs(*old.Cells[0].Rate-.3) > 1e-9 {
		t.Fatalf("historical fallback should use older admissible data: %+v", old.Cells)
	}
	oldPath := "/api/v1/community/map?resolution=12&bbox=6.5,46.15,6.7,46.25"
	for _, f := range []struct {
		token, device, uuid, model string
		down                       int
	}{
		{alice, testDeviceOne, "b0000000-0000-4000-8000-000000000008", "private-model-a", 1},
		{bob, testDeviceOne, "b0000000-0000-4000-8000-000000000009", "private-model-c", 5},
	} {
		upload := serviceRequest(s, "POST", "/api/v1/trips", "application/zip", f.token,
			communityFixture(t, f.uuid, f.model, "22801", 10, f.down, newStart, "46.2"), authDevice(f.device))
		requireStatus(t, upload, 201)
		if f.token == alice {
			indexAccount(aliceAccount.ID)
		} else {
			indexAccount(bobAccount.ID)
		}
		updated := readAt(alice, oldPath)
		if f.token == alice && len(updated.Cells) != 0 {
			t.Fatalf("recent measurements below threshold must hide old data: %+v", updated.Cells)
		}
		if f.token == bob && (len(updated.Cells) != 1 || updated.Cells[0].Historical || updated.Cells[0].Accounts != 2) {
			t.Fatalf("recent measurements from two accounts should replace historical fallback: %+v", updated.Cells)
		}
	}
	if got := read(alice, "&operator=22802"); len(got.Cells) != 0 {
		t.Fatalf("private operator leaked: %+v", got.Cells)
	}
	if got := read(alice, "&operator=22801"); len(got.Cells) != 1 {
		t.Fatalf("operator threshold: %+v", got.Cells)
	}
	operatorList := serviceRequest(s, "GET", "/api/v1/community/map/filters", "", alice, nil)
	requireStatus(t, operatorList, 200)
	if strings.Contains(operatorList.Body.String(), "22802") || !strings.Contains(operatorList.Body.String(), "22801") {
		t.Fatalf("unpublished or private operators exposed, or published operator missing: %s", operatorList.Body.String())
	}
	// Thresholds are evaluated after filters, independently for each category.
	categoryBody := []byte(`{"unfiltered":2,"operator":3,"period":3,"operatorPeriod":3}`)
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/thresholds", "application/json", "", categoryBody, browserSession(alice)), 200)
	if got := read(alice, ""); len(got.Cells) != 1 {
		t.Fatalf("unfiltered category unexpectedly hidden: %+v", got.Cells)
	}
	periodStart := time.Now().UTC().Truncate(24 * time.Hour).Add(-48 * time.Hour).UnixMilli()
	periodEnd := time.Now().UTC().Truncate(24 * time.Hour).Add(24 * time.Hour).UnixMilli()
	period := fmt.Sprintf("&fromMs=%d&toMs=%d", periodStart, periodEnd)
	for _, filter := range []string{"&operator=22801", period, "&operator=22801" + period} {
		if got := read(alice, filter); len(got.Cells) != 0 {
			t.Fatalf("filtered category below threshold %q: %+v", filter, got.Cells)
		}
	}
	for _, body := range []string{
		`{"unfiltered":2,"operator":3,"period":2,"operatorPeriod":2}`,
		`{"unfiltered":2,"operator":2,"period":3,"operatorPeriod":2}`,
	} {
		requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/thresholds", "application/json", "", []byte(body), browserSession(alice)), 200)
		if got := read(alice, "&operator=22801"+period); len(got.Cells) != 0 {
			t.Fatalf("combined filter must respect maximum of applicable thresholds: %+v", got.Cells)
		}
	}
	setThreshold(alice, 2, http.StatusOK)
	for _, filter := range []string{"&operator=22801", period, "&operator=22801" + period} {
		if got := read(alice, filter); len(got.Cells) != 1 {
			t.Fatalf("lowered threshold not applied to %q: %+v", filter, got.Cells)
		}
	}
	setThreshold(alice, 3, http.StatusOK)
	if got := read(alice, ""); len(got.Cells) != 0 {
		t.Fatalf("threshold change did not apply immediately: %+v", got.Cells)
	}
	setThreshold(alice, 2, http.StatusOK)
	setEnabled(bob, false)
	requireStatus(t, serviceRequest(s, "GET", community, "", personal, nil), http.StatusForbidden)
	if got := read(alice, ""); len(got.Cells) != 0 {
		t.Fatalf("revoked contribution remains visible: %+v", got.Cells)
	}
	for _, uuid := range []string{uuidA, uuidB, uuidOldA, "b0000000-0000-4000-8000-000000000008"} {
		requireStatus(t, serviceRequest(s, "DELETE", "/api/v1/trips/"+uuid, "application/json", "", []byte(`{"confirm":true}`), browserSession(alice)), 204)
	}
	requireStatus(t, serviceRequest(s, "GET", community, "", alice, nil), http.StatusForbidden)
}
