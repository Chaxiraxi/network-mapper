package main

import (
	"net/http"
	"strings"
	"testing"
)

func TestItineraryTilesStaticAssetsAndPrivacyBoundary(t *testing.T) {
	for _, prefix := range []string{"", "/network"} {
		t.Run("base"+prefix, func(t *testing.T) {
			dir := t.TempDir()
			db, err := openStore(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			s := newService(db, config{basePath: prefix}, dir, true)
			defer s.stopMapIndex()

			home := serviceRequest(s, "GET", prefix+"/", "", "", nil)
			requireStatus(t, home, http.StatusOK)
			if !strings.Contains(home.Body.String(), "./assets/itinerary-tiles.js?v=") {
				t.Fatal("missing versioned, prefix-relative tile script")
			}
			asset := serviceRequest(s, "GET", prefix+"/assets/itinerary-tiles.js?v=0.11.2", "", "", nil)
			requireStatus(t, asset, http.StatusOK)
			if !strings.Contains(asset.Header().Get("Content-Type"), "javascript") {
				t.Fatal("tile script must be served as JavaScript")
			}
			for _, headers := range []http.Header{home.Header(), asset.Header()} {
				csp := headers.Get("Content-Security-Policy")
				if !strings.Contains(csp, "script-src 'self';") ||
					!strings.Contains(csp, "img-src 'self' data: https://tile.openstreetmap.org;") ||
					strings.Count(csp, "tile.openstreetmap.org") != 1 {
					t.Fatal("unexpected content security policy for tiles")
				}
				if headers.Get("Referrer-Policy") != "strict-origin-when-cross-origin" ||
					headers.Get("Cache-Control") != "no-store" || headers.Get("X-Content-Type-Options") != "nosniff" {
					t.Fatal("unexpected app response protections")
				}
			}
			for _, path := range []string{"/api/v1/itineraries", "/api/v1/itineraries/synthetic", "/api/v1/trips"} {
				r := serviceRequest(s, "GET", prefix+path, "", "", nil)
				requireStatus(t, r, http.StatusUnauthorized)
				if r.Header().Get("Cache-Control") != "no-store" {
					t.Fatal("private response could be cached")
				}
			}
		})
	}
}
