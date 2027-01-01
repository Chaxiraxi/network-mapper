package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestRestoreManifestIndependentBytesAliasAndTombstone(t *testing.T) {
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
	_, alice := testLogin(t, s, "alice")
	_, bob := testLogin(t, s, "bob")
	uuid := "a9300000-0000-4000-8000-000000000001"
	otherID := "a9300000-0000-4000-8000-000000000002"
	archive := mapFixture(t, uuid, "synthetic", "22801", 10, 2, time.Now().Add(-time.Hour).UnixMilli())
	other := mapFixture(t, otherID, "synthetic", "22801", 10, 1, time.Now().Add(-time.Hour).UnixMilli())
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", alice, archive, authDevice(testDeviceOne)), 201)
	requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", alice, other, authDevice(testDeviceTwo)), 201)
	alias := "a9300000-0000-4000-8000-000000000011"
	body := []byte(fmt.Sprintf(`{"deviceId":%q,"profile":{}}`, testDeviceOne))
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/devices/resolve", "application/json", alice, body, authDevice(alias)), 200)
	type change struct {
		UUID          string
		Deleted       bool
		ArchiveBytes  *int64
		UnpackedBytes *int64
	}
	type page struct {
		Changes []change
		Cursor  int64
		HasMore bool
	}
	get := func(tok, device string, cursor int64) page {
		t.Helper()
		r := serviceRequest(s, "GET", fmt.Sprintf("/api/v1/sync?since=%d", cursor), "", tok, nil, authDevice(device))
		requireStatus(t, r, 200)
		var v page
		if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	p := get(alice, alias, 0)
	if len(p.Changes) != 1 || p.Changes[0].UUID != uuid || p.Changes[0].ArchiveBytes == nil || *p.Changes[0].ArchiveBytes != int64(len(archive)) {
		t.Fatalf("alias size or scope: %+v", p)
	}
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	var unpacked int64
	for _, entry := range zr.File {
		unpacked += int64(entry.UncompressedSize64)
	}
	if p.Changes[0].UnpackedBytes == nil || *p.Changes[0].UnpackedBytes != unpacked {
		t.Fatalf("unpacked size: got %v, want %d", p.Changes[0].UnpackedBytes, unpacked)
	}
	if foreign := get(bob, alias, 0); len(foreign.Changes) != 0 {
		t.Fatal("other account saw archive")
	}
	requireStatus(t, serviceRequest(s, "DELETE", "/api/v1/trips/"+uuid, "application/json", "", []byte(`{"confirm":true}`), browserSession(alice)), 204)
	delta := get(alice, alias, p.Cursor)
	if len(delta.Changes) != 1 || delta.Changes[0].UUID != uuid || !delta.Changes[0].Deleted || delta.Changes[0].ArchiveBytes != nil || delta.Changes[0].UnpackedBytes != nil {
		t.Fatalf("tombstone must omit size: %+v", delta)
	}
	requireStatus(t, serviceRequest(s, "GET", "/api/v1/trips/"+otherID+"/archive", "", alice, nil, authDevice(alias)), 404)
}

func TestRestoreManifestIndependentPaginationAndMissingChunks(t *testing.T) {
	dir := t.TempDir()
	db, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := createAccount(t.Context(), db, "alice", "synthetic-password"); err != nil {
		t.Fatal(err)
	}
	var account string
	if err := db.QueryRow("SELECT id FROM accounts WHERE username='alice'").Scan(&account); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 201; i++ {
		id := fmt.Sprintf("a9310000-0000-4000-8000-%012d", i)
		summary := fmt.Sprintf(`{"uuid":%q,"deviceId":%q}`, id, testDeviceOne)
		if _, err := tx.Exec("INSERT INTO trips(account_id,uuid,digest,started_ms,summary,detail) VALUES(?,?,zeroblob(32),?,?,?)", account, id, i, summary, summary); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec("INSERT INTO trip_sync(account_id,uuid,device_id,digest,deleted,revision) VALUES(?,?,?,zeroblob(32),0,?)", account, id, testDeviceOne, i); err != nil {
			t.Fatal(err)
		}
		if i != 200 {
			if _, err := tx.Exec("INSERT INTO archive_chunks(account_id,uuid,chunk,content) VALUES(?,?,0,?), (?,?,1,?)", account, id, []byte{1, 2}, account, id, []byte{3, 4, 5}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := tx.Exec("INSERT INTO sync_revisions(account_id,revision) VALUES(?,201)", account); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	s := newService(db, config{}, dir, true)
	defer s.stopMapIndex()
	_, token := testLogin(t, s, "alice")
	type change struct {
		UUID          string
		ArchiveBytes  *int64
		UnpackedBytes *int64
	}
	type page struct {
		Changes []change
		Cursor  int64
		HasMore bool
	}
	read := func(cursor int64) page {
		t.Helper()
		r := serviceRequest(s, "GET", fmt.Sprintf("/api/v1/sync?since=%d", cursor), "", token, nil, authDevice(testDeviceOne))
		requireStatus(t, r, 200)
		var v page
		if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	first := read(0)
	if len(first.Changes) != 200 || !first.HasMore || first.Cursor != 200 {
		t.Fatalf("first page %+v", first)
	}
	for i, item := range first.Changes {
		if item.UnpackedBytes != nil {
			t.Fatal("absent or structurally invalid ZIP must omit unpacked size")
		}
		if i == 199 {
			if item.ArchiveBytes != nil {
				t.Fatal("missing archive must omit size")
			}
		} else if item.ArchiveBytes == nil || *item.ArchiveBytes != 5 {
			t.Fatalf("page %d size %v", i, item.ArchiveBytes)
		}
	}
	next := read(first.Cursor)
	if len(next.Changes) != 1 || next.HasMore || next.Cursor != 201 || next.Changes[0].ArchiveBytes == nil || *next.Changes[0].ArchiveBytes != 5 || next.Changes[0].UnpackedBytes != nil {
		t.Fatalf("second page %+v", next)
	}
	if empty := read(next.Cursor); len(empty.Changes) != 0 {
		t.Fatalf("old cursor repeated changes %+v", empty)
	}
}
