package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
)

const maxViewportTiles = 64
const maxPrivatePathBoxes = 4

type mapTransportQuery struct {
	includeExtent bool
	compute       bool
	known         map[mapCellID]string
	pathVersion   string
	pathBoxes     [][4]float64
	pathView      []mercatorBox
	emptyProof    bool
}

type mapTransportTile struct {
	ID    string          `json:"id"`
	Key   string          `json:"key"`
	Cells json.RawMessage `json:"cells,omitempty"`
}

type mapTileTransport struct {
	TransportVersion int                `json:"transportVersion"`
	Compute          string             `json:"compute,omitempty"`
	InputVersion     int                `json:"inputVersion,omitempty"`
	Tiles            []mapTransportTile `json:"tiles"`
}

func parseMapTransport(r *http.Request, q *mapQuery, personal, allowCompute bool) error {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return errors.New("paramètres de carte invalides")
	}
	if !values.Has("transport") {
		if values.Has("compute") {
			return errors.New("calcul local indisponible sans le transport par tuiles")
		}
		if values.Has("pathVersion") || values.Has("pathBox") || values.Has("emptyProof") {
			return errors.New("bandes de tracés indisponibles sans le transport par tuiles")
		}
		return nil
	}
	if len(values["transport"]) != 1 || values.Get("transport") != "tiles" {
		return errors.New("transport cartographique invalide")
	}
	transport := &mapTransportQuery{}
	if values.Has("compute") {
		if !allowCompute || len(values["compute"]) != 1 || values.Get("compute") != "client" {
			return errors.New("mode de calcul cartographique invalide")
		}
		transport.compute = true
	}
	if values.Has("includeExtent") {
		v := values.Get("includeExtent")
		if !personal || len(values["includeExtent"]) != 1 || v != "0" && v != "1" {
			return errors.New("option d’étendue invalide")
		}
		transport.includeExtent = v == "1"
	}
	if q.bbox == nil && !transport.includeExtent {
		return errors.New("emprise de carte requise")
	}
	transport.known, err = parseKnownMapTiles(values["known"])
	if err != nil {
		return err
	}
	if values.Has("pathVersion") || values.Has("pathBox") {
		if !personal || !q.paths || q.bbox == nil {
			return errors.New("bandes de tracés réservées à la carte personnelle")
		}
		if err := transport.parsePathBoxes(values, *q.bbox); err != nil {
			return err
		}
	}
	if values.Has("emptyProof") {
		if !personal || q.bbox == nil || len(values["emptyProof"]) != 1 || values.Get("emptyProof") != "1" {
			return errors.New("preuve d’emprise vide réservée à la carte personnelle")
		}
		transport.emptyProof = true
	}
	q.transport = transport
	return nil
}

func (transport *mapTransportQuery) parsePathBoxes(values url.Values, viewport mapBox) error {
	version := values.Get("pathVersion")
	boxes := values["pathBox"]
	if len(values["pathVersion"]) != 1 || len(version) != 43 || len(boxes) == 0 || len(boxes) > maxPrivatePathBoxes {
		return errors.New("version ou nombre de bandes de tracés invalide")
	}
	if _, err := base64.RawURLEncoding.Strict().DecodeString(version); err != nil {
		return errors.New("version de bandes de tracés invalide")
	}
	var projected []mercatorBox
	bounds := viewport.project()
	const epsilon = 1e-12
	for _, raw := range boxes {
		box, ok := parseMapBounds(raw)
		if !ok {
			return errors.New("bande de tracés invalide")
		}
		pathBox := (mapBox{box[0], box[1], box[2], box[3]}).project()
		for _, part := range pathBox {
			if part.minX >= part.maxX || part.minY >= part.maxY ||
				!slices.ContainsFunc(bounds, func(view mercatorBox) bool {
					return part.minX >= view.minX-epsilon && part.maxX <= view.maxX+epsilon &&
						part.minY >= view.minY-epsilon && part.maxY <= view.maxY+epsilon
				}) {
				return errors.New("bande de tracés hors emprise")
			}
			if slices.ContainsFunc(projected, func(other mercatorBox) bool {
				return min(part.maxX, other.maxX)-max(part.minX, other.minX) > epsilon &&
					min(part.maxY, other.maxY)-max(part.minY, other.minY) > epsilon
			}) {
				return errors.New("bandes de tracés superposées")
			}
			projected = append(projected, part)
		}
		transport.pathBoxes = append(transport.pathBoxes, box)
	}
	transport.pathVersion = version
	transport.pathView = projected
	return nil
}

func (s *service) selectPrivatePathCoverage(q mapQuery, accountID string, state mapIndexResponse) (string, [][4]float64) {
	if q.transport == nil || !q.paths {
		return "", nil
	}
	blob, _ := json.Marshal(struct {
		Scope mapTransportScope
		State mapIndexResponse
	}{transportScope(q, "", 0, accountID, "private-path-bands-v1", ""), state})
	mac := hmac.New(sha256.New, s.tileSecret[:])
	mac.Write(blob)
	version := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if state.Indexing || !hmac.Equal([]byte(version), []byte(q.transport.pathVersion)) {
		q.transport.pathView = nil
		return version, nil
	}
	return version, q.transport.pathBoxes
}

func parseKnownMapTiles(values []string) (map[mapCellID]string, error) {
	if len(values) > maxViewportTiles {
		return nil, errors.New("trop de tuiles connues")
	}
	known := make(map[mapCellID]string, len(values))
	for _, value := range values {
		tile, key, _ := strings.Cut(value, ".")
		id, err := parseCellID(tile)
		if err != nil || id.hex() || tile != id.String() || len(key) != 43 || known[id] != "" {
			return nil, errors.New("tuile connue invalide")
		}
		if _, err := base64.RawURLEncoding.Strict().DecodeString(key); err != nil {
			return nil, errors.New("clé de tuile invalide")
		}
		known[id] = key
	}
	return known, nil
}

