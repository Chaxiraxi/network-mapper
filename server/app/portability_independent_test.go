package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func portabilityBatchFixture(t *testing.T, archives ...[]byte) []byte {
	t.Helper()
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for i, archive := range archives {
		r, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range r.File {
			src, err := e.Open()
			if err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(src)
			src.Close()
			if err != nil {
				t.Fatal(err)
			}
			parts := strings.SplitN(e.Name, "/", 2)
			dst, err := w.Create(fmt.Sprintf("session-%d/%s", i+1, parts[1]))
			if err != nil {
				t.Fatal(err)
			}
			if _, err = dst.Write(data); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
func TestPortabilityIndependentBatchAtomicityAndIsolation(t *testing.T) {
	dir := t.TempDir()
	db, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, n := range []string{"alice", "bob"} {
		if err := createAccount(t.Context(), db, n, "synthetic-password"); err != nil {
			t.Fatal(err)
		}
	}
	s := newService(db, config{}, dir, true)
	defer s.stopMapIndex()
	account, alice := testLogin(t, s, "alice")
	_, bob := testLogin(t, s, "bob")
	start := time.Now().UTC().Add(-24 * time.Hour).UnixMilli()
	ids := []string{"a8300000-0000-4000-8000-000000000001", "a8300000-0000-4000-8000-000000000002", "a8300000-0000-4000-8000-000000000003"}
	archives := make([][]byte, 3)
	for i, id := range ids {
		archives[i] = mapFixture(t, id, "synthetic-model", "22801", 10, i, start+int64(i)*10000)
	}
	archives[2] = communityFixture(t, ids[2], "synthetic-model", "22801", 10, 2, start+20000, "46.2")
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", alice, archives[0], authDevice(testDeviceOne)), 201)
	seedB := mapFixture(t, "a8300000-0000-4000-8000-000000000004", "another-model", "22801", 10, 0, start+60000)
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", alice, seedB, authDevice(testDeviceTwo)), 201)
	batch := portabilityBatchFixture(t, archives[0], archives[1])
	preview := serviceRequest(s, "POST", "/api/v1/portability/preview", "application/zip", "", batch, browserSession(alice))
	requireStatus(t, preview, 200)
	var p struct {
		Trips []struct{ UUID, StatusOnServer, Attachment string }
	}
	if err := json.Unmarshal(preview.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	if len(p.Trips) != 2 {
		t.Fatalf("preview %d", len(p.Trips))
	}
	states := map[string]string{}
	attachments := map[string]string{}
	for _, trip := range p.Trips {
		states[trip.UUID] = trip.StatusOnServer
		attachments[trip.UUID] = trip.Attachment
	}
	if states[ids[0]] != "already_exists" || states[ids[1]] != "new" {
		t.Fatalf("preview statuses %+v", states)
	}
	if attachments[ids[1]] != "model" {
		t.Fatalf("Android archive with matching model must require confirmation: %+v", attachments)
	}
	var incomplete bytes.Buffer
	broken := zip.NewWriter(&incomplete)
	entry, err := broken.Create("session-1/metadata.json")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = entry.Write([]byte(`{"formatVersion":1}`))
	if err := broken.Close(); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/portability/preview", "application/zip", "", incomplete.Bytes(), browserSession(alice)), 422)
	var collision bytes.Buffer
	cw := zip.NewWriter(&collision)
	for _, archive := range [][]byte{archives[1], archives[2]} {
		zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range zr.File {
			r, err := item.Open()
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(r)
			r.Close()
			if err != nil {
				t.Fatal(err)
			}
			w, err := cw.Create(item.Name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = w.Write(body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := cw.Close(); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/portability/preview", "application/zip", "", collision.Bytes(), browserSession(alice)), 422)
	importBatch := func(token string, zipData []byte, assign string) *httptest.ResponseRecorder {
		t.Helper()
		var b bytes.Buffer
		w := multipart.NewWriter(&b)
		file, err := w.CreateFormFile("archive", "fixtures.zip")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = file.Write(zipData); err != nil {
			t.Fatal(err)
		}
		if err = w.WriteField("assignments", assign); err != nil {
			t.Fatal(err)
		}
		if err = w.Close(); err != nil {
			t.Fatal(err)
		}
		return serviceRequest(s, "POST", "/api/v1/portability/import", w.FormDataContentType(), "", b.Bytes(), browserSession(token))
	}
	assigns := fmt.Sprintf(`{"%s":%q}`, ids[1], testDeviceOne)
	imp := importBatch(alice, batch, assigns)
	requireStatus(t, imp, 200)
	var result struct{ Imported, Unchanged int }
	if err := json.Unmarshal(imp.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Imported != 1 || result.Unchanged != 1 {
		t.Fatalf("import %+v", result)
	}
	requireStatus(t, serviceRequest(s, "GET", "/api/v1/trips/"+ids[1], "", bob, nil), 404)
	exportBody, _ := json.Marshal(map[string]any{"uuids": []string{ids[0], ids[1]}})
	exp := serviceRequest(s, "POST", "/api/v1/portability/export", "application/json", "", exportBody, browserSession(alice))
	requireStatus(t, exp, 200)
	zr, err := zip.NewReader(bytes.NewReader(exp.Body.Bytes()), int64(exp.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	folders := map[string]bool{}
	for _, entry := range zr.File {
		folders[strings.SplitN(entry.Name, "/", 2)[0]] = true
	}
	if len(folders) != 2 {
		t.Fatalf("export has colliding session directories: %+v", folders)
	}
	recognized := serviceRequest(s, "POST", "/api/v1/portability/preview", "application/zip", "", exp.Body.Bytes(), browserSession(alice))
	requireStatus(t, recognized, 200)
	var own struct {
		Trips []struct{ Attachment, DeviceID string }
	}
	if err := json.Unmarshal(recognized.Body.Bytes(), &own); err != nil {
		t.Fatal(err)
	}
	for _, trip := range own.Trips {
		if trip.Attachment != "identified" || trip.DeviceID != testDeviceOne {
			t.Fatalf("known installation not recognized: %+v", trip)
		}
	}
	foreign := serviceRequest(s, "POST", "/api/v1/portability/preview", "application/zip", "", exp.Body.Bytes(), browserSession(bob))
	requireStatus(t, foreign, 200)
	var other struct {
		Trips []struct{ Attachment, DeviceID string }
	}
	if err := json.Unmarshal(foreign.Body.Bytes(), &other); err != nil {
		t.Fatal(err)
	}
	for _, trip := range other.Trips {
		if trip.Attachment == "identified" || trip.DeviceID != "" {
			t.Fatalf("foreign installation identified: %+v", trip)
		}
	}
	conflict := mapFixture(t, ids[0], "synthetic-model", "22801", 10, 9, start)
	blockedConflict := importBatch(alice, portabilityBatchFixture(t, conflict, archives[2]), "{}")
	requireStatus(t, blockedConflict, 409)
	requireStatus(t, serviceRequest(s, "GET", "/api/v1/trips/"+ids[2], "", alice, nil), 404)
	// Freeze the background worker to reproduce an already-parsed, stale A projection
	// publishing after the Web transaction has detached the same trip.
	s.stopMapIndex()
	stale, _, err := parseArchiveMode(t.Context(), bytes.NewReader(archives[1]), int64(len(archives[1])), testDeviceOne, true)
	if err != nil {
		t.Fatal(err)
	}
	requireStatus(t, serviceRequest(s, "PATCH", "/api/v1/portability/trips/"+ids[1]+"/device", "application/json", "", []byte(`{"deviceId":null}`), browserSession(alice)), 200)
	if err := s.storeMapProjection(t.Context(), account.ID, stale); err != nil {
		t.Fatal(err)
	}
	var oldSegments int
	if err := db.QueryRow("SELECT count(*) FROM map_segments WHERE account_id=? AND uuid=? AND device_id=?", account.ID, ids[1], testDeviceOne).Scan(&oldSegments); err != nil {
		t.Fatal(err)
	}
	if oldSegments != 0 {
		t.Fatalf("stale projection republished %d segments under old device", oldSegments)
	}
	requireStatus(t, serviceRequest(s, "PATCH", "/api/v1/portability/trips/"+ids[1]+"/device", "application/json", "", []byte(fmt.Sprintf(`{"deviceId":%q}`, testDeviceTwo)), browserSession(alice)), 200)
	if err := s.storeMapProjection(t.Context(), account.ID, stale); err != nil {
		t.Fatal(err)
	}
	if err := s.indexMapTrip(t.Context(), account.ID, ids[1], testDeviceTwo); err != nil {
		t.Fatal(err)
	}
	var bSegments int
	if err := db.QueryRow("SELECT count(*) FROM map_segments WHERE account_id=? AND uuid=? AND device_id=?", account.ID, ids[1], testDeviceTwo).Scan(&bSegments); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT count(*) FROM map_segments WHERE account_id=? AND uuid=? AND device_id=?", account.ID, ids[1], testDeviceOne).Scan(&oldSegments); err != nil {
		t.Fatal(err)
	}
	if bSegments == 0 || oldSegments != 0 {
		t.Fatalf("reassigned projection: B=%d old A=%d", bSegments, oldSegments)
	}
	requireStatus(t, serviceRequest(s, "PATCH", "/api/v1/portability/trips/"+ids[1]+"/device", "application/json", "", []byte(fmt.Sprintf(`{"deviceId":%q}`, testDeviceOne)), browserSession(alice)), 200)
	requireStatus(t, serviceRequest(s, "DELETE", "/api/v1/trips/"+ids[1], "application/json", "", []byte(`{"confirm":true}`), browserSession(alice)), 204)
	blocked := importBatch(alice, portabilityBatchFixture(t, archives[1], archives[2]), "{}")
	requireStatus(t, blocked, 409)
	requireStatus(t, serviceRequest(s, "GET", "/api/v1/trips/"+ids[2], "", alice, nil), 404)
	withoutDevice := importBatch(alice, archives[2], fmt.Sprintf(`{"%s":null}`, ids[2]))
	requireStatus(t, withoutDevice, 200)
	if err := s.indexMapTrip(t.Context(), account.ID, ids[2], ""); err != nil {
		t.Fatal(err)
	}
	syncBefore := serviceRequest(s, "GET", "/api/v1/sync?since=0", "", alice, nil, authDevice(testDeviceOne))
	requireStatus(t, syncBefore, 200)
	if bytes.Contains(syncBefore.Body.Bytes(), []byte(ids[2])) {
		t.Fatal("unassigned import unexpectedly restored to device")
	}
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"enabled":true}`), browserSession(alice)), 200)
	communityPath := "/api/v1/community/map?resolution=12&bbox=6.5,46.15,6.7,46.25"
	communityBefore := serviceRequest(s, "GET", communityPath, "", alice, nil)
	requireStatus(t, communityBefore, 200)
	var hidden struct{ Cells []json.RawMessage }
	if err := json.Unmarshal(communityBefore.Body.Bytes(), &hidden); err != nil {
		t.Fatal(err)
	}
	if len(hidden.Cells) != 0 {
		t.Fatal("unassigned trip contributed to community")
	}
	requireStatus(t, serviceRequest(s, "PATCH", "/api/v1/portability/trips/"+ids[2]+"/device", "application/json", "", []byte(fmt.Sprintf(`{"deviceId":%q}`, testDeviceOne)), browserSession(alice)), 200)
	if err := s.indexMapTrip(t.Context(), account.ID, ids[2], testDeviceOne); err != nil {
		t.Fatal(err)
	}
	syncAfter := serviceRequest(s, "GET", "/api/v1/sync?since=0", "", alice, nil, authDevice(testDeviceOne))
	requireStatus(t, syncAfter, 200)
	if !bytes.Contains(syncAfter.Body.Bytes(), []byte(ids[2])) {
		t.Fatal("reattached trip not offered for sync restoration")
	}
	requireStatus(t, serviceRequest(s, "GET", "/api/v1/trips/"+ids[2]+"/archive", "", alice, nil, authDevice(testDeviceOne)), 200)
	communityAfter := serviceRequest(s, "GET", communityPath, "", alice, nil)
	requireStatus(t, communityAfter, 200)
	var visible struct{ Cells []json.RawMessage }
	if err := json.Unmarshal(communityAfter.Body.Bytes(), &visible); err != nil {
		t.Fatal(err)
	}
	if len(visible.Cells) == 0 {
		t.Fatal("reattached trip did not contribute")
	}
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/portability/preview", "application/zip", alice, batch), 403)
}
