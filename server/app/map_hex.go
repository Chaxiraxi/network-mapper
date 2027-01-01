package main

import (
	"math"
	"sort"
)

const (
	hexRoot3  = 1.7320508075688772935
	hexStride = hexRoot3 / 2
	hexRadius = 1 / hexRoot3
)

// Negative internal z keeps the existing three-field square key while giving
// equal coordinates in the two grids distinct identities.
func hexID(z, col, row int) mapCellID { return mapCellID{-1 - z, col & ((1 << z) - 1), row} }
func (c mapCellID) hex() bool         { return c.z < 0 }
func (c mapCellID) zoom() int {
	if c.hex() {
		return -1 - c.z
	}
	return c.z
}

func maxHexRow(z int) int {
	n := float64(uint64(1) << z)
	return int(math.Floor((n + hexRadius) / hexStride))
}

func hexCellFor(point mapPoint, z int) mapCellID {
	n := float64(uint64(1) << z)
	x, y := point.x*n, point.y*n
	row := int(math.Floor(y / hexStride))
	best, bestDistance := hexID(z, 0, 0), math.Inf(1)
	for j := max(0, row); j <= min(row+1, maxHexRow(z)); j++ {
		offset := float64(j&1) / 2
		i := int(math.Floor(x - offset))
		for col := i; col <= i+1; col++ {
			dx, dy := x-float64(col)-offset, y-float64(j)*hexStride
			distance := dx*dx + dy*dy
			id := hexID(z, col, j)
			if distance < bestDistance-1e-12 || math.Abs(distance-bestDistance) <= 1e-12 && (j < best.y || j == best.y && id.x < best.x) {
				best, bestDistance = id, distance
			}
		}
	}
	return best
}

func (c mapCellID) center() mapPoint {
	if c.hex() {
		h := math.Ldexp(1, -c.zoom())
		return mapPoint{(float64(c.x) + float64(c.y&1)/2) * h, float64(c.y) * hexStride * h}
	}
	n := math.Ldexp(1, -c.z)
	return mapPoint{(float64(c.x) + .5) * n, (float64(c.y) + .5) * n}
}

func (f mapFragment) visitHexRanges(z int, visit func(mapCellID, float64, float64)) {
	n := math.Ldexp(1, z)
	x, y, u, v := f.a.x*n, f.a.y*n, f.b.x*n, f.b.y*n
	var small [12]float64
	cuts := append(small[:0], 0, 1)
	for _, axis := range [][2]float64{{2 * x, 2 * u}, {x + hexRoot3*y, u + hexRoot3*v}, {x - hexRoot3*y, u - hexRoot3*v}} {
		a, b := axis[0], axis[1]
		for edge := math.Floor(min(a, b)) + 1; edge < max(a, b); edge++ {
			cuts = append(cuts, (edge-a)/(b-a))
		}
	}
	sort.Float64s(cuts)
	var current mapCellID
	start := 0.0
	for i := 1; i < len(cuts); i++ {
		lo, hi := cuts[i-1], cuts[i]
		if hi-lo < 1e-12 {
			continue
		}
		id := hexCellFor(interpolateMap(f.a, f.b, (lo+hi)/2), z)
		if !current.hex() {
			current = id
		} else if id != current {
			visit(current, start, lo)
			current, start = id, lo
		}
	}
	visit(current, start, 1)
}

func clipHexPolygon(poly []mapPoint, b mercatorBox) []mapPoint {
	for _, wall := range [...]struct {
		xAxis, minimum bool
		edge           float64
	}{{true, true, b.minX}, {true, false, b.maxX}, {false, true, b.minY}, {false, false, b.maxY}} {
		if len(poly) == 0 {
			return nil
		}
		coordinate := func(p mapPoint) float64 {
			if wall.xAxis {
				return p.x
			}
			return p.y
		}
		points := make([]mapPoint, 0, len(poly)+1)
		prev := poly[len(poly)-1]
		for _, next := range poly {
			a, c := coordinate(prev), coordinate(next)
			prevInside := a >= wall.edge && wall.minimum || a <= wall.edge && !wall.minimum
			nextInside := c >= wall.edge && wall.minimum || c <= wall.edge && !wall.minimum
			if prevInside != nextInside {
				points = append(points, interpolateMap(prev, next, (wall.edge-a)/(c-a)))
			}
			if nextInside {
				points = append(points, next)
			}
			prev = next
		}
		poly = points
	}
	return poly
}

func hasHexArea(poly []mapPoint) bool {
	if len(poly) < 3 {
		return false
	}
	origin := poly[0]
	var area float64
	for i := 1; i+1 < len(poly); i++ {
		a, b := poly[i], poly[i+1]
		area += (a.x-origin.x)*(b.y-origin.y) - (a.y-origin.y)*(b.x-origin.x)
	}
	return math.Abs(area) > 1e-26
}

func (c mapCellID) hexPolygons(b mercatorBox) [][]mapPoint {
	h := math.Ldexp(1, -c.zoom())
	center := c.center()
	r := h * hexRadius
	var polygons [][]mapPoint
	for _, offset := range [...]float64{0, -1, 1} {
		x, y := center.x+offset, center.y
		if x+h/2 <= b.minX || x-h/2 >= b.maxX || y+r <= b.minY || y-r >= b.maxY {
			continue
		}
		poly := clipHexPolygon([]mapPoint{
			{x, y - r}, {x + h/2, y - r/2}, {x + h/2, y + r/2},
			{x, y + r}, {x - h/2, y + r/2}, {x - h/2, y - r/2},
		}, b)
		if hasHexArea(poly) {
			polygons = append(polygons, poly)
		}
	}
	return polygons
}

type mapCellGeometry [][][2]float64

func (c mapCellID) geometry() mapCellGeometry {
	if !c.hex() {
		return nil
	}
	var result mapCellGeometry
	for _, poly := range c.hexPolygons(mercatorBox{0, 0, 1, 1}) {
		ring := make([][2]float64, 0, len(poly))
		for _, point := range poly {
			latlon := geographic(point)
			p := [2]float64{latlon[1], latlon[0]}
			if len(ring) == 0 || ring[len(ring)-1] != p {
				ring = append(ring, p)
			}
		}
		if ring[0] == ring[len(ring)-1] {
			ring = ring[:len(ring)-1]
		}
		result = append(result, ring)
	}
	return result
}

func (c mapCellID) coverage() []mercatorBox {
	if !c.hex() {
		return []mercatorBox{c.box()}
	}
	var boxes []mercatorBox
	for _, poly := range c.hexPolygons(mercatorBox{0, 0, 1, 1}) {
		b := mercatorBox{1, 1, 0, 0}
		for _, p := range poly {
			b.minX, b.minY = min(b.minX, p.x), min(b.minY, p.y)
			b.maxX, b.maxY = max(b.maxX, p.x), max(b.maxY, p.y)
		}
		boxes = append(boxes, b)
	}
	return boxes
}
