package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	maxArchive      = 256 << 20
	maxMetadata     = 1 << 20
	maxObservations = 256 << 20
	maxObservation  = 3 << 20
	freshness       = 5000
)

var sessionFolder = regexp.MustCompile("^session-([1-9][0-9]*)/")

type tripSummary struct {
	UUID        string `json:"uuid"`
	Status      string `json:"status"`
	DeviceID    string `json:"deviceId,omitempty"`
	Device      string `json:"device,omitempty"`
	StartedMs   int64  `json:"startedUtcMs"`
	EndedMs     int64  `json:"endedUtcMs"`
	ObservedMs  int64  `json:"observedMs"`
	OutageMs    int64  `json:"outageMs"`
	OutageCount int    `json:"outageCount"`
}

type tripDetail struct {
	tripSummary
	TimeOriginMs      int64          `json:"timeOriginMs"`
	Points            [][3]float64   `json:"points"`
	Observed          []interval     `json:"observed"`
	Outages           []interval     `json:"outages"`
	Recoveries        []tripRecovery `json:"recoveries"`
	operatorWindows   []operatorWindow
	confirmedService  []interval
	gpsAccuracy       []float64
	mapTimeOrigin     int64
	qualityWindows    []qualityWindow
	diagnosticSignals []diagnosticSignal
}

type tripMetadata struct {
	FormatVersion int             `json:"formatVersion"`
	UUID          string          `json:"uuid"`
	ID            int64           `json:"id"`
	StartedMs     int64           `json:"startedUtcMs"`
	EndedMs       int64           `json:"endedUtcMs"`
	Status        string          `json:"status"`
	Profile       json.RawMessage `json:"profile"`
}

func parseArchive(ctx context.Context, source io.ReaderAt, size int64, deviceID string) (tripDetail, []byte, error) {
	return parseArchiveMode(ctx, source, size, deviceID, false)
}

func parseArchiveMode(ctx context.Context, source io.ReaderAt, size int64, deviceID string, includeQuality bool) (tripDetail, []byte, error) {
	return parseArchiveOptions(ctx, source, size, deviceID, includeQuality, false)
}

