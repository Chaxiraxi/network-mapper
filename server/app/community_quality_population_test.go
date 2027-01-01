package main

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"strconv"
	"testing"
	"time"
)

// A separate model for the public score. The synthetic journeys occupy disjoint
// cells, so the comparison isolates account gates and nonlinear device weighting.
// Reusing device IDs and trip UUIDs across accounts catches unintended joins.
func TestCommunityQualityPopulationModel(t *testing.T) {
	dir := t.TempDir()
	db, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = createAccount(t.Context(), db, "viewer", "synthetic-password"); err != nil {
		t.Fatal(err)
	}
	s := newService(db, config{}, dir, true)
	defer s.stopMapIndex()
	viewer, token := testLogin(t, s, "viewer")
	const n = 64
	type phone struct {
		owner        int
		length, loss int64
		channels     [3]float64
	}
	groups := make(map[string][]phone)
	today := time.Now().UTC().Truncate(24 * time.Hour).UnixMilli()
	rng := rand.New(rand.NewSource(20270102))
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
	const private = 6
	for account := 0; account <= private; account++ {
		uid := viewer.ID
		if account > 0 {
			uid = fmt.Sprintf("private-%02d", account)
			exec("INSERT INTO accounts(id,username,salt,password) VALUES(?,?,X'01',X'01')", uid, uid)
		}
		if account != private {
			exec("INSERT INTO community_consent(account_id) VALUES(?)", uid)
		}
		for zone := 0; zone < n; zone++ {
			if account != private && account > zone%6 {
				continue
			}
			col, row := 122+3*(zone%8), 119+3*(zone/8)
			id := fmt.Sprintf("8/%d/%d", col, row)
			x, y := (float64(col)+.4)/256, (float64(row)+.4)/256
			for d, count := 0, 1+rng.Intn(3); d < count; d++ {
				device := strconv.Itoa(d + 1)
				uuid := fmt.Sprintf("fixture-%03d-%d", zone, d)
				start := today - 86400000 + int64(zone)*300000
				duration := int64(10+rng.Intn(170)) * 1000
				lost := int64(rng.Intn(int(duration/1000)+1)) * 1000
				if zone == 0 {
					lost = duration
				}
				p := phone{owner: account, length: duration, loss: lost, channels: [3]float64{-1, -1, -1}}
				exec("INSERT INTO trips(account_id,uuid,digest,started_ms,summary,detail) VALUES(?,?,X'01',?,X'7b7d',X'7b7d')", uid, uuid, start)
				exec("INSERT INTO map_projections(account_id,uuid) VALUES(?,?)", uid, uuid)
				exec("INSERT INTO map_quality_index(account_id,uuid) VALUES(?,?)", uid, uuid)
				segment := func(lo, hi int64, outage int) {
					exec("INSERT INTO map_segments(account_id,uuid,device_id,device_label,operator_id,operator_label,start_ms,end_ms,x0,y0,x1,y1,outage) VALUES(?,?,?,'synthetic','22801','carrier',?,?,?,?,?,?,?)", uid, uuid, device, lo, hi, x, y, x, y, outage)
				}
				if lost > 0 {
					segment(start, start+lost, 1)
					exec("INSERT INTO map_quality_episodes(account_id,uuid,start_ms,end_ms) VALUES(?,?,?,?)", uid, uuid, start, start+lost)
				}
				if lost < duration {
					segment(start+lost, start+duration, 0)
					for i, kind := range []string{"download", "upload", "latency"} {
						if rng.Intn(5) < (i + 1) {
							continue
						}
						value := rng.Float64() * []float64{78, 13, 360}[i]
						p.channels[i] = value
						exec("INSERT INTO map_quality_samples(account_id,uuid,device_id,operator_id,start_ms,end_ms,min_x,min_y,max_x,max_y,kind,value) VALUES(?,?,?,'22801',?,?,?,?,?,?,?,?)", uid, uuid, device, start+lost, start+lost+1000, x, y, x, y, kind, value)
					}
				}
				if account != private {
					groups[id] = append(groups[id], p)
				}
			}
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	deviceCount := 0
	for _, phones := range groups {
		deviceCount += len(phones)
	}
	checks := 0
	for minimum := 1; minimum <= 6; minimum++ {
		if _, err := db.Exec("UPDATE community_thresholds SET unfiltered=?,operator=?,period=?,operator_period=?", minimum, minimum, minimum, minimum); err != nil {
			t.Fatal(err)
		}
		r := serviceRequest(s, "GET", "/api/v1/community/map?quality=1&grid=square&resolution=8&bbox=-12,-22,26,16&operator=22801", "", token, nil)
		requireStatus(t, r, 200)
		var result struct {
			Resolution int
			Cells      []struct {
				ID       string
				Accounts int
				Rate     *float64
				Quality  *struct{ Score *float64 }
			}
		}
		if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.Resolution != 8 {
			t.Fatalf("resolution %d", result.Resolution)
		}
		seen := make(map[string]bool)
		for _, cell := range result.Cells {
			phones := groups[cell.ID]
			if len(phones) == 0 || seen[cell.ID] {
				t.Fatal("unexpected or duplicate cell", cell.ID)
			}
			seen[cell.ID] = true
			checks++
			owners := [5]map[int]bool{{}, {}, {}, {}, {}}
			for _, p := range phones {
				owners[4][p.owner] = true
				if p.length >= 60000 {
					owners[3][p.owner] = true
				}
				for i, v := range p.channels {
					if v >= 0 {
						owners[i][p.owner] = true
					}
				}
			}
			if cell.Accounts != len(owners[4]) || cell.Accounts < minimum {
				t.Fatal("invalid account set", cell.ID)
			}
			var sum, rate float64
			for _, p := range phones {
				var weighted, weight, speed, speeds float64
				for i, v := range p.channels {
					if v < 0 || len(owners[i]) < minimum {
						continue
					}
					if i == 2 {
						weighted += 30 * math.Min(100, math.Max(0, 100*math.Log(300/v)/math.Log(10)))
						weight += 30
					} else {
						speed += 100 * math.Min(1, math.Log(v+1)/math.Log([]float64{51, 11}[i]))
						speeds++
					}
				}
				if speeds > 0 {
					weighted += 50 * speed / speeds
					weight += 50
				}
				if p.length >= 60000 && len(owners[3]) >= minimum {
					stability := 100.0
					if p.loss > 0 {
						stability = 100 * float64(p.length) / float64(p.length+600000)
					}
					weighted += 20 * stability
					weight += 20
				}
				if weight == 0 {
					weighted = 100
					weight = 1
				}
				fraction := float64(p.loss) / float64(p.length)
				rate += fraction
				sum += (1 - fraction) * weighted / weight
			}
			mean := sum / float64(len(phones))
			if cell.Rate == nil || math.Abs(*cell.Rate-rate/float64(len(phones))) > 1e-9 {
				t.Fatalf("unexpected rate, cell %s", cell.ID)
			}
			if cell.Quality == nil || cell.Quality.Score == nil {
				t.Fatalf("threshold %d: missing score for %s", minimum, cell.ID)
			}
			if math.Abs(*cell.Quality.Score-mean) > 1e-8 {
				t.Fatalf("threshold %d, cell %s: got %.10f expected %.10f from %d phones of %d accounts", minimum, cell.ID, *cell.Quality.Score, mean, len(phones), cell.Accounts)
			}
		}
		for id, phones := range groups {
			if seen[id] != (phones[len(phones)-1].owner+1 >= minimum) {
				t.Fatalf("unexpected visibility: threshold %d cell %s", minimum, id)
			}
		}
	}
	t.Logf("%d distinct cells, %d device-cell observations, %d scores across 6 thresholds", len(groups), deviceCount, checks)
}

// A measured cell must not be returned when it is outside the view.
// Its effect on the neighboring, publishable estimate must stay unchanged.
func TestCommunityQualityViewportEstimate(t *testing.T) {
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
	exec := func(stmt string, args ...any) {
		t.Helper()
		if _, err := db.Exec(stmt, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO accounts(id,username,salt,password) VALUES('peer','peer',X'01',X'01')")
	exec("UPDATE community_thresholds SET unfiltered=2,operator=2,period=2,operator_period=2")
	// At the equator, the centers of hex row 75675 are in square row
	// 65536. Each source is one column west, about 305 m from its target.
	const n = 1 << 17
	y := 75675 * math.Sqrt(3) / 2 / n
	start := time.Now().UTC().Truncate(24*time.Hour).UnixMilli() - 86400000
	for i, account := range []string{viewer.ID, "peer"} {
		exec("INSERT INTO community_consent(account_id) VALUES(?)", account)
		for j, col := range []int{0, n / 2} {
			uuid := fmt.Sprintf("estimate%d", j)
			tm := start + 60000*int64(j)
			exec("INSERT INTO trips(account_id,uuid,digest,started_ms,summary,detail) VALUES(?,?,X'01',?,X'7b7d',X'7b7d')", account, uuid, tm)
			exec("INSERT INTO map_projections(account_id,uuid) VALUES(?,?)", account, uuid)
			exec("INSERT INTO map_quality_index(account_id,uuid) VALUES(?,?)", account, uuid)
			for k := 0; k <= 1; k++ {
				x := (float64((col-1+k+n)%n) + .5) / n
				t0 := tm + 20000*int64(k)
				exec("INSERT INTO map_segments(account_id,uuid,device_id,device_label,operator_id,operator_label,start_ms,end_ms,x0,y0,x1,y1,outage) VALUES(?,?,'1','test','22801','test',?,?,?,?,?,?,0)", account, uuid, t0, t0+20000, x, y, x, y)
				if k == 0 {
					exec("INSERT INTO map_quality_samples(account_id,uuid,device_id,operator_id,start_ms,end_ms,min_x,min_y,max_x,max_y,kind,value) VALUES(?,?,'1','22801',?,?,?,?,?,?,'download',?)", account, uuid, tm+1000, tm+2000, x, y, x, y, 50*i)
				}
			}
		}
	}
	type cell struct {
		ID      string
		Quality *struct {
			Score              float64
			Estimated, Partial bool
		}
	}
	for _, col := range []int{0, n / 2} {
		for _, grid := range []string{"hex", "square"} {
			target := fmt.Sprintf("17/%d/65536", col)
			if grid == "hex" {
				target = fmt.Sprintf("h/17/%d/75675", col)
			}
			for _, transport := range []string{"", "&transport=tiles"} {
				for _, left := range []float64{.85, -1.2, .05, .85} {
					lon := func(dx float64) float64 { return math.Mod(float64(col)+dx+n, n)*360/n - 180 }
					path := fmt.Sprintf("/api/v1/community/map?resolution=17&quality=1&grid=%s&operator=22801&bbox=%.12f,-0.0014,%.12f,-0.0012%s", grid, lon(left), lon(.98), transport)
					r := serviceRequest(s, "GET", path, "", token, nil)
					requireStatus(t, r, 200)
					var result struct {
						Cells []cell
						Tiles []struct{ Cells []cell }
					}
					if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil {
						t.Fatal(err)
					}
					for _, tile := range result.Tiles {
						result.Cells = append(result.Cells, tile.Cells...)
					}
					count := 1
					if left < 0 {
						count++
					}
					if len(result.Cells) != count {
						t.Fatalf("%s got %d cells, want %d", path, len(result.Cells), count)
					}
					seen := false
					for _, c := range result.Cells {
						q := c.Quality
						if q == nil || !q.Partial || q.Estimated != (c.ID == target) || math.Abs(q.Score-50) > 1e-9 {
							t.Fatalf("%s: expected 50 for %s (target %s), got %+v", path, c.ID, target, q)
						}
						seen = seen || c.ID == target
					}
					if !seen {
						t.Fatalf("%s: missing target %s", path, target)
					}
				}
			}
		}
	}
}
