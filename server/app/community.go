package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"sort"
	"time"
)

const communityDayMs = int64(24 * time.Hour / time.Millisecond)

type communityGenerationKey struct{}

// A read captures the publication generation before opening its database snapshot.
func (s *service) communityRead(next func(http.ResponseWriter, *http.Request, credential)) func(http.ResponseWriter, *http.Request, credential) {
	return func(w http.ResponseWriter, r *http.Request, auth credential) {
		s.communityPublication.RLock()
		generation := s.communityGeneration
		s.communityPublication.RUnlock()
		next(w, r.WithContext(context.WithValue(r.Context(), communityGenerationKey{}, generation)), auth)
	}
}

func (s *service) commitCommunityChange(tx *sql.Tx) error {
	s.communityPublication.Lock()
	defer s.communityPublication.Unlock()
	if err := tx.Commit(); err != nil {
		return err
	}
	s.invalidateSharedMapsLocked()
	return nil
}

func (s *service) invalidateSharedMapsLocked() {
	s.communityGeneration++
	if s.sharedMaps != nil {
		s.sharedMaps.clear()
	}
}

func (s *service) invalidateSharedMaps() {
	s.communityPublication.Lock()
	defer s.communityPublication.Unlock()
	s.invalidateSharedMapsLocked()
}

func (s *service) publishCommunity(w http.ResponseWriter, r *http.Request, result any) {
	s.publishCommunityResponse(w, r, func() { writeJSON(w, http.StatusOK, result) })
}

