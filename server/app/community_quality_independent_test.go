package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strings"
	"testing"
	"time"
)

// The same phone identifier is deliberately reused in different accounts.
// Durations differ by 100x; device scores 0, 50 and 100 must weigh equally.
func TestIndependentCommunityQualityPerPhoneAndRareComponent(t *testing.T) {
	dir := t.TempDir()
	db, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, name := range []string{"alice", "bob", "carol"} {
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
	cc, _ := testLogin(t, s, "carol")
	start := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour).UnixMilli()
	point := mercator(46.8, 6.6)
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{aa.ID, bb.ID} {
		exec(`INSERT INTO community_consent(account_id) VALUES(?)`, id)
	}
	fixtures := []struct {
		account, uuid, device string
		duration, outage      int64
		download              float64
	}{
		{aa.ID, "shared-trip", "shared-phone", 500, 0, 0},
		{aa.ID, "other-trip", "another-phone", 5000, 2500, 50},
		{bb.ID, "shared-trip", "shared-phone", 50000, 0, 50},
		{cc.ID, "private-trip", "private-phone", 50000, 50000, 0},
	}
	for i, f := range fixtures {
		exec(`INSERT INTO trips(account_id,uuid,digest,started_ms,summary,detail) VALUES(?,?,X'01',?,X'7b7d',X'7b7d')`, f.account, f.uuid, start)
		exec(`INSERT INTO trip_sync(account_id,uuid,device_id,digest,deleted,revision) VALUES(?,?,?,X'01',0,?)`, f.account, f.uuid, f.device, i+1)
		exec(`INSERT INTO map_projections(account_id,uuid) VALUES(?,?)`, f.account, f.uuid)
		exec(`INSERT INTO map_quality_index(account_id,uuid) VALUES(?,?)`, f.account, f.uuid)
		segment := func(lo, hi int64, out int) {
			if hi <= lo {
				return
			}
			exec(`INSERT INTO map_segments(account_id,uuid,device_id,device_label,operator_id,operator_label,start_ms,end_ms,x0,y0,x1,y1,outage) VALUES(?,?,?,'synthetic','22801','carrier',?,?,?,?,?,?,?)`, f.account, f.uuid, f.device, lo, hi, point.x, point.y, point.x, point.y, out)
		}
		segment(start, start+f.outage, 1)
		segment(start+f.outage, start+f.duration, 0)
		if f.outage > 0 {
			exec(`INSERT INTO map_quality_episodes(account_id,uuid,start_ms,end_ms) VALUES(?,?,?,?)`, f.account, f.uuid, start, start+f.outage)
		}
		if f.outage < f.duration {
			lo := start + f.outage
			hi := min(lo+100, f.duration+start)
			exec(`INSERT INTO map_quality_samples(account_id,uuid,device_id,operator_id,start_ms,end_ms,min_x,min_y,max_x,max_y,kind,value) VALUES(?,?,?,'22801',?,?,?,?,?,?,?,?)`, f.account, f.uuid, f.device, lo, hi, point.x, point.y, point.x, point.y, "download", f.download)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	// The projection and quality rows above are the complete synthetic fixture;
	// prevent background archival workers from trying to index fictitious ZIPs.
	s.stopMapIndex()
	threshold := func(n int) {
		t.Helper()
		data := []byte(fmt.Sprintf(`{"unfiltered":%d,"operator":%d,"period":%d,"operatorPeriod":%d}`, n, n, n, n))
		requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/thresholds", "application/json", "", data, browserSession(alice)), 200)
	}
	threshold(2)
	base := "/api/v1/community/map?resolution=12&adaptive=0&bbox=6.55,46.78,6.65,46.82&operator=22801"
	type cell struct {
		Accounts   int            `json:"accounts"`
		Historical bool           `json:"historical"`
		Quality    map[string]any `json:"quality"`
	}
	read := func(query string) ([]cell, string) {
		t.Helper()
		r := serviceRequest(s, "GET", base+query, "", alice, nil)
		requireStatus(t, r, 200)
		var result struct {
			Cells []cell `json:"cells"`
		}
		if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result.Cells, r.Body.String()
	}
	legacy, _ := read("")
	if len(legacy) != 1 || legacy[0].Quality != nil {
		t.Fatal("legacy request must not disclose quality")
	}
	quality, body := read("&quality=1")
	if len(quality) != 1 || quality[0].Accounts != 2 || quality[0].Quality == nil {
		t.Fatalf("quality missing %+v", quality)
	}
	q := quality[0].Quality
	score, ok := q["score"].(float64)
	if !ok || math.Abs(score-50) > 1e-7 {
		t.Fatalf("mean individual score=%v want 50", q["score"])
	}
	if q["partial"] != true || q["estimated"] != false || q["availabilityOnly"] != false || len(q) != 4 {
		t.Fatalf("unexpected quality disclosure %+v", q)
	}
	for _, private := range []string{"shared-phone", "another-phone", "private-phone", "shared-trip", "downloadMbps", "throughputScore", "latencyScore", "stabilityScore"} {
		if strings.Contains(body, private) {
			t.Fatalf("private detail exposed: %s", private)
		}
	}
	transport := serviceRequest(s, "GET", base+"&quality=1&transport=tiles", "", alice, nil)
	requireStatus(t, transport, 200)
	var tileBody struct {
		Tiles []struct {
			ID    string            `json:"id"`
			Key   string            `json:"key"`
			Cells []json.RawMessage `json:"cells"`
		} `json:"tiles"`
	}
	if err := json.Unmarshal(transport.Body.Bytes(), &tileBody); err != nil {
		t.Fatal(err)
	}
	if len(tileBody.Tiles) == 0 || len(tileBody.Tiles[0].Cells) == 0 {
		t.Fatal("quality tile missing")
	}
	known := "&transport=tiles&known=" + url.QueryEscape(tileBody.Tiles[0].ID+"."+tileBody.Tiles[0].Key)
	cached := serviceRequest(s, "GET", base+"&quality=1"+known, "", alice, nil)
	requireStatus(t, cached, 200)
	var cachedTiles struct {
		Tiles []struct {
			Cells json.RawMessage `json:"cells"`
		} `json:"tiles"`
	}
	if err := json.Unmarshal(cached.Body.Bytes(), &cachedTiles); err != nil {
		t.Fatal(err)
	}
	if len(cachedTiles.Tiles) == 0 || len(cachedTiles.Tiles[0].Cells) != 0 {
		t.Fatal("known quality tile not revalidated")
	}
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"action":"suspend"}`), browserSession(bob)), 200)
	frozen, _ := read("&quality=1")
	if len(frozen) != 1 || !transportEquivalent(q, frozen[0].Quality) {
		t.Fatalf("suspension changed frozen quality: %+v", frozen)
	}
	requireStatus(t, serviceRequest(s, "GET", base+"&quality=1", "", bob, nil), 403)
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"action":"enable"}`), browserSession(bob)), 200)
	shift := func(delta int64) {
		t.Helper()
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		for _, table := range []string{"map_segments", "map_quality_samples", "map_quality_episodes"} {
			query := `UPDATE ` + table + ` SET start_ms=start_ms+?,end_ms=end_ms+? WHERE account_id IN (?,?)`
			if _, err = tx.Exec(query, delta, delta, aa.ID, bb.ID); err != nil {
				tx.Rollback()
				t.Fatal(err)
			}
		}
		if err = s.commitCommunityChange(tx); err != nil {
			t.Fatal(err)
		}
	}
	const hundredDays = int64(100 * 24 * time.Hour / time.Millisecond)
	shift(-hundredDays)
	historical, _ := read("&quality=1")
	if len(historical) != 1 || !historical[0].Historical || historical[0].Quality == nil || math.Abs(historical[0].Quality["score"].(float64)-50) > 1e-7 {
		t.Fatalf("historical quality mismatch: %+v", historical)
	}
	explicit, _ := read(fmt.Sprintf("&quality=1&fromMs=%d&toMs=%d", start, start+int64(24*time.Hour/time.Millisecond)))
	if len(explicit) != 0 {
		t.Fatal("explicit period must not include historical fallback")
	}
	shift(hundredDays)
	threshold(3)
	hidden, _ := read("&quality=1")
	if len(hidden) != 0 {
		t.Fatal("cached cell bypassed increased account threshold")
	}
	hiddenKnown := serviceRequest(s, "GET", base+"&quality=1"+known, "", alice, nil)
	requireStatus(t, hiddenKnown, 200)
	var hiddenTiles struct {
		Tiles []json.RawMessage `json:"tiles"`
	}
	if err := json.Unmarshal(hiddenKnown.Body.Bytes(), &hiddenTiles); err != nil {
		t.Fatal(err)
	}
	if len(hiddenTiles.Tiles) != 0 {
		t.Fatal("known quality tile bypassed raised threshold")
	}
	threshold(2)
	// With only one account reporting DL, the direction must be suppressed
	// before any score; adding/removing its rare values cannot change output.
	mutate := func(query string, args ...any) {
		t.Helper()
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec(query, args...); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		if err = s.commitCommunityChange(tx); err != nil {
			t.Fatal(err)
		}
	}
	mutate(`UPDATE map_quality_index SET failed=1 WHERE account_id=?`, bb.ID)
	incomplete, _ := read("&quality=1")
	if len(incomplete) != 1 || incomplete[0].Quality != nil {
		t.Fatalf("incomplete indexing must not publish a partial score: %+v", incomplete)
	}
	mutate(`UPDATE map_quality_index SET failed=0 WHERE account_id=?`, bb.ID)
	reindexed, _ := read("&quality=1")
	if len(reindexed) != 1 || !transportEquivalent(q, reindexed[0].Quality) {
		t.Fatalf("completed index must restore score: %+v", reindexed)
	}
	mutate(`DELETE FROM map_quality_samples WHERE account_id=?`, bb.ID)
	rare, _ := read("&quality=1")
	if len(rare) != 1 || rare[0].Quality == nil {
		t.Fatal("availability must remain publishable")
	}
	if rare[0].Quality["availabilityOnly"] != true {
		t.Fatalf("rare download not masked %+v", rare[0].Quality)
	}
	mutate(`DELETE FROM map_quality_samples WHERE account_id=?`, aa.ID)
	without, _ := read("&quality=1")
	if len(without) != 1 || !transportEquivalent(rare[0].Quality, without[0].Quality) {
		t.Fatalf("rare component affected public score: %+v vs %+v", rare, without)
	}
	mutate(`UPDATE map_segments SET outage=1 WHERE account_id IN (?,?)`, aa.ID, bb.ID)
	allOffline, _ := read("&quality=1")
	if len(allOffline) != 1 || allOffline[0].Quality == nil || allOffline[0].Quality["score"] != float64(0) {
		t.Fatalf("fully disconnected scores must be published as zero: %+v", allOffline)
	}
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/settings", "application/json", "", []byte(`{"action":"withdraw"}`), browserSession(bob)), 200)
	removed, _ := read("&quality=1")
	if len(removed) != 0 {
		t.Fatal("withdrawn account retained threshold")
	}
	requireStatus(t, serviceRequest(s, "GET", base+"&quality=1", "", bob, nil), 403)
}

