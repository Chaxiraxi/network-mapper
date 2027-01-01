package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"os"
)

// Historical trips retain their original archive and all previously calculated durations.
func (s *service) withRecoveryProjection(ctx context.Context, accountID, tripID string, current []byte) []byte {
	select {
	case s.projectionSlots <- struct{}{}:
		defer func() { <-s.projectionSlots }()
	default:
		return current
	}
	data, err := s.cacheRecoveries(ctx, accountID, tripID)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("recovery projection: %T", err)
		}
		return current
	}
	return data
}

func (s *service) cacheRecoveries(ctx context.Context, accountID, tripID string) ([]byte, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var current []byte
	var cache sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT detail,json_type(detail,'$.recoveries')
		FROM trips WHERE account_id=? AND uuid=?`, accountID, tripID).Scan(&current, &cache); err != nil {
		return nil, err
	}
	if cache.Valid {
		return current, nil
	}
	archive, err := os.CreateTemp(s.directory, "projection-*.tmp")
	if err != nil {
		return nil, err
	}
	defer func() { archive.Close(); _ = os.Remove(archive.Name()) }()
	size, err := copyArchive(ctx, tx, accountID, tripID, archive)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	detail, _, err := parseArchive(ctx, archive, size, "")
	if err != nil {
		return nil, err
	}
	recoveries, err := json.Marshal(detail.Recoveries)
	if err != nil {
		return nil, err
	}
	var updated []byte
	err = s.db.QueryRowContext(ctx, `UPDATE trips SET detail=json_set(detail,'$.recoveries',json(?))
		WHERE account_id=? AND uuid=? RETURNING detail`, string(recoveries), accountID, tripID).Scan(&updated)
	return updated, err
}
