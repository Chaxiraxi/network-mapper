package main

import (
	"encoding/json"
	"math"
	"testing"
)

func TestItineraryPlacesIndependentRecalculationAndMissingCoordinates(t *testing.T) {
	geneva := itineraryPoint{46.2004, 6.1470}
	lausanne := itineraryPoint{46.5099, 6.6307}
	group := itinerarySummary{Start: &geneva, End: &lausanne, Name: "Choix personnel"}
	group.nameEndpoints()
	if group.StartCity != "Genève" || group.EndCity != "Lausanne" || group.StartCityNearby || group.EndCityNearby || group.Name != "Choix personnel" {
		t.Fatalf("official places and custom name: %+v", group)
	}
	group.Name = ""
	group.End = &geneva
	group.nameEndpoints()
	if group.StartCity != "Genève" || group.EndCity != "Genève" || group.Name != "" {
		t.Fatalf("same-city endpoints or cleared custom name: %+v", group)
	}
	group.Start, group.End = nil, nil
	group.nameEndpoints()
	encoded, err := json.Marshal(group)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	if _, exists := fields["startCity"]; exists {
		t.Fatalf("absent start coordinate must not retain old city: %s", encoded)
	}
	if _, exists := fields["endCity"]; exists {
		t.Fatalf("absent end coordinate must not retain old city: %s", encoded)
	}
}

func TestItineraryPlacesIndependentNearbyRadius(t *testing.T) {
	index := &itineraryPlaces{local: make(map[[2]int32][]int), nearby: make(map[[3]int32][]localityMark)}
	point := localityVector(0, 0)
	index.nearby[localityNearCell(point)] = []localityMark{{name: "Localité fictive", position: point}}
	latitude := func(meters float64) float64 { return meters / localityEarthRadiusM * 180 / math.Pi }
	if name, nearby := index.find(latitude(4999), 0); name != "Localité fictive" || !nearby {
		t.Fatalf("4999 m: got %q nearby=%v", name, nearby)
	}
	if name, nearby := index.find(latitude(5001), 0); name != "" || nearby {
		t.Fatalf("5001 m must remain unknown: got %q nearby=%v", name, nearby)
	}
	if name, nearby := index.find(math.NaN(), 0); name != "" || nearby {
		t.Fatalf("invalid coordinate must not yield a locality: %q", name)
	}
}