func (s *service) publishCommunityResponse(w http.ResponseWriter, r *http.Request, publish func()) {
	s.communityPublication.RLock()
	defer s.communityPublication.RUnlock()
	generation, ok := r.Context().Value(communityGenerationKey{}).(uint64)
	if ok && generation != s.communityGeneration {
		reject(w, r, 409, "la participation ou les données ont changé")
		return
	}
	controller := http.NewResponseController(w)
	if err := controller.SetWriteDeadline(time.Now().Add(8 * time.Second)); err == nil {
		defer controller.SetWriteDeadline(time.Time{})
	}
	publish()
}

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
	Participation string              `json:"participation"`
	SuspendedAtMs *int64              `json:"suspendedAtMs"`
	Enabled       bool                `json:"enabled"`
	Eligible      bool                `json:"eligible"`
	Access        bool                `json:"access"`
	Admin         bool                `json:"admin"`
	Thresholds    communityThresholds `json:"thresholds"`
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
		CREATE TABLE IF NOT EXISTS community_suspensions (
			account_id TEXT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
			cutoff_ms INTEGER NOT NULL
		);
		CREATE TABLE IF NOT EXISTS community_frozen_trips (
			account_id TEXT NOT NULL REFERENCES community_suspensions(account_id) ON DELETE CASCADE,
			uuid TEXT NOT NULL,
			device_id TEXT NOT NULL,
			revision INTEGER NOT NULL,
			PRIMARY KEY(account_id,uuid),
			FOREIGN KEY(account_id,uuid) REFERENCES trips(account_id,uuid) ON DELETE CASCADE
		);
		CREATE TRIGGER IF NOT EXISTS community_new_consent_resets_suspension
			AFTER INSERT ON community_consent BEGIN
				DELETE FROM community_suspensions WHERE account_id=NEW.account_id;
			END;
	`)
	return err
}

func (s *service) resumeMapIndexes(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT t.account_id FROM trips t
		LEFT JOIN map_projections p ON p.account_id=t.account_id AND p.uuid=t.uuid
		LEFT JOIN map_quality_index q ON q.account_id=t.account_id AND q.uuid=t.uuid
		LEFT JOIN map_diagnostic_index d ON d.account_id=t.account_id AND d.uuid=t.uuid
		LEFT JOIN itinerary_members i ON i.account_id=t.account_id AND i.uuid=t.uuid
		WHERE p.uuid IS NULL OR (p.failed=0 AND (q.uuid IS NULL OR i.uuid IS NULL OR d.uuid IS NULL))`)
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
			(SELECT cutoff_ms FROM community_suspensions WHERE account_id=?),
			unfiltered,operator,period,operator_period
		FROM community_thresholds WHERE id=1`, auth.ID, auth.ID, auth.ID).
		Scan(&state.Enabled, &state.Eligible, &state.SuspendedAtMs, &state.Thresholds.Unfiltered, &state.Thresholds.Operator,
			&state.Thresholds.Period, &state.Thresholds.OperatorPeriod)
	state.Participation = "off"
	if state.Enabled {
		state.Participation = "active"
	} else if state.SuspendedAtMs != nil {
		state.Participation = "suspended"
	}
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

var (
	errCommunityThresholdsChanged = errors.New("seuils de publication modifiés : consultez les nouveaux seuils avant d’activer")
	errCommunityUnchanged         = errors.New("participation déjà active")
)

func (s *service) writeCommunitySettings(w http.ResponseWriter, r *http.Request, auth credential, change func(context.Context, *sql.Tx) error) bool {
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: change == nil})
	if err != nil {
		s.storageError(w, err)
		return false
	}
	defer tx.Rollback()
	mutated := change != nil
	if change != nil {
		switch err := change(ctx, tx); {
		case errors.Is(err, errCommunityUnchanged):
			mutated = false
		case errors.Is(err, errCommunityThresholdsChanged):
			reject(w, r, http.StatusConflict, err.Error())
			return false
		case err != nil:
			s.storageError(w, err)
			return false
		}
	}
	state, err := s.communityState(ctx, tx, auth)
	if err == nil {
		if !mutated {
			err = tx.Commit()
		} else {
			err = s.commitCommunityChange(tx)
		}
	}
	if err != nil {
		s.storageError(w, err)
		return false
	}
	if change == nil {
		s.publishCommunity(w, r, state)
	} else {
		writeJSON(w, 200, state)
	}
	return mutated
}

func (s *service) setCommunityConsent(w http.ResponseWriter, r *http.Request, auth credential) {
	if !communityWebSession(r, auth) {
		reject(w, r, 403, "une session Web est requise")
		return
	}
	var input struct {
		Enabled            *bool                `json:"enabled"`
		Action             string               `json:"action"`
		ExpectedThresholds *communityThresholds `json:"expectedThresholds"`
	}
	if decodeJSON(w, r, &input) != nil || (input.Enabled == nil) == (input.Action == "") {
		reject(w, r, 400, "choix de participation requis")
		return
	}
	action := input.Action
	if input.Enabled != nil {
		action = "withdraw"
		if *input.Enabled {
			action = "enable"
		}
	}
	switch action {
	case "enable":
		if input.ExpectedThresholds != nil && !input.ExpectedThresholds.valid() {
			reject(w, r, 400, "quatre seuils attendus compris entre 1 et 1000 sont requis")
			return
		}
	case "suspend", "withdraw":
	default:
		reject(w, r, 400, "choix de participation inconnu")
		return
	}
	mutated := s.writeCommunitySettings(w, r, auth, func(ctx context.Context, tx *sql.Tx) error {
		if action == "enable" {
			state, err := s.communityState(ctx, tx, auth)
			if err != nil {
				return err
			}
			if state.Enabled {
				return errCommunityUnchanged
			}
			if input.ExpectedThresholds != nil && state.Thresholds != *input.ExpectedThresholds {
				return errCommunityThresholdsChanged
			}
		}
		if action == "suspend" {
			result, err := tx.ExecContext(ctx, `INSERT INTO community_suspensions(account_id,cutoff_ms)
				SELECT account_id,? FROM community_consent WHERE account_id=?
				ON CONFLICT(account_id) DO NOTHING`, time.Now().UnixMilli(), auth.ID)
			if err != nil {
				return err
			}
			inserted, err := result.RowsAffected()
			if err != nil || inserted == 0 {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO community_frozen_trips(account_id,uuid,device_id,revision)
				SELECT t.account_id,t.uuid,t.device_id,t.revision FROM trip_sync t
				JOIN community_suspensions s ON s.account_id=t.account_id
				WHERE t.account_id=? AND t.deleted=0 AND t.device_id<>'' AND EXISTS(
					SELECT 1 FROM map_segments m WHERE m.account_id=t.account_id AND m.uuid=t.uuid
					AND m.device_id=t.device_id AND m.end_ms<=s.cutoff_ms)`, auth.ID); err != nil {
				return err
			}
		} else if _, err := tx.ExecContext(ctx, "DELETE FROM community_suspensions WHERE account_id=?", auth.ID); err != nil {
			return err
		}
		statement := "DELETE FROM community_consent WHERE account_id=?"
		if action == "enable" {
			statement = "INSERT OR IGNORE INTO community_consent(account_id) VALUES (?)"
		}
		_, err := tx.ExecContext(ctx, statement, auth.ID)
		return err
	})
	if mutated && action == "enable" {
		s.requestMapIndex(auth.ID)
	}
}

