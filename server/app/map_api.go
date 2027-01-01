package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
)

const (
	maxMapZoom          = 22
	maxVisibleMapCells  = 1536
	maxMapPaths         = 48
	maxMapDeviceFilters = 16
	maxMapPathPoints    = 8000
	maxMapTime          = 253402300799999
)

type mapBox struct{ west, south, east, north float64 }
type mercatorBox struct{ minX, minY, maxX, maxY float64 }
type mapQuery struct {
	resolution           int
	grid                 string
	adaptive, exact      bool
	bbox                 *mapBox
	device, operator     string
	deviceIDs            []string
	from, to             int64
	paths                bool
	quality              bool
	unidentifiedOperator bool
	transport            *mapTransportQuery
}

func parseMapQuery(q url.Values) (mapQuery, error) {
	query := mapQuery{resolution: 8, to: maxMapTime, device: q.Get("deviceId"), operator: q.Get("operator")}
	switch q.Get("grid") {
	case "", "square":
		query.grid = "square"
	case "hex", "auto":
		query.grid = "hex"
	default:
		return query, errors.New("grille invalide")
	}
	switch q.Get("adaptive") {
	case "":
	case "0":
		query.exact = true
	case "1":
		query.adaptive = true
	default:
		return query, errors.New("adaptation de résolution invalide")
	}
	if query.device != "" && query.device != "unknown" && !validUUID(query.device) {
		return query, errors.New("appareil invalide")
	}
	if len(query.operator) > 120 {
		return query, errors.New("opérateur invalide")
	}
	query.device = strings.ToLower(query.device)
	var err error
	if value := q.Get("resolution"); value != "" {
		query.resolution, err = strconv.Atoi(value)
		if err != nil || query.resolution < 0 || query.resolution > maxMapZoom {
			return query, errors.New("résolution invalide")
		}
	}
	for name, target := range map[string]*int64{"fromMs": &query.from, "toMs": &query.to} {
		if value := q.Get(name); value != "" {
			*target, err = strconv.ParseInt(value, 10, 64)
			if err != nil || *target < 0 || *target > maxMapTime {
				return query, errors.New("période invalide")
			}
		}
	}
	if query.from >= query.to {
		return query, errors.New("période invalide")
	}
	if value := q.Get("bbox"); value != "" {
		box, ok := parseMapBounds(value)
		if !ok {
			return query, errors.New("emprise invalide")
		}
		query.bbox = &mapBox{box[0], box[1], box[2], box[3]}
	}
	switch q.Get("paths") {
	case "", "0":
	case "1":
		query.paths = true
	default:
		return query, errors.New("tracés invalides")
	}
	switch q.Get("quality") {
	case "", "0":
	case "1":
		query.quality = true
	default:
		return query, errors.New("indicateur de qualité invalide")
	}
	return query, nil
}

func parseMapBounds(value string) ([4]float64, bool) {
	parts := strings.Split(value, ",")
	var box [4]float64
	if len(parts) != len(box) {
		return box, false
	}
	for i, part := range parts {
		value, err := strconv.ParseFloat(part, 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			return box, false
		}
		box[i] = value
	}
	return box, box[1] >= -90 && box[3] <= 90 && box[1] < box[3] && math.Abs(box[0]) <= 1800 &&
		math.Abs(box[2]) <= 1800 && box[0] != box[2] && !(box[0] > box[2] && (box[0] < 0 || box[2] > 0))
}

func parsePersonalMapQuery(r *http.Request) (mapQuery, error) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return mapQuery{}, errors.New("paramètres de carte invalides")
	}
	query, err := parseMapQuery(values)
	if err != nil {
		return query, err
	}
	requested := values["deviceId"]
	if len(requested) > maxMapDeviceFilters {
		return query, errors.New("trop d’appareils sélectionnés")
	}
	for _, value := range requested {
		device := strings.ToLower(value)
		switch {
		case value == "unknown":
			device = ""
		case !validUUID(device):
			return query, errors.New("appareil invalide")
		}
		if !slices.Contains(query.deviceIDs, device) {
			query.deviceIDs = append(query.deviceIDs, device)
		}
	}
	return query, nil
}

func (box mapBox) project() []mercatorBox {
	top, bottom := mercator(box.north, 0).y, mercator(box.south, 0).y
	width := box.east - box.west
	if math.Abs(width) >= 360 {
		return []mercatorBox{{0, top, 1, bottom}}
	}
	if width < 0 {
		width += 360
	}
	start := mercator(0, box.west).x
	start -= math.Floor(start)
	end := start + width/360
	if end <= 1 {
		return []mercatorBox{{start, top, end, bottom}}
	}
	return []mercatorBox{{start, top, 1, bottom}, {0, top, end - 1, bottom}}
}

