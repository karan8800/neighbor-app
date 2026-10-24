package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/neighbor-app/server/internal/config"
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

// These handler tests intentionally need no database or real map service.
func geoTestRequest(t *testing.T, a *App, path string, reverse bool) map[string]any {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r = r.WithContext(context.WithValue(r.Context(), keyUser, &user{ID: 1}))
	w := httptest.NewRecorder()
	var err error
	if reverse {
		err = a.geoReverse(w, r)
	} else {
		err = a.geoSearch(w, r)
	}
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestGeoReverseCacheKeepsRequestedCoordinates(t *testing.T) {
	srv, calls := fakePhoton(t)
	defer srv.Close()
	a := &App{cfg: config.Config{GeoURL: srv.URL}, rl: newLimiter()}
	geoMem = geoCache{}
	geoTestRequest(t, a, "/?lat=28.42312&lng=77.33811", true)
	r := geoTestRequest(t, a, "/?lat=28.42313&lng=77.33812", true)
	if r["lat"] != 28.42313 || r["lng"] != 77.33812 {
		t.Fatalf("cached address moved selected pin: %v", r)
	}
	if atomic.LoadInt32(calls) != 1 {
		t.Fatal("nearby reverse names should share the cache")
	}
}

func TestGeoEmptyReverseIsRetried(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			fmt.Fprint(w, `{"features":[]}`)
			return
		}
		fmt.Fprint(w, `{"features":[{"geometry":{"coordinates":[77.3,28.4]},"properties":{"name":"Market gate","countrycode":"IN"}}]}`)
	}))
	defer srv.Close()
	a := &App{cfg: config.Config{GeoURL: srv.URL}, rl: newLimiter()}
	geoMem = geoCache{}
	geoTestRequest(t, a, "/?lat=28.4&lng=77.3", true)
	r := geoTestRequest(t, a, "/?lat=28.4&lng=77.3", true)
	if r["n"] != "Market gate" || calls != 2 {
		t.Fatalf("empty reverse result prevented recovery: %v (%d calls)", r, calls)
	}
}

func TestGeoMalformedProviderResponseRejected(t *testing.T) {
	for _, body := range []string{`{}`, `null`, `{"features":null}`, `{"features":[]} {"unexpected":true}`, `{"features":[]}garbage`} {
		t.Run(body, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
			defer srv.Close()
			a := &App{cfg: config.Config{GeoURL: srv.URL}, rl: newLimiter()}
			if _, err := a.photon(context.Background(), "/reverse", url.Values{}); err == nil {
				t.Fatal("malformed provider response accepted")
			}
		})
	}
}

func TestGeoSearchKeepsDistinctBranchesAndRejectsInvalidGeometry(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") != "नई दिल्ली" {
			t.Error("Unicode search was changed")
		}
		fmt.Fprint(w, `{"features":[
		 {"geometry":{"type":"Point","coordinates":[77.3,28.4]},"properties":{"name":"Market","city":"Delhi","countrycode":"IN"}},
		 {"geometry":{"type":"Point","coordinates":[77.3,28.4]},"properties":{"name":"Market","city":"Delhi","countrycode":"IN"}},
		 {"geometry":{"type":"Point","coordinates":[77.4,28.5]},"properties":{"name":"Market","city":"Delhi","countrycode":"IN"}},
		 {"geometry":{"coordinates":[77.3,90.000001]},"properties":{"name":"Invalid pole","countrycode":"IN"}},
		 {"geometry":{"type":"LineString","coordinates":[77.3,28.4]},"properties":{"name":"Wrong shape","countrycode":"IN"}},
		 {"geometry":{"coordinates":[0,0]},"properties":{"name":"Null island","countrycode":"IN"}}
		]}`)
	}))
	defer srv.Close()
	a := &App{cfg: config.Config{GeoURL: srv.URL}, rl: newLimiter()}
	geoMem = geoCache{}
	r := geoTestRequest(t, a, "/?q="+url.QueryEscape("नई दिल्ली"), false)
	items := r["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("expected both distinct branches only: %v", items)
	}
}

func TestGeoCacheSeparatesProviders(t *testing.T) {
	geoMem = geoCache{}
	for _, label := range []string{"First provider", "Replacement provider"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"features":[{"geometry":{"coordinates":[77.3,28.4]},"properties":{"name":%q,"countrycode":"IN"}}]}`, label)
		}))
		a := &App{cfg: config.Config{GeoURL: srv.URL}, rl: newLimiter()}
		r := geoTestRequest(t, a, "/?lat=28.4&lng=77.3", true)
		srv.Close()
		if r["n"] != label {
			t.Fatalf("provider change reused stale names: %v", r)
		}
	}
}
