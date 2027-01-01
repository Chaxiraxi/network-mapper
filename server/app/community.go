package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"sort"
	"time"
)

const communityDayMs = int64(24 * time.Hour / time.Millisecond)

type communityThresholds struct {
	Unfiltered     int `json:"unfiltered"`
	Operator       int `json:"operator"`
	Period         int `json:"period"`
	OperatorPeriod int `json:"operatorPeriod"`
}

func (t communityThresholds) valid() bool {
	for _, value := range []int{t.Unfiltered, t.Operator, t.Period, t.OperatorPeriod} {
		if value < 1 || value > 1000 {
			return false
		}
	}
	return true
}

func (t communityThresholds) selected(operator, period bool) int {
	switch {
	case operator && period:
		return max(t.OperatorPeriod, t.Operator, t.Period)
	case operator:
		return t.Operator
	case period:
		return t.Period
	default:
		return t.Unfiltered
	}
}

type communityStatus struct {
	Enabled    bool                `json:"enabled"`
	Eligible   bool                `json:"eligible"`
	Access     bool                `json:"access"`
	Admin      bool                `json:"admin"`
	Thresholds communityThresholds `json:"thresholds"`
}

func initializeCommunity(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS community_consent (
			account_id TEXT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE
		);
		CREATE TABLE IF NOT EXISTS community_thresholds (
			id INTEGER PRIMARY KEY CHECK (id=1),
			unfiltered INTEGER NOT NULL CHECK (unfiltered BETWEEN 1 AND 1000),
			operator INTEGER NOT NULL CHECK (operator BETWEEN 1 AND 1000),
			period INTEGER NOT NULL CHECK (period BETWEEN 1 AND 1000),
			operator_period INTEGER NOT NULL CHECK (operator_period BETWEEN 1 AND 1000)
		);
		INSERT OR IGNORE INTO community_thresholds VALUES (1,1,1,1,1);
	`)
	return err
}

func (s *service) resumeMapIndexes(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT t.account_id FROM trips t
		LEFT JOIN map_projections p ON p.account_id=t.account_id AND p.uuid=t.uuid
		LEFT JOIN map_quality_index q ON q.account_id=t.account_id AND q.uuid=t.uuid
		LEFT JOIN itinerary_members i ON i.account_id=t.account_id AND i.uuid=t.uuid
		WHERE p.uuid IS NULL OR (p.failed=0 AND (q.uuid IS NULL OR i.uuid IS NULL))`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var accountID string
		if err := rows.Scan(&accountID); err != nil {
			return err
		}
		s.requestMapIndex(accountID)
	}
	return rows.Err()
}

func (s *service) communityState(ctx context.Context, tx *sql.Tx, auth credential) (communityStatus, error) {
	state := communityStatus{Admin: auth.Kind == "session" && auth.ID == s.communityAdminAccountID}
	err := tx.QueryRowContext(ctx, `
		SELECT EXISTS(SELECT 1 FROM community_consent WHERE account_id=?),
			EXISTS(SELECT 1 FROM map_segments WHERE account_id=? AND device_id<>''),
			unfiltered,operator,period,operator_period
		FROM community_thresholds WHERE id=1`, auth.ID, auth.ID).
		Scan(&state.Enabled, &state.Eligible, &state.Thresholds.Unfiltered, &state.Thresholds.Operator,
			&state.Thresholds.Period, &state.Thresholds.OperatorPeriod)
	state.Access = state.Enabled && state.Eligible
	return state, err
}

func communityWebSession(r *http.Request, auth credential) bool {
	_, cookie := requestToken(r)
	return cookie && auth.Kind == "session" && r.Header.Get(webHeader) == "1"
}

func (s *service) communitySettings(w http.ResponseWriter, r *http.Request, auth credential) {
	s.writeCommunitySettings(w, r, auth, nil)
}

func (s *service) writeCommunitySettings(w http.ResponseWriter, r *http.Request, auth credential, change func(context.Context, *sql.Tx) error) {
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: change == nil})
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer tx.Rollback()
	if change != nil {
		if err := change(ctx, tx); err != nil {
			s.storageError(w, err)
			return
		}
	}
	state, err := s.communityState(ctx, tx, auth)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		s.storageError(w, err)
		return
	}
	writeJSON(w, 200, state)
}

func (s *service) setCommunityConsent(w http.ResponseWriter, r *http.Request, auth credential) {
	if !communityWebSession(r, auth) {
		reject(w, r, 403, "une session Web est requise")
		return
	}
	var input struct {
		Enabled *bool `json:"enabled"`
	}
	if decodeJSON(w, r, &input) != nil || input.Enabled == nil {
		reject(w, r, 400, "choix de participation requis")
		return
	}
	if *input.Enabled {
		s.requestMapIndex(auth.ID)
	}
	s.writeCommunitySettings(w, r, auth, func(ctx context.Context, tx *sql.Tx) error {
		statement := "DELETE FROM community_consent WHERE account_id=?"
		if *input.Enabled {
			statement = "INSERT OR IGNORE INTO community_consent(account_id) VALUES (?)"
		}
		_, err := tx.ExecContext(ctx, statement, auth.ID)
		return err
	})
}

