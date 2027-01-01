package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

type itineraryQuery struct {
	mapQuery
	group                    string
	direction, limit, offset int
}

func readItineraryQuery(r *http.Request) (itineraryQuery, error) {
	values := r.URL.Query()
	mapFilter, err := parseMapQuery(values)
	q := itineraryQuery{mapQuery: mapFilter, group: strings.ToLower(r.PathValue("id")), limit: 30}
	if err != nil {
		return q, err
	}
	if q.group != "" && !validUUID(q.group) {
		return q, errors.New("itinéraire invalide")
	}
	switch values.Get("direction") {
	case "":
	case "forward":
		q.direction = 1
	case "reverse":
		q.direction = -1
	default:
		return q, errors.New("sens invalide")
	}
	if n := values.Get("limit"); n != "" {
		q.limit, err = strconv.Atoi(n)
		if err != nil || q.limit < 1 || q.limit > 100 {
			return q, errors.New("limite invalide")
		}
	}
	if n := values.Get("offset"); n != "" {
		q.offset, err = strconv.Atoi(n)
		if err != nil || q.offset < 0 || q.offset > 1000000 {
			return q, errors.New("pagination invalide")
		}
	}
	return q, nil
}

func (q itineraryQuery) selection(account string) (string, []any) {
	conditions := "t.account_id=? AND t.started_ms>=? AND t.started_ms<?"
	args := []any{account, q.from, q.to}
	if q.device != "" {
		device := q.device
		if device == "unknown" {
			device = ""
		}
		conditions += " AND coalesce(json_extract(t.summary,'$.deviceId'),'')=?"
		args = append(args, device)
	}
	if q.group != "" {
		conditions += " AND i.group_id=?"
		args = append(args, q.group)
	}
	if q.direction != 0 {
		conditions += " AND i.direction=?"
		args = append(args, q.direction)
	}
	return conditions, args
}

type itineraryPath struct {
	Direction   string           `json:"direction"`
	Coordinates []itineraryPoint `json:"coordinates"`
}

type itinerarySummary struct {
	ID              string          `json:"id"`
	Name            string          `json:"name"`
	FirstMs         int64           `json:"firstMs"`
	LastMs          int64           `json:"lastMs"`
	Trips           int             `json:"trips"`
	ForwardTrips    int             `json:"forwardTrips"`
	ReverseTrips    int             `json:"reverseTrips"`
	ObservedMs      int64           `json:"observedMs"`
	OutageMs        int64           `json:"outageMs"`
	Start           *itineraryPoint `json:"start"`
	StartCity       string          `json:"startCity,omitempty"`
	EndCity         string          `json:"endCity,omitempty"`
	StartCityNearby bool            `json:"startCityNearby,omitempty"`
	EndCityNearby   bool            `json:"endCityNearby,omitempty"`
	End             *itineraryPoint `json:"end"`
	Paths           []itineraryPath `json:"paths"`
}

func (group *itinerarySummary) nameEndpoints() {
	group.StartCity, group.StartCityNearby = findItineraryCity(group.Start)
	group.EndCity, group.EndCityNearby = findItineraryCity(group.End)
}

func itineraryDirection(direction int) string {
	if direction < 0 {
		return "reverse"
	}
	return "forward"
}