// Match live contributions or a previously published trip with its original association.
// A conservative cutoff excludes any segment not wholly observed before suspension.
const publicCommunitySegment = `(
	EXISTS(SELECT 1 FROM community_consent c WHERE c.account_id=m.account_id)
	OR EXISTS(SELECT 1 FROM community_frozen_trips f
		JOIN community_suspensions s ON s.account_id=f.account_id
		JOIN trip_sync t ON t.account_id=f.account_id AND t.uuid=f.uuid
		WHERE f.account_id=m.account_id AND f.uuid=m.uuid AND f.device_id=m.device_id
		AND t.device_id=f.device_id AND t.revision=f.revision AND t.deleted=0 AND m.end_ms<=s.cutoff_ms)
)`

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
	Geometry       mapCellGeometry   `json:"geometry,omitempty"`
	ID             string            `json:"id"`
	Bounds         [4]float64        `json:"bounds"`
	ObservedMs     int64             `json:"observedMs"`
	OutageMs       int64             `json:"outageMs"`
	Trips          int               `json:"trips"`
	AffectedTrips  int               `json:"affectedTrips"`
	Accounts       int               `json:"accounts"`
	Rate           *float64          `json:"rate"`
	MeanTripRate   *float64          `json:"meanTripRate"`
	Historical     bool              `json:"historical"`
	LowReliability bool              `json:"lowReliability"`
	WindowStartMs  int64             `json:"windowStartMs"`
	WindowEndMs    *int64            `json:"windowEndMs"`
	Quality        *communityQuality `json:"quality,omitempty"`
}

type communityCellTotals struct {
	mapCellTotals
	accounts      map[string]struct{}
	qualityPieces map[communityQualityScope][]communityQualitySpan
}

func (t *communityCellTotals) add(account string, f mapTripFragment, duration float64) {
	t.accounts[account] = struct{}{}
	f.uuid = account + "/" + f.uuid
	if f.deviceID != "" {
		f.deviceID = account + "/" + f.deviceID
	}
	t.addPiece(f, duration)
}

func (t *communityCellTotals) summarize(id mapCellID, window communityCellWindow, historical bool) communityCell {
	observed, outage := t.rounded()
	var totals mapRateAccumulator
	for key, device := range t.devices {
		if key != "" {
			totals.add(device.rate(), device.meanTripRate())
		}
	}
	rate, mean := totals.rates()
	var windowEnd *int64
	if window.end != maxMapTime {
		windowEnd = &window.end
	}
	return communityCell{ID: id.String(), Bounds: id.bounds(), Geometry: id.geometry(), ObservedMs: observed, OutageMs: outage,
		Trips: len(t.trips), AffectedTrips: t.affected(), Accounts: len(t.accounts), Rate: rate, MeanTripRate: mean,
		WindowStartMs: window.start, WindowEndMs: windowEnd,
		Historical: historical, LowReliability: len(t.accounts) < 3 || len(t.trips) < 3 || rate == nil}
}

const communityWindowMs = 90 * communityDayMs

type communityCellWindow struct {
	start, end int64
	totals     *communityCellTotals
}

type communityQueryError struct{ error }

