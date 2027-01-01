package main

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const archiveChunkBytes = 512 << 10

func (s *service) uploadTrip(w http.ResponseWriter, r *http.Request, auth credential) {
	controller := http.NewResponseController(w)
	_ = controller.EnableFullDuplex()
	_ = controller.SetReadDeadline(time.Now().Add(5 * time.Minute))
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/zip" ||
		(r.Header.Get("Content-Encoding") != "" && r.Header.Get("Content-Encoding") != "identity") {
		reject(w, r, 415, "application/zip requis")
		return
	}
	deviceID := strings.ToLower(r.Header.Get("X-Device-Id"))
	if deviceID != "" && !validUUID(deviceID) {
		reject(w, r, 400, "identifiant d’appareil invalide")
		return
	}
	if r.ContentLength > maxArchive {
		reject(w, r, 413, "archive trop volumineuse")
		return
	}
	select {
	case s.uploadSlots <- struct{}{}:
		defer func() { <-s.uploadSlots }()
	default:
		w.Header().Set("Retry-After", "1")
		reject(w, r, 429, "un envoi est déjà en cours")
		return
	}
	archive, err := os.CreateTemp(s.directory, "upload-*.tmp")
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer func() { archive.Close(); _ = os.Remove(archive.Name()) }()
	size, err := io.Copy(archive, http.MaxBytesReader(w, r.Body, maxArchive))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		reject(w, r, 413, "archive trop volumineuse")
		return
	}
	if err != nil || (r.ContentLength >= 0 && size != r.ContentLength) {
		reject(w, r, 400, "envoi incomplet")
		return
	}
	detail, digest, err := parseArchive(r.Context(), archive, size, deviceID)
	if err != nil {
		reject(w, r, 422, err.Error())
		return
	}
	if _, err = archive.Seek(0, io.SeekStart); err != nil {
		s.storageError(w, err)
		return
	}
	status, result, err := s.saveTrip(r.Context(), auth.ID, detail, digest, archive)
	if err != nil {
		s.storageError(w, err)
		return
	}
	if status == http.StatusCreated {
		s.requestMapIndex(auth.ID)
	}
	writeJSON(w, status, result)
}

type uploadAcknowledgment struct {
	UUID     string `json:"uuid"`
	Status   string `json:"status"`
	Revision int64  `json:"revision,omitempty"`
	Digest   string `json:"digest,omitempty"`
	Error    string `json:"error,omitempty"`
}

func acknowledge(record syncRecord, status string, includeVersion bool) uploadAcknowledgment {
	result := uploadAcknowledgment{UUID: record.UUID, Status: status}
	if includeVersion {
		result.Revision, result.Digest = record.Revision, record.Digest
	}
	return result
}

func (s *service) storageError(w http.ResponseWriter, err error) {
	log.Printf("storage: %T", err)
	writeJSON(w, 500, map[string]string{"error": "stockage indisponible"})
}

func (s *service) saveTrip(ctx context.Context, accountID string, detail tripDetail, digest []byte, archive io.Reader) (int, uploadAcknowledgment, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, uploadAcknowledgment{}, err
	}
	defer tx.Rollback()
	detail.DeviceID, err = canonicalInstallation(ctx, tx, accountID, detail.DeviceID)
	if err != nil {
		return 0, uploadAcknowledgment{}, err
	}
	digestHex := hex.EncodeToString(digest)
	record, err := findSync(ctx, tx, accountID, detail.UUID)
	if err == nil {
		if record.Deleted {
			return 410, acknowledge(record, "deleted", true), nil
		}
		belongsToDevice := record.DeviceID == detail.DeviceID
		if record.Digest == digestHex && (belongsToDevice || detail.DeviceID == "") {
			return 200, acknowledge(record, "already_exists", belongsToDevice), nil
		}
		conflict := acknowledge(record, "conflict", belongsToDevice)
		conflict.Error = "cet UUID existe déjà avec un contenu ou un appareil différent"
		return 409, conflict, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, uploadAcknowledgment{}, err
	}
	status, result, err := insertNewTrip(ctx, tx, accountID, detail, digest, archive)
	if err != nil {
		return 0, uploadAcknowledgment{}, err
	}
	if err := s.commitCommunityChange(tx); err != nil {
		return 0, uploadAcknowledgment{}, err
	}
	return status, result, nil
}

