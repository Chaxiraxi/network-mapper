package main

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

// TestMapFragmentSelection compares the SQL candidate selection against a full
// traversal of the synthetic source, including order and fractional durations.
// Both paths use the same final geometric clipping. Their input selection must
// agree even when the RTree expands its stored boxes to float32 boundaries.
func TestMapFragmentSelection(t *testing.T) {
	db, err := openStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	add := func(query string, args ...any) {
		t.Helper()
		if _, err := tx.ExecContext(t.Context(), query, args...); err != nil {
			t.Fatal(err)
		}
	}
	const epoch = 1800000000000
	rng := rand.New(rand.NewPCG(116, 943))
	near := math.Nextafter(.5, 1)
	pairs := [][4]float64{
		{0, 0, 0, 0}, {1, 1, 1, 1}, {0, .5, 0, .5}, {1, .5, 1, .5},
		{.5, .5, .5, .5}, {near, near, near, near}, {.5, 0, .5, 1}, {.5, 1, .5, 0},
		{.4, .4, .6, .6}, {.6, .5, .4, .5}, {.3, .5, .5, .5}, {.5, .5, .7, .5},
		{.5, .5, .50000001, .49999999}, {.50000002, .5, .49999998, .50000001},
	}
	for range 60 {
		x, y := rng.Float64(), rng.Float64()
		pairs = append(pairs, [4]float64{x, y, .5 + (x-.5)/30, .5 + (y-.5)/30})
	}
	var mine []mapTripFragment
	devices := []string{"", "phone-1", "phone-2", "phone-1"}
	for _, account := range []string{"mine", "peer"} {
		add("INSERT INTO accounts(id,username,salt,password) VALUES(?,?,x'00',x'00')", account, account)
		for i, device := range devices {
			// Use the same trip and device keys in each account, but distinct labels.
			trip := fmt.Sprintf("trip-%02d", i)
			label := fmt.Sprintf("%s-%02d", account, i)
			add("INSERT INTO trips(account_id,uuid,digest,started_ms,summary,detail) VALUES(?,?,x'00',?,x'00',x'00')", account, trip, epoch)
			add("INSERT INTO map_projections(account_id,uuid) VALUES(?,?)", account, trip)
			// Insert out of time order to check the ordering relied on by path assembly.
			ordered := make([]mapTripFragment, len(pairs))
			for _, j := range rng.Perm(len(pairs)) {
				p := pairs[j]
				operator := []string{"22801", "22802", "unknown"}[(i+j)%3]
				start := float64(epoch+j*1000) + .25
				f := mapTripFragment{
					uuid: trip, deviceID: device, deviceLabel: label,
					mapFragment: mapFragment{
						a: mapPoint{p[0], p[1]}, b: mapPoint{p[2], p[3]},
						start: start, end: start + 999.5, operator: operatorIdentity{ID: operator}, outage: j%2 == 0,
					},
				}
				add(`INSERT INTO map_segments(account_id,uuid,device_id,device_label,operator_id,operator_label,
				    start_ms,end_ms,x0,y0,x1,y1,outage) VALUES(?,?,?,?,?,'',?,?,?,?,?,?,?)`,
					account, trip, device, label, operator, f.start, f.end, f.a.x, f.a.y, f.b.x, f.b.y, f.outage)
				ordered[j] = f
			}
			if account == "mine" {
				mine = append(mine, ordered...)
			}
		}
	}
	boxes := []mercatorBox{
		{0, 0, 1, 1}, {0, 0, .5, .5}, {.5, .5, 1, 1}, {.5, 0, 1, .5}, {0, .5, .5, 1},
		{0, .499, 1e-6, .501}, {.999999, .499, 1, .501}, {.5, .5, near, near},
		{.49999999, .49999999, .50000001, .50000001}, {.1, .1, .9, .9},
		{.38, .1, .389, 1}, {.02, .02, .1, .021},
	}
	for z := 1; z <= 22; z++ {
		radius := math.Ldexp(.5, -z)
		boxes = append(boxes, mercatorBox{.5 - radius, .5 - radius, .5 + radius, .5 + radius})
	}
	queries := []mapQuery{
		{to: maxMapTime}, {to: maxMapTime, device: "unknown"}, {to: maxMapTime, device: "phone-1", operator: "22801"},
		{from: epoch + 3175, to: epoch + 42624, deviceIDs: []string{"phone-2", ""}},
		{from: epoch + 5333, to: epoch + 67548, unidentifiedOperator: true}, {to: epoch},
	}
	for i, q := range queries {
		for j, box := range boxes {
			var want, got []mapTripFragment
			for _, f := range mine {
				if q.device == "unknown" && f.deviceID != "" || q.device != "" && q.device != "unknown" && f.deviceID != q.device ||
					len(q.deviceIDs) > 0 && !slices.Contains(q.deviceIDs, f.deviceID) || q.operator != "" && q.operator != f.operator.ID ||
					q.unidentifiedOperator && f.operator.ID != "unknown" {
					continue
				}
				// An internal upper edge belongs to the adjacent cell. A point on
				// the outer edge of the whole world must still be included.
				if f.a.x == f.b.x && f.a.x == box.maxX && box.maxX < 1 || f.a.y == f.b.y && f.a.y == box.maxY && box.maxY < 1 {
					continue
				}
				if clipped, ok := f.clip(box, float64(q.from), float64(q.to)); ok {
					f.mapFragment = clipped
					want = append(want, f)
				}
			}
			err := mapFragments(t.Context(), tx, q, "mine", box, func(f mapTripFragment) { got = append(got, f) })
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, want) {
				t.Fatalf("query %d box %d: different selection or ordering, %d fragments, expected %d", i, j, len(got), len(want))
			}
		}
	}
}
