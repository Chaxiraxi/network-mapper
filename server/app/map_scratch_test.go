package main

import (
	"os"
	"testing"
)

// Run inside a read-only scratch container with only NM_SCRATCH_ROOT writable.
// This exercises SQLite's disk-backed temporary work on a large synthetic trip.
func TestMapLargeArchiveWithReadOnlyScratch(t *testing.T) {
	root := os.Getenv("NM_SCRATCH_ROOT")
	if root == "" {
		t.Skip("requires isolated scratch container and writable fixture volume")
	}
	dir, err := os.MkdirTemp(root, "map-scratch-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if os.Getenv("NM_TEST_CONFIGURE_SQLITE") == "1" {
		if err := configureSQLiteTemporaryFiles(dir); err != nil {
			t.Fatal(err)
		}
	}
	db, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := createAccount(t.Context(), db, "alice", "synthetic-password"); err != nil {
		t.Fatal(err)
	}
	s := newService(db, config{}, dir, true)
	account, token := testLogin(t, s, "alice")
	uuid := "a0000000-0000-4000-8000-000000000777"
	archive := mapFixture(t, uuid, "Synthetic", "22801", 20000, 10000, 1750000000000)
	response := serviceRequest(s, "POST", "/api/v1/trips", "application/zip", token, archive, authDevice(testDeviceOne))
	requireStatus(t, response, 201)
	if err := s.indexMapTrip(t.Context(), account.ID, uuid, testDeviceOne); err != nil {
		t.Fatalf("large projection failed: %v", err)
	}
	var segments int
	if err := db.QueryRow("SELECT count(*) FROM map_segments WHERE account_id=? AND uuid=?", account.ID, uuid).Scan(&segments); err != nil {
		t.Fatal(err)
	}
	if segments != 20000 {
		t.Fatalf("expected 20000 projected intervals, got %d", segments)
	}
}
