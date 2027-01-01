//go:build linux

package main

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// This workload starts with an empty temporary SQLite store. It never accepts
// an existing data path, a network address or a real credential.
const workloadTrips = 25
const workloadSeconds = 4800

func mapWorkloadTrip(t *testing.T, i int, utc int64) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	entry, err := z.Create("session-1/metadata.json")
	if err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprintf("55550000-0000-4000-affe-%012x", i+1)
	if err := json.NewEncoder(entry).Encode(map[string]any{
		"formatVersion": 1, "uuid": id, "id": 1, "status": "completed",
		"startedUtcMs": utc, "endedUtcMs": utc + 1000*workloadSeconds,
		"profile": map[string]string{"device": "Map fixture"},
	}); err != nil {
		t.Fatal(err)
	}
	data, err := z.Create("session-1/observations.csv")
	if err != nil {
		t.Fatal(err)
	}
	w := csv.NewWriter(data)
	if err := w.Write([]string{"id", "utcMs", "elapsedNanos", "kind", "json"}); err != nil {
		t.Fatal(err)
	}
	for j := 0; j <= workloadSeconds; j++ {
		state := "online"
		if (j+17*i)%600 < 120 {
			state = "outage"
		}
		u := float64(j) / workloadSeconds
		lon := 6.0 + 0.4*u
		lat := 46.8 + 0.012*math.Sin(8*math.Pi*u) + float64(i%4)*0.0001
		payload := fmt.Sprintf("{\"latitude\":%.7f,\"longitude\":%.7f,\"accuracy\":5,\"operator\":\"22801\",\"status\":\"%s\"}", lat, lon, state)
		if err := w.Write([]string{strconv.Itoa(j + 1), strconv.FormatInt(utc+int64(j)*1000, 10), strconv.FormatInt(int64(j)*1_000_000_000, 10), "sample", payload}); err != nil {
			t.Fatal(err)
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func mapWorkloadResources(t *testing.T) (float64, int64) {
	t.Helper()
	var cpu syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &cpu); err != nil {
		t.Fatal(err)
	}
	return float64(cpu.Utime.Nano()+cpu.Stime.Nano()) / 1e6, cpu.Maxrss
}

// Run separately from functional tests. The repeatable request sequence
// distinguishes first display from the median of three subsequent reads.
func TestMapLongHistoryWorkload(t *testing.T) {
	if os.Getenv("NM_RUN_MAP_WORKLOAD") != "1" {
		t.Skip("set NM_RUN_MAP_WORKLOAD=1 for the isolated performance measurement")
	}
	dir := t.TempDir()
	db, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := newService(db, config{}, dir, true)
	defer s.stopMapIndex()
	tokens := make([]string, 2)
	for i, user := range []string{"viewer", "peer"} {
		if err := createAccount(t.Context(), db, user, "synthetic-password"); err != nil {
			t.Fatal(err)
		}
		_, tokens[i] = testLogin(t, s, user)
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	for i := 0; i <= workloadTrips; i++ {
		who := 0
		if i == workloadTrips {
			who = 1
		}
		start := today.AddDate(0, 0, -1-i).Add(8 * time.Hour).UnixMilli()
		data := mapWorkloadTrip(t, i, start)
		requireStatus(t, serviceRequest(s, "POST", "/api/v1/trips", "application/zip", tokens[who], data, authDevice(testDeviceOne)), http.StatusCreated)
	}
	for _, token := range tokens {
		requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte("{\"enabled\":true}"), browserSession(token)), 200)
	}
	if err := s.resumeMapIndexes(t.Context()); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Minute)
	for {
		var ready int
		if err := db.QueryRow("SELECT COUNT(*) FROM map_projections p JOIN map_quality_index q USING (account_id,uuid) JOIN map_diagnostic_index d USING (account_id,uuid) WHERE p.failed=0 AND q.failed=0 AND d.failed=0").Scan(&ready); err != nil {
			t.Fatal(err)
		}
		if ready == workloadTrips+1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("indexed %d of %d", ready, workloadTrips+1)
		}
		time.Sleep(150 * time.Millisecond)
	}
	var intervals int
	if err := db.QueryRow("SELECT COUNT(*) FROM map_segments").Scan(&intervals); err != nil {
		t.Fatal(err)
	}
	if intervals != (workloadTrips+1)*workloadSeconds {
		t.Fatalf("intervals %d", intervals)
	}
	t.Logf("viewer trips=%d intervals=%d, peer trips=1 intervals=%d, GOMAXPROCS=%d", workloadTrips, workloadTrips*workloadSeconds, workloadSeconds, runtime.GOMAXPROCS(0))
	const view = "resolution=17&bbox=6.18,46.79,6.22,46.81"
	const hex = "&grid=hex&adaptive=1"
	communityQualityWorkload := os.Getenv("NM_MAP_COMMUNITY_QUALITY") == "1"
	emptyProofWorkload := os.Getenv("NM_MAP_EMPTY_PROOF") == "1"
	if communityQualityWorkload {
		// Seed projected samples only in this temporary synthetic database.
		// Include genuine zeroes and both accounts, with one sample per
		// direction in roughly every thirtieth connected segment.
		_, err := db.Exec(`INSERT INTO map_quality_samples
			(account_id,uuid,device_id,operator_id,start_ms,end_ms,min_x,min_y,max_x,max_y,kind,value)
			SELECT m.account_id,m.uuid,m.device_id,m.operator_id,m.start_ms,m.end_ms,
			       min(m.x0,m.x1),min(m.y0,m.y1),max(m.x0,m.x1),max(m.y0,m.y1),
			       k.kind,CASE WHEN m.id%7=0 THEN 0 ELSE k.value END
			FROM map_segments m CROSS JOIN (
				SELECT ? kind,50.0 value UNION ALL SELECT ?,10.0 UNION ALL SELECT ?,30.0
			) k WHERE m.outage=0 AND m.id%30=0`, qualityDownload, qualityUpload, qualityLatency)
		if err != nil {
			t.Fatal(err)
		}
	}
	transport := os.Getenv("NM_MAP_TRANSPORT")
	if transport != "" && transport != "tiles" && transport != "browser" {
		t.Fatal("NM_MAP_TRANSPORT must be empty, tiles or browser")
	}
	tiles := transport != ""
	type cellResult struct {
		ObservedMs, OutageMs int64
		Quality              *communityQuality
	}
	t.Logf("tile transport=%v, browser computation requested=%v", tiles, transport == "browser")
	scenarios := []struct{ label, endpoint string }{
		{"overview", "/api/v1/map?resolution=12"},
		{"zoom", "/api/v1/map?" + view},
		{"paths", "/api/v1/map?" + view + "&paths=1"},
		{"quality", "/api/v1/map?" + view + "&quality=1"},
		{"shared", "/api/v1/community/map?" + view},
		{"comparison", "/api/v1/compare/map?mode=community&deviceId=" + testDeviceOne + "&" + view},
		{"overview_hex", "/api/v1/map?resolution=12" + hex},
		{"zoom_hex", "/api/v1/map?" + view + hex},
		{"quality_hex", "/api/v1/map?" + view + "&quality=1" + hex},
		{"shared_hex", "/api/v1/community/map?" + view + hex},
		{"comparison_hex", "/api/v1/compare/map?mode=community&deviceId=" + testDeviceOne + "&" + view + hex},
	}
	if communityQualityWorkload {
		const full = "resolution=12&bbox=5.98,46.76,6.44,46.84"
		scenarios = []struct{ label, endpoint string }{
			{"shared", "/api/v1/community/map?" + full},
			{"shared_quality", "/api/v1/community/map?" + full + "&quality=1"},
			{"shared_hex", "/api/v1/community/map?" + full + hex},
			{"shared_quality_hex", "/api/v1/community/map?" + full + hex + "&quality=1"},
			{"shared_quality_dense", "/api/v1/community/map?resolution=0&bbox=-180,-85,180,85&quality=1"},
		}
	}
	if emptyProofWorkload {
		if !tiles || communityQualityWorkload {
			t.Fatal("empty proof measurement needs NM_MAP_TRANSPORT=tiles without the community quality workload")
		}
		scenarios = []struct{ label, endpoint string }{
			{"pan_square", "/api/v1/map?" + view + "&paths=1"},
			{"proof_square", "/api/v1/map?" + view + "&paths=1&emptyProof=1"},
			{"pan_hex", "/api/v1/map?" + view + hex + "&paths=1"},
			{"proof_hex", "/api/v1/map?" + view + hex + "&paths=1&emptyProof=1"},
		}
	}
	for _, scenario := range scenarios {
		t.Run(scenario.label, func(t *testing.T) {
			endpoint := scenario.endpoint
			compute := transport == "browser" && !communityQualityWorkload && scenario.label != "shared" && scenario.label != "shared_hex"
			if compute {
				endpoint += "&compute=client"
			}
			if tiles {
				endpoint += "&transport=tiles"
				if scenario.label == "overview" || scenario.label == "overview_hex" {
					endpoint += "&includeExtent=1"
				}
			}
			var wall, cpu, alloc []float64
			gzipResponse := false
			n, bytesWire, bytesJSON, proofs, peak := 0, 0, 0, 0, int64(0)
			for run := 0; run < 4; run++ {
				var pre, post runtime.MemStats
				runtime.ReadMemStats(&pre)
				c0, _ := mapWorkloadResources(t)
				before := time.Now()
				response := serviceRequest(s, "GET", endpoint, "", tokens[0], nil, func(req *http.Request) { req.Header.Set("Accept-Encoding", "gzip") })
				dt := float64(time.Since(before)) / 1e6
				c1, rss := mapWorkloadResources(t)
				runtime.ReadMemStats(&post)
				requireStatus(t, response, http.StatusOK)
				gzipResponse = response.Header().Get("Content-Encoding") == "gzip"
				bytesWire = response.Body.Len()
				raw := response.Body.Bytes()
				if gzipResponse {
					zr, err := gzip.NewReader(response.Body)
					if err != nil {
						t.Fatal(err)
					}
					raw, err = io.ReadAll(zr)
					if err != nil {
						t.Fatal(err)
					}
					if err := zr.Close(); err != nil {
						t.Fatal(err)
					}
				}
				bytesJSON = len(raw)
				var result struct {
					Cells            []cellResult
					TransportVersion int
					Compute          string
					Tiles            []struct{ Cells []cellResult }
					Summary          struct{ ComparableMs int64 }
					Indexing         bool
					IndexFailures    int
					EmptyCoverage    [][4]float64
				}
				if err := json.Unmarshal(raw, &result); err != nil {
					t.Fatal(err)
				}
				if compute {
					expected := "client"
					if scenario.label == "overview" || scenario.label == "overview_hex" {
						expected = "server"
					}
					if result.Compute != expected {
						t.Fatalf("expected compute=%s, got %q", expected, result.Compute)
					}
				}
				if tiles {
					if result.TransportVersion != 1 || len(result.Cells) != 0 || len(result.Tiles) == 0 {
						t.Fatal("expected a fresh tile batch")
					}
					for _, tile := range result.Tiles {
						if len(tile.Cells) == 0 {
							t.Fatal("missing fresh fragment")
						}
						result.Cells = append(result.Cells, tile.Cells...)
					}
				}
				n = len(result.Cells)
				proofs = len(result.EmptyCoverage)
				if scenario.label == "proof_square" || scenario.label == "proof_hex" {
					if proofs < 1 || proofs > 16 {
						t.Fatalf("unexpected empty coverage size %d", proofs)
					}
				}
				if communityQualityWorkload && scenario.label != "shared" && scenario.label != "shared_hex" {
					for _, cell := range result.Cells {
						if cell.Quality == nil || cell.Quality.Score < 0 || cell.Quality.Score > 100 {
							t.Fatal("missing or invalid public quality score")
						}
					}
				}
				if n == 0 || result.Indexing || result.IndexFailures != 0 {
					t.Fatalf("incomplete response, cells=%d", n)
				}
				if (scenario.label == "comparison" || scenario.label == "comparison_hex") && result.Summary.ComparableMs == 0 {
					t.Fatal("missing comparable segments")
				}
				if scenario.label == "overview" || scenario.label == "overview_hex" {
					var observed, outage int64
					for _, cell := range result.Cells {
						observed += cell.ObservedMs
						outage += cell.OutageMs
					}
					if math.Abs(float64(observed-workloadTrips*workloadSeconds*1000)) > float64(n) || math.Abs(float64(outage-workloadTrips*workloadSeconds*200)) > float64(n) {
						t.Fatalf("unexpected totals %d/%d", outage, observed)
					}
				}
				peak = max(peak, rss)
				if run == 0 {
					t.Logf("first_ms=%.2f first_cpu_ms=%.2f", dt, c1-c0)
				} else {
					wall = append(wall, dt)
					cpu = append(cpu, c1-c0)
					alloc = append(alloc, float64(post.TotalAlloc-pre.TotalAlloc)/1048576)
				}
			}
			sort.Float64s(wall)
			sort.Float64s(cpu)
			sort.Float64s(alloc)
			t.Logf("median_ms=%.2f cpu_ms=%.2f allocated_MiB=%.2f process_peak_KiB=%d cells=%d gzip=%v body_B=%d json_B=%d empty_rectangles=%d", wall[1], cpu[1], alloc[1], peak, n, gzipResponse, bytesWire, bytesJSON, proofs)
		})
	}
}
