package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type portabilityPreviewTrip struct {
	UUID               string   `json:"uuid"`
	Device             string   `json:"device"`
	StartedMs          int64    `json:"startedUtcMs"`
	Status             string   `json:"status"`
	Attachment         string   `json:"attachment"`
	DeviceID           string   `json:"deviceId,omitempty"`
	CandidateDeviceIDs []string `json:"candidateDeviceIds,omitempty"`
	StatusOnServer     string   `json:"statusOnServer"`
}

func portabilityAssessment(ctx context.Context, tx *sql.Tx, account string, entry preparedPortableTrip, devices []portabilityDevice) (portabilityPreviewTrip, error) {
	summary := entry.Summary
	result := portabilityPreviewTrip{UUID: summary.UUID, Device: summary.Device, StartedMs: summary.StartedMs, Status: summary.Status, Attachment: "unknown", StatusOnServer: "new"}
	canonical, err := canonicalInstallation(ctx, tx, account, entry.Installation)
	if err != nil {
		return result, err
	}
	for _, device := range devices {
		if device.ID == canonical {
			result.Attachment, result.DeviceID = "identified", device.ID
		}
		if summary.Device != "" && strings.EqualFold(strings.TrimSpace(summary.Device), strings.TrimSpace(device.model)) {
			result.CandidateDeviceIDs = append(result.CandidateDeviceIDs, device.ID)
		}
	}
	if result.Attachment == "unknown" && len(result.CandidateDeviceIDs) > 0 {
		result.Attachment = "model"
	}
	record, err := findSync(ctx, tx, account, summary.UUID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return result, nil
	case err != nil:
		return result, err
	case record.Deleted:
		result.StatusOnServer = "deleted"
	case record.Digest == hex.EncodeToString(entry.Digest):
		result.StatusOnServer = "already_exists"
		result.DeviceID = record.DeviceID
	default:
		result.StatusOnServer = "conflict"
	}
	return result, nil
}

func (s *service) portabilityFailure(w http.ResponseWriter, r *http.Request, err error) {
	var tooLarge *http.MaxBytesError
	switch {
	case errors.Is(err, errPortableLarge) || errors.As(err, &tooLarge):
		reject(w, r, 413, errPortableLarge.Error())
	case errors.Is(err, errPortableInvalid):
		reject(w, r, 422, err.Error())
	case errors.Is(err, errPortableAttachment):
		reject(w, r, 400, err.Error())
	case errors.Is(err, errPortableConflict):
		reject(w, r, 409, err.Error())
	case errors.Is(err, sql.ErrNoRows):
		reject(w, r, 404, "trajet introuvable")
	default:
		s.storageError(w, err)
	}
}

func (s *service) portabilityJob(w http.ResponseWriter, r *http.Request, auth credential, run func(context.Context, string) error) {
	if !communityWebSession(r, auth) {
		reject(w, r, 403, "une session Web est requise")
		return
	}
	select {
	case s.uploadSlots <- struct{}{}:
		defer func() { <-s.uploadSlots }()
	default:
		w.Header().Set("Retry-After", "1")
		reject(w, r, 429, "un transfert est déjà en cours")
		return
	}
	deadline := time.Now().Add(5 * time.Minute)
	controller := http.NewResponseController(w)
	_ = controller.EnableFullDuplex()
	_ = controller.SetReadDeadline(deadline)
	_ = controller.SetWriteDeadline(deadline)
	ctx, cancel := context.WithDeadline(r.Context(), deadline)
	defer cancel()
	directory, err := os.MkdirTemp(s.directory, "portability-*")
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer os.RemoveAll(directory)
	if err := run(ctx, directory); err != nil {
		s.portabilityFailure(w, r, err)
	}
}

func (s *service) portabilityDevices(w http.ResponseWriter, r *http.Request, auth credential) {
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer tx.Rollback()
	devices, err := readPortabilityDevices(ctx, tx, auth.ID)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		s.storageError(w, err)
		return
	}
	writeJSON(w, 200, struct {
		Devices []portabilityDevice `json:"devices"`
	}{devices})
}

