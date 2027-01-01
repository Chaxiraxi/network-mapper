package main

import (
	"context"
	"database/sql"
)

func initializePortability(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS portability_devices (
			account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
			device_id TEXT NOT NULL, model TEXT NOT NULL,
			PRIMARY KEY(account_id,device_id)
		);
		INSERT OR IGNORE INTO portability_devices(account_id,device_id,model)
		SELECT s.account_id,s.device_id,coalesce(max(json_extract(t.summary,'$.device')),'')
		FROM trip_sync s LEFT JOIN trips t ON t.account_id=s.account_id AND t.uuid=s.uuid
		WHERE s.device_id<>'' GROUP BY s.account_id,s.device_id;
	`)
	return err
}

func registerPortabilityDevice(ctx context.Context, tx *sql.Tx, account, device, model string) error {
	if device == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO portability_devices(account_id,device_id,model) VALUES(?,?,?)
		ON CONFLICT(account_id,device_id) DO UPDATE SET model=excluded.model
		WHERE excluded.model<>'' AND portability_devices.model=''`, account, device, model)
	return err
}

type portabilityDevice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	model string
}

func readPortabilityDevices(ctx context.Context, tx *sql.Tx, account string) ([]portabilityDevice, error) {
	rows, err := tx.QueryContext(ctx, `SELECT device_id,model FROM portability_devices WHERE account_id=? ORDER BY model,device_id`, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	devices := []portabilityDevice{}
	for rows.Next() {
		var device portabilityDevice
		if err := rows.Scan(&device.ID, &device.model); err != nil {
			return nil, err
		}
		device.Label = deviceLabel(device.ID, device.model)
		devices = append(devices, device)
	}
	return devices, rows.Err()
}

func knownPortabilityDevice(ctx context.Context, tx *sql.Tx, account, device string) (bool, error) {
	if device == "" {
		return true, nil
	}
	var known bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM portability_devices WHERE account_id=? AND device_id=?)`, account, device).Scan(&known)
	return known, err
}

func attachPortableTrip(ctx context.Context, tx *sql.Tx, account string, record syncRecord, device string) error {
	if record.DeviceID == device {
		return nil
	}
	revision, err := nextSyncRevision(ctx, tx, account)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE trip_sync SET device_id=?, revision=?
		WHERE account_id=? AND uuid=? AND deleted=0`, device, revision, account, record.UUID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE trips SET summary=CAST(json_set(summary,'$.deviceId',?) AS BLOB),
		detail=CAST(json_set(detail,'$.deviceId',?) AS BLOB) WHERE account_id=? AND uuid=?`, device, device, account, record.UUID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM map_projections WHERE account_id=? AND uuid=?`, account, record.UUID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM map_quality_index WHERE account_id=? AND uuid=?`, account, record.UUID); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM map_diagnostic_index WHERE account_id=? AND uuid=?`, account, record.UUID)
	return err
}
