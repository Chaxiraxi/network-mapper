package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"slices"

	"github.com/google/uuid"
)

const itinerarySamples = 48

type itineraryPoint [2]float64

type itineraryGeometry struct {
	Points []itineraryPoint `json:"points"`
	Length float64          `json:"length"`
	reason string
}

func itineraryDistance(a, b itineraryPoint) float64 {
	const radians = math.Pi / 180
	lat, lon := (b[0]-a[0])*radians, math.Remainder(b[1]-a[1], 360)*radians
	x, y := math.Sin(lat/2), math.Sin(lon/2)
	h := x*x + math.Cos(a[0]*radians)*math.Cos(b[0]*radians)*y*y
	return 12742000 * math.Asin(math.Sqrt(min(1, h)))
}

func itineraryInterpolate(a, b itineraryPoint, fraction float64) itineraryPoint {
	lon := a[1] + math.Remainder(b[1]-a[1], 360)*fraction
	return itineraryPoint{a[0] + (b[0]-a[0])*fraction, math.Remainder(lon, 360)}
}

func makeItineraryGeometry(detail tripDetail) itineraryGeometry {
	points := detail.Points
	lengthMs := float64(detail.EndedMs - detail.StartedMs)
	if detail.Status != "completed" {
		return itineraryGeometry{reason: "interrupted"}
	}
	if len(points) < 3 || lengthMs <= 0 {
		return itineraryGeometry{reason: "no_gps"}
	}
	span := points[len(points)-1][0] - points[0][0]
	if span <= 0 || lengthMs-span > max(10000, .15*lengthMs) {
		return itineraryGeometry{reason: "incomplete_gps"}
	}
	route := []itineraryPoint{{points[0][1], points[0][2]}}
	cumulative := []float64{0}
	var gapMs float64
	for i := 1; i < len(points); i++ {
		before, current := points[i-1], points[i]
		dt := current[0] - before[0]
		p := itineraryPoint{current[1], current[2]}
		jump := itineraryDistance(itineraryPoint{before[1], before[2]}, p)
		if dt <= 0 || jump > dt*.085+50 {
			return itineraryGeometry{reason: "gps_jump"}
		}
		if dt > 30000 {
			gapMs += dt
			if dt > 45000 || jump > 150 || gapMs > max(45000, .15*span) {
				return itineraryGeometry{reason: "gps_gap"}
			}
		}
		step := itineraryDistance(route[len(route)-1], p)
		if step < 15 && i < len(points)-1 {
			continue
		}
		if step > 0 {
			route = append(route, p)
			cumulative = append(cumulative, cumulative[len(cumulative)-1]+step)
		}
	}
	distance := cumulative[len(cumulative)-1]
	if distance < 500 {
		return itineraryGeometry{reason: "short"}
	}
	if itineraryDistance(route[0], route[len(route)-1]) <= 200 {
		return itineraryGeometry{reason: "loop"}
	}
	out := itineraryGeometry{Points: make([]itineraryPoint, itinerarySamples), Length: distance}
	j := 1
	for i := range out.Points {
		wanted := distance * float64(i) / float64(itinerarySamples-1)
		for j < len(cumulative)-1 && cumulative[j] < wanted {
			j++
		}
		fraction := (wanted - cumulative[j-1]) / (cumulative[j] - cumulative[j-1])
		out.Points[i] = itineraryInterpolate(route[j-1], route[j], fraction)
	}
	return out
}

func matchItinerary(a, b itineraryGeometry) (int, float64) {
	if len(a.Points) != itinerarySamples || len(b.Points) != itinerarySamples || min(a.Length, b.Length) <= 0 ||
		max(a.Length, b.Length) > 1.25*min(a.Length, b.Length) {
		return 0, 0
	}
	bestDirection, best := 0, math.Inf(1)
	for _, direction := range []int{1, -1} {
		index := func(i int) int {
			if direction < 0 {
				return itinerarySamples - 1 - i
			}
			return i
		}
		first, last := itineraryDistance(a.Points[0], b.Points[index(0)]), itineraryDistance(a.Points[itinerarySamples-1], b.Points[index(itinerarySamples-1)])
		if first > 200 || last > 200 {
			continue
		}
		var distances [itinerarySamples]float64
		var sum float64
		for i := range distances {
			distances[i] = itineraryDistance(a.Points[i], b.Points[index(i)])
			sum += distances[i]
		}
		slices.Sort(distances[:])
		if distances[43] > 150 || distances[47] > 350 {
			continue
		}
		score := sum/itinerarySamples + (first+last)/4
		if score < best {
			bestDirection, best = direction, score
		}
	}
	return bestDirection, best
}