func (s *service) setCommunityThresholds(w http.ResponseWriter, r *http.Request, auth credential) {
	if !communityWebSession(r, auth) || auth.ID != s.communityAdminAccountID {
		reject(w, r, 403, "une session administrateur est requise")
		return
	}
	var input communityThresholds
	if decodeJSON(w, r, &input) != nil || !input.valid() {
		reject(w, r, 400, "quatre seuils compris entre 1 et 1000 sont requis")
		return
	}
	s.writeCommunitySettings(w, r, auth, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE community_thresholds SET unfiltered=?,operator=?,period=?,operator_period=? WHERE id=1",
			input.Unfiltered, input.Operator, input.Period, input.OperatorPeriod)
		return err
	})
}

var publicOperatorCode = regexp.MustCompile("^[0-9]{5,6}$")

func communityOperatorLabel(code string) string {
	switch code {
	case "unknown":
		return unknownOperator.Label
	case "22801":
		return "Swisscom"
	case "22802":
		return "Sunrise"
	case "22803":
		return "Salt"
	default:
		return "Réseau " + code
	}
}

func parseCommunityQuery(r *http.Request) (mapQuery, bool, error) {
	values := r.URL.Query()
	query, err := parseMapQuery(values)
	if err != nil {
		return query, false, err
	}
	if values.Has("deviceId") || values.Has("paths") {
		return query, false, errors.New("appareils et tracés indisponibles sur la carte communautaire")
	}
	if query.operator != "" && query.operator != "unknown" && !publicOperatorCode.MatchString(query.operator) {
		return query, false, errors.New("code opérateur invalide")
	}
	period := values.Has("fromMs") || values.Has("toMs")
	if values.Has("fromMs") && (values.Get("fromMs") == "" || query.from%communityDayMs != 0) ||
		values.Has("toMs") && (values.Get("toMs") == "" || query.to%communityDayMs != 0) {
		return query, false, errors.New("la période doit être exprimée en jours UTC")
	}
	return query, period, nil
}

type communityCell struct {
	ID             string     `json:"id"`
	Bounds         [4]float64 `json:"bounds"`
	ObservedMs     int64      `json:"observedMs"`
	OutageMs       int64      `json:"outageMs"`
	Trips          int        `json:"trips"`
	AffectedTrips  int        `json:"affectedTrips"`
	Accounts       int        `json:"accounts"`
	Rate           *float64   `json:"rate"`
	Historical     bool       `json:"historical"`
	LowReliability bool       `json:"lowReliability"`
}

type communityCellTotals struct {
	mapCellTotals
	accounts map[string]struct{}
}

func (t *communityCellTotals) add(account string, f mapTripFragment, duration float64) {
	t.accounts[account] = struct{}{}
	f.uuid = account + "/" + f.uuid
	if f.deviceID != "" {
		f.deviceID = account + "/" + f.deviceID
	}
	t.addPiece(f, duration)
}

func (t *communityCellTotals) summarize(id mapCellID, historical bool) communityCell {
	observed, outage := t.rounded()
	var rate *float64
	var total float64
	var devices int
	for key, device := range t.devices {
		if key != "" && device.observed > 0 {
			devices++
			total += device.outage / device.observed
		}
	}
	if devices > 0 {
		value := total / float64(devices)
		rate = &value
	}
	return communityCell{ID: id.String(), Bounds: id.bounds(), ObservedMs: observed, OutageMs: outage,
		Trips: len(t.trips), AffectedTrips: t.affected(), Accounts: len(t.accounts), Rate: rate,
		Historical: historical, LowReliability: len(t.accounts) < 3 || len(t.trips) < 3 || rate == nil}
}

type communityCellPair struct {
	recent, historical *communityCellTotals
}

type communityQueryError struct{ error }

func addCommunityPiece(cells map[mapCellID]communityCellPair, z int, account string, f mapTripFragment, historical bool) {
	f.splitCells(z, func(id mapCellID, duration float64) {
		pair := cells[id]
		target := &pair.recent
		if historical {
			target = &pair.historical
		}
		if *target == nil {
			*target = &communityCellTotals{mapCellTotals: mapCellTotals{devices: make(map[string]*mapDeviceTotals)}, accounts: make(map[string]struct{})}
			cells[id] = pair
		}
		(*target).add(account, f, duration)
	})
}

const knownCommunityOperator = `length(m.operator_id) BETWEEN 5 AND 6 AND m.operator_id NOT GLOB '*[^0-9]*'`

