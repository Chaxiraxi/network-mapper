package main

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func (s *service) portabilityExport(w http.ResponseWriter, r *http.Request, auth credential) {
	s.portabilityJob(w, r, auth, func(ctx context.Context, directory string) error {
		kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || kind != "application/json" {
			reject(w, r, 415, "application/json requis")
			return nil
		}
		var input struct {
			UUIDs []string `json:"uuids"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPortableJSON))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF || len(input.UUIDs) == 0 {
			reject(w, r, 400, "sélection de trajets invalide")
			return nil
		}
		if len(input.UUIDs) > maxPortableTrips {
			return errPortableLarge
		}
		seen := make(map[string]bool, len(input.UUIDs))
		for i, id := range input.UUIDs {
			id = strings.ToLower(id)
			if !validUUID(id) || seen[id] {
				reject(w, r, 400, "sélection de trajets invalide")
				return nil
			}
			seen[id] = true
			input.UUIDs[i] = id
		}
		result, err := os.OpenFile(filepath.Join(directory, "output.zip"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if err != nil {
			return err
		}
		defer result.Close()
		if err = s.writePortableExport(ctx, auth.ID, input.UUIDs, directory, result); err != nil {
			return err
		}
		size, err := result.Seek(0, io.SeekCurrent)
		if err != nil {
			return err
		}
		if _, err = result.Seek(0, io.SeekStart); err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="network-mapper-trajets.zip"`)
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		w.WriteHeader(200)
		// A disconnected client receives an incomplete download, never an additional JSON body.
		_, _ = io.Copy(w, result)
		return nil
	})
}

func (s *service) writePortableExport(ctx context.Context, account string, ids []string, directory string, target io.Writer) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	records := make([]syncRecord, 0, len(ids))
	for _, id := range ids {
		record, err := findSync(ctx, tx, account, id)
		if err != nil {
			return err
		}
		if record.Deleted {
			return sql.ErrNoRows
		}
		records = append(records, record)
	}
	single, err := os.OpenFile(filepath.Join(directory, "export-source.zip"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer single.Close()
	writer := zip.NewWriter(&portableOutput{target, maxArchive})
	remaining := uint64(maxPortableUncompressed)
	for i, record := range records {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := single.Truncate(0); err != nil {
			return err
		}
		if _, err := single.Seek(0, io.SeekStart); err != nil {
			return err
		}
		size, err := copyArchive(ctx, tx, account, record.UUID, single)
		if err != nil {
			return err
		}
		if size <= 0 {
			return errors.New("archive absente")
		}
		reader, err := zip.NewReader(single, size)
		if err != nil {
			return errPortableInvalid
		}
		pairs, err := portablePairs(reader)
		if err != nil {
			return err
		}
		if len(pairs) != 1 {
			return errPortableInvalid
		}
		if err := validatePortableObservations(pairs[0].observations); err != nil {
			return err
		}
		if err := exportPortablePair(writer, pairs[0], record.DeviceID, i+1, &remaining); err != nil {
			return err
		}
	}
	if err = writer.Close(); err != nil {
		return err
	}
	return tx.Commit()
}