func savePortableBody(directory string, input io.Reader) (*os.File, error) {
	archive, err := os.OpenFile(filepath.Join(directory, "input.zip"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	n, err := io.Copy(archive, io.LimitReader(input, maxArchive+1))
	if n > maxArchive {
		err = errPortableLarge
	}
	if err != nil {
		archive.Close()
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, errPortableInvalid
		}
		return nil, err
	}
	return archive, nil
}

func portableBatch(ctx context.Context, archive *os.File, directory string, details bool) ([]preparedPortableTrip, error) {
	size, err := archive.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	return preparePortableBatch(ctx, archive, size, directory, details)
}

func (s *service) portabilityPreview(w http.ResponseWriter, r *http.Request, auth credential) {
	s.portabilityJob(w, r, auth, func(ctx context.Context, directory string) error {
		mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mediaType != "application/zip" {
			reject(w, r, 415, "application/zip requis")
			return nil
		}
		archive, err := savePortableBody(directory, http.MaxBytesReader(w, r.Body, maxArchive))
		if err != nil {
			return err
		}
		defer archive.Close()
		batch, err := portableBatch(ctx, archive, directory, false)
		if err != nil {
			return err
		}
		tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer tx.Rollback()
		devices, err := readPortabilityDevices(ctx, tx, auth.ID)
		if err != nil {
			return err
		}
		trips := make([]portabilityPreviewTrip, 0, len(batch))
		for _, entry := range batch {
			assessment, err := portabilityAssessment(ctx, tx, auth.ID, entry, devices)
			if err != nil {
				return err
			}
			trips = append(trips, assessment)
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		writeJSON(w, 200, struct {
			Trips   []portabilityPreviewTrip `json:"trips"`
			Devices []portabilityDevice      `json:"devices"`
		}{trips, devices})
		return nil
	})
}

func readPortabilityMultipart(w http.ResponseWriter, r *http.Request, directory string) (*os.File, map[string]*string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxArchive+maxPortableJSON+65536)
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, nil, errPortableInvalid
	}
	var archive *os.File
	var assignments map[string]*string
	success := false
	defer func() {
		if !success && archive != nil {
			archive.Close()
		}
	}()
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				return nil, nil, err
			}
			return nil, nil, errPortableInvalid
		}
		switch part.FormName() {
		case "archive":
			if archive != nil {
				return nil, nil, errPortableInvalid
			}
			archive, err = savePortableBody(directory, part)
			if err != nil {
				return nil, nil, err
			}
		case "assignments":
			if assignments != nil {
				return nil, nil, errPortableInvalid
			}
			body, err := io.ReadAll(io.LimitReader(part, maxPortableJSON+1))
			if err != nil {
				return nil, nil, err
			}
			if len(body) > maxPortableJSON {
				return nil, nil, errPortableLarge
			}
			if json.Unmarshal(body, &assignments) != nil || assignments == nil || len(assignments) > maxPortableTrips {
				return nil, nil, errPortableAttachment
			}
		default:
			return nil, nil, errPortableInvalid
		}
		if err := part.Close(); err != nil {
			return nil, nil, errPortableInvalid
		}
	}
	if archive == nil {
		return nil, nil, errPortableInvalid
	}
	success = true
	return archive, assignments, nil
}

type portableInsert struct {
	entry  preparedPortableTrip
	device string
}

func planPortableImports(ctx context.Context, tx *sql.Tx, account string, batch []preparedPortableTrip, assignments map[string]*string) ([]portableInsert, int, error) {
	devices, err := readPortabilityDevices(ctx, tx, account)
	if err != nil {
		return nil, 0, err
	}
	known := map[string]bool{"": true}
	for _, device := range devices {
		known[device.ID] = true
	}
	list := make([]portableInsert, 0, len(batch))
	seen := make(map[string]bool, len(batch))
	unchanged := 0
	for _, entry := range batch {
		seen[entry.Summary.UUID] = true
		assessment, err := portabilityAssessment(ctx, tx, account, entry, devices)
		if err != nil {
			return nil, 0, err
		}
		switch assessment.StatusOnServer {
		case "conflict", "deleted":
			return nil, 0, errPortableConflict
		case "already_exists":
			unchanged++
			continue
		}
		device := assessment.DeviceID
		if chosen, explicit := assignments[entry.Summary.UUID]; explicit {
			device = ""
			if chosen != nil {
				device = strings.ToLower(*chosen)
				if device == "" {
					return nil, 0, errPortableAttachment
				}
			}
		} else if assessment.Attachment == "model" {
			return nil, 0, errPortableAttachment
		}
		if !known[device] {
			return nil, 0, errPortableAttachment
		}
		list = append(list, portableInsert{entry, device})
	}
	for id := range assignments {
		if !seen[id] {
			return nil, 0, errPortableAttachment
		}
	}
	return list, unchanged, nil
}