func initializeItineraries(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS itinerary_groups (
			account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
			id TEXT NOT NULL, PRIMARY KEY(account_id,id)
		);
		CREATE TABLE IF NOT EXISTS itinerary_members (
			seq INTEGER PRIMARY KEY, account_id TEXT NOT NULL, uuid TEXT NOT NULL,
			group_id TEXT, direction INTEGER NOT NULL DEFAULT 0 CHECK(direction IN(-1,0,1)),
			start_lat REAL, end_lat REAL, geometry BLOB, reason TEXT NOT NULL DEFAULT '',
			UNIQUE(account_id,uuid),
			FOREIGN KEY(account_id,uuid) REFERENCES trips(account_id,uuid) ON DELETE CASCADE,
			FOREIGN KEY(account_id,group_id) REFERENCES itinerary_groups(account_id,id)
		);
		CREATE INDEX IF NOT EXISTS itinerary_members_group ON itinerary_members(account_id,group_id,seq);
		CREATE TABLE IF NOT EXISTS itinerary_labels (
			account_id TEXT NOT NULL, group_id TEXT NOT NULL, name TEXT NOT NULL,
			PRIMARY KEY(account_id,group_id),
			FOREIGN KEY(account_id,group_id) REFERENCES itinerary_groups(account_id,id) ON DELETE CASCADE
		);
		CREATE TABLE IF NOT EXISTS itinerary_revisions (
			account_id TEXT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
			revision INTEGER NOT NULL
		);
		CREATE TRIGGER IF NOT EXISTS itinerary_version_insert AFTER INSERT ON itinerary_members BEGIN
			INSERT INTO itinerary_revisions VALUES(NEW.account_id,1)
			ON CONFLICT(account_id) DO UPDATE SET revision=revision+1;
		END;
		CREATE TRIGGER IF NOT EXISTS itinerary_version_delete AFTER DELETE ON itinerary_members BEGIN
			INSERT INTO itinerary_revisions SELECT id,1 FROM accounts WHERE id=OLD.account_id
			ON CONFLICT(account_id) DO UPDATE SET revision=revision+1;
		END;
		CREATE TRIGGER IF NOT EXISTS itinerary_remove_empty_group AFTER DELETE ON itinerary_members
		WHEN OLD.group_id IS NOT NULL BEGIN
			DELETE FROM itinerary_groups WHERE account_id=OLD.account_id AND id=OLD.group_id
			AND NOT EXISTS(SELECT 1 FROM itinerary_members WHERE account_id=OLD.account_id AND group_id=OLD.group_id);
		END;
	`)
	return err
}

func storeItineraryProjection(ctx context.Context, tx *sql.Tx, accountID string, detail tripDetail) error {
	var exists, present bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM itinerary_members WHERE account_id=? AND uuid=?),
		EXISTS(SELECT 1 FROM trips WHERE account_id=? AND uuid=?)`, accountID, detail.UUID, accountID, detail.UUID).Scan(&exists, &present); err != nil {
		return err
	}
	if exists || !present {
		return nil
	}
	geometry := makeItineraryGeometry(detail)
	if len(geometry.Points) == 0 {
		_, err := tx.ExecContext(ctx, `INSERT INTO itinerary_members(account_id,uuid,reason) VALUES(?,?,?)`, accountID, detail.UUID, geometry.reason)
		return err
	}
	first, last := geometry.Points[0], geometry.Points[len(geometry.Points)-1]
	group, direction, err := findItineraryGroup(ctx, tx, accountID, geometry)
	if err != nil {
		return err
	}
	if direction == 0 {
		group, direction = uuid.NewString(), 1
		if _, err := tx.ExecContext(ctx, `INSERT INTO itinerary_groups(account_id,id) VALUES(?,?)`, accountID, group); err != nil {
			return err
		}
	}
	encoded, err := json.Marshal(geometry)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO itinerary_members(account_id,uuid,group_id,direction,start_lat,end_lat,geometry)
		VALUES(?,?,?,?,?,?,?)`, accountID, detail.UUID, group, direction, first[0], last[0], encoded)
	return err
}

func findItineraryGroup(ctx context.Context, tx *sql.Tx, accountID string, geometry itineraryGeometry) (string, int, error) {
	first, last := geometry.Points[0][0], geometry.Points[len(geometry.Points)-1][0]
	rows, err := tx.QueryContext(ctx, `SELECT g.id,m.direction,m.geometry FROM itinerary_groups g
		JOIN itinerary_members m ON m.seq=(SELECT seq FROM itinerary_members r WHERE r.account_id=g.account_id AND r.group_id=g.id AND r.geometry IS NOT NULL ORDER BY seq LIMIT 1)
		WHERE g.account_id=? AND ((abs(m.start_lat-?)<=.002 AND abs(m.end_lat-?)<=.002)
		OR (abs(m.start_lat-?)<=.002 AND abs(m.end_lat-?)<=.002)) ORDER BY g.id`, accountID, first, last, last, first)
	if err != nil {
		return "", 0, err
	}
	defer rows.Close()
	group, direction, best := "", 0, math.Inf(1)
	for rows.Next() {
		var id string
		var canonical int
		var raw []byte
		if err := rows.Scan(&id, &canonical, &raw); err != nil {
			return "", 0, err
		}
		var rep itineraryGeometry
		if err := json.Unmarshal(raw, &rep); err != nil {
			return "", 0, err
		}
		match, score := matchItinerary(geometry, rep)
		if match != 0 && score < best {
			group, direction, best = id, match*canonical, score
		}
	}
	return group, direction, rows.Err()
}
