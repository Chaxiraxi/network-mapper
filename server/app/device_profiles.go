package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"unicode"
)

type androidDeviceProfile struct {
	Manufacturer        string `json:"manufacturer"`
	Model               string `json:"model"`
	SystemVersion       string `json:"systemVersion"`
	FirstInstallAtMs    *int64 `json:"firstInstallAtMs"`
	UptimeMs            *int64 `json:"uptimeMs"`
	ProfileObservedAtMs *int64 `json:"profileObservedAtMs"`
}

type deviceCatalogEntry struct {
	Name        string `json:"name"`
	Market      string `json:"market"`
	ReleaseDate string `json:"releaseDate"`
	SourceURL   string `json:"sourceUrl"`
}

func deviceCatalog(model string) *deviceCatalogEntry {
	const samsungSource = "https://news.samsung.com/ch_fr/le-nouveau-s21-fe-5g-allie-performance-appareil-photo-et-design"
	const pixel8Source = "https://blog.google/intl/fr-fr/nouveautes-produits/appareils-services/pixel-8-pixel-8-pro/"
	const pixel9Source = "https://blog.google/intl/fr-fr/nouveautes-produits/telephones-pixel-9-meilleur-ia-google/"
	switch strings.ToLower(strings.TrimSpace(model)) {
	case "sm-g990b", "sm-g990b/ds":
		return &deviceCatalogEntry{"Galaxy S21 FE 5G", "CH", "2022-01-04", samsungSource}
	case "pixel 8":
		return &deviceCatalogEntry{"Pixel 8", "FR", "2023-10-12", pixel8Source}
	case "pixel 8 pro":
		return &deviceCatalogEntry{"Pixel 8 Pro", "FR", "2023-10-12", pixel8Source}
	case "pixel 9":
		return &deviceCatalogEntry{"Pixel 9", "FR", "2024-08-22", pixel9Source}
	case "pixel 9 pro xl":
		return &deviceCatalogEntry{"Pixel 9 Pro XL", "FR", "2024-08-22", pixel9Source}
	default:
		return nil
	}
}

type accountDevice struct {
	ID                   string              `json:"id"`
	Label                string              `json:"label"`
	FirstMeasurementAtMs *int64              `json:"firstMeasurementAtMs"`
	Catalog              *deviceCatalogEntry `json:"catalog"`
	androidDeviceProfile
}

type accountDeviceResolution struct {
	DeviceID *string         `json:"deviceId"`
	Devices  []accountDevice `json:"devices"`
}

func initializeDeviceProfiles(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS device_installations (
			account_id TEXT NOT NULL,
			installation_id TEXT NOT NULL,
			device_id TEXT NOT NULL,
			manufacturer TEXT NOT NULL,
			model TEXT NOT NULL,
			system_version TEXT NOT NULL,
			first_install_ms INTEGER,
			uptime_ms INTEGER,
			observed_ms INTEGER,
			received_ms INTEGER NOT NULL,
			PRIMARY KEY(account_id,installation_id),
			FOREIGN KEY (account_id, device_id) REFERENCES portability_devices(account_id,device_id) ON DELETE CASCADE
		);
		CREATE INDEX IF NOT EXISTS device_installations_profile ON device_installations(account_id,device_id,received_ms DESC,installation_id);
	`)
	return err
}

func canonicalInstallation(ctx context.Context, tx *sql.Tx, account, installation string) (string, error) {
	if installation == "" {
		return "", nil
	}
	var device string
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(
		(SELECT device_id FROM device_installations WHERE account_id=? AND installation_id=?), ?)`,
		account, installation, installation).Scan(&device)
	return device, err
}

