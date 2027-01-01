package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const (
	testDeviceOne = "da034ca3-29fa-48b6-9411-faaa9f312d48"
	testDeviceTwo = "954444e4-beae-465b-aa8d-ae8c6635de97"
)

func authDevice(device string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set("X-Device-Id", device) }
}

func browserSession(token string) func(*http.Request) {
	return func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		r.Header.Set(webHeader, "1")
	}
}

func TestDeviceSyncArchiveAndAccountWideTombstones(t *testing.T) {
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
	alice, aliceToken := testLogin(t, s, "alice")
	_, bobToken := testLogin(t, s, "bob")
	list := func(token, device string, cursor int64) (changes []syncRecord, next int64) {
		t.Helper()
		response := serviceRequest(s, "GET", fmt.Sprintf("/api/v1/sync?since=%d", cursor), "", token, nil, authDevice(device))
		requireStatus(t, response, 200)
		var result struct {
			Version int
			Changes []syncRecord
			Cursor  int64
			HasMore bool
		}
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Version != 1 || result.HasMore {
			t.Fatalf("invalid manifest: %v", err)
		}
		return result.Changes, result.Cursor
	}
	upload := func(token, device string, archive []byte, code int) uploadAcknowledgment {
		t.Helper()
		response := serviceRequest(s, "POST", "/api/v1/trips", "application/zip", token, archive, authDevice(device))
		requireStatus(t, response, code)
		var result uploadAcknowledgment
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	u := "/api/v1/trips/" + fixtureUUID
	archive := fixtureArchive(t, "interrupted", "Synthetic phone", 1)
	created := upload(aliceToken, testDeviceOne, archive, 201)
	if created.Revision != 1 || len(created.Digest) != 64 {
		t.Fatalf("invalid creation acknowledgment: %+v", created)
	}
	retry := upload(aliceToken, testDeviceOne, archive, 200)
	if retry.Revision != created.Revision || retry.Digest != created.Digest {
		t.Fatal("idempotent retry changed revision")
	}
	conflict := upload(aliceToken, testDeviceOne, fixtureArchive(t, "completed", "Other content", 1), 409)
	if conflict.Revision != created.Revision || conflict.Digest != created.Digest {
		t.Fatal("conflict changed stored revision")
	}
	otherDevice := upload(aliceToken, testDeviceTwo, archive, 409)
	if otherDevice.Revision != 0 || otherDevice.Digest != "" {
		t.Fatal("cross-device conflict exposed active metadata")
	}
	requireStatus(t, serviceRequest(s, "GET", "/api/v1/sync", "", aliceToken, nil), 400)
	changes, first := list(aliceToken, testDeviceOne, 0)
	if len(changes) != 1 || changes[0].Deleted || first != 1 {
		t.Fatalf("active manifest: %+v", changes)
	}
	changes, _ = list(aliceToken, testDeviceTwo, 0)
	if len(changes) != 0 {
		t.Fatal("manifest leaked active trip across device")
	}
	requireStatus(t, serviceRequest(s, "GET", u+"/archive", "", aliceToken, nil, authDevice(testDeviceTwo)), 404)
	requireStatus(t, serviceRequest(s, "GET", u+"/archive", "", bobToken, nil, authDevice(testDeviceOne)), 404)
	result := serviceRequest(s, "GET", u+"/archive", "", aliceToken, nil, authDevice(testDeviceOne))
	requireStatus(t, result, 200)
	if result.Header().Get("X-Trip-Digest") != created.Digest || result.Header().Get("X-Trip-Revision") != "1" ||
		!bytes.Equal(result.Body.Bytes(), archive) {
		t.Fatal("archive download did not preserve original bytes and version")
	}
	confirmation := []byte(`{"confirm":true}`)
	requireStatus(t, serviceRequest(s, "DELETE", u, "application/json", aliceToken, confirmation), 403)
	requireStatus(t, serviceRequest(s, "DELETE", u, "application/json", "", []byte(`{"confirm":false}`), browserSession(aliceToken)), 400)
	requireStatus(t, serviceRequest(s, "DELETE", u, "application/json", "", confirmation, browserSession(bobToken)), 404)
	requireStatus(t, serviceRequest(s, "DELETE", u, "application/json", "", confirmation, browserSession(aliceToken)), 204)
	requireStatus(t, serviceRequest(s, "DELETE", u, "application/json", "", confirmation, browserSession(aliceToken)), 204)
	for _, device := range []string{testDeviceOne, testDeviceTwo} {
		changes, cursor := list(aliceToken, device, first)
		if len(changes) != 1 || !changes[0].Deleted || cursor != 2 || changes[0].Digest != created.Digest {
			t.Fatalf("tombstone not delivered to device %s: %+v, cursor=%d", device, changes, cursor)
		}
		changes, _ = list(aliceToken, device, 0)
		if len(changes) != 1 || !changes[0].Deleted {
			t.Fatal("tombstone missing from full synchronization")
		}
		response := serviceRequest(s, "GET", u+"/archive", "", aliceToken, nil, authDevice(device))
		requireStatus(t, response, 410)
		if !strings.Contains(response.Body.String(), created.Digest) {
			t.Fatal("archive deletion proof missing")
		}
		deleted := upload(aliceToken, device, archive, 410)
		if deleted.Revision != cursor || deleted.Digest != created.Digest {
			t.Fatal("upload deletion proof missing")
		}
	}
	changes, _ = list(bobToken, testDeviceOne, 0)
	if len(changes) != 0 {
		t.Fatal("tombstone leaked to a different account")
	}
	requireStatus(t, serviceRequest(s, "GET", u, "", aliceToken, nil), 404)
	requireStatus(t, serviceRequest(s, "GET", u+"/archive", "", bobToken, nil, authDevice(testDeviceOne)), 404)
	var count int
	err = db.QueryRow("SELECT count(*) FROM archive_chunks WHERE account_id=? AND uuid=?", alice.ID, fixtureUUID).Scan(&count)
	if err != nil || count != 0 {
		t.Fatalf("deleted archive retained: %d %v", count, err)
	}
	if _, err := db.Exec("INSERT INTO trips(account_id,uuid,digest,started_ms,summary,detail) VALUES(?,?,x'00',0,'{}','{}')", alice.ID, fixtureUUID); err == nil {
		t.Fatal("rollback compatibility trigger allowed resurrection")
	}
	upload(bobToken, testDeviceOne, archive, 201)
}

func TestSyncMigrationAndPagination(t *testing.T) {
	dir := t.TempDir()
	db, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := createAccount(t.Context(), db, "alice", "synthetic-password"); err != nil {
		t.Fatal(err)
	}
	var accountID string
	if err := db.QueryRow("SELECT id FROM accounts WHERE username='alice'").Scan(&accountID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DROP TRIGGER tombstone_blocks_insert; DROP TABLE trip_sync; DROP TABLE sync_revisions"); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= syncPageSize; i++ {
		id := fmt.Sprintf("3adc3607-158a-4813-8dcd-%012x", i)
		summary := fmt.Sprintf(`{"uuid":%q,"deviceId":%q}`, id, testDeviceOne)
		if _, err := tx.Exec("INSERT INTO trips(account_id,uuid,digest,started_ms,summary,detail) VALUES(?,?,zeroblob(32),?,?,?)",
			accountID, id, i, summary, summary); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := newService(db, config{}, dir, true)
	_, token := testLogin(t, s, "alice")
	for i, url := range []string{"/api/v1/sync", "/api/v1/sync?since=200", "/api/v1/sync?since=201"} {
		result := serviceRequest(s, "GET", url, "", token, nil, authDevice(testDeviceOne))
		requireStatus(t, result, 200)
		var response struct {
			Changes []syncRecord
			Cursor  int64
			HasMore bool
		}
		if err := json.Unmarshal(result.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if len(response.Changes) != []int{200, 1, 0}[i] || response.Cursor != []int64{200, 201, 201}[i] || response.HasMore != (i == 0) {
			t.Fatalf("unexpected manifest page %d: size=%d cursor=%d more=%t", i, len(response.Changes), response.Cursor, response.HasMore)
		}
	}
}
