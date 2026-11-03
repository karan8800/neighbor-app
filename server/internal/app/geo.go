package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Place search and "what is this address" for the whole of India, through Photon (OpenStreetMap).
// The browser only ever talks to this server: results are cached, budgets are enforced here,
// and the outside service never sees who is asking.

type geoCache struct {
	mu sync.Mutex
	m  map[string]geoEntry
}

type geoEntry struct {
	val any
	exp time.Time
}

func (c *geoCache) get(k string) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[k]
	if !ok || time.Now().After(e.exp) {
		delete(c.m, k)
		return nil, false
	}
	return e.val, true
}

func (c *geoCache) put(k string, v any, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil || len(c.m) > 20000 {
		c.m = map[string]geoEntry{} // simple bound on memory
	}
	c.m[k] = geoEntry{val: v, exp: time.Now().Add(ttl)}
}

var (
	geoMem    geoCache
	geoClient = &http.Client{Timeout: 6 * time.Second}
)

type photonProps struct {
	Name        string `json:"name"`
	HouseNumber string `json:"housenumber"`
	Street      string `json:"street"`
	Locality    string `json:"locality"`
	District    string `json:"district"`
	City        string `json:"city"`
	County      string `json:"county"`
	State       string `json:"state"`
	Postcode    string `json:"postcode"`
	CountryCode string `json:"countrycode"`
	Type        string `json:"type"`
	OSMKey      string `json:"osm_key"`
	OSMValue    string `json:"osm_value"`
}

type photonResp struct {
	Features []struct {
		Geometry struct {
			Type        string    `json:"type"`
			Coordinates []float64 `json:"coordinates"` // lon, lat
		} `json:"geometry"`
		Properties photonProps `json:"properties"`
	} `json:"features"`
}

// geoPlace is what the website receives.
type geoPlace struct {
	N     string  `json:"n"`               // main line: "Sector 15" / "Forum Mall"
	T     string  `json:"t"`               // second line: "Faridabad, Haryana"
	Label string  `json:"label,omitempty"` // short area name for a profile: "Sector 15, Faridabad"
	Full  string  `json:"full,omitempty"`  // full address for a delivery spot
	City  string  `json:"city,omitempty"`
	Lat   float64 `json:"lat"`
	Lng   float64 `json:"lng"`
}

func joinDistinct(sep string, parts ...string) string {
	seen := map[string]bool{}
	out := []string{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		k := strings.ToLower(p)
		if p == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, p)
	}
	return strings.Join(out, sep)
}

func firstOf(v ...string) string {
	for _, s := range v {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}

var areaTypes = map[string]bool{"locality": true, "district": true, "suburb": true, "neighbourhood": true, "quarter": true, "village": true, "hamlet": true, "town": true}

func toPlace(p photonProps, lat, lng float64) geoPlace {
	city := firstOf(p.City, p.County, p.State)
	areaName := ""
	if areaTypes[p.Type] || areaTypes[p.OSMValue] || p.OSMKey == "place" {
		areaName = p.Name
	}
	local := firstOf(p.Locality, p.District, areaName, p.Street)
	street := joinDistinct(" ", p.HouseNumber, p.Street)
	main := firstOf(p.Name, street, local, city)
	g := geoPlace{
		N:     main,
		T:     joinDistinct(", ", local, city, p.State),
		Label: joinDistinct(", ", local, city),
		Full:  joinDistinct(", ", p.Name, street, local, city, p.State, p.Postcode),
		City:  city,
		Lat:   math.Round(lat*1e5) / 1e5,
		Lng:   math.Round(lng*1e5) / 1e5,
	}
	if g.T == g.N || strings.HasPrefix(g.T, g.N+", ") && local == main {
		g.T = joinDistinct(", ", city, p.State)
	}
	if g.Label == "" {
		g.Label = firstOf(main, city)
	}
	return g
}

func (a *App) photon(ctx context.Context, path string, q url.Values) (*photonResp, error) {
	if !a.rl.allow("geo:global", 40, 240) { // stay polite to the shared service
		return nil, errf(http.StatusServiceUnavailable, "geo_busy", "Place search is busy. Try again in a moment.")
	}
	q.Set("lang", "en")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.cfg.GeoURL+path+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "NeighborApp/1.0 (neighbor-app; place search for a neighbourhood help app)")
	res, err := geoClient.Do(req)
	if err != nil {
		return nil, errf(http.StatusBadGateway, "geo_down", "Couldn't reach place search. Check your internet and try again.")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, errf(http.StatusBadGateway, "geo_down", "Place search isn't working right now. Try again soon.")
	}
	// Reject truncated, oversized and trailing data, rather than caching it as "no places".
	const maxResponse = 2 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
	var out photonResp
	if err != nil || len(body) > maxResponse || json.Unmarshal(body, &out) != nil || out.Features == nil {
		return nil, errf(http.StatusBadGateway, "geo_down", "Place search sent something unexpected. Try again.")
	}
	return &out, nil
}

func latLngParams(r *http.Request) (float64, float64, bool) {
	lat, e1 := strconv.ParseFloat(r.URL.Query().Get("lat"), 64)
	lng, e2 := strconv.ParseFloat(r.URL.Query().Get("lng"), 64)
	return lat, lng, e1 == nil && e2 == nil && okLatLng(lat, lng)
}

