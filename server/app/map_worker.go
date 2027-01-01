package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"sort"
)

const (
	workerInputVersion     = 1
	maxWorkerPieces        = 16000
	maxWorkerPiecesScanned = 32000
	maxWorkerIncidents     = 8000
	maxWorkerInputBytes    = 768 << 10
	maxWorkerViewSpan      = 1.0 / 16
)

var errWorkerInputTooLarge = errors.New("entrée de calcul cartographique trop grande")

type workerPiece struct {
	trip                 string
	device               *string
	start, end, duration float64
	outage               int
}

func (p workerPiece) MarshalJSON() ([]byte, error) {
	return json.Marshal([6]any{p.trip, p.device, p.start, p.end, p.duration, p.outage})
}

type workerIncident struct {
	trip       string
	episode    int64
	start, end float64
}

func (e workerIncident) MarshalJSON() ([]byte, error) {
	return json.Marshal([4]any{e.trip, e.episode, e.start, e.end})
}

type workerCellInput struct {
	Pieces            []workerPiece    `json:"pieces"`
	Incidents         []workerIncident `json:"incidents"`
	Labels            [][2]string      `json:"labels"`
	Metrics           [][10]any        `json:"metrics"`
	Quality           bool             `json:"quality"`
	IncidentsComplete bool             `json:"incidentsComplete"`
	cutDevices        map[string]bool
}

type workerCell struct {
	ID       string           `json:"id"`
	Bounds   [4]float64       `json:"bounds"`
	Geometry mapCellGeometry  `json:"geometry,omitempty"`
	Input    *workerCellInput `json:"input"`
}

type mapWorkerCollector struct {
	secret                     [32]byte
	account                    string
	index                      *qualityAreas
	cells                      map[mapCellID]*workerCellInput
	trips                      map[string]string
	devices                    map[string]*string
	scanned, pieces, incidents int
	rejected                   bool
}

func acceptsWorkerView(view []mercatorBox) bool {
	if len(view) == 0 {
		return false
	}
	width := 0.0
	for _, box := range view {
		width += box.maxX - box.minX
		if box.maxY-box.minY > maxWorkerViewSpan {
			return false
		}
	}
	return width <= maxWorkerViewSpan
}

func newMapWorkerCollector(secret [32]byte, account string, index *qualityAreas) *mapWorkerCollector {
	return &mapWorkerCollector{secret: secret, account: account, index: index,
		cells: make(map[mapCellID]*workerCellInput), trips: make(map[string]string), devices: make(map[string]*string)}
}

func (c *mapWorkerCollector) discard() {
	c.rejected = true
	c.cells, c.trips, c.devices = nil, nil, nil
}

func (c *mapWorkerCollector) alias(kind, id string) string {
	mac := hmac.New(sha256.New, c.secret[:])
	_, _ = mac.Write([]byte("map-input-v1\x00" + kind + "\x00" + c.account + "\x00" + id))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:16])
}

func (c *mapWorkerCollector) tripAlias(id string) string {
	if value := c.trips[id]; value != "" {
		return value
	}
	value := c.alias("trip", id)
	c.trips[id] = value
	return value
}

func (c *mapWorkerCollector) deviceAlias(id string) *string {
	if id == "" {
		return nil
	}
	if value := c.devices[id]; value != nil {
		return value
	}
	value := c.alias("device", id)
	c.devices[id] = &value
	return &value
}