func insertPortableTrip(ctx context.Context, tx *sql.Tx, account string, job portableInsert) error {
	archive, err := os.Open(job.entry.ZIP)
	if err != nil {
		return err
	}
	defer archive.Close()
	detailFile, err := os.Open(job.entry.Detail)
	if err != nil {
		return err
	}
	defer detailFile.Close()
	var detail tripDetail
	if err = json.NewDecoder(detailFile).Decode(&detail); err != nil {
		return err
	}
	detail.DeviceID = job.device
	_, _, err = insertNewTrip(ctx, tx, account, detail, job.entry.Digest, archive)
	return err
}

func (s *service) portabilityImport(w http.ResponseWriter, r *http.Request, auth credential) {
	s.portabilityJob(w, r, auth, func(ctx context.Context, directory string) error {
		archive, assignments, err := readPortabilityMultipart(w, r, directory)
		if err != nil {
			return err
		}
		defer archive.Close()
		batch, err := portableBatch(ctx, archive, directory, true)
		if err != nil {
			return err
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		inserts, unchanged, err := planPortableImports(ctx, tx, auth.ID, batch, assignments)
		if err != nil {
			return err
		}
		for _, insert := range inserts {
			if err = insertPortableTrip(ctx, tx, auth.ID, insert); err != nil {
				return err
			}
		}
		if len(inserts) > 0 {
			err = s.commitCommunityChange(tx)
		} else {
			err = tx.Commit()
		}
		if err != nil {
			return err
		}
		if len(inserts) > 0 {
			s.requestMapIndex(auth.ID)
		}
		writeJSON(w, 200, struct {
			Imported  int `json:"imported"`
			Unchanged int `json:"unchanged"`
		}{len(inserts), unchanged})
		return nil
	})
}

func (s *service) portabilityAttach(w http.ResponseWriter, r *http.Request, auth credential) {
	if !communityWebSession(r, auth) {
		reject(w, r, 403, "une session Web est requise")
		return
	}
	var input struct {
		DeviceID json.RawMessage `json:"deviceId"`
	}
	if decodeJSON(w, r, &input) != nil || len(input.DeviceID) == 0 {
		reject(w, r, 400, errPortableAttachment.Error())
		return
	}
	var device string
	null := bytes.Equal(input.DeviceID, []byte("null"))
	if !null && (json.Unmarshal(input.DeviceID, &device) != nil || !validUUID(device)) {
		reject(w, r, 400, errPortableAttachment.Error())
		return
	}
	device = strings.ToLower(device)
	id := strings.ToLower(r.PathValue("uuid"))
	if !validUUID(id) {
		reject(w, r, 404, "trajet introuvable")
		return
	}
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer tx.Rollback()
	record, err := findSync(ctx, tx, auth.ID, id)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && record.Deleted) {
		reject(w, r, 404, "trajet introuvable")
		return
	}
	if err != nil {
		s.storageError(w, err)
		return
	}
	known, err := knownPortabilityDevice(ctx, tx, auth.ID, device)
	if err != nil {
		s.storageError(w, err)
		return
	}
	if !known {
		reject(w, r, 400, errPortableAttachment.Error())
		return
	}
	if err = attachPortableTrip(ctx, tx, auth.ID, record, device); err != nil {
		s.storageError(w, err)
		return
	}
	current, err := findSync(ctx, tx, auth.ID, id)
	if err == nil {
		if record.DeviceID == device {
			err = tx.Commit()
		} else {
			err = s.commitCommunityChange(tx)
		}
	}
	if err != nil {
		s.storageError(w, err)
		return
	}
	if record.DeviceID != device {
		s.requestMapIndex(auth.ID)
	}
	var responseDevice *string
	if device != "" {
		responseDevice = &device
	}
	writeJSON(w, 200, struct {
		DeviceID *string `json:"deviceId"`
		Revision int64   `json:"revision"`
	}{responseDevice, current.Revision})
}