func readAccountDevices(ctx context.Context, tx *sql.Tx, account string) ([]accountDevice, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT d.device_id, coalesce(p.manufacturer,''), coalesce(nullif(p.model,''),d.model),
			coalesce(p.system_version,''), p.first_install_ms,p.uptime_ms,p.observed_ms,
			(SELECT min(t.started_ms) FROM trip_sync r JOIN trips t ON t.account_id=r.account_id AND t.uuid=r.uuid
			 WHERE r.account_id=d.account_id AND r.device_id=d.device_id AND r.deleted=0)
		FROM portability_devices d
		LEFT JOIN device_installations p ON p.account_id=d.account_id AND p.installation_id=(
			SELECT installation_id FROM device_installations WHERE account_id=d.account_id AND device_id=d.device_id
			ORDER BY received_ms DESC, installation_id LIMIT 1)
		WHERE d.account_id=? ORDER BY d.model,d.device_id`, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	devices := []accountDevice{}
	for rows.Next() {
		var d accountDevice
		if err := rows.Scan(&d.ID, &d.Manufacturer, &d.Model, &d.SystemVersion, &d.FirstInstallAtMs, &d.UptimeMs,
			&d.ProfileObservedAtMs, &d.FirstMeasurementAtMs); err != nil {
			return nil, err
		}
		d.Catalog = deviceCatalog(d.Model)
		d.Label = d.Model
		if d.Label == "" {
			d.Label = "Appareil"
		}
		devices = append(devices, d)
	}
	return devices, rows.Err()
}

func (p androidDeviceProfile) valid() bool {
	for _, val := range []string{p.Manufacturer, p.Model, p.SystemVersion} {
		if len(val) > 128 || strings.ContainsRune(val, unicode.ReplacementChar) || strings.IndexFunc(val, unicode.IsControl) >= 0 {
			return false
		}
	}
	for _, val := range []*int64{p.FirstInstallAtMs, p.ProfileObservedAtMs} {
		if val != nil && (*val <= 0 || *val > time.Now().Add(24*time.Hour).UnixMilli()) {
			return false
		}
	}
	return (p.UptimeMs == nil || (p.ProfileObservedAtMs != nil && *p.UptimeMs >= 0 && *p.UptimeMs <= *p.ProfileObservedAtMs)) &&
		(p.FirstInstallAtMs == nil || p.ProfileObservedAtMs == nil || *p.FirstInstallAtMs <= *p.ProfileObservedAtMs)
}

func (s *service) accountDevices(w http.ResponseWriter, r *http.Request, auth credential) {
	s.deviceResolution(w, r, auth, "", nil)
}

func (s *service) resolveDevice(w http.ResponseWriter, r *http.Request, auth credential) {
	installation, ok := requestDevice(w, r)
	if ok {
		s.deviceResolution(w, r, auth, installation, nil)
	}
}

type deviceInstallChoice struct {
	target  string
	profile androidDeviceProfile
}

func (s *service) bindDevice(w http.ResponseWriter, r *http.Request, auth credential) {
	installation, ok := requestDevice(w, r)
	if !ok {
		return
	}
	var input struct {
		DeviceID json.RawMessage       `json:"deviceId"`
		Profile  *androidDeviceProfile `json:"profile"`
	}
	target := installation
	if decodeJSON(w, r, &input) != nil || len(input.DeviceID) == 0 || input.Profile == nil || !input.Profile.valid() ||
		(string(input.DeviceID) != "null" && (json.Unmarshal(input.DeviceID, &target) != nil || !validUUID(target))) {
		reject(w, r, 400, "choix ou profil d’appareil invalide")
		return
	}
	s.deviceResolution(w, r, auth, installation, &deviceInstallChoice{strings.ToLower(target), *input.Profile})
}

func (s *service) deviceResolution(w http.ResponseWriter, r *http.Request, auth credential, installation string, choice *deviceInstallChoice) {
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: choice == nil})
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer tx.Rollback()
	var resolved *string
	if installation != "" {
		id, err := canonicalInstallation(ctx, tx, auth.ID, installation)
		if err != nil {
			s.storageError(w, err)
			return
		}
		exists, err := knownPortabilityDevice(ctx, tx, auth.ID, id)
		if err != nil {
			s.storageError(w, err)
			return
		}
		if exists {
			resolved = &id
		}
		if choice != nil {
			if exists && id != choice.target {
				reject(w, r, 409, "installation déjà associée à un appareil")
				return
			}
			if choice.target != installation {
				known, err := knownPortabilityDevice(ctx, tx, auth.ID, choice.target)
				if err != nil {
					s.storageError(w, err)
					return
				}
				if !known {
					reject(w, r, 404, "appareil introuvable")
					return
				}
			}
			if err := persistDeviceChoice(ctx, tx, auth.ID, installation, *choice); err != nil {
				s.storageError(w, err)
				return
			}
			resolved = &choice.target
		}
	}
	devices, err := readAccountDevices(ctx, tx, auth.ID)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		s.storageError(w, err)
		return
	}
	if installation == "" {
		writeJSON(w, 200, struct {
			Devices []accountDevice `json:"devices"`
		}{devices})
		return
	}
	writeJSON(w, 200, accountDeviceResolution{resolved, devices})
}

func persistDeviceChoice(ctx context.Context, tx *sql.Tx, account, installation string, choice deviceInstallChoice) error {
	p := choice.profile
	if err := registerPortabilityDevice(ctx, tx, account, choice.target, p.Model); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO device_installations
		(account_id,installation_id,device_id,manufacturer,model,system_version,first_install_ms,uptime_ms,observed_ms,received_ms)
		VALUES(?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(account_id,installation_id) DO UPDATE SET manufacturer=excluded.manufacturer,
		model=excluded.model,system_version=excluded.system_version,
		first_install_ms=coalesce(device_installations.first_install_ms,excluded.first_install_ms),
		uptime_ms=excluded.uptime_ms,observed_ms=excluded.observed_ms,received_ms=excluded.received_ms
		WHERE device_installations.device_id=excluded.device_id
		AND coalesce(excluded.observed_ms,0)>=coalesce(device_installations.observed_ms,0)`,
		account, installation, choice.target, p.Manufacturer, p.Model, p.SystemVersion, p.FirstInstallAtMs, p.UptimeMs,
		p.ProfileObservedAtMs, time.Now().UnixMilli())
	return err
}