func (query mapQuery) conditions(accountID string) (string, []any) {
	condition := "m.account_id=? AND m.start_ms < ? AND m.end_ms > ?"
	args := []any{accountID, query.to, query.from}
	if len(query.deviceIDs) > 0 {
		condition += " AND m.device_id IN (?" + strings.Repeat(",?", len(query.deviceIDs)-1) + ")"
		for _, device := range query.deviceIDs {
			args = append(args, device)
		}
	} else if query.device != "" {
		device := query.device
		if device == "unknown" {
			device = ""
		}
		condition += " AND m.device_id=?"
		args = append(args, device)
	}
	if query.unidentifiedOperator {
		condition += " AND NOT (" + knownCommunityOperator + ")"
	} else if query.operator != "" {
		condition += " AND m.operator_id=?"
		args = append(args, query.operator)
	}
	return condition, args
}

type mapCellID struct{ z, x, y int }

func (cell mapCellID) String() string {
	if cell.hex() {
		return fmt.Sprintf("h/%d/%d/%d", cell.zoom(), cell.x, cell.y)
	}
	return fmt.Sprintf("%d/%d/%d", cell.z, cell.x, cell.y)
}
func (cell mapCellID) box() mercatorBox {
	if cell.hex() {
		center, h := cell.center(), math.Ldexp(1, -cell.zoom())
		return mercatorBox{center.x - h/2, center.y - h*hexRadius, center.x + h/2, center.y + h*hexRadius}
	}
	n := math.Exp2(float64(cell.z))
	return mercatorBox{float64(cell.x) / n, float64(cell.y) / n, float64(cell.x+1) / n, float64(cell.y+1) / n}
}
func (cell mapCellID) bounds() [4]float64 {
	bounds := cell.coverage()
	b := bounds[0]
	for _, item := range bounds[1:] {
		b.minX, b.minY = min(b.minX, item.minX), min(b.minY, item.minY)
		b.maxX, b.maxY = max(b.maxX, item.maxX), max(b.maxY, item.maxY)
	}
	nw, se := geographic(mapPoint{b.minX, b.minY}), geographic(mapPoint{b.maxX, b.maxY})
	return [4]float64{nw[1], se[0], se[1], nw[0]}
}
func parseCellID(value string) (mapCellID, error) {
	parts := strings.Split(value, "/")
	hex := len(parts) == 4 && parts[0] == "h"
	if hex {
		parts = parts[1:]
	}
	if len(parts) != 3 {
		return mapCellID{}, errors.New("zone invalide")
	}
	var fields [3]int
	for i, part := range parts {
		v, err := strconv.Atoi(part)
		if err != nil || v < 0 {
			return mapCellID{}, errors.New("zone invalide")
		}
		fields[i] = v
	}
	z, x, y := fields[0], fields[1], fields[2]
	if z > maxMapZoom || x >= 1<<z || (!hex && y >= 1<<z) || (hex && y > maxHexRow(z)) {
		return mapCellID{}, errors.New("zone invalide")
	}
	if hex {
		return hexID(z, x, y), nil
	}
	return mapCellID{z, x, y}, nil
}
func adaptiveResolution(requested int, boxes []mercatorBox) int {
	for requested > 0 && !gridFits(requested, false, boxes) {
		requested--
	}
	return requested
}

func coveringCells(boxes []mercatorBox, resolution int) []mercatorBox {
	n := math.Exp2(float64(resolution))
	coverage := make([]mercatorBox, 0, len(boxes))
	for _, b := range boxes {
		coverage = append(coverage, mercatorBox{
			math.Floor(b.minX*n) / n, math.Floor(b.minY*n) / n,
			math.Ceil(b.maxX*n) / n, math.Ceil(b.maxY*n) / n,
		})
	}
	if len(coverage) == 2 && coverage[1].maxX >= coverage[0].minX {
		return []mercatorBox{{0, coverage[0].minY, 1, coverage[0].maxY}}
	}
	return coverage
}

type mapTotals struct {
	observed, outage float64
	trips            map[string]mapTripDurations
}

type mapTripDurations struct{ observed, outage float64 }

func (t *mapTotals) add(uuid string, duration float64, outage bool) {
	if t.trips == nil {
		t.trips = make(map[string]mapTripDurations)
	}
	trip := t.trips[uuid]
	t.observed += duration
	trip.observed += duration
	if outage {
		t.outage += duration
		trip.outage += duration
	}
	t.trips[uuid] = trip
}
func (t mapTotals) affected() int {
	count := 0
	for _, trip := range t.trips {
		if trip.outage > 0 {
			count++
		}
	}
	return count
}
func (t mapTotals) meanTripRate() *float64 {
	var sum float64
	count := 0
	for _, trip := range t.trips {
		if trip.observed > 0 {
			sum += min(1, trip.outage/trip.observed)
			count++
		}
	}
	if count == 0 {
		return nil
	}
	result := sum / float64(count)
	return &result
}
func (t mapTotals) rate() *float64 {
	if t.observed <= 0 {
		return nil
	}
	rate := min(1, t.outage/t.observed)
	return &rate
}
func (t mapTotals) rounded() (int64, int64) {
	return int64(math.Round(t.observed)), int64(math.Round(t.outage))
}

