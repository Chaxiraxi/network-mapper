package main

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
)

const syncPageSize = 200

type syncRecord struct {
	UUID     string `json:"uuid"`
	DeviceID string `json:"deviceId"`
	Deleted  bool   `json:"deleted"`
	Revision int64  `json:"revision"`
	Digest   string `json:"digest"`
}

func initializeSync(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`
		CREATE TABLE IF NOT EXISTS sync_revisions (
			account_id TEXT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
			revision INTEGER NOT NULL
		);
		CREATE TABLE IF NOT EXISTS trip_sync (
			account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
			uuid TEXT NOT NULL, device_id TEXT NOT NULL, digest BLOB NOT NULL,
			deleted INTEGER NOT NULL CHECK(deleted IN (0,1)), revision INTEGER NOT NULL,
			PRIMARY KEY(account_id, uuid), UNIQUE(account_id, revision)
		);
		CREATE INDEX IF NOT EXISTS trip_sync_device ON trip_sync(account_id, device_id, revision);
		CREATE TRIGGER IF NOT EXISTS tombstone_blocks_insert
			BEFORE INSERT ON trips
			WHEN EXISTS (SELECT 1 FROM trip_sync WHERE account_id=NEW.account_id AND uuid=NEW.uuid AND deleted=1)
			BEGIN
				SELECT RAISE(ABORT, 'trip permanently deleted');
			END;
		INSERT INTO trip_sync (account_id, uuid, device_id, digest, deleted, revision)
		SELECT t.account_id, t.uuid, coalesce(json_extract(t.summary, '$.deviceId'), ''), t.digest, 0,
			coalesce(c.revision, 0) + row_number() OVER (PARTITION BY t.account_id ORDER BY t.started_ms,t.uuid)
		FROM trips t
		LEFT JOIN trip_sync s ON s.account_id=t.account_id AND s.uuid=t.uuid
		LEFT JOIN sync_revisions c ON c.account_id=t.account_id
		WHERE s.uuid IS NULL;
		INSERT INTO sync_revisions(account_id,revision)
		SELECT account_id,max(revision) FROM trip_sync GROUP BY account_id
		ON CONFLICT(account_id) DO UPDATE SET revision=max(sync_revisions.revision,excluded.revision);
	`)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func nextSyncRevision(ctx context.Context, tx *sql.Tx, accountID string) (int64, error) {
	var revision int64
	err := tx.QueryRowContext(ctx, `INSERT INTO sync_revisions(account_id,revision) VALUES(?,1)
		ON CONFLICT(account_id) DO UPDATE SET revision=revision+1 RETURNING revision`, accountID).Scan(&revision)
	return revision, err
}

type rowScanner interface{ Scan(...any) error }

func scanSync(row rowScanner) (syncRecord, error) {
	var record syncRecord
	var digest []byte
	err := row.Scan(&record.UUID, &record.DeviceID, &record.Deleted, &record.Revision, &digest)
	record.Digest = hex.EncodeToString(digest)
	return record, err
}

func findSync(ctx context.Context, tx *sql.Tx, accountID, uuid string) (syncRecord, error) {
	return scanSync(tx.QueryRowContext(ctx, `SELECT uuid,device_id,deleted,revision,digest FROM trip_sync
		WHERE account_id=? AND uuid=?`, accountID, uuid))
}

func requestDevice(w http.ResponseWriter, r *http.Request) (string, bool) {
	if bearer(r.Header.Values("Authorization")) == "" {
		reject(w, r, 401, "jeton requis")
		return "", false
	}
	devices := r.Header.Values("X-Device-Id")
	if len(devices) != 1 || !validUUID(devices[0]) {
		reject(w, r, 400, "identifiant d’appareil requis")
		return "", false
	}
	return strings.ToLower(devices[0]), true
}

func (s *service) syncManifest(w http.ResponseWriter, r *http.Request, auth credential) {
	deviceID, ok := requestDevice(w, r)
	if !ok {
		return
	}
	var since int64
	if cursor := r.URL.Query().Get("since"); cursor != "" {
		var err error
		since, err = strconv.ParseInt(cursor, 10, 64)
		if err != nil || since < 0 {
			reject(w, r, 400, "curseur de synchronisation invalide")
			return
		}
	}
	rows, err := s.db.QueryContext(r.Context(), `SELECT uuid,device_id,deleted,revision,digest FROM trip_sync
		WHERE account_id=? AND (device_id=coalesce((SELECT device_id FROM device_installations
			WHERE account_id=? AND installation_id=?),?) OR deleted=1)
		AND revision>? ORDER BY revision LIMIT ?`, auth.ID, auth.ID, deviceID, deviceID, since, syncPageSize+1)
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer rows.Close()
	changes := make([]syncRecord, 0, syncPageSize)
	hasMore := false
	for rows.Next() {
		if len(changes) == syncPageSize {
			hasMore = true
			break
		}
		record, err := scanSync(rows)
		if err != nil {
			s.storageError(w, err)
			return
		}
		changes = append(changes, record)
		since = record.Revision
	}
	if rows.Err() != nil {
		s.storageError(w, rows.Err())
		return
	}
	writeJSON(w, 200, struct {
		Version int          `json:"version"`
		Changes []syncRecord `json:"changes"`
		Cursor  int64        `json:"cursor"`
		HasMore bool         `json:"hasMore"`
	}{1, changes, since, hasMore})
}

