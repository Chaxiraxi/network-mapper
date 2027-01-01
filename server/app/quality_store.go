package main

import (
	"context"
	"database/sql"
)

func initializeQuality(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS map_quality_index (
			account_id TEXT NOT NULL, uuid TEXT NOT NULL, failed INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY(account_id,uuid),
			FOREIGN KEY(account_id,uuid) REFERENCES trips(account_id,uuid) ON DELETE CASCADE
		);
		CREATE TABLE IF NOT EXISTS map_quality_episodes (
			account_id TEXT NOT NULL, uuid TEXT NOT NULL, start_ms INTEGER NOT NULL, end_ms INTEGER NOT NULL,
			PRIMARY KEY(account_id,uuid,start_ms),
			FOREIGN KEY(account_id,uuid) REFERENCES map_quality_index(account_id,uuid) ON DELETE CASCADE
		);
		CREATE TABLE IF NOT EXISTS map_quality_samples (
			id INTEGER PRIMARY KEY, account_id TEXT NOT NULL, uuid TEXT NOT NULL, device_id TEXT NOT NULL,
			operator_id TEXT NOT NULL, start_ms INTEGER NOT NULL, end_ms INTEGER NOT NULL,
			min_x REAL NOT NULL, min_y REAL NOT NULL, max_x REAL NOT NULL, max_y REAL NOT NULL,
			kind TEXT NOT NULL, value REAL NOT NULL,
			FOREIGN KEY(account_id,uuid) REFERENCES map_quality_index(account_id,uuid) ON DELETE CASCADE
		);
		CREATE INDEX IF NOT EXISTS map_quality_samples_account_time ON map_quality_samples(account_id,start_ms);
		CREATE INDEX IF NOT EXISTS map_quality_samples_trip ON map_quality_samples(account_id,uuid);
	`)
	if err != nil {
		return err
	}
	return initializeDiagnostic(db)
}

func storeQualityProjection(ctx context.Context, tx *sql.Tx, accountID string, detail tripDetail) error {
	claim, err := tx.ExecContext(ctx, `INSERT INTO map_quality_index(account_id,uuid)
		SELECT account_id,uuid FROM trips WHERE account_id=? AND uuid=? ON CONFLICT DO NOTHING`, accountID, detail.UUID)
	if err != nil {
		return err
	}
	count, err := claim.RowsAffected()
	if err != nil || count == 0 || detail.DeviceID == "" {
		return err
	}
	for _, span := range detail.Outages {
		if _, err := tx.ExecContext(ctx, `INSERT INTO map_quality_episodes(account_id,uuid,start_ms,end_ms) VALUES(?,?,?,?)`,
			accountID, detail.UUID, detail.mapTimeOrigin+span[0], detail.mapTimeOrigin+span[1]); err != nil {
			return err
		}
	}
	if len(detail.qualityWindows) == 0 {
		return nil
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO map_quality_samples
		(account_id,uuid,device_id,operator_id,start_ms,end_ms,min_x,min_y,max_x,max_y,kind,value)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, window := range detail.qualityWindows {
		if err := ctx.Err(); err != nil {
			return err
		}
		box, operator, ok := localizeQualityWindow(detail, window)
		if !ok {
			continue
		}
		start := detail.mapTimeOrigin + window.span[0] - detail.TimeOriginMs
		end := detail.mapTimeOrigin + window.span[1] - detail.TimeOriginMs
		if window.localized {
			start = detail.mapTimeOrigin + window.nominalStartMs - detail.TimeOriginMs
			end = start + int64(1000)
		}
		if _, err := stmt.ExecContext(ctx, accountID, detail.UUID, detail.DeviceID, operator, start, end,
			box.minX, box.minY, box.maxX, box.maxY, window.kind, window.value); err != nil {
			return err
		}
	}
	return nil
}