// geoReverse turns a GPS point into a readable place name.
func (a *App) geoReverse(w http.ResponseWriter, r *http.Request) error {
	u := currentUser(r)
	lat, lng, okp := latLngParams(r)
	if !okp {
		return badRequest("Location is missing.")
	}
	// Ola Maps, then Google, when set up and within today's budget (their answers are not cached), then
	// OpenStreetMap below.
	if a.olaOn() || a.googleOn() {
		if !a.rl.allow(fmt.Sprintf("geo:%d", u.ID), 20, 40) {
			return errRate
		}
		if a.olaOn() && a.geoOla.take(a.cfg.OlaMapsDailyCap) {
			if place, found := a.olaReverse(r.Context(), lat, lng); found {
				return ok(w, place)
			}
		}
		if a.googleOn() && a.geoGoogle.take(a.cfg.GoogleMapsDailyCap) {
			if place, found := a.googleReverse(r.Context(), lat, lng); found {
				return ok(w, place)
			}
		}
	}
	key := a.cfg.GeoURL + fmt.Sprintf("|r:%.4f,%.4f", lat, lng) // share names within about 10 m, never pin coordinates
	if v, hit := geoMem.get(key); hit {
		place := v.(geoPlace)
		place.Lat, place.Lng = math.Round(lat*1e5)/1e5, math.Round(lng*1e5)/1e5
		return ok(w, place)
	}
	if !a.rl.allow(fmt.Sprintf("geo:%d", u.ID), 20, 40) {
		return errRate
	}
	res, err := a.photon(r.Context(), "/reverse", url.Values{"lat": {ftoa(lat)}, "lon": {ftoa(lng)}, "limit": {"1"}})
	if err != nil {
		return err
	}
	var place geoPlace
	for _, f := range res.Features {
		if len(f.Geometry.Coordinates) != 2 || (f.Geometry.Type != "" && f.Geometry.Type != "Point") ||
			!okLatLng(f.Geometry.Coordinates[1], f.Geometry.Coordinates[0]) {
			continue
		}
		place = toPlace(f.Properties, lat, lng)
		if place.N != "" || place.Label != "" {
			break
		}
	}
	place.Lat, place.Lng = math.Round(lat*1e5)/1e5, math.Round(lng*1e5)/1e5
	// An unmapped spot or temporary empty response must remain retryable.
	if place.N != "" || place.Label != "" {
		geoMem.put(key, place, 24*time.Hour)
	}
	return ok(w, place)
}

// geoSearch finds places in India by name, nearest to the person first.
func (a *App) geoSearch(w http.ResponseWriter, r *http.Request) error {
	u := currentUser(r)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if n := len([]rune(q)); n < 2 || n > 80 {
		return ok(w, map[string]any{"items": []geoPlace{}})
	}
	lat, lng, near := latLngParams(r)
	// Clients that can resolve a picked suggestion send v=2 and get Ola, else Google, suggestions (which may
	// come without coordinates). Older app versions keep getting OpenStreetMap results with coordinates.
	if (a.olaOn() || a.googleOn()) && r.URL.Query().Get("v") == "2" {
		if !a.rl.allow(fmt.Sprintf("geo:%d", u.ID), 20, 40) {
			return errRate
		}
		if a.olaOn() && a.geoOlaSuggest.take(a.cfg.OlaMapsDailyCap) { // Ola bills suggestions too: same cap as lookups
			items, err := a.olaSearch(r.Context(), q, lat, lng, near)
			if err == nil && len(items) > 0 {
				return ok(w, map[string]any{"items": items, "source": "ola"})
			}
		}
		if a.googleOn() && a.geoGoogleSuggest.take(5*a.cfg.GoogleMapsDailyCap) {
			items, err := a.googleSearch(r.Context(), q, r.URL.Query().Get("session"), lat, lng, near)
			if err == nil && len(items) > 0 {
				return ok(w, map[string]any{"items": items, "source": "google"})
			}
		}
	}
	key := a.cfg.GeoURL + "|s:" + strings.ToLower(q)
	params := url.Values{"q": {q}, "limit": {"15"}}
	if near {
		key += fmt.Sprintf("|%.1f,%.1f", lat, lng) // about 10 km
		params.Set("lat", ftoa(lat))
		params.Set("lon", ftoa(lng))
	}
	if v, hit := geoMem.get(key); hit {
		return ok(w, v)
	}
	if !a.rl.allow(fmt.Sprintf("geo:%d", u.ID), 20, 40) {
		return errRate
	}
	res, err := a.photon(r.Context(), "/api/", params)
	if err != nil {
		return err
	}
	items := []geoPlace{}
	seen := map[string]bool{}
	for _, f := range res.Features {
		if len(f.Geometry.Coordinates) != 2 || (f.Geometry.Type != "" && f.Geometry.Type != "Point") ||
			!okLatLng(f.Geometry.Coordinates[1], f.Geometry.Coordinates[0]) || !strings.EqualFold(f.Properties.CountryCode, "IN") {
			continue
		}
		pl := toPlace(f.Properties, f.Geometry.Coordinates[1], f.Geometry.Coordinates[0])
		if !okLatLng(pl.Lat, pl.Lng) || pl.N == "" {
			continue
		}
		// Two branches with the same name in the same city are still different destinations.
		k := strings.ToLower(pl.N+"|"+pl.T) + fmt.Sprintf("|%.5f,%.5f", pl.Lat, pl.Lng)
		if seen[k] {
			continue
		}
		seen[k] = true
		pl.Full = ""
		items = append(items, pl)
		if len(items) == 8 {
			break
		}
	}
	out := map[string]any{"items": items}
	ttl := 6 * time.Hour
	if len(items) == 0 {
		ttl = 30 * time.Second
	}
	geoMem.put(key, out, ttl)
	return ok(w, out)
}

func ftoa(f float64) string { return strconv.FormatFloat(f, 'f', 6, 64) }
