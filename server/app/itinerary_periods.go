package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

type itineraryPeriodResult struct {
	FromMs               int64    `json:"fromMs"`
	ToMs                 int64    `json:"toMs"`
	TripCount            int      `json:"tripCount"`
	ObservedMs           int64    `json:"observedMs"`
	OutageMs             int64    `json:"outageMs"`
	UnknownMs            int64    `json:"unknownMs"`
	UnknownTrips         int      `json:"unknownTrips"`
	TripsWithUnknown     int      `json:"tripsWithUnknown"`
	CumulativeRate       *float64 `json:"cumulativeRate"`
	MeanTripRate         *float64 `json:"meanTripRate"`
	Outages              int      `json:"outages"`
	OutagesPerHour       *float64 `json:"outagesPerHour"`
	MedianOutageMs       *float64 `json:"medianOutageMs"`
	P95OutageMs          *int64   `json:"p95OutageMs"`
	AffectedTrips        int      `json:"affectedTrips"`
	ConfirmedRecoveries  int      `json:"confirmedRecoveries"`
	RecoveryUnknownTrips int      `json:"recoveryUnknownTrips"`
}

type itineraryPeriodTotals struct {
	itineraryPeriodResult
	durations     []int64
	observedTrips int
	tripRateSum   float64
}

func (s *itineraryPeriodTotals) add(start, end, observed int64, outages []interval, recoveries []tripRecovery, recoveryEvidence bool) {
	s.TripCount++
	s.ObservedMs += observed
	missing := max(0, end-start-observed)
	s.UnknownMs += missing
	if missing > 0 {
		s.TripsWithUnknown++
	}
	if observed <= 0 {
		s.UnknownTrips++
		return
	}
	s.observedTrips++
	episodes := mergeIntervals(outages)
	var offline int64
	confirmed := make(map[int64]int64, len(recoveries))
	for _, r := range recoveries {
		if r.Time < r.OutageEnd {
			continue
		}
		first, seen := confirmed[r.OutageEnd]
		if !seen || r.Time < first {
			confirmed[r.OutageEnd] = r.Time
		}
	}
	for i, span := range episodes {
		length := span[1] - span[0]
		if length <= 0 {
			continue
		}
		offline += length
		s.durations = append(s.durations, length)
		s.Outages++
		if at, ok := confirmed[span[1]]; ok && (i+1 == len(episodes) || at < episodes[i+1][0]) {
			s.ConfirmedRecoveries++
		}
	}
	if offline > 0 {
		s.AffectedTrips++
		if !recoveryEvidence {
			s.RecoveryUnknownTrips++
		}
	}
	offline = min(offline, observed)
	s.OutageMs += offline
	s.tripRateSum += float64(offline) / float64(observed)
}

func (s *itineraryPeriodTotals) finish() itineraryPeriodResult {
	if s.ObservedMs > 0 {
		cumulative := float64(s.OutageMs) / float64(s.ObservedMs)
		mean := s.tripRateSum / float64(s.observedTrips)
		frequency := float64(s.Outages) * 3600000 / float64(s.ObservedMs)
		s.CumulativeRate, s.MeanTripRate, s.OutagesPerHour = &cumulative, &mean, &frequency
	}
	if n := len(s.durations); n > 0 {
		slices.Sort(s.durations)
		median := (float64(s.durations[(n-1)/2]) + float64(s.durations[n/2])) / 2
		p95 := s.durations[int(math.Ceil(float64(n)*.95))-1]
		s.MedianOutageMs, s.P95OutageMs = &median, &p95
	}
	return s.itineraryPeriodResult
}

func parseItineraryPeriod(values url.Values, fromName, toName string) (int64, int64, error) {
	from, firstErr := strconv.ParseInt(values.Get(fromName), 10, 64)
	to, lastErr := strconv.ParseInt(values.Get(toName), 10, 64)
	if firstErr != nil || lastErr != nil || from < 0 || to > maxMapTime || to <= from {
		return 0, 0, errors.New("une période de début et de fin valide est requise")
	}
	return from, to, nil
}

func itineraryPeriod(ctx context.Context, tx *sql.Tx, account string, q itineraryQuery) (itineraryPeriodResult, error) {
	condition, args := q.selection(account)
	rows, err := tx.QueryContext(ctx, `SELECT t.started_ms,
		coalesce(json_extract(t.summary,'$.endedUtcMs'),t.started_ms),
		coalesce(json_extract(t.summary,'$.observedMs'),0),
		json_extract(t.detail,'$.outages'),json_extract(t.detail,'$.recoveries')
		FROM trips t JOIN itinerary_members i ON i.account_id=t.account_id AND i.uuid=t.uuid
		WHERE `+condition, args...)
	if err != nil {
		return itineraryPeriodResult{}, err
	}
	defer rows.Close()
	total := itineraryPeriodTotals{itineraryPeriodResult: itineraryPeriodResult{FromMs: q.from, ToMs: q.to}}
	for rows.Next() {
		var start, end, observed int64
		var outageRaw, recoveryRaw []byte
		if err := rows.Scan(&start, &end, &observed, &outageRaw, &recoveryRaw); err != nil {
			return itineraryPeriodResult{}, err
		}
		var outages []interval
		var recoveries []tripRecovery
		if len(outageRaw) > 0 {
			if err := json.Unmarshal(outageRaw, &outages); err != nil {
				return itineraryPeriodResult{}, err
			}
		}
		if len(recoveryRaw) > 0 {
			if err := json.Unmarshal(recoveryRaw, &recoveries); err != nil {
				return itineraryPeriodResult{}, err
			}
		}
		total.add(start, end, max(0, observed), outages, recoveries, recoveries != nil)
	}
	return total.finish(), rows.Err()
}

func (s *service) compareItineraryPeriods(w http.ResponseWriter, r *http.Request, auth credential) {
	primary, err := readItineraryQuery(r)
	if err != nil {
		reject(w, r, 400, err.Error())
		return
	}
	values := r.URL.Query()
	primary.from, primary.to, err = parseItineraryPeriod(values, "fromMs", "toMs")
	if err != nil {
		reject(w, r, 400, err.Error())
		return
	}
	reference := primary
	reference.from, reference.to, err = parseItineraryPeriod(values, "referenceFromMs", "referenceToMs")
	if err != nil {
		reject(w, r, 400, err.Error())
		return
	}
	if values.Has("referenceDeviceId") {
		reference.device = strings.ToLower(values.Get("referenceDeviceId"))
		if reference.device != "" && reference.device != "unknown" && !validUUID(reference.device) {
			reject(w, r, 400, "appareil de référence invalide")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer tx.Rollback()
	if err = itineraryGroupExists(ctx, tx, auth.ID, primary.group); errors.Is(err, errItineraryMissing) {
		reject(w, r, 404, err.Error())
		return
	}
	if err != nil {
		s.storageError(w, err)
		return
	}
	first, err := itineraryPeriod(ctx, tx, auth.ID, primary)
	if err != nil {
		s.storageError(w, err)
		return
	}
	second, err := itineraryPeriod(ctx, tx, auth.ID, reference)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		s.storageError(w, err)
		return
	}
	writeJSON(w, 200, struct {
		Primary   itineraryPeriodResult `json:"primary"`
		Reference itineraryPeriodResult `json:"reference"`
	}{first, second})
}
