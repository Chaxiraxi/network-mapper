package main

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestIndependentHexGeometryConservesDurationsAndBoundaries(t *testing.T) {
	const z = 8
	h := math.Ldexp(1, -z)
	center := hexID(z, 90, 100).center()
	edge := mapPoint{center.x + h/2, center.y}
	left := hexCellFor(mapPoint{edge.x - h*1e-7, edge.y}, z)
	right := hexCellFor(mapPoint{edge.x + h*1e-7, edge.y}, z)
	if left == right {
		t.Fatal("opposite sides of a hex edge must have different owners")
	}
	tie := hexCellFor(edge, z)
	if tie != left && tie != right {
		t.Fatal("edge belongs to an unrelated cell")
	}
	vertex := mapPoint{center.x + h/2, center.y + h*hexRadius/2}
	owner := hexCellFor(vertex, z)
	for i := 0; i < 30; i++ {
		if hexCellFor(vertex, z) != owner {
			t.Fatal("vertex owner not deterministic")
		}
	}
	rng := rand.New(rand.NewSource(1101))
	samples := []mapFragment{{a: center, b: center}, {a: mapPoint{.999, .5}, b: mapPoint{1.001, .5}}, {a: mapPoint{edge.x, edge.y - h}, b: mapPoint{edge.x, edge.y + h}}}
	for i := 0; i < 250; i++ {
		samples = append(samples, mapFragment{a: mapPoint{.2 + rng.Float64()*.6, .2 + rng.Float64()*.6}, b: mapPoint{.2 + rng.Float64()*.6, .2 + rng.Float64()*.6}})
	}
	for index, segment := range samples {
		last := 0.0
		pieces := 0
		segment.visitHexRanges(z, func(id mapCellID, lo, hi float64) {
			if !id.hex() || id.zoom() != z || math.Abs(lo-last) > 1e-10 || hi <= lo || hi > 1+1e-10 {
				t.Fatalf("segment %d gap/overlap: [%g,%g] after %g", index, lo, hi, last)
			}
			for _, fraction := range []float64{.1, .5, .9} {
				sample := interpolateMap(segment.a, segment.b, lo+(hi-lo)*fraction)
				if got := hexCellFor(sample, z); got != id {
					t.Fatalf("segment %d crossed cell without split: got %s expected %s", index, got.String(), id.String())
				}
			}
			pieces++
			last = hi
		})
		if pieces == 0 || math.Abs(last-1) > 1e-10 {
			t.Fatalf("segment %d failed to conserve duration: %g", index, last)
		}
	}
}

func TestIndependentHexAntimeridianGeometryAndID(t *testing.T) {
	id := hexID(8, 0, 100)
	rings := id.geometry()
	if len(rings) != 2 {
		t.Fatalf("expected two rings at antimeridian, got %d", len(rings))
	}
	for _, ring := range rings {
		if len(ring) < 3 || ring[0] == ring[len(ring)-1] {
			t.Fatal("rings must have at least 3 points and be unclosed")
		}
		for _, p := range ring {
			if p[0] < -180 || p[0] > 180 || p[1] < -90 || p[1] > 90 {
				t.Fatalf("invalid lon/lat %v", p)
			}
		}
	}
	parsed, err := parseCellID(id.String())
	if err != nil || parsed != id {
		t.Fatalf("hex ID round trip %s: %v", id.String(), err)
	}
}

func TestIndependentHexReturnAcrossBoundaryConservesTravel(t *testing.T) {
	const z = 12
	center := hexID(z, 2100, 1600).center()
	h := math.Ldexp(1, -z)
	other := mapPoint{center.x + h, center.y}
	if hexCellFor(center, z) == hexCellFor(other, z) {
		t.Fatal("fixture must visit two hexagons")
	}
	counts := map[mapCellID]float64{}
	for _, segment := range []mapFragment{{a: center, b: other}, {a: other, b: center}} {
		segment.visitHexRanges(z, func(id mapCellID, lo, hi float64) { counts[id] += (hi - lo) * 100000 })
	}
	var duration float64
	for _, v := range counts {
		duration += v
	}
	if len(counts) != 2 || math.Abs(duration-200000) > 1e-6 || math.Abs(counts[hexCellFor(center, z)]-100000) > 1e-6 {
		t.Fatalf("return must conserve two traversals: %+v", counts)
	}
}

