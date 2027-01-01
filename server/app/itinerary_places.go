package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"sync"
)

//go:embed itinerary_places_data.bin.gz
var embeddedItineraryPlaces []byte

const localityScale = 100000
const localityGrid = localityScale / 20
const nearbyLocalityDistanceM = 5000
const localityEarthRadiusM = 6371008.8
const localityChord = nearbyLocalityDistanceM / localityEarthRadiusM

var loadItineraryPlaces = sync.OnceValues(func() (*itineraryPlaces, error) {
	return decodeItineraryPlaces(embeddedItineraryPlaces)
})

type localityPoint [2]int32 // longitude, latitude at 1e-5 degree
type localityBox struct{ min, max localityPoint }
type localityPolygon struct {
	name  string
	box   localityBox
	rings [][]localityPoint
}
type localityMark struct {
	name     string
	position [3]float64
}
type itineraryPlaces struct {
	polygons []localityPolygon
	local    map[[2]int32][]int
	nearby   map[[3]int32][]localityMark
}

func findItineraryCity(point *itineraryPoint) (name string, nearby bool) {
	if point == nil {
		return "", false
	}
	index, err := loadItineraryPlaces()
	if err != nil {
		return "", false
	}
	return index.find((*point)[0], (*point)[1])
}

func (index *itineraryPlaces) find(lat, lon float64) (string, bool) {
	if math.IsNaN(lat) || math.IsNaN(lon) || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		return "", false
	}
	point := localityPoint{int32(math.Round(lon * localityScale)), int32(math.Round(lat * localityScale))}
	name := ""
	for _, id := range index.local[localityCell(point)] {
		polygon := index.polygons[id]
		if !polygon.contains(point) {
			continue
		}
		if name != "" && name != polygon.name {
			return "", false
		}
		name = polygon.name
	}
	if name != "" {
		return name, false
	}
	position := localityVector(lat, lon)
	cell := localityNearCell(position)
	limit := 2 * math.Sin(nearbyLocalityDistanceM/(2*localityEarthRadiusM))
	best := limit * limit
	ambiguous := false
	for dx := int32(-1); dx <= 1; dx++ {
		for dy := int32(-1); dy <= 1; dy++ {
			for dz := int32(-1); dz <= 1; dz++ {
				for _, mark := range index.nearby[[3]int32{cell[0] + dx, cell[1] + dy, cell[2] + dz}] {
					a := mark.position[0] - position[0]
					b := mark.position[1] - position[1]
					c := mark.position[2] - position[2]
					distance := a*a + b*b + c*c
					if distance < best {
						best, name, ambiguous = distance, mark.name, false
					} else if distance == best && name != mark.name {
						ambiguous = true
					}
				}
			}
		}
	}
	if ambiguous {
		return "", false
	}
	return name, name != ""
}

func localityCell(point localityPoint) [2]int32 {
	return [2]int32{point[0] / localityGrid, point[1] / localityGrid}
}

func localityVector(lat, lon float64) [3]float64 {
	latitude, longitude := lat*math.Pi/180, lon*math.Pi/180
	return [3]float64{math.Cos(latitude) * math.Cos(longitude), math.Cos(latitude) * math.Sin(longitude), math.Sin(latitude)}
}

func localityNearCell(p [3]float64) [3]int32 {
	return [3]int32{int32(math.Floor(p[0] / localityChord)), int32(math.Floor(p[1] / localityChord)), int32(math.Floor(p[2] / localityChord))}
}

func (polygon localityPolygon) contains(p localityPoint) bool {
	if p[0] < polygon.box.min[0] || p[0] > polygon.box.max[0] ||
		p[1] < polygon.box.min[1] || p[1] > polygon.box.max[1] || !localityRingContains(polygon.rings[0], p) {
		return false
	}
	for _, hole := range polygon.rings[1:] {
		if localityRingContains(hole, p) {
			return false
		}
	}
	return true
}