func (c *mapWorkerCollector) add(id mapCellID, fragment mapTripFragment, duration float64) {
	if c.rejected {
		return
	}
	c.scanned++
	if c.scanned > maxWorkerPiecesScanned {
		c.discard()
		return
	}
	cell := c.cells[id]
	if cell == nil {
		cell = &workerCellInput{Pieces: []workerPiece{}, Incidents: []workerIncident{},
			Labels: [][2]string{}, Metrics: [][10]any{}, IncidentsComplete: true,
			cutDevices: make(map[string]bool)}
		c.cells[id] = cell
	}
	part := workerPiece{trip: c.tripAlias(fragment.uuid), device: c.deviceAlias(fragment.deviceID),
		start: fragment.start, end: fragment.end, duration: duration}
	if fragment.outage {
		part.outage = 1
	}
	n := len(cell.Pieces)
	if n > 0 && cell.Pieces[n-1].trip == part.trip && cell.Pieces[n-1].device == part.device &&
		cell.Pieces[n-1].outage == part.outage && cell.Pieces[n-1].end == part.start {
		cell.Pieces[n-1].end = part.end
		cell.Pieces[n-1].duration += duration
	} else {
		if c.pieces >= maxWorkerPieces {
			c.discard()
			return
		}
		c.pieces++
		cell.Pieces = append(cell.Pieces, part)
	}
	if fragment.outage {
		c.addIncidents(cell, fragment, part.trip)
	}
}

func (c *mapWorkerCollector) addIncidents(cell *workerCellInput, fragment mapTripFragment, trip string) {
	if !c.index.indexed[fragment.uuid] {
		cell.IncidentsComplete = false
		cell.cutDevices[fragment.deviceID] = true
		return
	}
	episodes := c.index.episodes[fragment.uuid]
	i := sort.Search(len(episodes), func(i int) bool { return float64(episodes[i][1]) > fragment.start+1e-6 })
	classified := 0.0
	for ; i < len(episodes) && float64(episodes[i][0]) < fragment.end; i++ {
		start := max(fragment.start, float64(episodes[i][0]))
		end := min(fragment.end, float64(episodes[i][1]))
		if end <= start {
			continue
		}
		last := len(cell.Incidents) - 1
		if last >= 0 && cell.Incidents[last].trip == trip && cell.Incidents[last].episode == episodes[i][0] &&
			cell.Incidents[last].end == start {
			cell.Incidents[last].end = end
		} else {
			if c.incidents >= maxWorkerIncidents {
				c.discard()
				return
			}
			c.incidents++
			cell.Incidents = append(cell.Incidents, workerIncident{trip, episodes[i][0], start, end})
		}
		classified += end - start
	}
	if classified < fragment.end-fragment.start-1e-6 {
		cell.IncidentsComplete = false
		cell.cutDevices[fragment.deviceID] = true
	}
}

func (c *mapWorkerCollector) payload(cells map[mapCellID]*mapCellTotals, quality *qualityAreas) []workerCell {
	result := make([]workerCell, 0, len(c.cells))
	for id, input := range c.cells {
		input.Quality = quality != nil
		keys := make([]string, 0, len(cells[id].devices))
		for key := range cells[id].devices {
			if key != "" {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		for _, device := range keys {
			alias := *c.deviceAlias(device)
			label := cells[id].devices[device].label
			if label == "" {
				label = "Appareil " + alias[:8]
			}
			input.Labels = append(input.Labels, [2]string{alias, label})
			complete := !input.cutDevices[device]
			var dl, ul, latency qualityMean
			var estimateDL, estimateUL *float64
			if quality != nil {
				area := quality.cells[id][device]
				complete = !area.incomplete
				means := make(map[string]qualityMean)
				addQualitySamples(means, quality.samples[id][device])
				dl, ul, latency = means[qualityDownload], means[qualityUpload], means[qualityLatency]
				if math.Max(0, 1-area.outage/area.observed) > 0 {
					if dl.weight == 0 {
						estimateDL = quality.estimate(id, device, qualityDownload, area)
					}
					if ul.weight == 0 {
						estimateUL = quality.estimate(id, device, qualityUpload, area)
					}
				}
			}
			input.Metrics = append(input.Metrics, [10]any{alias, complete,
				dl.sum, dl.weight, ul.sum, ul.weight, latency.sum, latency.weight, estimateDL, estimateUL})
		}
		result = append(result, workerCell{ID: id.String(), Bounds: id.bounds(), Geometry: id.geometry(), Input: input})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result
}