func (s *service) downloadTrip(w http.ResponseWriter, r *http.Request, auth credential) {
	deviceID, ok := requestDevice(w, r)
	if !ok {
		return
	}
	select {
	case s.archiveSlots <- struct{}{}:
		defer func() { <-s.archiveSlots }()
	default:
		w.Header().Set("Retry-After", "1")
		reject(w, r, 429, "un téléchargement est déjà en cours")
		return
	}
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer tx.Rollback()
	deviceID, err = canonicalInstallation(ctx, tx, auth.ID, deviceID)
	if err != nil {
		s.storageError(w, err)
		return
	}
	record, err := findSync(ctx, tx, auth.ID, strings.ToLower(r.PathValue("uuid")))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !record.Deleted && record.DeviceID != deviceID) {
		reject(w, r, 404, "trajet introuvable pour cet appareil")
		return
	}
	if err != nil {
		s.storageError(w, err)
		return
	}
	if record.Deleted {
		if err := tx.Commit(); err != nil {
			s.storageError(w, err)
			return
		}
		writeJSON(w, 410, acknowledge(record, "deleted", true))
		return
	}
	archive, err := os.CreateTemp(s.directory, "download-*.tmp")
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer func() { archive.Close(); _ = os.Remove(archive.Name()) }()
	size, err := copyArchive(ctx, tx, auth.ID, record.UUID, archive)
	if err != nil {
		s.storageError(w, err)
		return
	}
	if err := tx.Commit(); err != nil {
		s.storageError(w, err)
		return
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		s.storageError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.Header().Set("X-Trip-Revision", strconv.FormatInt(record.Revision, 10))
	w.Header().Set("X-Trip-Digest", record.Digest)
	_, _ = io.Copy(w, archive)
}

func copyArchive(ctx context.Context, tx *sql.Tx, accountID, uuid string, target io.Writer) (int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT chunk,content FROM archive_chunks
		WHERE account_id=? AND uuid=? ORDER BY chunk`, accountID, uuid)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var size int64
	next := 0
	for rows.Next() {
		var index int
		var chunk []byte
		if err := rows.Scan(&index, &chunk); err != nil {
			return 0, err
		}
		if index != next || len(chunk) == 0 || size+int64(len(chunk)) > maxArchive {
			return 0, errors.New("archives de trajet incohérentes")
		}
		if _, err := target.Write(chunk); err != nil {
			return 0, err
		}
		size += int64(len(chunk))
		next++
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if next == 0 {
		return 0, errors.New("archive de trajet manquante")
	}
	return size, nil
}

func (s *service) deleteTrip(w http.ResponseWriter, r *http.Request, auth credential) {
	_, cookie := requestToken(r)
	if !cookie || auth.Kind != "session" || r.Header.Get(webHeader) != "1" {
		reject(w, r, 403, "une session Web est requise")
		return
	}
	var input struct{ Confirm bool }
	if decodeJSON(w, r, &input) != nil || !input.Confirm {
		reject(w, r, 400, "confirmation de suppression requise")
		return
	}
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer tx.Rollback()
	record, err := findSync(ctx, tx, auth.ID, strings.ToLower(r.PathValue("uuid")))
	if errors.Is(err, sql.ErrNoRows) {
		reject(w, r, 404, "trajet introuvable")
		return
	}
	if err != nil {
		s.storageError(w, err)
		return
	}
	if record.Deleted {
		w.WriteHeader(204)
		return
	}
	revision, err := nextSyncRevision(ctx, tx, auth.ID)
	if err != nil {
		s.storageError(w, err)
		return
	}
	if _, err := tx.ExecContext(ctx, "UPDATE trip_sync SET deleted=1,revision=? WHERE account_id=? AND uuid=?", revision, auth.ID, record.UUID); err != nil {
		s.storageError(w, err)
		return
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM trips WHERE account_id=? AND uuid=?", auth.ID, record.UUID); err != nil {
		s.storageError(w, err)
		return
	}
	if err := s.commitCommunityChange(tx); err != nil {
		s.storageError(w, err)
		return
	}
	w.WriteHeader(204)
}