// Synthetic observations in one hexagon, at two different longitudes.
func hexPositionArchive(t *testing.T, id string, start int64, seconds, down int, lat, lon float64) []byte {
	t.Helper()
	src := mapFixture(t, id, "synthetic", "22801", seconds, down, start)
	zr, err := zip.NewReader(bytes.NewReader(src), int64(len(src)))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, entry := range zr.File {
		r, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(entry.Name, "observations.csv") {
			rows, err := csv.NewReader(bytes.NewReader(body)).ReadAll()
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range rows[1:] {
				var v map[string]any
				if err := json.Unmarshal([]byte(row[4]), &v); err != nil {
					t.Fatal(err)
				}
				v["latitude"], v["longitude"] = lat, lon
				b, err := json.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				row[4] = string(b)
			}
			var b bytes.Buffer
			w := csv.NewWriter(&b)
			if err := w.WriteAll(rows); err != nil {
				t.Fatal(err)
			}
			body = b.Bytes()
		}
		dst, err := zw.Create(entry.Name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = dst.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestIndependentHexAPICompleteCellAndPrivacy(t *testing.T) {
	dir := t.TempDir()
	db, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, name := range []string{"alice", "bob"} {
		if err := createAccount(t.Context(), db, name, "synthetic-password"); err != nil {
			t.Fatal(err)
		}
	}
	var admin string
	if err := db.QueryRow("SELECT id FROM accounts WHERE username='alice'").Scan(&admin); err != nil {
		t.Fatal(err)
	}
	s := newService(db, config{communityAdminAccountID: admin}, dir, true)
	defer s.stopMapIndex()
	aa, alice := testLogin(t, s, "alice")
	bb, bob := testLogin(t, s, "bob")
	center := hexCellFor(mercator(46.8, 6.6), 12).center()
	latlonA := geographic(mapPoint{center.x - math.Ldexp(.2, -12), center.y})
	latlonB := geographic(mapPoint{center.x + math.Ldexp(.2, -12), center.y})
	start := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour).UnixMilli()
	fixtures := []struct {
		token, device, id string
		sec, down         int
		position          [2]float64
	}{
		{alice, testDeviceOne, "a1110000-0000-4000-8000-000000000001", 100, 40, latlonA},
		{alice, testDeviceTwo, "a1110000-0000-4000-8000-000000000002", 100, 20, latlonB},
		{alice, "", "a1110000-0000-4000-8000-000000000003", 30, 30, latlonA},
		{bob, testDeviceOne, "a1110000-0000-4000-8000-000000000004", 100, 10, latlonA},
	}
	for i, f := range fixtures {
		archive := hexPositionArchive(t, f.id, start+int64(i)*200000, f.sec, f.down, f.position[0], f.position[1])
		requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", f.token, archive, authDevice(f.device)), 201)
	}
	for _, id := range []string{aa.ID, bb.ID} {
		deadline := time.Now().Add(20 * time.Second)
		for {
			var n int
			if err := db.QueryRow(`SELECT count(*) FROM trips t LEFT JOIN map_projections p ON p.account_id=t.account_id AND p.uuid=t.uuid WHERE t.account_id=? AND p.uuid IS NULL`, id).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("index timeout")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	near := func(v *float64, w float64) bool { return v != nil && math.Abs(*v-w) < 1e-7 }
	bbox := func(p [2]float64) string {
		return fmt.Sprintf("%.7f,%.7f,%.7f,%.7f", p[1]-.001, p[0]-.001, p[1]+.001, p[0]+.001)
	}
	path := "/api/v1/map?grid=hex&adaptive=0&resolution=12&quality=1&bbox=" + bbox(latlonA)
	r := serviceRequest(s, "GET", path, "", alice, nil)
	requireStatus(t, r, 200)
	var partial struct {
		Grid  string
		Cells []struct {
			ID                   string
			ObservedMs, OutageMs int64
			Geometry             [][][2]float64
		}
	}
	if err := json.Unmarshal(r.Body.Bytes(), &partial); err != nil {
		t.Fatal(err)
	}
	if partial.Grid != "hex" || len(partial.Cells) != 1 || partial.Cells[0].ObservedMs != 230000 || !strings.HasPrefix(partial.Cells[0].ID, "h/") || len(partial.Cells[0].Geometry) == 0 {
		t.Fatalf("partial viewport %+v", partial)
	}
	for _, check := range []struct {
		query string
		want  int
	}{{"", 13}, {"&deviceId=" + testDeviceOne, 12}} {
		r := serviceRequest(s, "GET", strings.Replace(path, "adaptive=0", "adaptive=1", 1)+check.query, "", alice, nil)
		requireStatus(t, r, 200)
		var value struct{ Resolution int }
		if err := json.Unmarshal(r.Body.Bytes(), &value); err != nil {
			t.Fatal(err)
		}
		if value.Resolution != check.want {
			t.Fatalf("adaptive hex resolution=%d want %d", value.Resolution, check.want)
		}
	}
	id := partial.Cells[0].ID
	r = serviceRequest(s, "GET", "/api/v1/map/cell?quality=1&cell="+url.QueryEscape(id), "", alice, nil)
	requireStatus(t, r, 200)
	var detail struct {
		Grid string
		Cell struct {
			ID                   string
			ObservedMs, OutageMs int64
			Rate, MeanTripRate   *float64
			Quality              *struct{ Score *float64 }
			Geometry             [][][2]float64
		}
		Devices []struct{ ID string }
	}
	if err := json.Unmarshal(r.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Grid != "hex" || detail.Cell.ID != id || detail.Cell.ObservedMs != 230000 || detail.Cell.OutageMs != 90000 || !near(detail.Cell.Rate, .3) || !near(detail.Cell.MeanTripRate, .3) || detail.Cell.Quality == nil || detail.Cell.Quality.Score == nil || len(detail.Devices) != 3 {
		t.Fatalf("detail must cover whole hex %+v", detail)
	}
	// A fixed point has identical duration, rate and quality under both partitions.
	type fixedResult struct {
		Cells []struct {
			ObservedMs, OutageMs int64
			Rate                 *float64
			Quality              *struct{ Score *float64 }
		}
	}
	var fixed [2]fixedResult
	for i, grid := range []string{"square", "hex"} {
		query := fmt.Sprintf("/api/v1/map?grid=%s&adaptive=0&resolution=12&quality=1&bbox=%s&deviceId=%s", grid, bbox(latlonA), testDeviceOne)
		response := serviceRequest(s, "GET", query, "", alice, nil)
		requireStatus(t, response, 200)
		if err := json.Unmarshal(response.Body.Bytes(), &fixed[i]); err != nil {
			t.Fatal(err)
		}
		if len(fixed[i].Cells) != 1 || fixed[i].Cells[0].Quality == nil || fixed[i].Cells[0].Quality.Score == nil {
			t.Fatalf("fixed %s %+v", grid, fixed[i])
		}
	}
	if fixed[0].Cells[0].ObservedMs != fixed[1].Cells[0].ObservedMs || fixed[0].Cells[0].OutageMs != fixed[1].Cells[0].OutageMs || !near(fixed[1].Cells[0].Rate, *fixed[0].Cells[0].Rate) || !near(fixed[1].Cells[0].Quality.Score, *fixed[0].Cells[0].Quality.Score) {
		t.Fatalf("fixed-point score changed across grids: %+v", fixed)
	}
	unknown := serviceRequest(s, "GET", path+"&deviceId=unknown", "", alice, nil)
	requireStatus(t, unknown, 200)
	var unknownData struct {
		Cells []struct {
			ObservedMs int64
			Rate       *float64
			Quality    *struct{ Score *float64 }
		}
	}
	if err := json.Unmarshal(unknown.Body.Bytes(), &unknownData); err != nil {
		t.Fatal(err)
	}
	if len(unknownData.Cells) != 1 || unknownData.Cells[0].ObservedMs != 30000 || unknownData.Cells[0].Rate != nil || unknownData.Cells[0].Quality == nil || unknownData.Cells[0].Quality.Score != nil {
		t.Fatalf("unassigned hex cannot create rate/quality: %+v", unknownData)
	}
	compare := fmt.Sprintf("/api/v1/compare/map?grid=hex&adaptive=0&resolution=12&bbox=%s&deviceId=%s&mode=personal&referenceDeviceId=%s", bbox(latlonA), testDeviceOne, testDeviceTwo)
	r = serviceRequest(s, "GET", compare, "", alice, nil)
	requireStatus(t, r, 200)
	var cv struct {
		Grid  string
		Cells []struct {
			ID       string
			Geometry [][][2]float64
		}
	}
	if err := json.Unmarshal(r.Body.Bytes(), &cv); err != nil {
		t.Fatal(err)
	}
	if cv.Grid != "hex" || len(cv.Cells) != 1 || cv.Cells[0].ID != id || len(cv.Cells[0].Geometry) == 0 {
		t.Fatalf("comparison geometry mismatch %+v", cv)
	}
	for _, token := range []string{alice, bob} {
		requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"enabled":true}`), browserSession(token)), 200)
	}
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/thresholds", "application/json", "", []byte(`{"unfiltered":2,"operator":2,"period":2,"operatorPeriod":2}`), browserSession(alice)), 200)
	shared := "/api/v1/community/map?grid=hex&adaptive=0&resolution=12&bbox=" + bbox(latlonA)
	r = serviceRequest(s, "GET", shared, "", alice, nil)
	requireStatus(t, r, 200)
	for _, secret := range []string{aa.ID, bb.ID, fixtures[0].id, testDeviceOne} {
		if strings.Contains(r.Body.String(), secret) {
			t.Fatal("individual community data leaked")
		}
	}
	var community struct {
		Grid  string
		Cells []struct {
			ID       string
			Geometry [][][2]float64
			Accounts int
		}
	}
	if err := json.Unmarshal(r.Body.Bytes(), &community); err != nil {
		t.Fatal(err)
	}
	if community.Grid != "hex" || len(community.Cells) != 1 || community.Cells[0].ID != id || community.Cells[0].Accounts != 2 || len(community.Cells[0].Geometry) == 0 {
		t.Fatalf("community same geometry %+v", community)
	}
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"enabled":false}`), browserSession(bob)), 200)
	r = serviceRequest(s, "GET", shared, "", alice, nil)
	requireStatus(t, r, 200)
	if err := json.Unmarshal(r.Body.Bytes(), &community); err != nil {
		t.Fatal(err)
	}
	if len(community.Cells) != 0 {
		t.Fatal("hex below account threshold leaked")
	}
}