func addCommunityPiece(cells map[mapCellID]communityCellWindow, grid mapViewGrid, account string, f mapTripFragment, query mapQuery, defaultPeriod bool, only map[mapCellID]bool) {
	grid.visit(f.mapFragment, func(id mapCellID, lo, hi float64) {
		if only != nil && !only[id] {
			return
		}
		piece := sliceFragment(f.mapFragment, lo, hi)
		start, end := query.from, query.to
		if defaultPeriod {
			// The last instant before piece.end belongs to the newest
			// window touched by this spatial portion. Exact boundaries
			// belong to the earlier window for an ending portion.
			age := max(0, float64(query.to)-piece.end)
			index := int64(age / float64(communityWindowMs))
			end = query.to - index*communityWindowMs
			start = end - communityWindowMs
		}
		window := cells[id]
		if window.totals != nil && window.end > end {
			return
		}
		span := f.end - f.start
		from := max(lo, (float64(start)-f.start)/span)
		to := min(hi, (float64(end)-f.start)/span)
		duration := (to - from) * span
		if duration <= 0 {
			return
		}
		if window.totals == nil || window.end < end {
			window = communityCellWindow{start, end, &communityCellTotals{mapCellTotals: mapCellTotals{devices: make(map[string]*mapDeviceTotals)}, accounts: make(map[string]struct{})}}
			cells[id] = window
		}
		window.totals.add(account, f, duration)
		if query.quality {
			window.totals.addQualityPiece(account, f, from, to, duration)
		}
	})
}

const knownCommunityOperator = `length(m.operator_id) BETWEEN 5 AND 6 AND m.operator_id NOT GLOB '*[^0-9]*'`

func collectCommunityCells(ctx context.Context, tx *sql.Tx, query mapQuery, box mercatorBox, grid mapViewGrid, defaultPeriod bool, cells map[mapCellID]communityCellWindow, only map[mapCellID]bool) error {
	condition := ""
	scan := spatialMapScan(box)
	args := append([]any{query.to, query.from}, scan.args...)
	switch query.operator {
	case "":
	case "unknown":
		condition = " AND NOT (" + knownCommunityOperator + ")"
	default:
		condition = " AND m.operator_id=?"
		args = append(args, query.operator)
	}
	operatorProjection := "''"
	if query.quality {
		operatorProjection = "m.operator_id"
	}
	rows, err := tx.QueryContext(ctx, `SELECT m.account_id,m.uuid,m.device_id,`+operatorProjection+`,m.start_ms,m.end_ms,
		m.x0,m.y0,m.x1,m.y1,m.outage
		FROM `+scan.from+`
		WHERE m.device_id<>'' AND `+publicCommunitySegment+` AND m.start_ms < ? AND m.end_ms > ?`+
		scan.condition+condition, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var account string
		var f mapTripFragment
		if err := rows.Scan(&account, &f.uuid, &f.deviceID, &f.operator.ID, &f.start, &f.end, &f.a.x, &f.a.y, &f.b.x, &f.b.y, &f.outage); err != nil {
			return err
		}
		if f.a.x == f.b.x && f.a.x == box.maxX && box.maxX < 1 || f.a.y == f.b.y && f.a.y == box.maxY && box.maxY < 1 {
			continue
		}
		if piece, ok := f.clip(box, float64(query.from), float64(query.to)); ok {
			f.mapFragment = piece
			addCommunityPiece(cells, grid, account, f, query, defaultPeriod, only)
		}
	}
	return rows.Err()
}

type compressedMapResponse []byte

func (s *service) publishSharedMap(w http.ResponseWriter, r *http.Request, response compressedMapResponse) {
	// Prepare bytes without delaying consent changes. Check the generation
	// again while publishing, including when no changed tile needed a body.
	data, gzip := representationFor(r, response)
	s.publishCommunityResponse(w, r, func() { writeJSONRepresentation(w, data, gzip) })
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
	if data, ok := response.(compressedMapResponse); ok {
		s.publishSharedMap(w, r, data)
	} else {
		s.publishCommunity(w, r, response)
	}
}

