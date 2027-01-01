package main

import (
	"context"
	"database/sql"
	"math"
	"sort"
)

const (
	diagnosticSignalKind   = "signal"
	diagnosticRecoveryKind = "recovery"
)

type diagnosticSignal struct {
	at, observedAt int64
	operator       string
	dbm            float64
}

func (q *qualityArchiveData) readRadio(at int64, values map[string]any) {
	age := number(values, "signalAgeMs", -1)
	dbm := decimal(values, "signalDbm")
	operator := identifyOperator(values).ID
	if age < 0 || age > 3000 || age > at || math.IsNaN(dbm) || dbm < -160 || dbm > -20 ||
		!publicOperatorCode.MatchString(operator) || len(q.signals) >= maxQualityEvents {
		return
	}
	q.signals = append(q.signals, diagnosticSignal{at - age, at, operator, dbm})
}

func initializeDiagnostic(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS map_diagnostic_index (
			account_id TEXT NOT NULL, uuid TEXT NOT NULL, failed INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY(account_id,uuid),
			FOREIGN KEY(account_id,uuid) REFERENCES trips(account_id,uuid) ON DELETE CASCADE
		);
		CREATE TABLE IF NOT EXISTS map_diagnostic_events (
			account_id TEXT NOT NULL, uuid TEXT NOT NULL, kind TEXT NOT NULL,
			time_ms INTEGER NOT NULL, operator_id TEXT NOT NULL, x REAL NOT NULL, y REAL NOT NULL,
			value REAL, incident_start_ms INTEGER,
			PRIMARY KEY(account_id,uuid,kind,time_ms),
			FOREIGN KEY(account_id,uuid) REFERENCES map_diagnostic_index(account_id,uuid) ON DELETE CASCADE
		);
		CREATE INDEX IF NOT EXISTS map_diagnostic_events_time ON map_diagnostic_events(account_id,time_ms);
	`)
	return err
}

func reliableDiagnosticGPS(detail tripDetail, at float64) (mapPoint, bool) {
	points := detail.Points
	index := sort.Search(len(points), func(i int) bool { return points[i][0] >= at })
	valid := func(i int) bool {
		return i >= 0 && i < len(detail.gpsAccuracy) && detail.gpsAccuracy[i] > 0 && detail.gpsAccuracy[i] <= 50
	}
	if index < len(points) && points[index][0] == at && valid(index) {
		return mercator(points[index][1], points[index][2]), true
	}
	if index == 0 || index == len(points) || !valid(index-1) || !valid(index) {
		return mapPoint{}, false
	}
	a, b := points[index-1], points[index]
	if b[0] <= a[0] || b[0]-a[0] > freshness || math.Abs(a[2]-b[2]) > 180 {
		return mapPoint{}, false
	}
	return interpolateMap(mercator(a[1], a[2]), mercator(b[1], b[2]), (at-a[0])/(b[0]-a[0])), true
}

func storeDiagnosticProjection(ctx context.Context, tx *sql.Tx, accountID string, detail tripDetail) error {
	claim, err := tx.ExecContext(ctx, `INSERT INTO map_diagnostic_index(account_id,uuid)
		SELECT account_id,uuid FROM trips WHERE account_id=? AND uuid=? ON CONFLICT DO NOTHING`, accountID, detail.UUID)
	if err != nil {
		return err
	}
	count, err := claim.RowsAffected()
	if err != nil || count == 0 || detail.DeviceID == "" || len(detail.Points) == 0 {
		return err
	}
	insert, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO map_diagnostic_events
		(account_id,uuid,kind,time_ms,operator_id,x,y,value,incident_start_ms) VALUES(?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer insert.Close()
	for _, signal := range detail.diagnosticSignals {
		at := float64(signal.at - detail.TimeOriginMs)
		point, ok := reliableDiagnosticGPS(detail, at)
		if !ok {
			continue
		}
		observed := float64(signal.observedAt - detail.TimeOriginMs)
		covered, op, _ := segmentContext(detail, at, observed+1)
		if op.ID != signal.operator || covered <= observed {
			continue
		}
		if _, err := insert.ExecContext(ctx, accountID, detail.UUID, diagnosticSignalKind, detail.mapTimeOrigin+int64(at), op.ID, point.x, point.y, signal.dbm, nil); err != nil {
			return err
		}
	}
	for _, recovery := range detail.Recoveries {
		episode := sort.Search(len(detail.Outages), func(i int) bool { return detail.Outages[i][1] >= recovery.OutageEnd })
		if episode == len(detail.Outages) || detail.Outages[episode][1] != recovery.OutageEnd {
			continue
		}
		at := float64(recovery.Time)
		point, ok := reliableDiagnosticGPS(detail, at)
		if !ok {
			continue
		}
		_, op, _ := segmentContext(detail, at, at+1)
		if _, err := insert.ExecContext(ctx, accountID, detail.UUID, diagnosticRecoveryKind, detail.mapTimeOrigin+recovery.Time, op.ID, point.x, point.y, nil,
			detail.mapTimeOrigin+detail.Outages[episode][0]); err != nil {
			return err
		}
	}
	return nil
}
