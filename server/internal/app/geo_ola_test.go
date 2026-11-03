package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

const testOlaKey = "test-ola-key-456"

// A fake Ola Maps Places API (Google-like shapes).
func fakeOlaMaps(t *testing.T, fail *atomic.Bool) (*httptest.Server, *int32) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if r.URL.Query().Get("api_key") != testOlaKey || r.Header.Get("X-Request-Id") == "" {
			t.Errorf("ola request without key or request id: %s", r.URL.Path)
		}
		if fail != nil && fail.Load() {
			http.Error(w, `{"status":"error"}`, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/places/v1/autocomplete":
			if r.URL.Query().Get("input") == "" || r.URL.Query().Get("location") == "" {
				t.Errorf("autocomplete query: %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"status":"ok","predictions":[
			  {"place_id":"ola-platform:a79ed32419962a11a588ea92b83ca78e","description":"Forum South Bengaluru, Konanakunte, Bengaluru, Karnataka","distance_meters":2340,
			   "geometry":{"location":{"lat":12.88752,"lng":77.56789}},"structured_formatting":{"main_text":"Forum South Bengaluru","secondary_text":"Konanakunte, Bengaluru, Karnataka"}},
			  {"place_id":"ola-platform:5000039498427","description":"Forum Mall, Koramangala, Bengaluru, Karnataka, 560029, India","distance_meters":4100},
			  {"place_id":"bad id","description":"Broken"}]}`)
		case "/places/v1/details":
			if r.URL.Query().Get("place_id") != "ola-platform:5000039498427" {
				http.Error(w, `{}`, http.StatusNotFound)
				return
			}
			fmt.Fprint(w, `{"status":"ok","result":{"name":"Forum Mall","formatted_address":"Forum Mall, Hosur Rd, Koramangala, Bengaluru, Karnataka 560029, India",
			  "geometry":{"location":{"lat":12.934533,"lng":77.611223}},
			  "address_components":[{"long_name":"Koramangala","types":["sublocality_level_1"]},{"long_name":"Bengaluru","types":["locality"]},{"long_name":"Karnataka","types":["administrative_area_level_1"]}]}}`)
		case "/places/v1/reverse-geocode":
			fmt.Fprint(w, `{"status":"ok","results":[{"formatted_address":"27th Main Rd, HSR Layout, Bengaluru, Karnataka, 560102, India","address_components":[]}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	return srv, &calls
}

func useOla(t *testing.T, url string, cap int) {
	t.Helper()
	testApp.cfg.OlaMapsKey, testApp.cfg.OlaMapsURL, testApp.cfg.OlaMapsDailyCap = testOlaKey, url, cap
	testApp.geoOla, testApp.geoOlaSuggest = googleBudget{}, googleBudget{}
	t.Cleanup(func() { testApp.cfg.OlaMapsKey = "" })
}

func TestOlaMapsSearchPickAndAddress(t *testing.T) {
	photon, photonCalls := fakePhoton(t)
	defer photon.Close()
	testGeoURL = photon.URL
	defer func() { testGeoURL = "" }()
	geoMem = geoCache{}
	ola, _ := fakeOlaMaps(t, nil)
	defer ola.Close()
	google, googleCalls := fakeGoogleMaps(t, nil)
	defer google.Close()

	_, client := setup(t)
	c := client("blr")
	c.login("+919876559101", 12.9121, 77.6446, "Neha")
	useOla(t, ola.URL, 100)
	useGoogle(t, google.URL, 100) // Ola comes first when both are set up

	out := c.must("GET", "/v1/geo/search?q=forum&lat=12.9121&lng=77.6446&v=2&session=sess-0001-abcd", nil)
	items := out["items"].([]any)
	if out["source"] != "ola" || len(items) != 2 {
		t.Fatalf("ola suggestions: %v", out)
	}
	withPoint, withID := items[0].(map[string]any), items[1].(map[string]any)
	if withPoint["lat"] != 12.88752 || withPoint["id"] != nil || withPoint["d"] != 2.3 || withPoint["src"] != "ola" {
		t.Fatalf("suggestion with coordinates: %v", withPoint)
	}
	if withID["id"] != "ola-platform:5000039498427" || withID["lat"] != nil || withID["n"] != "Forum Mall" || withID["t"] != "Koramangala, Bengaluru, Karnataka, 560029, India" {
		t.Fatalf("suggestion to resolve: %v", withID)
	}

	p := c.must("GET", "/v1/geo/place?src=ola&id=ola-platform:5000039498427", nil)
	if p["lat"] != 12.93453 || p["label"] != "Koramangala, Bengaluru" {
		t.Fatalf("picked ola place: %v", p)
	}
	for _, bad := range []string{"/v1/geo/place?src=ola&id=ola-platform:unknown-place", "/v1/geo/place?src=ola&id=ola-platform:..%2F..%2Fx", "/v1/geo/place?src=bing&id=ola-platform:5000039498427"} {
		if code, _ := c.do("GET", bad, nil); code != 404 {
			t.Fatalf("%s: %d", bad, code)
		}
	}

	// an address that only comes as text is still read as area + city
	rv := c.must("GET", "/v1/geo/reverse?lat=12.9121&lng=77.6446", nil)
	if rv["label"] != "HSR Layout, Bengaluru" || rv["t"] != "Bengaluru, Karnataka" {
		t.Fatalf("ola address: %v", rv)
	}
	if strings.Contains(fmt.Sprint(out, p, rv), testOlaKey) {
		t.Fatal("the Ola key reached a client")
	}
	if atomic.LoadInt32(googleCalls) != 0 || atomic.LoadInt32(photonCalls) != 0 {
		t.Fatalf("other providers were asked: google %d, osm %d", atomic.LoadInt32(googleCalls), atomic.LoadInt32(photonCalls))
	}
}

func TestOlaMapsFallsBackToGoogleThenOpenStreetMap(t *testing.T) {
	photon, _ := fakePhoton(t)
	defer photon.Close()
	testGeoURL = photon.URL
	defer func() { testGeoURL = "" }()
	geoMem = geoCache{}
	var olaDown atomic.Bool
	ola, _ := fakeOlaMaps(t, &olaDown)
	defer ola.Close()
	google, _ := fakeGoogleMaps(t, nil)
	defer google.Close()

	_, client := setup(t)
	c := client("fbd")
	c.login("+919876559111", 28.4231, 77.3381, "Shrijal")
	useOla(t, ola.URL, 100)
	olaDown.Store(true)

	// Ola down, no Google: OpenStreetMap
	if out := c.must("GET", "/v1/geo/search?q=crown&lat=28.42&lng=77.33&v=2", nil); out["source"] != nil {
		t.Fatalf("search with Ola down: %v", out)
	}
	// Ola down, Google set up: Google
	useGoogle(t, google.URL, 100)
	if out := c.must("GET", "/v1/geo/search?q=forum&lat=12.9121&lng=77.6446&v=2&session=sess-0001-abcd", nil); out["source"] != "google" {
		t.Fatalf("search falls back to Google: %v", out)
	}
	if rv := c.must("GET", "/v1/geo/reverse?lat=12.9121&lng=77.6446", nil); rv["label"] != "HSR Layout, Bengaluru" {
		t.Fatalf("address falls back to Google: %v", rv)
	}
	// Ola budget used up: a pick says to use the map
	olaDown.Store(false)
	useOla(t, ola.URL, 0)
	if code, out := c.do("GET", "/v1/geo/place?src=ola&id=ola-platform:5000039498427", nil); code != 503 || errCode(out) != "geo_busy" {
		t.Fatalf("pick past the budget: %d %v", code, out)
	}
	// Ola bills suggestions too, so the same daily cap stops Ola suggestions (Google answers instead)
	if out := c.must("GET", "/v1/geo/search?q=forum&lat=12.9121&lng=77.6446&v=2&session=sess-0001-abcd", nil); out["source"] != "google" {
		t.Fatalf("suggestions past the Ola budget: %v", out)
	}
}

func TestAddressFromText(t *testing.T) {
	for in, want := range map[string][3]string{
		"27th Main Rd, HSR Layout, Bengaluru, Karnataka, 560102, India": {"HSR Layout", "Bengaluru", "Karnataka"},
		"Sector 15, Faridabad": {"Sector 15", "Faridabad", ""},
		"India":                {"", "", ""},
		"":                     {"", "", ""},
		"Koramangala, Bengaluru, Karnataka 560034": {"Koramangala", "Bengaluru", "Karnataka"},
	} {
		l, c, s := addressFromText(in)
		if [3]string{l, c, s} != want {
			t.Errorf("%q: %q %q %q", in, l, c, s)
		}
	}
}