func collectCommunityCells(ctx context.Context, tx *sql.Tx, query mapQuery, box mercatorBox, z int, historicalBefore int64, cells map[mapCellID]communityCellPair) error {
	condition := ""
	args := []any{query.to, query.from, box.maxX, box.minX, box.maxY, box.minY}
	switch query.operator {
	case "":
	case "unknown":
		condition = " AND NOT (" + knownCommunityOperator + ")"
	default:
		condition = " AND m.operator_id=?"
		args = append(args, query.operator)
	}
	rows, err := tx.QueryContext(ctx, `SELECT m.account_id,m.uuid,m.device_id,m.start_ms,m.end_ms,
		m.x0,m.y0,m.x1,m.y1,m.outage
		FROM map_segments m JOIN community_consent c ON c.account_id=m.account_id
		JOIN map_segment_boxes b ON b.id=m.id
		WHERE m.device_id<>'' AND m.start_ms < ? AND m.end_ms > ?
		AND b.min_x<=? AND b.max_x>=? AND b.min_y<=? AND b.max_y>=?`+condition, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var account string
		var f mapTripFragment
		if err := rows.Scan(&account, &f.uuid, &f.deviceID, &f.start, &f.end, &f.a.x, &f.a.y, &f.b.x, &f.b.y, &f.outage); err != nil {
			return err
		}
		if f.a.x == f.b.x && f.a.x == box.maxX && box.maxX < 1 || f.a.y == f.b.y && f.a.y == box.maxY && box.maxY < 1 {
			continue
		}
		if piece, ok := f.clip(box, float64(max(historicalBefore, query.from)), float64(query.to)); ok {
			recent := f
			recent.mapFragment = piece
			addCommunityPiece(cells, z, account, recent, false)
		}
		if historicalBefore > query.from {
			if piece, ok := f.clip(box, float64(query.from), float64(historicalBefore)); ok {
				f.mapFragment = piece
				addCommunityPiece(cells, z, account, f, true)
			}
		}
	}
	return rows.Err()
}

func (s *service) withCommunityMap(w http.ResponseWriter, r *http.Request, auth credential,
	read func(context.Context, *sql.Tx, communityThresholds) (any, error)) {
	// Allow a viewport and its facet request together, with room for replacements.
	select {
	case s.communitySlots <- struct{}{}:
		defer func() { <-s.communitySlots }()
	default:
		reject(w, r, 503, "la carte communautaire est occupée")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer tx.Rollback()
	state, err := s.communityState(ctx, tx, auth)
	if err != nil {
		s.storageError(w, err)
		return
	}
	if !state.Access {
		reject(w, r, 403, "une contribution communautaire active est requise")
		return
	}
	response, err := read(ctx, tx, state.Thresholds)
	var invalid communityQueryError
	if errors.As(err, &invalid) {
		reject(w, r, 400, invalid.Error())
		return
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		s.storageError(w, err)
		return
	}
	writeJSON(w, 200, response)
}

func (s *service) communityMap(w http.ResponseWriter, r *http.Request, auth credential) {
	s.withCommunityMap(w, r, auth, func(ctx context.Context, tx *sql.Tx, thresholds communityThresholds) (any, error) {
		query, period, err := parseCommunityQuery(r)
		if err != nil {
			return nil, communityQueryError{err}
		}
		world := []mercatorBox{{0, 0, 1, 1}}
		view := world
		if query.bbox != nil {
			view = query.bbox.project()
		}
		z := adaptiveResolution(query.resolution, view)
		historicalBefore := int64(0)
		if !period {
			today := time.Now().UnixMilli() / communityDayMs * communityDayMs
			query.to = today + communityDayMs
			historicalBefore = query.to - 90*communityDayMs
		}
		cells := make(map[mapCellID]communityCellPair)
		for _, box := range coveringCells(view, z) {
			if err := collectCommunityCells(ctx, tx, query, box, z, historicalBefore, cells); err != nil {
				return nil, err
			}
		}
		threshold := thresholds.selected(query.operator != "", period)
		result := make([]communityCell, 0, len(cells))
		for id, pair := range cells {
			if pair.recent != nil && len(pair.recent.accounts) >= threshold {
				result = append(result, pair.recent.summarize(id, false))
			} else if pair.recent == nil && pair.historical != nil && len(pair.historical.accounts) >= threshold {
				result = append(result, pair.historical.summarize(id, true))
			}
		}
		sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
		return struct {
			Resolution int             `json:"resolution"`
			Cells      []communityCell `json:"cells"`
			Threshold  int             `json:"threshold"`
		}{z, result, threshold}, nil
	})
}

func (s *service) communityMapFilters(w http.ResponseWriter, r *http.Request, auth credential) {
	s.withCommunityMap(w, r, auth, func(ctx context.Context, tx *sql.Tx, thresholds communityThresholds) (any, error) {
		// These are globally publishable, whole-history operator categories.
		// Individual zones still have to meet their own threshold after all filters.
		rows, err := tx.QueryContext(ctx, `SELECT CASE WHEN `+knownCommunityOperator+` THEN m.operator_id ELSE 'unknown' END code
			FROM map_segments m JOIN community_consent c ON c.account_id=m.account_id
			WHERE m.device_id<>''
			GROUP BY code HAVING count(DISTINCT m.account_id)>=? ORDER BY code`, thresholds.Operator)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		facets := make([]mapFacet, 0)
		for rows.Next() {
			var code string
			if err := rows.Scan(&code); err != nil {
				return nil, err
			}
			facets = append(facets, mapFacet{ID: code, Label: communityOperatorLabel(code)})
		}
		return struct {
			Operators []mapFacet `json:"operators"`
		}{facets}, rows.Err()
	})
}