func readItineraryGroups(ctx context.Context, tx *sql.Tx, account string, q itineraryQuery) ([]itinerarySummary, error) {
	conditions, args := q.selection(account)
	args = append(args, q.limit+1, q.offset, account)
	rows, err := tx.QueryContext(ctx, `WITH matches AS (
		SELECT i.group_id,i.direction,i.geometry,i.seq,t.started_ms,t.summary
		FROM trips t JOIN itinerary_members i ON i.account_id=t.account_id AND i.uuid=t.uuid
		WHERE `+conditions+` AND i.group_id IS NOT NULL
	), grouped AS (
		SELECT group_id,min(started_ms) first_ms,max(started_ms) last_ms,count(*) trips,
		count(*) FILTER(WHERE direction=1) forwards,count(*) FILTER(WHERE direction=-1) reverses,
		sum(json_extract(summary,'$.observedMs')) observed,sum(json_extract(summary,'$.outageMs')) outage
		FROM matches GROUP BY group_id ORDER BY last_ms DESC,group_id LIMIT ? OFFSET ?
	)
	SELECT g.*,coalesce(l.name,''),
		(SELECT geometry FROM matches m WHERE m.group_id=g.group_id AND m.direction=1 AND geometry IS NOT NULL ORDER BY seq LIMIT 1),
		(SELECT geometry FROM matches m WHERE m.group_id=g.group_id AND m.direction=-1 AND geometry IS NOT NULL ORDER BY seq LIMIT 1)
	FROM grouped g LEFT JOIN itinerary_labels l ON l.account_id=? AND l.group_id=g.group_id ORDER BY g.last_ms DESC,g.group_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]itinerarySummary, 0)
	for rows.Next() {
		var group itinerarySummary
		var forward, reverse []byte
		if err := rows.Scan(&group.ID, &group.FirstMs, &group.LastMs, &group.Trips, &group.ForwardTrips,
			&group.ReverseTrips, &group.ObservedMs, &group.OutageMs, &group.Name, &forward, &reverse); err != nil {
			return nil, err
		}
		group.Paths = make([]itineraryPath, 0, 2)
		for i, raw := range [][]byte{forward, reverse} {
			if len(raw) == 0 {
				continue
			}
			var geometry itineraryGeometry
			if err := json.Unmarshal(raw, &geometry); err != nil {
				return nil, err
			}
			if len(geometry.Points) < 2 {
				return nil, errors.New("géométrie d’itinéraire invalide")
			}
			direction := itineraryDirection(1 - 2*i)
			group.Paths = append(group.Paths, itineraryPath{direction, geometry.Points})
			if len(group.Paths) == 1 {
				group.Start, group.End = &geometry.Points[0], &geometry.Points[len(geometry.Points)-1]
				if direction == "reverse" {
					group.Start, group.End = group.End, group.Start
				}
			}
		}
		result = append(result, group)
	}
	return result, rows.Err()
}

func itineraryNext(offset, limit, count int) *int {
	if count <= limit {
		return nil
	}
	next := offset + limit
	return &next
}

func (s *service) itineraries(w http.ResponseWriter, r *http.Request, auth credential) {
	query, err := readItineraryQuery(r)
	if err != nil {
		reject(w, r, 400, err.Error())
		return
	}
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer tx.Rollback()
	groups, err := readItineraryGroups(ctx, tx, auth.ID, query)
	if err != nil {
		s.storageError(w, err)
		return
	}
	revision, err := itineraryRevision(ctx, tx, auth.ID)
	if err != nil {
		s.storageError(w, err)
		return
	}
	pending, unassigned, err := itineraryIndexCounts(ctx, tx, auth.ID, query)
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
	for i := range groups[:min(query.limit, len(groups))] {
		groups[i].nameEndpoints()
	}
	writeJSON(w, 200, struct {
		Groups          []itinerarySummary `json:"groups"`
		UnassignedTrips int                `json:"unassignedTrips"`
		Indexing        bool               `json:"indexing"`
		NextOffset      *int               `json:"nextOffset"`
		Revision        int64              `json:"revision"`
	}{groups[:min(query.limit, len(groups))], unassigned, pending > 0, itineraryNext(query.offset, query.limit, len(groups)), revision})
}

func itineraryIndexCounts(ctx context.Context, tx *sql.Tx, account string, query itineraryQuery) (int, int, error) {
	condition, args := query.selection(account)
	var pending, unassigned int
	err := tx.QueryRowContext(ctx, `SELECT
		count(*) FILTER(WHERE i.uuid IS NULL AND coalesce(p.failed,0)=0),
		count(*) FILTER(WHERE i.group_id IS NULL AND (i.uuid IS NOT NULL OR p.failed=1))
		FROM trips t LEFT JOIN itinerary_members i ON i.account_id=t.account_id AND i.uuid=t.uuid
		LEFT JOIN map_projections p ON p.account_id=t.account_id AND p.uuid=t.uuid
		WHERE `+condition, args...).Scan(&pending, &unassigned)
	return pending, unassigned, err
}

type itineraryTrip struct {
	tripSummary
	Direction string `json:"direction"`
}

func readItineraryTrips(ctx context.Context, tx *sql.Tx, account string, q itineraryQuery) ([]itineraryTrip, error) {
	condition, args := q.selection(account)
	args = append(args, q.limit+1, q.offset)
	rows, err := tx.QueryContext(ctx, `SELECT t.summary,i.direction FROM trips t
		JOIN itinerary_members i ON i.account_id=t.account_id AND i.uuid=t.uuid
		WHERE `+condition+` ORDER BY t.started_ms DESC,t.uuid LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	trips := make([]itineraryTrip, 0)
	for rows.Next() {
		var raw []byte
		var direction int
		if err := rows.Scan(&raw, &direction); err != nil {
			return nil, err
		}
		var trip itineraryTrip
		if err := json.Unmarshal(raw, &trip.tripSummary); err != nil {
			return nil, err
		}
		trip.Direction = itineraryDirection(direction)
		trips = append(trips, trip)
	}
	return trips, rows.Err()
}

func (s *service) itineraryDetail(w http.ResponseWriter, r *http.Request, auth credential) {
	query, err := readItineraryQuery(r)
	if err != nil {
		reject(w, r, 400, err.Error())
		return
	}
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer tx.Rollback()
	groupQuery := query
	groupQuery.limit, groupQuery.offset = 1, 0
	groups, err := readItineraryGroups(ctx, tx, auth.ID, groupQuery)
	if err != nil {
		s.storageError(w, err)
		return
	}
	if len(groups) == 0 {
		reject(w, r, 404, "itinéraire introuvable")
		return
	}
	trips, err := readItineraryTrips(ctx, tx, auth.ID, query)
	var revision int64
	if err == nil {
		revision, err = itineraryRevision(ctx, tx, auth.ID)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		s.storageError(w, err)
		return
	}
	groups[0].nameEndpoints()
	writeJSON(w, 200, struct {
		Group      itinerarySummary `json:"group"`
		Paths      []itineraryPath  `json:"paths"`
		Trips      []itineraryTrip  `json:"trips"`
		NextOffset *int             `json:"nextOffset"`
		Revision   int64            `json:"revision"`
	}{groups[0], groups[0].Paths, trips[:min(query.limit, len(trips))], itineraryNext(query.offset, query.limit, len(trips)), revision})
}
