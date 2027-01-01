package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"testing"
	"time"
)

// This opt-in scenario groups more than 2^18 observations in a single cell.
// Each of the three phones should still get its own vote on both grids.
func TestWholeCommunityDenseCell(t *testing.T) {
	if os.Getenv("NM_RUN_MAP_WORKLOAD") != "1" {
		t.Skip("set NM_RUN_MAP_WORKLOAD=1 for the isolated performance measurement")
	}
	dir := t.TempDir()
	db, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = createAccount(t.Context(), db, "tester", "synthetic-password"); err != nil {
		t.Fatal(err)
	}
	s := newService(db, config{}, dir, true)
	defer s.stopMapIndex()
	viewer, token := testLogin(t, s, "tester")
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	exec := func(stmt string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(stmt, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO accounts(id,username,salt,password) VALUES('a','ppa',X'01',X'01'),('b','ppb',X'01',X'01')")
	exec("UPDATE community_thresholds SET unfiltered=3,operator=3,period=3,operator_period=3")
	start := time.Now().Add(-10 * 24 * time.Hour).UnixMilli()
	const (
		tripsPerPhone  = 10
		secondsPerTrip = 11000
		pieces         = secondsPerTrip * tripsPerPhone
	)
	// Reuse phone IDs and trip numbers across accounts. One phone stays offline,
	// another drops for 30 seconds every 550 seconds, the third stays online.
	for i, account := range []string{viewer.ID, "a", "b"} {
		exec("INSERT INTO community_consent(account_id) VALUES(?)", account)
		for j := 0; j < tripsPerPhone; j++ {
			uuid := fmt.Sprintf("many-%d", j)
			tm := start + (secondsPerTrip+1000)*1000*int64(j)
			exec("INSERT INTO trips(account_id,uuid,digest,started_ms,summary,detail) VALUES(?,?,X'01',?,X'7b7d',X'7b7d')", account, uuid, tm)
			exec("INSERT INTO map_projections(account_id,uuid) VALUES(?,?)", account, uuid)
			exec("INSERT INTO map_quality_index(account_id,uuid) VALUES(?,?)", account, uuid)
			exec(`WITH RECURSIVE seq(v) AS (
                VALUES(0) UNION ALL SELECT v+1 FROM seq WHERE v+1 < ?
            )
            INSERT INTO map_segments(account_id,uuid,device_id,device_label,operator_id,operator_label,
                start_ms,end_ms,x0,y0,x1,y1,outage)
            SELECT ?,?,'1','test','22801','test',?+v*1000,?+v*1000+1000,0.535,0.349,0.535,0.349,
                CASE ? WHEN 0 THEN 1 WHEN 1 THEN v%550<30 ELSE 0 END FROM seq`,
				secondsPerTrip, account, uuid, tm, tm, i)
			if i == 0 {
				exec("INSERT INTO map_quality_episodes(account_id,uuid,start_ms,end_ms) VALUES(?,?,?,?)", account, uuid, tm, tm+secondsPerTrip*1000)
			}
			if i == 1 {
				for k := int64(0); k < secondsPerTrip/550; k++ {
					exec("INSERT INTO map_quality_episodes(account_id,uuid,start_ms,end_ms) VALUES(?,?,?,?)", account, uuid, tm+k*550000, tm+k*550000+30000)
				}
			}
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	// The mixed phone has 520 s online per 550 s. At one outage per
	// 550 s, its stability is 100 / (1 + (3600 / 550) / 6).
	const expected = (0.0 + (520.0/550)*(100/(1+600.0/550)) + 100) / 3
	const rate = (1.0 + 30.0/550 + 0.0) / 3
	for _, grid := range []string{"square", "hex"} {
		for pass := range 2 {
			t0 := time.Now()
			path := fmt.Sprintf("/api/v1/community/map?resolution=12&quality=1&grid=%s&operator=22801&bbox=12.58,47.64,12.62,47.69", grid)
			r := serviceRequest(s, "GET", path, "", token, nil)
			requireStatus(t, r, 200)
			var result struct {
				Cells []struct {
					Accounts, Trips, ObservedMs, OutageMs int
					Rate, MeanTripRate                    float64
					Quality                               *struct {
						Score                                float64
						Partial, AvailabilityOnly, Estimated bool
					}
				}
			}
			if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if len(result.Cells) != 1 {
				t.Fatalf("%s got %d cells", path, len(result.Cells))
			}
			c := result.Cells[0]
			if c.Accounts != 3 || c.Trips != 3*tripsPerPhone || c.ObservedMs != 3000*pieces || c.OutageMs != 116000000 ||
				math.Abs(c.Rate-rate) > 1e-9 || math.Abs(c.MeanTripRate-rate) > 1e-9 {
				t.Fatalf("unexpected counts or rates: %+v", c)
			}
			if c.Quality == nil || c.Quality.AvailabilityOnly || c.Quality.Estimated || math.Abs(c.Quality.Score-expected) > 1e-9 || !c.Quality.Partial {
				t.Fatalf("result %+v quality %+v expected %.10f", c, c.Quality, expected)
			}
			t.Logf("grid=%s pass=%d segments=%d score %.8f ms %.3f", grid, pass+1, 3*pieces, c.Quality.Score, float64(time.Since(t0).Microseconds())/1000)
		}
	}
}
