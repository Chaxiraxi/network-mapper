package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"
	"slices"
	"time"
)

func initializeMap(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS map_preferences (
			account_id TEXT PRIMARY KEY NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
			indicator TEXT NOT NULL CHECK (indicator IN ('cumulative','meanTripRate','quality')),
			missing_style TEXT NOT NULL CHECK (missing_style IN ('gray','transparent','hatched'))
		);
		CREATE TABLE IF NOT EXISTS map_projections (
			account_id TEXT NOT NULL, uuid TEXT NOT NULL, failed INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY(account_id,uuid),
			FOREIGN KEY(account_id,uuid) REFERENCES trips(account_id,uuid) ON DELETE CASCADE
		);
		CREATE TABLE IF NOT EXISTS map_segments (
			id INTEGER PRIMARY KEY,
			account_id TEXT NOT NULL, uuid TEXT NOT NULL, device_id TEXT NOT NULL, device_label TEXT NOT NULL,
			operator_id TEXT NOT NULL, operator_label TEXT NOT NULL,
			start_ms REAL NOT NULL, end_ms REAL NOT NULL,
			x0 REAL NOT NULL, y0 REAL NOT NULL, x1 REAL NOT NULL, y1 REAL NOT NULL,
			outage INTEGER NOT NULL CHECK (outage IN (0,1)),
			FOREIGN KEY(account_id,uuid) REFERENCES map_projections(account_id,uuid) ON DELETE CASCADE
		);
		CREATE INDEX IF NOT EXISTS map_segments_trip ON map_segments(account_id,uuid);
		CREATE INDEX IF NOT EXISTS map_segments_device ON map_segments(account_id,device_id,start_ms);
		CREATE VIRTUAL TABLE IF NOT EXISTS map_segment_boxes USING rtree(id,min_x,max_x,min_y,max_y);
		CREATE TRIGGER IF NOT EXISTS map_segment_index_insert AFTER INSERT ON map_segments
			BEGIN
				INSERT INTO map_segment_boxes VALUES(
					new.id,min(new.x0,new.x1),max(new.x0,new.x1),min(new.y0,new.y1),max(new.y0,new.y1));
			END;
		CREATE TRIGGER IF NOT EXISTS map_segment_index_delete AFTER DELETE ON map_segments
			BEGIN DELETE FROM map_segment_boxes WHERE id=old.id; END;
	`)
	return err
}

func (s *service) requestMapIndex(accountID string) {
	s.mapIndexMu.Lock()
	defer s.mapIndexMu.Unlock()
	if s.mapIndexContext.Err() != nil {
		return
	}
	if !slices.Contains(s.mapIndexQueue, accountID) {
		s.mapIndexQueue = append(s.mapIndexQueue, accountID)
	}
	if s.mapIndexRunning {
		return
	}
	s.mapIndexRunning = true
	s.mapIndexWorkers.Add(1)
	go s.runMapIndexQueue()
}

func (s *service) stopMapIndex() {
	s.mapIndexMu.Lock()
	s.mapIndexCancel()
	s.mapIndexQueue = nil
	s.mapIndexMu.Unlock()
	s.mapIndexWorkers.Wait()
}

func (s *service) runMapIndexQueue() {
	defer s.mapIndexWorkers.Done()
	for {
		s.mapIndexMu.Lock()
		if len(s.mapIndexQueue) == 0 {
			s.mapIndexRunning = false
			s.mapIndexMu.Unlock()
			return
		}
		accountID := s.mapIndexQueue[0]
		s.mapIndexQueue = slices.Delete(s.mapIndexQueue, 0, 1)
		s.mapIndexMu.Unlock()
		s.indexPendingMapTrips(accountID)
	}
}

func (s *service) indexPendingMapTrips(accountID string) {
	ctx, cancel := context.WithTimeout(s.mapIndexContext, 4*time.Minute)
	defer cancel()
	for ctx.Err() == nil {
		var uuid, deviceID string
		err := s.db.QueryRowContext(ctx, `SELECT t.uuid,coalesce(json_extract(t.summary,'$.deviceId'),'')
			FROM trips t LEFT JOIN map_projections p ON p.account_id=t.account_id AND p.uuid=t.uuid
				LEFT JOIN map_quality_index q ON q.account_id=t.account_id AND q.uuid=t.uuid
				LEFT JOIN map_diagnostic_index d ON d.account_id=t.account_id AND d.uuid=t.uuid
				LEFT JOIN itinerary_members i ON i.account_id=t.account_id AND i.uuid=t.uuid
				WHERE t.account_id=? AND (p.uuid IS NULL OR (p.failed=0 AND (q.uuid IS NULL OR i.uuid IS NULL OR d.uuid IS NULL)))
				ORDER BY p.uuid IS NOT NULL,t.started_ms,t.uuid LIMIT 1`, accountID).Scan(&uuid, &deviceID)
		if errors.Is(err, sql.ErrNoRows) {
			return
		}
		if err == nil {
			err = s.indexMapTrip(ctx, accountID, uuid, deviceID)
		}
		if err != nil {
			if ctx.Err() == nil {
				s.invalidateSharedMaps()
				var sqliteError interface{ Code() int }
				if errors.As(err, &sqliteError) {
					log.Printf("map projection: sqlite code %d", sqliteError.Code())
				} else {
					log.Printf("map projection: %T", err)
				}
			}
			return
		}
	}
}

func (s *service) indexMapTrip(ctx context.Context, accountID, uuid, deviceID string) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists int
	err = tx.QueryRowContext(ctx, "SELECT 1 FROM trips WHERE account_id=? AND uuid=?", accountID, uuid).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	archive, err := os.CreateTemp(s.directory, "projection-*.tmp")
	if err != nil {
		return err
	}
	defer func() { archive.Close(); _ = os.Remove(archive.Name()) }()
	size, err := copyArchive(ctx, tx, accountID, uuid, archive)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	detail, _, err := parseArchiveMode(ctx, archive, size, deviceID, true)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Publish a failed projection and its dependent rows together.
		return s.storeFailedMapProjection(ctx, accountID, uuid)
	}
	return s.storeMapProjection(ctx, accountID, detail)
}

func (s *service) storeFailedMapProjection(ctx context.Context, accountID, uuid string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, statement := range []string{
		`INSERT INTO map_projections(account_id,uuid,failed)
			SELECT account_id,uuid,1 FROM trips WHERE account_id=? AND uuid=? ON CONFLICT DO NOTHING`,
		`INSERT INTO map_quality_index(account_id,uuid,failed)
			SELECT account_id,uuid,1 FROM trips WHERE account_id=? AND uuid=? ON CONFLICT DO NOTHING`,
		`INSERT INTO map_diagnostic_index(account_id,uuid,failed)
			SELECT account_id,uuid,1 FROM trips WHERE account_id=? AND uuid=? ON CONFLICT DO NOTHING`,
		`INSERT INTO itinerary_members(account_id,uuid)
			SELECT account_id,uuid FROM trips WHERE account_id=? AND uuid=? ON CONFLICT DO NOTHING`,
	} {
		if _, err := tx.ExecContext(ctx, statement, accountID, uuid); err != nil {
			return err
		}
	}
	return s.commitCommunityChange(tx)
}

func (s *service) storeMapProjection(ctx context.Context, accountID string, detail tripDetail) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var deviceID string
	err = tx.QueryRowContext(ctx, `SELECT coalesce(json_extract(summary,'$.deviceId'),'')
		FROM trips WHERE account_id=? AND uuid=?`, accountID, detail.UUID).Scan(&deviceID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && deviceID != detail.DeviceID) {
		// The projection queue will pick up the current attachment on its next pass.
		return nil
	}
	if err != nil {
		return err
	}
	claim, err := tx.ExecContext(ctx, `INSERT INTO map_projections(account_id,uuid)
		SELECT account_id,uuid FROM trips WHERE account_id=? AND uuid=? ON CONFLICT DO NOTHING`, accountID, detail.UUID)
	if err != nil {
		return err
	}
	count, err := claim.RowsAffected()
	if err != nil {
		return err
	}
	if err := storeDiagnosticProjection(ctx, tx, accountID, detail); err != nil {
		return err
	}
	if count == 0 {
		if err := storeQualityProjection(ctx, tx, accountID, detail); err != nil {
			return err
		}
		if err := storeItineraryProjection(ctx, tx, accountID, detail); err != nil {
			return err
		}
		return s.commitCommunityChange(tx)
	}
	statement, err := tx.PrepareContext(ctx, `INSERT INTO map_segments(account_id,uuid,device_id,device_label,operator_id,operator_label,
		start_ms,end_ms,x0,y0,x1,y1,outage) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer statement.Close()
	err = overlapObserved(detail, func(fragment mapFragment) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, err := statement.ExecContext(ctx, accountID, detail.UUID, detail.DeviceID, detail.Device, fragment.operator.ID, fragment.operator.Label,
			fragment.start, fragment.end, fragment.a.x, fragment.a.y, fragment.b.x, fragment.b.y, fragment.outage)
		return err
	})
	if err != nil {
		return err
	}
	if err := storeQualityProjection(ctx, tx, accountID, detail); err != nil {
		return err
	}
	if err := storeItineraryProjection(ctx, tx, accountID, detail); err != nil {
		return err
	}
	return s.commitCommunityChange(tx)
}