func localityRingContains(ring []localityPoint, p localityPoint) bool {
	inside := false
	prev := ring[len(ring)-1]
	for _, next := range ring {
		cross := int64(next[0]-prev[0])*int64(p[1]-prev[1]) - int64(next[1]-prev[1])*int64(p[0]-prev[0])
		if cross == 0 && min(prev[0], next[0]) <= p[0] && p[0] <= max(prev[0], next[0]) &&
			min(prev[1], next[1]) <= p[1] && p[1] <= max(prev[1], next[1]) {
			return true
		}
		if (prev[1] > p[1]) != (next[1] > p[1]) && (cross > 0) == (next[1] > prev[1]) {
			inside = !inside
		}
		prev = next
	}
	return inside
}

func decodeItineraryPlaces(data []byte) (*itineraryPlaces, error) {
	stream, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	d := &placeDecoder{reader: bufio.NewReader(stream)}
	if d.text(4) != "NML1" {
		return nil, errors.New("version de l’index de localités inconnue")
	}
	index := &itineraryPlaces{local: make(map[[2]int32][]int), nearby: make(map[[3]int32][]localityMark)}
	polygons := d.count(10000)
	for i := 0; i < polygons && d.err == nil; i++ {
		name := d.text(d.count(256))
		parts := d.count(500)
		for j := 0; j < parts && d.err == nil; j++ {
			poly := localityPolygon{name: name}
			rings := d.count(1000)
			for k := 0; k < rings && d.err == nil; k++ {
				points := d.count(500000)
				if points < 3 {
					return nil, errors.New("contour de localité invalide")
				}
				var p localityPoint
				ring := make([]localityPoint, points)
				for k := range ring {
					p[0] += d.delta()
					p[1] += d.delta()
					ring[k] = p
					if len(poly.rings) == 0 {
						poly.box.extend(p, k == 0)
					}
				}
				poly.rings = append(poly.rings, ring)
			}
			if rings == 0 {
				return nil, errors.New("contour de localité absent")
			}
			index.addPolygon(poly)
		}
	}
	features := d.count(500000)
	var lat, lon int32
	for i := 0; i < features && d.err == nil; i++ {
		lat += d.delta()
		lon += d.delta()
		name := d.text(d.count(256))
		position := localityVector(float64(lat)/localityScale, float64(lon)/localityScale)
		cell := localityNearCell(position)
		index.nearby[cell] = append(index.nearby[cell], localityMark{name, position})
	}
	if d.err != nil {
		return nil, d.err
	}
	if _, err := d.reader.ReadByte(); !errors.Is(err, io.EOF) {
		return nil, errors.New("fin de l’index de localités invalide")
	}
	return index, nil
}

func (box *localityBox) extend(point localityPoint, first bool) {
	if first {
		box.min, box.max = point, point
		return
	}
	for i, coordinate := range point {
		box.min[i] = min(box.min[i], coordinate)
		box.max[i] = max(box.max[i], coordinate)
	}
}

func (index *itineraryPlaces) addPolygon(poly localityPolygon) {
	id := len(index.polygons)
	index.polygons = append(index.polygons, poly)
	lo, hi := localityCell(poly.box.min), localityCell(poly.box.max)
	for x := lo[0]; x <= hi[0]; x++ {
		for y := lo[1]; y <= hi[1]; y++ {
			cell := [2]int32{x, y}
			index.local[cell] = append(index.local[cell], id)
		}
	}
}

type placeDecoder struct {
	reader *bufio.Reader
	err    error
}

func (d *placeDecoder) count(maximum uint64) int {
	if d.err != nil {
		return 0
	}
	value, err := binary.ReadUvarint(d.reader)
	d.err = err
	if value > maximum {
		d.err = errors.New("index de localités hors limites")
		return 0
	}
	return int(value)
}

func (d *placeDecoder) delta() int32 {
	if d.err != nil {
		return 0
	}
	value, err := binary.ReadVarint(d.reader)
	d.err = err
	if value < math.MinInt32 || value > math.MaxInt32 {
		d.err = errors.New("coordonnée de l’index hors limites")
		return 0
	}
	return int32(value)
}

func (d *placeDecoder) text(length int) string {
	if d.err != nil {
		return ""
	}
	data := make([]byte, length)
	_, d.err = io.ReadFull(d.reader, data)
	return string(data)
}
