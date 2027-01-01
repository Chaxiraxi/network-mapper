package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

var (
	errItineraryMissing  = errors.New("itinéraire ou trajet introuvable")
	errItineraryConflict = errors.New("les itinéraires ont changé, actualisez la liste")
	errItineraryAction   = errors.New("modification d’itinéraire invalide")
)

type itinerarySelection struct {
	UUID      string `json:"uuid"`
	Direction string `json:"direction"`
}

type itineraryAction struct {
	Action        string               `json:"action"`
	Revision      *int64               `json:"revision"`
	GroupID       string               `json:"groupId"`
	SourceGroupID string               `json:"sourceGroupId"`
	Name          string               `json:"name"`
	Reverse       *bool                `json:"reverse"`
	Trips         []itinerarySelection `json:"trips"`
}

func (a *itineraryAction) validate() bool {
	a.GroupID = strings.ToLower(a.GroupID)
	a.SourceGroupID = strings.ToLower(a.SourceGroupID)
	a.Name = strings.TrimSpace(a.Name)
	if a.Revision == nil || *a.Revision < 0 || utf8.RuneCountInString(a.Name) > 80 || strings.ContainsFunc(a.Name, unicode.IsControl) {
		return false
	}
	if (a.GroupID != "" && !validUUID(a.GroupID)) || (a.SourceGroupID != "" && !validUUID(a.SourceGroupID)) {
		return false
	}
	switch a.Action {
	case "rename":
		return a.GroupID != "" && a.SourceGroupID == "" && a.Reverse == nil && len(a.Trips) == 0
	case "merge":
		return a.GroupID != "" && a.SourceGroupID != "" && a.SourceGroupID != a.GroupID && a.Reverse != nil && a.Name == "" && len(a.Trips) == 0
	case "create":
		if a.GroupID != "" {
			return false
		}
	case "split":
		if a.GroupID == "" {
			return false
		}
	case "reassign":
		if a.Name != "" {
			return false
		}
	default:
		return false
	}
	if a.SourceGroupID != "" || a.Reverse != nil || len(a.Trips) == 0 || len(a.Trips) > 100 {
		return false
	}
	unique := make(map[string]bool, len(a.Trips))
	for i := range a.Trips {
		trip := &a.Trips[i]
		trip.UUID = strings.ToLower(trip.UUID)
		if !validUUID(trip.UUID) || unique[trip.UUID] {
			return false
		}
		unique[trip.UUID] = true
		if (a.Action != "reassign" || a.GroupID != "") && trip.Direction != "forward" && trip.Direction != "reverse" {
			return false
		}
	}
	return true
}

func itineraryRevision(ctx context.Context, tx *sql.Tx, account string) (int64, error) {
	var revision int64
	err := tx.QueryRowContext(ctx, `SELECT coalesce((SELECT revision FROM itinerary_revisions WHERE account_id=?),0)`, account).Scan(&revision)
	return revision, err
}

func itineraryGroupExists(ctx context.Context, tx *sql.Tx, account, id string) error {
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM itinerary_groups WHERE account_id=? AND id=?)`, account, id).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return errItineraryMissing
	}
	return nil
}

func setItineraryName(ctx context.Context, tx *sql.Tx, account, id, name string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO itinerary_labels(account_id,group_id,name) VALUES(?,?,?)
		ON CONFLICT(account_id,group_id) DO UPDATE SET name=excluded.name`, account, id, name)
	return err
}

func (a itineraryAction) apply(ctx context.Context, tx *sql.Tx, account string) (string, error) {
	revision, err := itineraryRevision(ctx, tx, account)
	if err != nil {
		return "", err
	}
	if revision != *a.Revision {
		return "", errItineraryConflict
	}
	for _, id := range []string{a.GroupID, a.SourceGroupID} {
		if id != "" {
			if err := itineraryGroupExists(ctx, tx, account, id); err != nil {
				return "", err
			}
		}
	}
	destination := a.GroupID
	switch a.Action {
	case "rename":
		if err := setItineraryName(ctx, tx, account, destination, a.Name); err != nil {
			return "", err
		}
	case "merge":
		invert := 1
		if *a.Reverse {
			invert = -1
		}
		if _, err := tx.ExecContext(ctx, `UPDATE itinerary_members SET group_id=?,direction=direction*?
			WHERE account_id=? AND group_id=?`, destination, invert, account, a.SourceGroupID); err != nil {
			return "", err
		}
	default:
		if err := a.checkTrips(ctx, tx, account); err != nil {
			return "", err
		}
		if a.Action == "create" || a.Action == "split" {
			destination = uuid.NewString()
			if _, err := tx.ExecContext(ctx, `INSERT INTO itinerary_groups(account_id,id) VALUES(?,?)`, account, destination); err != nil {
				return "", err
			}
			if err := setItineraryName(ctx, tx, account, destination, a.Name); err != nil {
				return "", err
			}
		}
		for _, trip := range a.Trips {
			var group any
			direction := 0
			if destination != "" {
				group = destination
				direction = 1
				if trip.Direction == "reverse" {
					direction = -1
				}
			}
			// Keep stored geometry when moving a trip, including trips without a usable preview.
			if _, err := tx.ExecContext(ctx, `INSERT INTO itinerary_members(account_id,uuid,group_id,direction,reason)
				VALUES(?,?,?,?,'manual')
				ON CONFLICT(account_id,uuid) DO UPDATE SET group_id=excluded.group_id,
				direction=excluded.direction,reason=excluded.reason`, account, trip.UUID, group, direction); err != nil {
				return "", err
			}
		}
	}
	if a.Action != "rename" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM itinerary_groups WHERE account_id=?
			AND NOT EXISTS(SELECT 1 FROM itinerary_members i WHERE i.account_id=itinerary_groups.account_id AND i.group_id=itinerary_groups.id)`, account); err != nil {
			return "", err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO itinerary_revisions(account_id,revision) VALUES(?,1)
		ON CONFLICT(account_id) DO UPDATE SET revision=revision+1`, account); err != nil {
		return "", err
	}
	return destination, nil
}