type mapDeviceSummary struct {
	ID            string             `json:"id"`
	Label         string             `json:"label"`
	ObservedMs    int64              `json:"observedMs"`
	OutageMs      int64              `json:"outageMs"`
	Trips         int                `json:"trips"`
	AffectedTrips int                `json:"affectedTrips"`
	Rate          *float64           `json:"rate"`
	MeanTripRate  *float64           `json:"meanTripRate"`
	Quality       *mapQualitySummary `json:"quality,omitempty"`
}

type mapCellSummary struct {
	Geometry      mapCellGeometry    `json:"geometry,omitempty"`
	ID            string             `json:"id"`
	Bounds        [4]float64         `json:"bounds"`
	ObservedMs    int64              `json:"observedMs"`
	OutageMs      int64              `json:"outageMs"`
	Trips         int                `json:"trips"`
	AffectedTrips int                `json:"affectedTrips"`
	Devices       int                `json:"devices"`
	Rate          *float64           `json:"rate"`
	MeanTripRate  *float64           `json:"meanTripRate"`
	Quality       *mapQualitySummary `json:"quality,omitempty"`
}
type mapDeviceTotals struct {
	label string
	mapTotals
}
type mapCellTotals struct {
	mapTotals
	devices map[string]*mapDeviceTotals
}

type mapRateAccumulator struct {
	cumulative, meanTrips float64
	devices               int
}

func (a *mapRateAccumulator) add(cumulative, meanTrips *float64) {
	if cumulative != nil && meanTrips != nil {
		a.cumulative += *cumulative
		a.meanTrips += *meanTrips
		a.devices++
	}
}

func (a mapRateAccumulator) rates() (cumulative, meanTrips *float64) {
	if a.devices > 0 {
		rate := a.cumulative / float64(a.devices)
		mean := a.meanTrips / float64(a.devices)
		return &rate, &mean
	}
	return nil, nil
}

func (cell *mapCellTotals) addPiece(piece mapTripFragment, duration float64) {
	cell.add(piece.uuid, duration, piece.outage)
	device, exists := cell.devices[piece.deviceID]
	if !exists {
		device = &mapDeviceTotals{label: piece.deviceLabel}
		cell.devices[piece.deviceID] = device
	}
	device.add(piece.uuid, duration, piece.outage)
}
func deviceLabel(id, name string) string {
	if id == "" {
		return "Appareil inconnu"
	}
	if name != "" {
		return name
	}
	return "Appareil " + id[:min(8, len(id))]
}
func (cell *mapCellTotals) summarize(id mapCellID) (mapCellSummary, []mapDeviceSummary) {
	observed, outage := cell.rounded()
	result := mapCellSummary{ID: id.String(), Bounds: id.bounds(), Geometry: id.geometry(), ObservedMs: observed, OutageMs: outage,
		Trips: len(cell.trips), AffectedTrips: cell.affected()}
	devices := make([]mapDeviceSummary, 0, len(cell.devices))
	var total mapRateAccumulator
	for deviceID, device := range cell.devices {
		observed, outage := device.rounded()
		rate, mean := device.rate(), device.meanTripRate()
		id := deviceID
		if id == "" {
			id = "unknown"
			rate, mean = nil, nil
		} else {
			total.add(rate, mean)
		}
		devices = append(devices, mapDeviceSummary{ID: id, Label: deviceLabel(deviceID, device.label),
			ObservedMs: observed, OutageMs: outage, Trips: len(device.trips), AffectedTrips: device.affected(), Rate: rate, MeanTripRate: mean})
	}
	result.Rate, result.MeanTripRate = total.rates()
	result.Devices = total.devices
	sort.Slice(devices, func(i, j int) bool { return devices[i].ID < devices[j].ID })
	return result, devices
}

type mapTripFragment struct {
	mapFragment
	uuid, deviceID, deviceLabel string
}

func (f mapFragment) clip(box mercatorBox, from, to float64) (mapFragment, bool) {
	duration := f.end - f.start
	if duration <= 0 {
		return f, false
	}
	start, end := max(0, (from-f.start)/duration), min(1, (to-f.start)/duration)
	for _, axis := range [][4]float64{{f.a.x, f.b.x, box.minX, box.maxX}, {f.a.y, f.b.y, box.minY, box.maxY}} {
		delta := axis[1] - axis[0]
		if delta == 0 {
			if axis[0] < axis[2] || axis[0] > axis[3] {
				return f, false
			}
			continue
		}
		lo, hi := (axis[2]-axis[0])/delta, (axis[3]-axis[0])/delta
		start = max(start, min(lo, hi))
		end = min(end, max(lo, hi))
	}
	if end <= start {
		return f, false
	}
	return sliceFragment(f, start, end), true
}

