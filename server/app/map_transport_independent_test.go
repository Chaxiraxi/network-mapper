package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestIndependentStaleSharedTilePublicationReturnsConflict(t *testing.T) {
	s := &service{communityGeneration: 2}
	req := httptest.NewRequest("GET", "/api/v1/community/map?transport=tiles", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	req = req.WithContext(context.WithValue(req.Context(), communityGenerationKey{}, uint64(1)))
	out := httptest.NewRecorder()
	s.publishSharedMap(out, req, compressedMapResponse(`{"tiles":[{"cells":[{"private":"synthetic-stale-marker"}]}]}`))
	if out.Code != http.StatusConflict || bytes.Contains(out.Body.Bytes(), []byte("synthetic-stale-marker")) {
		t.Fatalf("stale shared publication status=%d leaked=%v", out.Code, bytes.Contains(out.Body.Bytes(), []byte("synthetic-stale-marker")))
	}
}

func transportEquivalent(a, b any) bool {
	switch x := a.(type) {
	case float64:
		y, ok := b.(float64)
		return ok && math.Abs(x-y) < 1e-10
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			if !transportEquivalent(v, y[k]) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !transportEquivalent(x[i], y[i]) {
				return false
			}
		}
		return true
	default:
		return a == b
	}
}

func TestIndependentTileOwnershipUsesCanonicalCenter(t *testing.T) {
	for _, z := range []int{3, 8, 12, 19} {
		n := 1 << z
		for _, xy := range [][2]int{{0, 0}, {n - 1, 0}, {0, n - 1}, {n - 1, n - 1}, {n / 2, n / 2}, {n / 3, n / 4}} {
			for _, hex := range []bool{false, true} {
				cell := mapCellID{z, xy[0], xy[1]}
				cx := (float64(xy[0]) + .5) / float64(n)
				cy := (float64(xy[1]) + .5) / float64(n)
				if hex {
					cell = hexID(z, xy[0], xy[1])
					cx = (float64(xy[0]) + float64(xy[1]&1)*.5) / float64(n)
					cy = float64(xy[1]) * math.Sqrt(3) / (2 * float64(n))
				}
				for _, tileZoom := range []int{0, z / 2, z - 1} {
					count := 1 << tileZoom
					wantX := int(math.Floor((cx - math.Floor(cx)) * float64(count)))
					wantY := int(math.Floor(cy * float64(count)))
					if wantY < 0 {
						wantY = 0
					}
					if wantY >= count {
						wantY = count - 1
					}
					if got := mapCellOwner(cell, tileZoom); got != (mapCellID{tileZoom, wantX, wantY}) {
						t.Fatalf("owner of %s at %d: %+v, want (%d,%d)", cell.String(), tileZoom, got, wantX, wantY)
					}
				}
			}
		}
	}
}