func mapTransportSecret() [32]byte {
	var secret [32]byte
	rand.Read(secret[:])
	return secret
}

// A private scope changes on login as another account or after replacing
// the server process, without identifying the account to the client cache.
func (s *service) privateMapCacheScope(accountID string) string {
	mac := hmac.New(sha256.New, s.tileSecret[:])
	_, _ = mac.Write([]byte("private-map-cache-v1\x00" + accountID))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:16])
}

type mapTransportScope struct {
	View, Account, Device, Operator, Reference, Grid string
	DeviceIDs                                        []string
	From, To                                         int64
	Resolution                                       int
	Quality                                          bool
}

func transportScope(q mapQuery, grid string, resolution int, account, view, reference string) mapTransportScope {
	devices := append([]string(nil), q.deviceIDs...)
	sort.Strings(devices)
	device := q.device
	if len(devices) > 0 {
		device = ""
	}
	return mapTransportScope{View: view, Account: account, Device: device, Operator: q.operator, Reference: reference,
		Grid: grid, DeviceIDs: devices, From: q.from, To: q.to, Resolution: resolution, Quality: q.quality}
}

// Tile ownership is assigned exactly once, after the cell's entire geometry
// has been evaluated in the visible map grid. The viewport is used to bound
// the transport tile count, independently of the number of published cells.
func mapTransportZoom(resolution int, view []mercatorBox) int {
	margin := math.Ldexp(1, -resolution)
	boxes := paddedMapBoxes(view, margin, margin)
	for z := max(resolution-3, 0); z > 0; z-- {
		n, count := math.Ldexp(1, z), 0.0
		for _, b := range boxes {
			count += (math.Floor(b.maxX*n) - math.Floor(b.minX*n) + 1) *
				(math.Floor(b.maxY*n) - math.Floor(b.minY*n) + 1)
		}
		if count <= maxViewportTiles {
			return z
		}
	}
	return 0
}

func mapCellOwner(id mapCellID, z int) mapCellID {
	center := id.center()
	center.x -= math.Floor(center.x)
	return qualityCellFor(center, z)
}

// Transport keys tolerate floating-point summation noise below the precision
// of the API metrics; individual responses retain their original precision.
func stableTileNumbers(raw []byte) []byte {
	var result bytes.Buffer
	result.Grow(len(raw))
	inString, escaped := false, false
	for i := 0; i < len(raw); {
		c := raw[i]
		if !inString && (c == '-' || c >= '0' && c <= '9') {
			end := i + 1
			for end < len(raw) && strings.IndexByte("0123456789-+.eE", raw[end]) >= 0 {
				end++
			}
			number := raw[i:end]
			if bytes.ContainsAny(number, ".eE") {
				if value, err := strconv.ParseFloat(string(number), 64); err == nil {
					result.WriteString(strconv.FormatFloat(value, 'g', 12, 64))
				} else {
					result.Write(number)
				}
			} else {
				result.Write(number)
			}
			i = end
			continue
		}
		result.WriteByte(c)
		i++
		if escaped {
			escaped = false
		} else if inString && c == '\\' {
			escaped = true
		} else if c == '"' {
			inString = !inString
		}
	}
	return result.Bytes()
}

func buildMapTiles[T any](secret [32]byte, scope mapTransportScope, query *mapTransportQuery,
	view []mercatorBox, cells []T, cellID func(T) string) (*mapTileTransport, error) {
	return buildBudgetedMapTiles(secret, scope, query, view, cells, cellID, 0)
}

func buildBudgetedMapTiles[T any](secret [32]byte, scope mapTransportScope, query *mapTransportQuery,
	view []mercatorBox, cells []T, cellID func(T) string, maxInputBytes int) (*mapTileTransport, error) {
	buckets := make(map[mapCellID][]T)
	zoom := mapTransportZoom(scope.Resolution, view)
	for _, cell := range cells {
		id, err := parseCellID(cellID(cell))
		if err != nil {
			return nil, err
		}
		owner := mapCellOwner(id, zoom)
		buckets[owner] = append(buckets[owner], cell)
	}
	if len(buckets) > maxViewportTiles {
		return nil, errors.New("limite du transport cartographique dépassée")
	}
	tiles := make([]mapTransportTile, 0, len(buckets))
	scopeJSON, err := json.Marshal(scope)
	if err != nil {
		return nil, err
	}
	consumed := 0
	for id, bucket := range buckets {
		data, err := json.Marshal(bucket)
		if err != nil {
			return nil, err
		}
		if maxInputBytes > 0 {
			consumed += len(data)
			if consumed > maxInputBytes {
				return nil, errWorkerInputTooLarge
			}
		}
		key := hmac.New(sha256.New, secret[:])
		_, _ = key.Write(scopeJSON)
		_, _ = key.Write([]byte(id.String()))
		if maxInputBytes > 0 {
			// Temporal inputs are keyed at full wire precision.
			_, _ = key.Write(data)
		} else {
			_, _ = key.Write(stableTileNumbers(data))
		}
		tile := mapTransportTile{ID: id.String(), Key: base64.RawURLEncoding.EncodeToString(key.Sum(nil))}
		if query.known[id] != tile.Key {
			tile.Cells = data
		}
		tiles = append(tiles, tile)
	}
	sort.Slice(tiles, func(i, j int) bool { return tiles[i].ID < tiles[j].ID })
	return &mapTileTransport{TransportVersion: 1, Tiles: tiles}, nil
}