func (f mapFragment) splitCells(z int, visit func(mapCellID, float64)) {
	f.visitCellRanges(z, func(id mapCellID, lo, hi float64) {
		visit(id, (f.end-f.start)*(hi-lo))
	})
}

func (f mapFragment) visitCellRanges(z int, visit func(mapCellID, float64, float64)) {
	subdivisions := 1 << z
	n := float64(subdivisions)
	cuts := []float64{0, 1}
	for _, axis := range [][2]float64{{f.a.x, f.b.x}, {f.a.y, f.b.y}} {
		a, b := axis[0]*n, axis[1]*n
		if a == b {
			continue
		}
		for edge := math.Floor(min(a, b)) + 1; edge < max(a, b); edge++ {
			cuts = append(cuts, (edge-a)/(b-a))
		}
	}
	sort.Float64s(cuts)
	for i := 1; i < len(cuts); i++ {
		lo, hi := cuts[i-1], cuts[i]
		if hi-lo < 1e-12 {
			continue
		}
		center := interpolateMap(f.a, f.b, (lo+hi)/2)
		cell := mapCellID{z, min(max(0, int(center.x*n)), subdivisions-1), min(max(0, int(center.y*n)), subdivisions-1)}
		visit(cell, lo, hi)
	}
}

type mapPathSegment struct {
	State       string       `json:"state"`
	Coordinates [][2]float64 `json:"coordinates"`
}
type mapPath struct {
	UUID     string           `json:"uuid"`
	Segments []mapPathSegment `json:"segments"`
}
type pathsAccumulator struct {
	paths     []mapPath
	index     map[string]int
	points    int
	truncated bool
}

func (p *pathsAccumulator) add(piece mapTripFragment) {
	index, exists := p.index[piece.uuid]
	if p.points+2 > maxMapPathPoints || (!exists && len(p.paths) >= maxMapPaths) {
		p.truncated = true
		return
	}
	if !exists {
		index = len(p.paths)
		p.index[piece.uuid] = index
		p.paths = append(p.paths, mapPath{UUID: piece.uuid})
	}
	state := "observed"
	if piece.outage {
		state = "outage"
	}
	a, b := geographic(piece.a), geographic(piece.b)
	path := &p.paths[index]
	if n := len(path.Segments); n > 0 {
		last := &path.Segments[n-1]
		tail := last.Coordinates[len(last.Coordinates)-1]
		if last.State == state && math.Abs(tail[0]-a[0]) < 1e-10 && math.Abs(tail[1]-a[1]) < 1e-10 {
			last.Coordinates = append(last.Coordinates, b)
			p.points++
			return
		}
	}
	path.Segments = append(path.Segments, mapPathSegment{state, [][2]float64{a, b}})
	p.points += 2
}

func mapExtent(ctx context.Context, tx *sql.Tx, query mapQuery, accountID string) (*[4]float64, error) {
	condition, args := query.conditions(accountID)
	const projectedExtent = `
		SELECT min(min(x0,x1)),min(min(y0,y1)),max(max(x0,x1)),max(max(y0,y1)),
			min(min(CASE WHEN x0<.5 THEN x0+1 ELSE x0 END,CASE WHEN x1<.5 THEN x1+1 ELSE x1 END)),
			max(max(CASE WHEN x0<.5 THEN x0+1 ELSE x0 END,CASE WHEN x1<.5 THEN x1+1 ELSE x1 END))`
	var west, north, east, south, alternateWest, alternateEast sql.NullFloat64
	dest := []any{&west, &north, &east, &south, &alternateWest, &alternateEast}
	if query.from == 0 && query.to == maxMapTime {
		// A fully observed segment uses a=0 and b=1. Preserve the endpoint
		// arithmetic near the meridian and fall back for boundary-crossing data.
		var first, last sql.NullFloat64
		err := tx.QueryRowContext(ctx, `WITH clipped AS (
			SELECT x0,y0,x0+(x1-x0) x1,y0+(y1-y0) y1,start_ms,end_ms
			FROM map_segments m WHERE `+condition+`
		)`+projectedExtent+",min(start_ms),max(end_ms) FROM clipped", args...).
			Scan(append(dest, &first, &last)...)
		if err != nil {
			return nil, err
		}
		if !first.Valid || (first.Float64 >= float64(query.from) && last.Float64 <= float64(query.to)) {
			return geographicExtent(west, north, east, south, alternateWest, alternateEast), nil
		}
	}
	args = append([]any{query.from, query.to}, args...)
	rows := tx.QueryRowContext(ctx, `WITH selection AS (
		SELECT x0,y0,x1,y1,
			max(0,(? - start_ms)/(end_ms-start_ms)) a,
			min(1,(? - start_ms)/(end_ms-start_ms)) b
		FROM map_segments m WHERE `+condition+`
	), clipped AS (
		SELECT x0+(x1-x0)*a x0,y0+(y1-y0)*a y0,x0+(x1-x0)*b x1,y0+(y1-y0)*b y1 FROM selection
	)`+projectedExtent+" FROM clipped", args...)
	if err := rows.Scan(dest...); err != nil {
		return nil, err
	}
	return geographicExtent(west, north, east, south, alternateWest, alternateEast), nil
}

