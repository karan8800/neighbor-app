package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

var testGeoURL string

// A fake Photon: Faridabad for reverse lookups, a mix of Indian and foreign results for search.
func fakePhoton(t *testing.T) (*httptest.Server, *int32) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if r.Header.Get("User-Agent") == "" {
			t.Error("no user agent sent to the place service")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/reverse":
			fmt.Fprint(w, `{"features":[{"geometry":{"coordinates":[77.3381,28.4231]},"properties":{"name":"Shiv Mandir","street":"Main Road","district":"Sector 15","city":"Faridabad","state":"Haryana","postcode":"121007","countrycode":"IN","type":"house","osm_key":"amenity"}}]}`)
		case "/api/":
			if !strings.Contains(r.URL.RawQuery, "lat=") {
				t.Error("search should be biased to the person's location")
			}
			fmt.Fprint(w, `{"features":[
			  {"geometry":{"coordinates":[77.3200,28.4100]},"properties":{"name":"Crown Interiorz Mall","district":"Sector 35","city":"Faridabad","state":"Haryana","countrycode":"IN","type":"house","osm_key":"shop"}},
			  {"geometry":{"coordinates":[-0.12,51.5]},"properties":{"name":"Crown Mall","city":"London","countrycode":"GB"}},
			  {"geometry":{"coordinates":[77.3200,28.4100]},"properties":{"name":"Crown Interiorz Mall","district":"Sector 35","city":"Faridabad","state":"Haryana","countrycode":"IN"}}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	return srv, &calls
}

func TestGeoReverseAndSearch(t *testing.T) {
	geo, calls := fakePhoton(t)
	defer geo.Close()
	testGeoURL = geo.URL
	defer func() { testGeoURL = "" }()
	geoMem = geoCache{} // fresh cache for this test

	_, client := setup(t)
	c := client("faridabad")
	c.login("+919876500051", 28.4231, 77.3381, "Shrijal")

	rv := c.must("GET", "/v1/geo/reverse?lat=28.42312&lng=77.33811", nil)
	if rv["label"] != "Sector 15, Faridabad" || !strings.Contains(rv["full"].(string), "Haryana") {
		t.Fatalf("reverse: %v", rv)
	}
	c.must("GET", "/v1/geo/reverse?lat=28.42312&lng=77.33811", nil) // served from cache
	if n := atomic.LoadInt32(calls); n != 1 {
		t.Fatalf("expected 1 upstream call, got %d", n)
	}

	sr := c.must("GET", "/v1/geo/search?q="+url.QueryEscape("crown mall")+"&lat=28.42&lng=77.33", nil)
	items := sr["items"].([]any)
	if len(items) != 1 { // the London result and the duplicate are dropped
		t.Fatalf("search items: %v", items)
	}
	if it := items[0].(map[string]any); it["n"] != "Crown Interiorz Mall" || it["t"] != "Sector 35, Faridabad, Haryana" {
		t.Fatalf("search item: %v", it)
	}
	if code, _ := c.do("GET", "/v1/geo/reverse?lat=999&lng=1", nil); code != 400 {
		t.Fatal("bad coordinates accepted")
	}
	// logged-out visitors can't use the place service
	anon := client("anon")
	if code, _ := anon.do("GET", "/v1/geo/search?q=mall", nil); code != 401 {
		t.Fatalf("anon search: %d", code)
	}
}
