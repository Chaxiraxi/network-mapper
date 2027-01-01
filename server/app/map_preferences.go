package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
)

type mapPreferences struct {
	Indicator    string `json:"indicator"`
	MissingStyle string `json:"missingStyle"`
}

func (p mapPreferences) valid() bool {
	return (p.Indicator == "cumulative" || p.Indicator == "meanTripRate" || p.Indicator == "quality") &&
		(p.MissingStyle == "gray" || p.MissingStyle == "transparent" || p.MissingStyle == "hatched")
}

func (s *service) readMapPreferences(ctx context.Context, accountID string) (mapPreferences, error) {
	prefs := mapPreferences{Indicator: "cumulative", MissingStyle: "gray"}
	err := s.db.QueryRowContext(ctx, "SELECT indicator,missing_style FROM map_preferences WHERE account_id=?", accountID).
		Scan(&prefs.Indicator, &prefs.MissingStyle)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return prefs, err
}

func (s *service) personalMapPreferences(w http.ResponseWriter, r *http.Request, auth credential) {
	prefs, err := s.readMapPreferences(r.Context(), auth.ID)
	if err != nil {
		s.storageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, prefs)
}

func (s *service) savePersonalMapPreferences(w http.ResponseWriter, r *http.Request, auth credential) {
	var prefs mapPreferences
	if err := decodeJSON(w, r, &prefs); err != nil || !prefs.valid() {
		reject(w, r, http.StatusBadRequest, "préférences de carte invalides")
		return
	}
	_, err := s.db.ExecContext(r.Context(), `INSERT INTO map_preferences(account_id,indicator,missing_style)
		VALUES(?,?,?) ON CONFLICT(account_id) DO UPDATE SET
		indicator=excluded.indicator,missing_style=excluded.missing_style`,
		auth.ID, prefs.Indicator, prefs.MissingStyle)
	if err != nil {
		s.storageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, prefs)
}
