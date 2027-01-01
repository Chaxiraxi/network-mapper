package main

import "testing"

func TestItineraryCityIndex(t *testing.T) {
	index, err := loadItineraryPlaces()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		place  itineraryPoint
		name   string
		nearby bool
	}{
		{itineraryPoint{46.4628, 6.8434}, "Vevey", false},
		{itineraryPoint{46.5099, 6.6307}, "Lausanne", false},
		{itineraryPoint{46.2004, 6.1470}, "Genève", false},
		{itineraryPoint{46.4695, 6.8345}, "Corseaux", false},
		{itineraryPoint{46.4300, 6.9100}, "Montreux", false},
		{itineraryPoint{47.141, 9.521}, "Vaduz", false},
		{itineraryPoint{48.85341, 2.3488}, "Paris", true},
		{itineraryPoint{-33.9289, 18.4174}, "Cape Town", true},
		{itineraryPoint{0, -35}, "", false},
	}
	for _, tc := range cases {
		got, nearby := index.find(tc.place[0], tc.place[1])
		if got != tc.name || nearby != tc.nearby {
			t.Errorf("%v: got %q, nearby=%v; want %q, nearby=%v", tc.place, got, nearby, tc.name, tc.nearby)
		}
	}
}

func TestItineraryCityPolygonHolesAndSeparateParts(t *testing.T) {
	index := &itineraryPlaces{local: make(map[[2]int32][]int), nearby: make(map[[3]int32][]localityMark)}
	index.addPolygon(localityPolygon{
		name: "Officiel",
		box:  localityBox{min: localityPoint{600000, 4600000}, max: localityPoint{600100, 4600100}},
		rings: [][]localityPoint{
			{{600000, 4600000}, {600100, 4600000}, {600100, 4600100}, {600000, 4600100}},
			{{600020, 4600020}, {600030, 4600020}, {600030, 4600030}, {600020, 4600030}},
		},
	})
	index.addPolygon(localityPolygon{
		name: "Officiel",
		box:  localityBox{min: localityPoint{600150, 4600100}, max: localityPoint{600200, 4600200}},
		rings: [][]localityPoint{
			{{600150, 4600100}, {600200, 4600100}, {600200, 4600200}, {600150, 4600200}},
		},
	})
	if got, _ := index.find(46.00025, 6.00025); got != "" {
		t.Fatalf("hole assigned %q", got)
	}
	for _, point := range []itineraryPoint{{46.00050, 6.00050}, {46.0015, 6.0017}} {
		if got, nearby := index.find(point[0], point[1]); got != "Officiel" || nearby {
			t.Fatalf("separate part %v assigned %q nearby=%v", point, got, nearby)
		}
	}
}

func BenchmarkItineraryCityLookup(b *testing.B) {
	index, err := loadItineraryPlaces()
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		index.find(46.4628, 6.8434)
		index.find(48.8582, 2.3387)
	}
}