func (a itineraryAction) checkTrips(ctx context.Context, tx *sql.Tx, account string) error {
	for _, trip := range a.Trips {
		var group sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT i.group_id FROM trips t
			LEFT JOIN itinerary_members i ON i.account_id=t.account_id AND i.uuid=t.uuid
			WHERE t.account_id=? AND t.uuid=?`, account, trip.UUID).Scan(&group)
		if errors.Is(err, sql.ErrNoRows) {
			return errItineraryMissing
		}
		if err != nil {
			return err
		}
		if (a.Action == "create" && group.Valid) || (a.Action == "split" && group.String != a.GroupID) {
			return errItineraryConflict
		}
	}
	if a.Action == "split" {
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM itinerary_members WHERE account_id=? AND group_id=?`, account, a.GroupID).Scan(&count); err != nil {
			return err
		}
		if len(a.Trips) >= count {
			return errItineraryAction
		}
	}
	return nil
}

func (s *service) updateItinerary(w http.ResponseWriter, r *http.Request, auth credential) {
	if !communityWebSession(r, auth) {
		reject(w, r, 403, "une session Web est requise")
		return
	}
	var input itineraryAction
	if decodeJSON(w, r, &input) != nil || !input.validate() {
		reject(w, r, 400, errItineraryAction.Error())
		return
	}
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer tx.Rollback()
	group, err := input.apply(ctx, tx, auth.ID)
	switch {
	case errors.Is(err, errItineraryMissing):
		reject(w, r, 404, err.Error())
		return
	case errors.Is(err, errItineraryConflict):
		reject(w, r, 409, err.Error())
		return
	case errors.Is(err, errItineraryAction):
		reject(w, r, 400, err.Error())
		return
	case err != nil:
		s.storageError(w, err)
		return
	}
	revision, err := itineraryRevision(ctx, tx, auth.ID)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		s.storageError(w, err)
		return
	}
	var id *string
	if group != "" {
		id = &group
	}
	writeJSON(w, 200, struct {
		Revision int64   `json:"revision"`
		GroupID  *string `json:"groupId"`
	}{revision, id})
}

type unassignedItineraryTrip struct {
	tripSummary
	HasTrace bool `json:"hasTrace"`
}

func readUnassignedTrips(ctx context.Context, tx *sql.Tx, account string, q itineraryQuery) ([]unassignedItineraryTrip, error) {
	condition, args := q.selection(account)
	args = append(args, q.limit+1, q.offset)
	rows, err := tx.QueryContext(ctx, `SELECT t.summary,coalesce(json_array_length(t.detail,'$.points'),0)>1
		FROM trips t LEFT JOIN itinerary_members i ON i.account_id=t.account_id AND i.uuid=t.uuid
		LEFT JOIN map_projections p ON p.account_id=t.account_id AND p.uuid=t.uuid
		WHERE `+condition+` AND i.group_id IS NULL AND (i.uuid IS NOT NULL OR p.failed=1)
		ORDER BY t.started_ms DESC,t.uuid LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	trips := make([]unassignedItineraryTrip, 0)
	for rows.Next() {
		var raw []byte
		var trip unassignedItineraryTrip
		if err := rows.Scan(&raw, &trip.HasTrace); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &trip.tripSummary); err != nil {
			return nil, err
		}
		trips = append(trips, trip)
	}
	return trips, rows.Err()
}

func (s *service) unassignedItineraryTrips(w http.ResponseWriter, r *http.Request, auth credential) {
	q, err := readItineraryQuery(r)
	if err != nil || q.direction != 0 {
		reject(w, r, 400, "filtres invalides")
		return
	}
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer tx.Rollback()
	trips, err := readUnassignedTrips(ctx, tx, auth.ID, q)
	if err != nil {
		s.storageError(w, err)
		return
	}
	revision, err := itineraryRevision(ctx, tx, auth.ID)
	if err != nil {
		s.storageError(w, err)
		return
	}
	pending, _, err := itineraryIndexCounts(ctx, tx, auth.ID, q)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		s.storageError(w, err)
		return
	}
	if pending > 0 {
		s.requestMapIndex(auth.ID)
	}
	writeJSON(w, 200, struct {
		Trips      []unassignedItineraryTrip `json:"trips"`
		NextOffset *int                      `json:"nextOffset"`
		Revision   int64                     `json:"revision"`
		Indexing   bool                      `json:"indexing"`
	}{trips[:min(q.limit, len(trips))], itineraryNext(q.offset, q.limit, len(trips)), revision, pending > 0})
}