func geographicExtent(west, north, east, south, alternateWest, alternateEast sql.NullFloat64) *[4]float64 {
	if !west.Valid {
		return nil
	}
	if alternateEast.Float64-alternateWest.Float64 < east.Float64-west.Float64 {
		west, east = alternateWest, alternateEast
		if west.Float64 >= 1 {
			west.Float64--
			east.Float64--
		}
	}
	return &[4]float64{west.Float64*360 - 180, geographic(mapPoint{0, south.Float64})[0],
		east.Float64*360 - 180, geographic(mapPoint{0, north.Float64})[0]}
}

func mapFragments(ctx context.Context, tx *sql.Tx, query mapQuery, accountID string, box mercatorBox, visit func(mapTripFragment)) error {
	condition, args := query.conditions(accountID)
	scan, err := privateSpatialMapScan(ctx, tx, box, accountID)
	if err != nil {
		return err
	}
	args = append(args, scan.args...)
	rows, err := tx.QueryContext(ctx, `SELECT m.uuid,m.device_id,m.device_label,m.operator_id,m.start_ms,m.end_ms,m.x0,m.y0,m.x1,m.y1,m.outage
		FROM `+scan.from+` WHERE `+condition+scan.condition+`
		ORDER BY m.uuid,m.start_ms,m.id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var f mapTripFragment
		if err := rows.Scan(&f.uuid, &f.deviceID, &f.deviceLabel, &f.operator.ID, &f.start, &f.end, &f.a.x, &f.a.y, &f.b.x, &f.b.y, &f.outage); err != nil {
			return err
		}
		// Half-open cell edges assign a stationary border segment to just one cell.
		if f.a.x == f.b.x && f.a.x == box.maxX && box.maxX < 1 || f.a.y == f.b.y && f.a.y == box.maxY && box.maxY < 1 {
			continue
		}
		clipped, ok := f.clip(box, float64(query.from), float64(query.to))
		if ok {
			f.mapFragment = clipped
			visit(f)
		}
	}
	return rows.Err()
}

type mapIndexResponse struct {
	CacheScope    string `json:"cacheScope,omitempty"`
	Revision      int64  `json:"revision"`
	Indexing      bool   `json:"indexing"`
	PendingTrips  int    `json:"pendingTrips"`
	IndexFailures int    `json:"indexFailures"`
}

func indexResponse(ctx context.Context, tx *sql.Tx, accountID string) (mapIndexResponse, error) {
	var state mapIndexResponse
	err := tx.QueryRowContext(ctx, `SELECT coalesce((SELECT revision FROM sync_revisions WHERE account_id=?),0),
		count(*) FILTER (WHERE p.uuid IS NULL), count(*) FILTER (WHERE p.failed=1)
		FROM trips t LEFT JOIN map_projections p ON p.account_id=t.account_id AND p.uuid=t.uuid
		WHERE t.account_id=?`, accountID, accountID).Scan(&state.Revision, &state.PendingTrips, &state.IndexFailures)
	state.Indexing = state.PendingTrips > 0
	return state, err
}

func qualityIndexState(ctx context.Context, tx *sql.Tx, accountID string, state *mapIndexResponse) error {
	var pending, failed int
	err := tx.QueryRowContext(ctx, `
		SELECT count(*) FILTER (WHERE q.uuid IS NULL), count(*) FILTER (WHERE q.failed=1)
		FROM map_projections p LEFT JOIN map_quality_index q ON q.account_id=p.account_id AND q.uuid=p.uuid
		WHERE p.account_id=? AND p.failed=0`, accountID).Scan(&pending, &failed)
	state.PendingTrips += pending
	state.IndexFailures += failed
	state.Indexing = state.PendingTrips > 0
	return err
}

func (s *service) personalMapVersion(w http.ResponseWriter, r *http.Request, auth credential) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	quality := values.Get("quality")
	if err != nil || len(values["quality"]) > 1 || (quality != "" && quality != "0" && quality != "1") {
		reject(w, r, http.StatusBadRequest, "indicateur de qualité invalide")
		return
	}
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer tx.Rollback()
	state, err := indexResponse(ctx, tx, auth.ID)
	if err == nil && quality == "1" {
		err = qualityIndexState(ctx, tx, auth.ID, &state)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		s.storageError(w, err)
		return
	}
	state.CacheScope = s.privateMapCacheScope(auth.ID)
	writeJSON(w, http.StatusOK, state)
}

func (s *service) personalMap(w http.ResponseWriter, r *http.Request, auth credential) {
	query, err := parsePersonalMapQuery(r)
	if err != nil {
		reject(w, r, 400, err.Error())
		return
	}
	if err := parseMapTransport(r, &query, true, true); err != nil {
		reject(w, r, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer tx.Rollback()
	state, err := indexResponse(ctx, tx, auth.ID)
	if err != nil {
		s.storageError(w, err)
		return
	}
	var extent *[4]float64
	needExtent := query.transport == nil || query.transport.includeExtent
	if needExtent {
		extent, err = mapExtent(ctx, tx, query, auth.ID)
		if err != nil {
			s.storageError(w, err)
			return
		}
	}
	hasData := !needExtent || extent != nil
	world := []mercatorBox{{0, 0, 1, 1}}
	resolutionBounds := world
	var viewport []mercatorBox
	if query.bbox != nil {
		viewport = query.bbox.project()
		resolutionBounds = viewport
	} else if extent != nil {
		resolutionBounds = mapBox{(*extent)[0], (*extent)[1], (*extent)[2], (*extent)[3]}.project()
	}
	grid, err := newMapViewGrid(query, viewport, resolutionBounds)
	if err != nil {
		reject(w, r, http.StatusBadRequest, err.Error())
		return
	}
	wantWorker := query.transport != nil && query.transport.compute
	buildWorker := wantWorker && acceptsWorkerView(viewport)
	var quality *qualityAreas
	var worker *mapWorkerCollector
	var index *qualityAreas
	if query.quality {
		if err := qualityIndexState(ctx, tx, auth.ID, &state); err != nil {
			s.storageError(w, err)
			return
		}
	}
	pathVersion, pathCoverage := s.selectPrivatePathCoverage(query, auth.ID, state)
	if query.quality || buildWorker {
		index, err = newQualityAreas(ctx, tx, auth.ID, query)
		if err != nil {
			s.storageError(w, err)
			return
		}
	}
	if query.quality {
		quality = index
	}
	if buildWorker {
		worker = newMapWorkerCollector(s.tileSecret, auth.ID, index)
	}
	cells, paths, err := collectPersonalMap(ctx, tx, query, auth.ID, grid, hasData, quality, worker)
	if err != nil {
		s.storageError(w, err)
		return
	}
	if query.adaptive {
		var density mapDensity
		for _, cell := range cells {
			density.observe(cell.observed, len(cell.trips))
		}
		if density.refine(query, grid, resolutionBounds) {
			grid = gridAt(grid.z+1, grid.hex, viewport)
			if quality != nil {
				clear(quality.cells)
			}
			if worker != nil && !worker.rejected {
				worker = newMapWorkerCollector(s.tileSecret, auth.ID, index)
			}
			cells, paths, err = collectPersonalMap(ctx, tx, query, auth.ID, grid, hasData, quality, worker)
			if err != nil {
				s.storageError(w, err)
				return
			}
		}
	}
	if quality != nil {
		if err := quality.readSamples(ctx, tx, auth.ID, query, grid.z, grid.fetched); err != nil {
			s.storageError(w, err)
			return
		}
	}
	var emptyCoverage [][4]float64
	if query.transport != nil && query.transport.emptyProof && !state.Indexing && state.IndexFailures == 0 {
		emptyCoverage, err = privateEmptyCoverage(ctx, tx, query, auth.ID, grid)
		if err != nil {
			s.storageError(w, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		s.storageError(w, err)
		return
	}
	if state.Indexing {
		s.requestMapIndex(auth.ID)
	}
	if query.transport != nil {
		state.CacheScope = s.privateMapCacheScope(auth.ID)
	}
	response := struct {
		mapIndexResponse
		*mapTileTransport
		Version        int               `json:"version"`
		Grid           string            `json:"grid"`
		Resolution     int               `json:"resolution"`
		Extent         *[4]float64       `json:"extent"`
		Cells          *[]mapCellSummary `json:"cells,omitempty"`
		Paths          []mapPath         `json:"paths"`
		PathsTruncated bool              `json:"pathsTruncated"`
		PathVersion    string            `json:"pathVersion,omitempty"`
		PathCoverage   [][4]float64      `json:"pathCoverage,omitempty"`
		EmptyCoverage  [][4]float64      `json:"emptyCoverage,omitempty"`
	}{mapIndexResponse: state, Version: 1, Grid: grid.name(), Resolution: grid.z, Extent: extent,
		Paths: paths.paths, PathsTruncated: paths.truncated, PathVersion: pathVersion, PathCoverage: pathCoverage, EmptyCoverage: emptyCoverage}
	if worker != nil && !worker.rejected {
		scope := transportScope(query, grid.name(), grid.z, auth.ID, "personal-map-input-v1", "")
		response.mapTileTransport, err = buildBudgetedMapTiles(s.tileSecret, scope, query.transport,
			resolutionBounds, worker.payload(cells, quality), func(cell workerCell) string { return cell.ID }, maxWorkerInputBytes)
		if err != nil && !errors.Is(err, errWorkerInputTooLarge) {
			s.storageError(w, err)
			return
		}
		if response.mapTileTransport != nil {
			response.Compute = "client"
			response.InputVersion = workerInputVersion
		}
	}
	if response.mapTileTransport == nil {
		summaries := summarizePersonalMap(cells, quality)
		if query.transport == nil {
			response.Cells = &summaries
		} else {
			scope := transportScope(query, grid.name(), grid.z, auth.ID, "personal-map", "")
			response.mapTileTransport, err = buildMapTiles(s.tileSecret, scope, query.transport, resolutionBounds, summaries,
				func(cell mapCellSummary) string { return cell.ID })
			if err != nil {
				s.storageError(w, err)
				return
			}
			if wantWorker {
				response.Compute = "server"
			}
		}
	}
	data, err := json.Marshal(response)
	if err != nil {
		s.storageError(w, err)
		return
	}
	writeStoredJSON(w, r, data)
}

func summarizePersonalMap(cells map[mapCellID]*mapCellTotals, quality *qualityAreas) []mapCellSummary {
	summaries := make([]mapCellSummary, 0, len(cells))
	for id, cell := range cells {
		summary, _ := cell.summarize(id)
		if quality != nil {
			summary.Quality, _ = quality.summarize(id)
		}
		summaries = append(summaries, summary)
	}
	sort.Slice(summaries, func(i, j int) bool { return summaries[i].ID < summaries[j].ID })
	return summaries
}

func collectPersonalMap(ctx context.Context, tx *sql.Tx, query mapQuery, account string, grid mapViewGrid,
	hasExtent bool, quality *qualityAreas, worker *mapWorkerCollector) (map[mapCellID]*mapCellTotals, pathsAccumulator, error) {
	cells := make(map[mapCellID]*mapCellTotals)
	paths := pathsAccumulator{paths: []mapPath{}, index: make(map[string]int)}
	if !hasExtent {
		return cells, paths, nil
	}
	for _, box := range grid.fetched {
		err := mapFragments(ctx, tx, query, account, box, func(piece mapTripFragment) {
			grid.visit(piece.mapFragment, func(id mapCellID, lo, hi float64) {
				duration := (piece.end - piece.start) * (hi - lo)
				cell := cells[id]
				if cell == nil {
					cell = &mapCellTotals{devices: make(map[string]*mapDeviceTotals)}
					cells[id] = cell
				}
				cell.addPiece(piece, duration)
				if quality != nil || worker != nil && !worker.rejected {
					cellPiece := piece
					cellPiece.mapFragment = sliceFragment(piece.mapFragment, lo, hi)
					if quality != nil {
						quality.add(id, cellPiece, duration)
					}
					if worker != nil {
						worker.add(id, cellPiece, duration)
					}
				}
			})
			if !query.paths {
				return
			}
			if query.transport != nil && len(query.transport.pathView) > 0 {
				addPrivatePathBands(&paths, piece, query.transport.pathView)
				return
			}
			if len(grid.view) == 0 {
				paths.add(piece)
				return
			}
			for _, view := range grid.view {
				if clipped, ok := piece.clip(view, float64(query.from), float64(query.to)); ok {
					pathPiece := piece
					pathPiece.mapFragment = clipped
					paths.add(pathPiece)
				}
			}
		})
		if err != nil {
			return cells, paths, err
		}
	}
	return cells, paths, nil
}

func addPrivatePathBands(paths *pathsAccumulator, piece mapTripFragment, boxes []mercatorBox) {
	var storage [2 * maxPrivatePathBoxes]mapFragment
	clips := storage[:0]
	for _, box := range boxes {
		if clipped, ok := piece.clip(box, piece.start, piece.end); ok {
			clips = append(clips, clipped)
		}
	}
	if len(clips) == 0 {
		return
	}
	if len(clips) > 1 {
		sort.Slice(clips, func(i, j int) bool { return clips[i].start < clips[j].start })
	}
	part := clips[0]
	for _, next := range clips[1:] {
		if next.start <= part.end {
			// A trace on a shared edge belongs to both bands geometrically.
			// Take its union so it is represented only once.
			if next.end > part.end {
				part.end, part.b = next.end, next.b
			}
			continue
		}
		piece.mapFragment = part
		paths.add(piece)
		part = next
	}
	piece.mapFragment = part
	paths.add(piece)
}

func (s *service) personalMapCell(w http.ResponseWriter, r *http.Request, auth credential) {
	query, err := parsePersonalMapQuery(r)
	if err != nil {
		reject(w, r, 400, err.Error())
		return
	}
	cellID, err := parseCellID(r.URL.Query().Get("cell"))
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
	state, err := indexResponse(ctx, tx, auth.ID)
	if err != nil {
		s.storageError(w, err)
		return
	}
	var quality *qualityAreas
	if query.quality {
		if err := qualityIndexState(ctx, tx, auth.ID, &state); err != nil {
			s.storageError(w, err)
			return
		}
		quality, err = newQualityAreas(ctx, tx, auth.ID, query)
		if err != nil {
			s.storageError(w, err)
			return
		}
	}
	cell := mapCellTotals{devices: make(map[string]*mapDeviceTotals)}
	if cellID.hex() {
		query.grid = "hex"
	} else {
		query.grid = "square"
	}
	boxes := cellID.coverage()
	for _, box := range boxes {
		err := mapFragments(ctx, tx, query, auth.ID, box, func(piece mapTripFragment) {
			add := func(id mapCellID, lo, hi float64) {
				if id != cellID {
					return
				}
				duration := (hi - lo) * (piece.end - piece.start)
				cell.addPiece(piece, duration)
				if quality != nil {
					part := piece
					part.mapFragment = sliceFragment(piece.mapFragment, lo, hi)
					quality.add(cellID, part, duration)
				}
			}
			if cellID.hex() {
				piece.visitHexRanges(cellID.zoom(), add)
			} else {
				add(cellID, 0, 1)
			}
		})
		if err != nil {
			s.storageError(w, err)
			return
		}
	}
	if quality != nil {
		if err := quality.readSamples(ctx, tx, auth.ID, query, cellID.zoom(), boxes); err != nil {
			s.storageError(w, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		s.storageError(w, err)
		return
	}
	if state.Indexing {
		s.requestMapIndex(auth.ID)
	}
	summary, devices := cell.summarize(cellID)
	if quality != nil {
		var individual map[string]*mapQualitySummary
		summary.Quality, individual = quality.summarize(cellID)
		for i := range devices {
			devices[i].Quality = individual[devices[i].ID]
		}
	}
	writeJSON(w, 200, struct {
		mapIndexResponse
		Grid    string             `json:"grid"`
		Cell    mapCellSummary     `json:"cell"`
		Devices []mapDeviceSummary `json:"devices"`
	}{state, query.grid, summary, devices})
}

type mapFacet struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

func readMapFacets(ctx context.Context, tx *sql.Tx, query, accountID string) ([]mapFacet, error) {
	rows, err := tx.QueryContext(ctx, query, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []mapFacet{}
	for rows.Next() {
		var facet mapFacet
		if err := rows.Scan(&facet.ID, &facet.Label); err != nil {
			return nil, err
		}
		result = append(result, facet)
	}
	return result, rows.Err()
}

func (s *service) personalMapFilters(w http.ResponseWriter, r *http.Request, auth credential) {
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer tx.Rollback()
	state, err := indexResponse(ctx, tx, auth.ID)
	if err != nil {
		s.storageError(w, err)
		return
	}
	devices, err := readMapFacets(ctx, tx, `SELECT coalesce(json_extract(summary,'$.deviceId'),'') id,
		coalesce(max(json_extract(summary,'$.device')),'') label FROM trips WHERE account_id=? GROUP BY id ORDER BY label,id`, auth.ID)
	if err != nil {
		s.storageError(w, err)
		return
	}
	for i := range devices {
		devices[i].Label = deviceLabel(devices[i].ID, devices[i].Label)
		if devices[i].ID == "" {
			devices[i].ID = "unknown"
		}
	}
	operators, err := readMapFacets(ctx, tx, `SELECT operator_id,max(operator_label) label
		FROM map_segments WHERE account_id=? GROUP BY operator_id ORDER BY label,operator_id`, auth.ID)
	if err != nil {
		s.storageError(w, err)
		return
	}
	if err := tx.Commit(); err != nil {
		s.storageError(w, err)
		return
	}
	if state.Indexing {
		s.requestMapIndex(auth.ID)
	}
	writeJSON(w, 200, struct {
		mapIndexResponse
		Devices   []mapFacet `json:"devices"`
		Operators []mapFacet `json:"operators"`
	}{state, devices, operators})
}