func (s *service) communityMap(w http.ResponseWriter, r *http.Request, auth credential) {
	s.withCommunityMap(w, r, auth, func(ctx context.Context, tx *sql.Tx, thresholds communityThresholds) (any, error) {
		query, period, err := parseCommunityQuery(r)
		if err != nil {
			return nil, communityQueryError{err}
		}
		if err := parseMapTransport(r, &query, false, false); err != nil {
			return nil, communityQueryError{err}
		}
		today := time.Now().UnixMilli() / communityDayMs * communityDayMs
		if !period {
			query.to = today + communityDayMs
		}
		key := newSharedMapCacheKey(query, auth.ID, "community-map", "", thresholds, period, today)
		if err := key.readSnapshotVersion(ctx, tx); err != nil {
			return nil, err
		}
		threshold := thresholds.selected(query.operator != "", period)
		data, err := s.sharedMapResult(ctx, key, func() (compressedMapResponse, error) {
			return s.collectSharedCommunityMap(ctx, tx, query, period, threshold, auth.ID, thresholds.selected(true, period))
		})
		if err != nil {
			return nil, err
		}
		return data.withKnown(query.transport)
	})
}

func (s *service) collectSharedCommunityMap(ctx context.Context, tx *sql.Tx, query mapQuery, period bool,
	threshold int, accountID string, operatorThreshold int) (compressedMapResponse, error) {
	world := []mercatorBox{{0, 0, 1, 1}}
	view := world
	if query.bbox != nil {
		view = query.bbox.project()
	}
	grid, err := newMapViewGrid(query, view, view)
	if err != nil {
		return nil, communityQueryError{err}
	}
	readCells := func(grid mapViewGrid) (map[mapCellID]communityCellWindow, error) {
		cells := make(map[mapCellID]communityCellWindow)
		for _, box := range grid.fetched {
			if err := collectCommunityCells(ctx, tx, query, box, grid, !period, cells, nil); err != nil {
				return nil, err
			}
		}
		return cells, nil
	}
	cells, err := readCells(grid)
	if err != nil {
		return nil, err
	}
	if query.adaptive {
		var density mapDensity
		for _, window := range cells {
			if len(window.totals.accounts) >= threshold {
				density.observe(window.totals.observed, len(window.totals.trips))
			}
		}
		if density.refine(query, grid, view) {
			grid = gridAt(grid.z+1, grid.hex, view)
			cells, err = readCells(grid)
			if err != nil {
				return nil, err
			}
		}
	}
	result := make([]communityCell, 0, len(cells))
	var qualities map[mapCellID]*communityQuality
	if query.quality {
		sourceThreshold := max(threshold, operatorThreshold)
		qualities, err = readCommunityQuality(ctx, tx, grid, query, period, threshold, sourceThreshold, cells)
		if err != nil {
			return nil, err
		}
	}
	for id, window := range cells {
		if len(window.totals.accounts) >= threshold {
			cell := window.totals.summarize(id, window, !period && window.end < query.to)
			cell.Quality = qualities[id]
			result = append(result, cell)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	response := struct {
		*mapTileTransport
		Grid       string           `json:"grid"`
		Resolution int              `json:"resolution"`
		Cells      *[]communityCell `json:"cells,omitempty"`
		Threshold  int              `json:"threshold"`
	}{Grid: grid.name(), Resolution: grid.z, Threshold: threshold}
	if query.transport == nil {
		response.Cells = &result
	} else {
		scope := transportScope(query, grid.name(), grid.z, accountID, "community-map", "")
		response.mapTileTransport, err = buildMapTiles(s.tileSecret, scope, &mapTransportQuery{}, view, result,
			func(cell communityCell) string { return cell.ID })
		if err != nil {
			return nil, err
		}
	}
	data, err := json.Marshal(response)
	return compressedMapResponse(data), err
}

func (s *service) communityMapFilters(w http.ResponseWriter, r *http.Request, auth credential) {
	s.withCommunityMap(w, r, auth, func(ctx context.Context, tx *sql.Tx, thresholds communityThresholds) (any, error) {
		// These are globally publishable, whole-history operator categories.
		// Individual zones still have to meet their own threshold after all filters.
		rows, err := tx.QueryContext(ctx, `SELECT CASE WHEN `+knownCommunityOperator+` THEN m.operator_id ELSE 'unknown' END code
			FROM map_segments m
			WHERE m.device_id<>'' AND `+publicCommunitySegment+`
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