func insertNewTrip(ctx context.Context, tx *sql.Tx, accountID string, detail tripDetail, digest []byte, archive io.Reader) (int, uploadAcknowledgment, error) {
	digestHex := hex.EncodeToString(digest)
	revision, err := nextSyncRevision(ctx, tx, accountID)
	if err != nil {
		return 0, uploadAcknowledgment{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO trip_sync(account_id,uuid,device_id,digest,deleted,revision)
		VALUES(?,?,?,?,0,?)`, accountID, detail.UUID, detail.DeviceID, digest, revision)
	if err != nil {
		return 0, uploadAcknowledgment{}, err
	}
	if err := registerPortabilityDevice(ctx, tx, accountID, detail.DeviceID, detail.Device); err != nil {
		return 0, uploadAcknowledgment{}, err
	}
	summaryJSON, err := json.Marshal(detail.tripSummary)
	if err != nil {
		return 0, uploadAcknowledgment{}, err
	}
	detailJSON, err := json.Marshal(detail)
	if err != nil {
		return 0, uploadAcknowledgment{}, err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO trips (account_id,uuid,digest,started_ms,summary,detail) VALUES(?,?,?,?,?,?)",
		accountID, detail.UUID, digest, detail.StartedMs, summaryJSON, detailJSON)
	if err != nil {
		return 0, uploadAcknowledgment{}, err
	}
	insert, err := tx.PrepareContext(ctx, "INSERT INTO archive_chunks (account_id,uuid,chunk,content) VALUES(?,?,?,?)")
	if err != nil {
		return 0, uploadAcknowledgment{}, err
	}
	defer insert.Close()
	chunk := make([]byte, archiveChunkBytes)
	for seq := 0; ; seq++ {
		n, err := io.ReadFull(archive, chunk)
		if err == io.EOF {
			break
		}
		if err != nil && err != io.ErrUnexpectedEOF {
			return 0, uploadAcknowledgment{}, err
		}
		if _, err := insert.ExecContext(ctx, accountID, detail.UUID, seq, chunk[:n]); err != nil {
			return 0, uploadAcknowledgment{}, err
		}
	}
	return 201, acknowledge(syncRecord{UUID: detail.UUID, Revision: revision, Digest: digestHex}, "created", true), nil
}

func (s *service) history(w http.ResponseWriter, r *http.Request, auth credential) {
	const limit = 50
	offset := 0
	if raw := r.URL.Query().Get("offset"); raw != "" {
		var err error
		offset, err = strconv.Atoi(raw)
		if err != nil || offset < 0 || offset > 1_000_000 {
			reject(w, r, 400, "position d’historique invalide")
			return
		}
	}
	rows, err := s.db.QueryContext(r.Context(), `SELECT summary FROM trips WHERE account_id=?
		ORDER BY started_ms DESC, uuid DESC LIMIT ? OFFSET ?`, auth.ID, limit+1, offset)
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer rows.Close()
	items := make([]json.RawMessage, 0, limit+1)
	for rows.Next() {
		var item []byte
		if err := rows.Scan(&item); err != nil {
			s.storageError(w, err)
			return
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		s.storageError(w, rows.Err())
		return
	}
	response := struct {
		Trips      []json.RawMessage `json:"trips"`
		NextOffset *int              `json:"nextOffset"`
	}{Trips: items}
	if len(items) > limit {
		response.Trips = items[:limit]
		nextOffset := offset + limit
		response.NextOffset = &nextOffset
	}
	payload, err := json.Marshal(response)
	if err != nil {
		s.storageError(w, err)
		return
	}
	writeStoredJSON(w, r, payload)
}

func (s *service) tripDetail(w http.ResponseWriter, r *http.Request, auth credential) {
	tripID := strings.ToLower(r.PathValue("uuid"))
	var data []byte
	var recoveryCache sql.NullString
	err := s.db.QueryRowContext(r.Context(), `SELECT detail,json_type(detail,'$.recoveries')
		FROM trips WHERE account_id=? AND uuid=?`, auth.ID, tripID).Scan(&data, &recoveryCache)
	if errors.Is(err, sql.ErrNoRows) {
		reject(w, r, 404, "trajet introuvable")
		return
	}
	if err != nil {
		s.storageError(w, err)
		return
	}
	if !recoveryCache.Valid {
		data = s.withRecoveryProjection(r.Context(), auth.ID, tripID, data)
	}
	writeStoredJSON(w, r, data)
}