func parseArchiveOptions(ctx context.Context, source io.ReaderAt, size int64, deviceID string, includeQuality, androidBounds bool) (tripDetail, []byte, error) {
	invalid := func(message string) (tripDetail, []byte, error) { return tripDetail{}, nil, errors.New(message) }
	reader, err := zip.NewReader(source, size)
	if err != nil || len(reader.File) != 2 {
		return invalid("l’archive ZIP doit contenir un seul trajet complet")
	}
	var metadataFile, observationsFile *zip.File
	folder := sessionFolder.FindString(reader.File[0].Name)
	if folder == "" {
		return invalid("chemin du trajet invalide")
	}
	for _, entry := range reader.File {
		if !entry.Mode().IsRegular() {
			return invalid("type d’entrée ZIP invalide")
		}
		switch entry.Name {
		case folder + "metadata.json":
			metadataFile = entry
		case folder + "observations.csv":
			observationsFile = entry
		}
	}
	if metadataFile == nil || observationsFile == nil || metadataFile.UncompressedSize64 > maxMetadata ||
		observationsFile.UncompressedSize64 > maxObservations {
		return invalid("entrées ZIP invalides ou trop volumineuses")
	}
	metadataReader, err := metadataFile.Open()
	if err != nil {
		return invalid("métadonnées ZIP illisibles")
	}
	defer metadataReader.Close()
	rawMetadata, err := io.ReadAll(io.LimitReader(metadataReader, maxMetadata+1))
	if err != nil || len(rawMetadata) > maxMetadata || !utf8.Valid(rawMetadata) {
		return invalid("métadonnées ZIP illisibles")
	}
	var payload tripMetadata
	if json.Unmarshal(rawMetadata, &payload) != nil || payload.FormatVersion != 1 ||
		!validUUID(payload.UUID) || "session-"+strconv.FormatInt(payload.ID, 10)+"/" != folder ||
		payload.StartedMs <= 0 || payload.EndedMs < payload.StartedMs || payload.EndedMs > 253402300799999 ||
		(payload.Status != "completed" && payload.Status != "interrupted") {
		return invalid("trajet clôturé au format Network Mapper v1 requis")
	}
	profile, err := decodeObject(string(payload.Profile))
	if err != nil {
		return invalid("profil du trajet invalide")
	}
	payload.UUID = strings.ToLower(payload.UUID)
	device, _ := profile["device"].(string)
	if len(device) > 128 {
		device = ""
	}
	// A new export can assign different local database identifiers, folder names and ZIP timestamps.
	digest := sha256.New()
	_ = json.NewEncoder(digest).Encode([]any{payload.UUID, payload.StartedMs, payload.EndedMs, payload.Status, profile})

	input, err := observationsFile.Open()
	if err != nil {
		return invalid("observations ZIP illisibles")
	}
	defer input.Close()
	var boundedInput io.Reader = input
	if androidBounds {
		boundedInput = &portableCSVLimit{reader: input}
	}
	perRecord := &io.LimitedReader{R: boundedInput, N: maxObservation + 4096}
	records := csv.NewReader(perRecord)
	records.FieldsPerRecord = 5
	records.ReuseRecord = true
	header, err := records.Read()
	if err != nil || !slices.Equal(header, []string{"id", "utcMs", "elapsedNanos", "kind", "json"}) {
		return invalid("en-tête des observations invalide")
	}
	analytics := newTripAnalytics()
	var quality qualityArchiveData
	var latestNanos int64 = -1
	var firstWall int64
	var latestID int64
	for {
		if err := ctx.Err(); err != nil {
			return tripDetail{}, nil, err
		}
		perRecord.N = maxObservation + 4096
		before := records.InputOffset()
		fields, err := records.Read()
		if errors.Is(err, errPortableLarge) {
			return tripDetail{}, nil, err
		}
		if err == io.EOF {
			break
		}
		if err != nil || perRecord.N == 0 || records.InputOffset()-before > maxObservation || records.InputOffset() > maxObservations {
			return invalid("observation trop longue ou CSV corrompu")
		}
		id, e1 := strconv.ParseInt(fields[0], 10, 64)
		wall, e2 := strconv.ParseInt(fields[1], 10, 64)
		nanos, e3 := strconv.ParseInt(fields[2], 10, 64)
		kind := fields[3]
		if e1 != nil || e2 != nil || e3 != nil || id <= 0 || wall <= 0 || nanos < 0 || nanos < latestNanos ||
			(nanos == latestNanos && id <= latestID) || strings.TrimSpace(kind) == "" || !utf8.ValidString(kind) {
			return invalid("identifiants ou horodatages d’observation invalides")
		}
		values, err := decodeObject(fields[4])
		if err != nil {
			return invalid("données d’observation invalides")
		}
		if latestNanos < 0 {
			firstWall = wall
		}
		latestNanos, latestID = nanos, id
		_ = json.NewEncoder(digest).Encode([]any{wall, nanos, kind, values})
		analytics.add(nanos, kind, values)
		if includeQuality && deviceID != "" {
			quality.read(kind, nanos/1e6, values)
		}
	}
	// A record that exceeds the limiter must not be interpreted as ZIP end-of-stream.
	if perRecord.N == 0 {
		return invalid("observation trop longue")
	}
	detail := analytics.detail(tripSummary{UUID: payload.UUID, Status: payload.Status,
		DeviceID: deviceID, Device: device, StartedMs: payload.StartedMs, EndedMs: payload.EndedMs})
	detail.qualityWindows = quality.windows()
	detail.diagnosticSignals = quality.signals
	detail.mapTimeOrigin = firstWall
	if started := number(profile, "startedElapsedNanos", -1); started >= 0 && started/1e6 <= detail.TimeOriginMs {
		offset := detail.TimeOriginMs - started/1e6
		if offset <= payload.EndedMs-payload.StartedMs {
			detail.mapTimeOrigin = payload.StartedMs + offset
		}
	}
	return detail, digest.Sum(nil), nil
}

func decodeObject(text string) (map[string]any, error) {
	var value map[string]any
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	if !utf8.ValidString(text) || decoder.Decode(&value) != nil || value == nil || decoder.Decode(new(any)) != io.EOF {
		return nil, fmt.Errorf("objet JSON invalide")
	}
	return value, nil
}