// A fresh client and two independent accounts exercise the wire contract, not
// the transport implementation. All positions and trips are synthetic.
func TestIndependentMapTileTransport(t *testing.T) {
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
	started := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour).UnixMilli()
	for i := 0; i < 16; i++ {
		token, device := alice, testDeviceOne
		if i%2 == 1 {
			token, device = bob, testDeviceTwo
		}
		id := fmt.Sprintf("a1140000-0000-4000-8000-%012d", i+1)
		data := hexPositionArchive(t, id, started+int64(i)*200000, 60, i%20, 46.80, 6.50+float64(i)*.01)
		requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", token, data, authDevice(device)), 201)
	}
	for _, account := range []string{aa.ID, bb.ID} {
		deadline := time.Now().Add(30 * time.Second)
		for {
			var n int
			if err := db.QueryRow(`SELECT count(*) FROM trips t LEFT JOIN map_projections p ON p.account_id=t.account_id AND p.uuid=t.uuid WHERE t.account_id=? AND p.uuid IS NULL`, account).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("synthetic indexing timeout")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	for _, token := range []string{alice, bob} {
		requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"enabled":true}`), browserSession(token)), 200)
	}
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/thresholds", "application/json", "", []byte(`{"unfiltered":1,"operator":1,"period":1,"operatorPeriod":1}`), browserSession(alice)), 200)

	type tile struct {
		ID    string          `json:"id"`
		Key   string          `json:"key"`
		Cells json.RawMessage `json:"cells"`
	}
	type response struct {
		TransportVersion int    `json:"transportVersion"`
		Grid             string `json:"grid"`
		Resolution       int    `json:"resolution"`
		Tiles            []tile `json:"tiles"`
	}
	keyPattern := regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	decode := func(r *response, body []byte) {
		t.Helper()
		if err := json.Unmarshal(body, r); err != nil {
			t.Fatal(err)
		}
	}
	for _, mode := range []struct{ name, endpoint, extra string }{
		{"personal", "/api/v1/map", "&paths=1"},
		{"community", "/api/v1/community/map", ""},
		{"comparison", "/api/v1/compare/map", "&deviceId=" + testDeviceOne + "&mode=community"},
	} {
		t.Run(mode.name, func(t *testing.T) {
			base := mode.endpoint + "?resolution=12&grid=hex&adaptive=0&bbox=6.48,46.78,6.68,46.82" + mode.extra
			requireStatus(t, serviceRequest(s, "GET", base+"&transport=tiles", "", "", nil), 401)
			first := serviceRequest(s, "GET", base+"&transport=tiles", "", alice, nil)
			requireStatus(t, first, 200)
			var got response
			decode(&got, first.Body.Bytes())
			if got.TransportVersion != 1 || got.Grid != "hex" || len(got.Tiles) == 0 {
				t.Fatalf("missing transport tiles: %+v", got)
			}
			legacy := serviceRequest(s, "GET", base, "", alice, nil)
			requireStatus(t, legacy, 200)
			var old struct {
				Cells []map[string]any `json:"cells"`
			}
			if err := json.Unmarshal(legacy.Body.Bytes(), &old); err != nil {
				t.Fatal(err)
			}
			assembled := map[string]map[string]any{}
			for _, item := range got.Tiles {
				var cells []map[string]any
				if err := json.Unmarshal(item.Cells, &cells); err != nil {
					t.Fatal(err)
				}
				for _, cell := range cells {
					id, ok := cell["id"].(string)
					if !ok || assembled[id] != nil {
						t.Fatal("missing or duplicated cell ID")
					}
					assembled[id] = cell
				}
			}
			for _, cell := range old.Cells {
				id, _ := cell["id"].(string)
				a, _ := json.Marshal(cell)
				b, _ := json.Marshal(assembled[id])
				if !transportEquivalent(cell, assembled[id]) {
					t.Fatalf("cell %s differs from legacy API: legacy=%s tile=%s", id, a, b)
				}
			}
			known := ""
			seen := map[string]bool{}
			for _, tile := range got.Tiles {
				if seen[tile.ID] || !keyPattern.MatchString(tile.Key) || len(tile.Cells) == 0 {
					t.Fatalf("invalid tile %+v", tile)
				}
				seen[tile.ID] = true
				known += "&known=" + url.QueryEscape(tile.ID+"."+tile.Key)
			}
			revalidated := serviceRequest(s, "GET", base+"&transport=tiles"+known, "", alice, nil)
			requireStatus(t, revalidated, 200)
			var fresh response
			decode(&fresh, revalidated.Body.Bytes())
			if len(fresh.Tiles) != len(got.Tiles) {
				t.Fatal("revalidation must retain authoritative tile list")
			}
			for _, tile := range fresh.Tiles {
				if len(tile.Cells) != 0 {
					t.Fatalf("unchanged tile resent: %s", tile.ID)
				}
			}
			// Keys must not cross account or filter scopes, even if a tile ID
			// appears in both views. The other account has its own fixtures.
			if mode.name != "comparison" {
				foreign := serviceRequest(s, "GET", base+"&transport=tiles"+known, "", bob, nil)
				requireStatus(t, foreign, 200)
				var other response
				decode(&other, foreign.Body.Bytes())
				for _, item := range other.Tiles {
					if len(item.Cells) == 0 {
						t.Fatalf("account-scoped key reused for %s", item.ID)
					}
				}
			}
			filtered := serviceRequest(s, "GET", base+"&operator=22801&transport=tiles"+known, "", alice, nil)
			requireStatus(t, filtered, 200)
			var different response
			decode(&different, filtered.Body.Bytes())
			for _, item := range different.Tiles {
				if len(item.Cells) == 0 {
					t.Fatalf("filter-scoped key reused for %s", item.ID)
				}
			}
			empty := serviceRequest(s, "GET", base+"&operator=99999&transport=tiles"+known, "", alice, nil)
			requireStatus(t, empty, 200)
			var noData response
			decode(&noData, empty.Body.Bytes())
			if len(noData.Tiles) != 0 {
				t.Fatal("empty filtered viewport retained tiles")
			}
			requireStatus(t, serviceRequest(s, "GET", base+"&transport=tiles&known=broken", "", alice, nil), 400)
			stale := got.Tiles[0].ID + "." + strings.Repeat("A", 43)
			changed := serviceRequest(s, "GET", base+"&transport=tiles&known="+url.QueryEscape(stale), "", alice, nil)
			requireStatus(t, changed, 200)
			var changedResponse response
			decode(&changedResponse, changed.Body.Bytes())
			for _, tile := range changedResponse.Tiles {
				if tile.ID == got.Tiles[0].ID && len(tile.Cells) == 0 {
					t.Fatal("stale key omitted data")
				}
			}
			tooMany := strings.Repeat("&known="+url.QueryEscape(stale), 65)
			requireStatus(t, serviceRequest(s, "GET", base+"&transport=tiles"+tooMany, "", alice, nil), 400)
			compressed := serviceRequest(s, "GET", base+"&transport=tiles", "", alice, nil, func(r *http.Request) { r.Header.Set("Accept-Encoding", "gzip") })
			requireStatus(t, compressed, 200)
			if compressed.Header().Get("Content-Encoding") != "gzip" {
				t.Fatal("expected actual gzip response")
			}
			reader, err := gzip.NewReader(bytes.NewReader(compressed.Body.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(reader)
			if err != nil {
				t.Fatal(err)
			}
			reader.Close()
			var uncompressed response
			decode(&uncompressed, body)
			if len(uncompressed.Tiles) != len(got.Tiles) {
				t.Fatal("compressed transport differs")
			}
		})
	}
}