func TestIndependentCommunityEstimateRequiresPublishableSameDirectionSource(t *testing.T) {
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
	bb, _ := testLogin(t, s, "bob")
	start := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour).UnixMilli()
	center := qualityCellFor(mercator(46.8, 6.6), 17)
	neighbor := mapCellID{17, center.x + 1, center.y}
	points := []mapPoint{center.center(), neighbor.center()}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{aa.ID, bb.ID} {
		exec(`INSERT INTO community_consent(account_id) VALUES(?)`, id)
	}
	for _, f := range []struct {
		account, uuid string
		zone          int
		download      *float64
	}{
		{aa.ID, "target-a", 0, nil}, {bb.ID, "target-b", 0, ptrFloat(0)},
		{aa.ID, "source-a", 1, ptrFloat(50)}, {bb.ID, "source-b", 1, ptrFloat(50)},
	} {
		p := points[f.zone]
		exec(`INSERT INTO trips(account_id,uuid,digest,started_ms,summary,detail) VALUES(?,?,X'01',?,X'7b7d',X'7b7d')`, f.account, f.uuid, start)
		exec(`INSERT INTO map_projections(account_id,uuid) VALUES(?,?)`, f.account, f.uuid)
		exec(`INSERT INTO map_quality_index(account_id,uuid) VALUES(?,?)`, f.account, f.uuid)
		exec(`INSERT INTO map_segments(account_id,uuid,device_id,device_label,operator_id,operator_label,start_ms,end_ms,x0,y0,x1,y1,outage) VALUES(?,?,'same-phone','synthetic','22801','carrier',?,?,?,?,?,?,0)`, f.account, f.uuid, start, start+30000, p.x, p.y, p.x, p.y)
		if f.download != nil {
			exec(`INSERT INTO map_quality_samples(account_id,uuid,device_id,operator_id,start_ms,end_ms,min_x,min_y,max_x,max_y,kind,value) VALUES(?,?,'same-phone','22801',?,?,?,?,?,?,?,?)`, f.account, f.uuid, start+1000, start+2000, p.x, p.y, p.x, p.y, "download", *f.download)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, serviceRequest(s, "PUT", "/api/v1/community/thresholds", "application/json", "", []byte(`{"unfiltered":2,"operator":2,"period":2,"operatorPeriod":2}`), browserSession(alice)), 200)
	first := geographic(points[0])
	second := geographic(points[1])
	bbox := fmt.Sprintf("%.8f,%.8f,%.8f,%.8f", min(first[1], second[1])-.001, min(first[0], second[0])-.001, max(first[1], second[1])+.001, max(first[0], second[0])+.001)
	path := "/api/v1/community/map?quality=1&resolution=17&adaptive=0&bbox=" + bbox + "&operator=22801"
	type cell struct {
		ID      string         `json:"id"`
		Quality map[string]any `json:"quality"`
	}
	read := func() map[string]any {
		t.Helper()
		r := serviceRequest(s, "GET", path, "", alice, nil)
		requireStatus(t, r, 200)
		var body struct {
			Cells []cell `json:"cells"`
		}
		if err := json.Unmarshal(r.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		for _, item := range body.Cells {
			if item.ID == center.String() {
				return item.Quality
			}
		}
		t.Fatal("target cell missing")
		return nil
	}
	initial := read()
	if initial == nil || initial["estimated"] != true || math.Abs(initial["score"].(float64)-100) > 1e-7 {
		t.Fatalf("eligible neighbor estimate %+v", initial)
	}
	mutate := func(query string, args ...any) {
		t.Helper()
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec(query, args...); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		if err = s.commitCommunityChange(tx); err != nil {
			t.Fatal(err)
		}
	}
	mutate(`DELETE FROM map_quality_samples WHERE account_id=? AND uuid='source-b'`, bb.ID)
	rare := read()
	if rare == nil || rare["estimated"] != false || rare["availabilityOnly"] != true || math.Abs(rare["score"].(float64)-100) > 1e-7 {
		t.Fatalf("unpublishable source contributed: %+v", rare)
	}
	p := points[1]
	mutate(`INSERT INTO map_quality_samples(account_id,uuid,device_id,operator_id,start_ms,end_ms,min_x,min_y,max_x,max_y,kind,value) VALUES(?,'source-b','same-phone','22801',?,?,?,?,?,?,'download',50)`, bb.ID, start+1000, start+2000, p.x, p.y, p.x, p.y)
	mutate(`UPDATE map_quality_samples SET kind='upload' WHERE account_id=? AND uuid='source-a'`, aa.ID)
	wrongDirection := read()
	if !transportEquivalent(rare, wrongDirection) {
		t.Fatalf("wrong direction leaked into estimate: %+v", wrongDirection)
	}
	mutate(`UPDATE map_quality_samples SET kind='download',device_id='other-phone' WHERE account_id=? AND uuid='source-a'`, aa.ID)
	wrongPhone := read()
	if !transportEquivalent(rare, wrongPhone) {
		t.Fatalf("other phone reused in estimate: %+v", wrongPhone)
	}
	mutate(`UPDATE map_quality_samples SET device_id='same-phone',operator_id='22802' WHERE account_id=? AND uuid='source-a'`, aa.ID)
	wrongOperator := read()
	if !transportEquivalent(rare, wrongOperator) {
		t.Fatalf("other operator reused in estimate: %+v", wrongOperator)
	}
	mutate(`UPDATE map_quality_samples SET operator_id='22801' WHERE account_id=? AND uuid='source-a'`, aa.ID)
	ageTx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	const eightDays = int64(8 * 24 * time.Hour / time.Millisecond)
	if _, err = ageTx.Exec(`UPDATE map_segments SET start_ms=start_ms-?,end_ms=end_ms-? WHERE account_id=? AND uuid='source-a'`, eightDays, eightDays, aa.ID); err != nil {
		ageTx.Rollback()
		t.Fatal(err)
	}
	if _, err = ageTx.Exec(`UPDATE map_quality_samples SET start_ms=start_ms-?,end_ms=end_ms-? WHERE account_id=? AND uuid='source-a'`, eightDays, eightDays, aa.ID); err != nil {
		ageTx.Rollback()
		t.Fatal(err)
	}
	if err = s.commitCommunityChange(ageTx); err != nil {
		t.Fatal(err)
	}
	tooOld := read()
	if !transportEquivalent(rare, tooOld) {
		t.Fatalf("source older than seven days was reused: %+v", tooOld)
	}
}

func ptrFloat(value float64) *float64 { return &value }
