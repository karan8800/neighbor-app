package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

const testGoogleKey = "test-google-key-123"

// A fake Google Maps Platform: Places (New) autocomplete + details, and the Geocoding web service.
func fakeGoogleMaps(t *testing.T, fail *atomic.Bool) (*httptest.Server, *int32) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if fail != nil && fail.Load() {
			http.Error(w, `{"error":{"status":"UNAVAILABLE"}}`, http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/places:autocomplete":
			if r.Method != http.MethodPost || r.Header.Get("X-Goog-Api-Key") != testGoogleKey || !strings.Contains(r.Header.Get("X-Goog-FieldMask"), "placePrediction.placeId") {
				t.Errorf("autocomplete request: %s key=%q mask=%q", r.Method, r.Header.Get("X-Goog-Api-Key"), r.Header.Get("X-Goog-FieldMask"))
			}
			var in map[string]any
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &in)
			if in["sessionToken"] != "sess-0001-abcd" || fmt.Sprint(in["includedRegionCodes"]) != "[in]" || in["locationBias"] == nil {
				t.Errorf("autocomplete body: %s", b)
			}
			fmt.Fprint(w, `{"suggestions":[
			  {"placePrediction":{"placeId":"ChIJplaceForumMall01","distanceMeters":2340,"structuredFormat":{"mainText":{"text":"Forum Mall"},"secondaryText":{"text":"Koramangala, Bengaluru, Karnataka"}}}},
			  {"placePrediction":{"placeId":"bad id!","structuredFormat":{"mainText":{"text":"Broken"}}}},
			  {"queryPrediction":{"text":{"text":"forum near me"}}}]}`)
		case strings.HasPrefix(r.URL.Path, "/v1/places/"):
			if r.URL.Query().Get("sessionToken") != "sess-0001-abcd" || r.Header.Get("X-Goog-FieldMask") == "" {
				t.Errorf("details request: %s mask=%q", r.URL, r.Header.Get("X-Goog-FieldMask"))
			}
			if !strings.HasSuffix(r.URL.Path, "/ChIJplaceForumMall01") {
				http.Error(w, `{}`, http.StatusNotFound)
				return
			}
			fmt.Fprint(w, `{"id":"ChIJplaceForumMall01","formattedAddress":"Forum Mall, Hosur Rd, Koramangala, Bengaluru, Karnataka 560029, India",
			  "location":{"latitude":12.934533,"longitude":77.611223},
			  "addressComponents":[{"longText":"Koramangala","types":["sublocality_level_1","sublocality"]},{"longText":"Bengaluru","types":["locality"]},{"longText":"Karnataka","types":["administrative_area_level_1"]}]}`)
		case r.URL.Path == "/maps/api/geocode/json":
			if r.URL.Query().Get("key") != testGoogleKey || r.URL.Query().Get("latlng") == "" {
				t.Errorf("geocode request: %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"status":"OK","results":[{"formatted_address":"27th Main Rd, HSR Layout, Bengaluru, Karnataka 560102, India",
			  "address_components":[{"long_name":"27th Main Road","types":["route"]},{"long_name":"HSR Layout","types":["sublocality_level_1","sublocality","political"]},{"long_name":"Bengaluru","types":["locality","political"]},{"long_name":"Karnataka","types":["administrative_area_level_1"]}]}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	return srv, &calls
}

func useGoogle(t *testing.T, url string, cap int) {
	t.Helper()
	testApp.cfg.GoogleMapsKey, testApp.cfg.GooglePlacesURL, testApp.cfg.GoogleGeocodeURL, testApp.cfg.GoogleMapsDailyCap = testGoogleKey, url, url, cap
	testApp.geoGoogle, testApp.geoGoogleSuggest = googleBudget{}, googleBudget{}
	t.Cleanup(func() { testApp.cfg.GoogleMapsKey = "" })
}

func TestGooglePlaceSearchPickAndAddress(t *testing.T) {
	photon, photonCalls := fakePhoton(t)
	defer photon.Close()
	testGeoURL = photon.URL
	defer func() { testGeoURL = "" }()
	geoMem = geoCache{}
	google, googleCalls := fakeGoogleMaps(t, nil)
	defer google.Close()

	_, client := setup(t)
	c := client("blr")
	c.login("+919876559001", 12.9121, 77.6446, "Neha")
	useGoogle(t, google.URL, 100)

	// new clients (v=2) get Google suggestions without coordinates
	out := c.must("GET", "/v1/geo/search?q=forum&lat=12.9121&lng=77.6446&v=2&session=sess-0001-abcd", nil)
	items := out["items"].([]any)
	if out["source"] != "google" || len(items) != 1 {
		t.Fatalf("google suggestions: %v", out)
	}
	it := items[0].(map[string]any)
	if it["id"] != "ChIJplaceForumMall01" || it["n"] != "Forum Mall" || it["t"] != "Koramangala, Bengaluru, Karnataka" || it["d"] != 2.3 || it["lat"] != nil {
		t.Fatalf("suggestion: %v", it)
	}
	// older apps (no v=2) keep getting OpenStreetMap results with coordinates
	if old := c.must("GET", "/v1/geo/search?q=crown&lat=28.42&lng=77.33", nil); old["source"] != nil || old["items"].([]any)[0].(map[string]any)["lat"] == nil {
		t.Fatalf("old client search: %v", old)
	}

	// picking a suggestion resolves its coordinates and address
	p := c.must("GET", "/v1/geo/place?id=ChIJplaceForumMall01&session=sess-0001-abcd", nil)
	if p["lat"] != 12.93453 || p["lng"] != 77.61122 || p["label"] != "Koramangala, Bengaluru" || !strings.Contains(p["full"].(string), "Hosur Rd") {
		t.Fatalf("picked place: %v", p)
	}
	for _, bad := range []string{"/v1/geo/place?id=x", "/v1/geo/place?id=../../admin%2Fkeys1234", "/v1/geo/place?id=ChIJunknownPlace99&session=sess-0001-abcd"} {
		if code, _ := c.do("GET", bad, nil); code != 404 {
			t.Fatalf("%s: %d", bad, code)
		}
	}

	// addresses come from Google and are never cached (Google's terms)
	rv := c.must("GET", "/v1/geo/reverse?lat=12.9121&lng=77.6446", nil)
	if rv["label"] != "HSR Layout, Bengaluru" || rv["n"] != "HSR Layout" || rv["lat"] != 12.9121 {
		t.Fatalf("google address: %v", rv)
	}
	before := atomic.LoadInt32(googleCalls)
	c.must("GET", "/v1/geo/reverse?lat=12.9121&lng=77.6446", nil)
	if atomic.LoadInt32(googleCalls) != before+1 {
		t.Fatal("a Google address was served from cache")
	}
	if strings.Contains(fmt.Sprint(out, p, rv), testGoogleKey) {
		t.Fatal("the Google key reached a client")
	}
	if atomic.LoadInt32(photonCalls) != 1 { // only the old-client search
		t.Fatalf("OpenStreetMap was asked %d times", atomic.LoadInt32(photonCalls))
	}
}

func TestGoogleMapsFallsBackToOpenStreetMap(t *testing.T) {
	photon, _ := fakePhoton(t)
	defer photon.Close()
	testGeoURL = photon.URL
	defer func() { testGeoURL = "" }()
	geoMem = geoCache{}
	var fail atomic.Bool
	google, _ := fakeGoogleMaps(t, &fail)
	defer google.Close()

	_, client := setup(t)
	c := client("fbd")
	c.login("+919876559011", 28.4231, 77.3381, "Shrijal")

	// no key: OpenStreetMap only, and nothing to resolve
	if out := c.must("GET", "/v1/geo/search?q=crown&lat=28.42&lng=77.33&v=2", nil); out["source"] != nil {
		t.Fatalf("search without a key: %v", out)
	}
	if code, _ := c.do("GET", "/v1/geo/place?id=ChIJplaceForumMall01", nil); code != 404 {
		t.Fatalf("place lookup without a key: %d", code)
	}

	// Google down: search and addresses keep working from OpenStreetMap
	useGoogle(t, google.URL, 100)
	fail.Store(true)
	out := c.must("GET", "/v1/geo/search?q=crown&lat=28.42&lng=77.33&v=2&session=sess-0001-abcd", nil)
	if out["source"] != nil || out["items"].([]any)[0].(map[string]any)["lat"] == nil {
		t.Fatalf("fallback search: %v", out)
	}
	if rv := c.must("GET", "/v1/geo/reverse?lat=28.42312&lng=77.33811", nil); rv["label"] != "Sector 15, Faridabad" {
		t.Fatalf("fallback address: %v", rv)
	}

	// daily budget used up: addresses fall back, a pick asks to use the map
	fail.Store(false)
	useGoogle(t, google.URL, 1)
	if rv := c.must("GET", "/v1/geo/reverse?lat=12.9121&lng=77.6446", nil); rv["label"] != "HSR Layout, Bengaluru" {
		t.Fatalf("first address within budget: %v", rv)
	}
	if rv := c.must("GET", "/v1/geo/reverse?lat=28.42312&lng=77.33811", nil); rv["label"] != "Sector 15, Faridabad" {
		t.Fatalf("address after the budget: %v", rv)
	}
	if code, out := c.do("GET", "/v1/geo/place?id=ChIJplaceForumMall01&session=sess-0001-abcd", nil); code != 503 || errCode(out) != "geo_busy" {
		t.Fatalf("pick after the budget: %d %v", code, out)
	}
}

func TestGoogleAddressParts(t *testing.T) {
	local, city, state, pin := googleAddress([]googleComponent{
		{LongName: "Sector 15", Types: []string{"sublocality_level_1"}},
		{LongName: "Faridabad", Types: []string{"locality"}},
		{LongName: "Haryana", Types: []string{"administrative_area_level_1"}},
		{LongName: "121007", Types: []string{"postal_code"}},
	})
	if local != "Sector 15" || city != "Faridabad" || state != "Haryana" || pin != "121007" {
		t.Fatalf("parts: %q %q %q %q", local, city, state, pin)
	}
	var b googleBudget
	if !b.take(2) || !b.take(2) || b.take(2) || b.take(0) {
		t.Fatal("budget")
	}
}
