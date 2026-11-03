package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Google Maps Platform for place search and addresses, used when GOOGLE_MAPS_KEY is set.
//
// Cost design (India pricing, Nov 2026): Autocomplete in a session that ends with Place Details is
// free; Place Details Essentials and Geocoding each have 70,000 free calls a month. So the browser or
// app asks for suggestions (no coordinates), and only the one place the person picks is looked up.
// A daily budget keeps us under the free tier; past it, or on any Google error, we quietly use
// OpenStreetMap (Photon) instead, so search never stops working.
//
// Google's terms: results are not cached here (only the place the person saves is kept, as their own
// data), and screens that list Google suggestions show "Google Maps" attribution.

var (
	placeIDPattern = regexp.MustCompile(`^[A-Za-z0-9_:.-]{10,300}$`) // Google (ChIJ…) and Ola (ola-platform:…) place ids
	googleSession  = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)
)

// googleBudget counts billable Google calls per India day on this server.
type googleBudget struct {
	mu   sync.Mutex
	day  string
	used int
}

var ist = time.FixedZone("IST", 5*3600+1800)

func (b *googleBudget) take(limit int) bool {
	if limit <= 0 {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if d := time.Now().In(ist).Format("2006-01-02"); d != b.day {
		b.day, b.used = d, 0
	}
	if b.used >= limit {
		return false
	}
	b.used++
	return true
}

func (a *App) googleOn() bool { return a.cfg.GoogleMapsKey != "" }

// googleCall sends one request to Google and decodes the JSON answer. Errors are logged without the key.
func (a *App) googleCall(ctx context.Context, method, rawURL string, body any, fieldMask string, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, rd)
	if err != nil {
		return err
	}
	req.Header.Set("X-Goog-Api-Key", a.cfg.GoogleMapsKey)
	if fieldMask != "" {
		req.Header.Set("X-Goog-FieldMask", fieldMask)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := geoClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		slog.Warn("google maps call failed", "status", res.StatusCode, "path", req.URL.Path, "body", strings.TrimSpace(string(data[:min(len(data), 300)])))
		if res.StatusCode == http.StatusNotFound {
			return errNotFound // an expired or unknown place id
		}
		return errf(http.StatusBadGateway, "geo_down", "Place search isn't working right now. Try again soon.")
	}
	return json.Unmarshal(data, out)
}

type googleText struct {
	Text string `json:"text"`
}

type googleAutocomplete struct {
	Suggestions []struct {
		PlacePrediction *struct {
			PlaceID          string `json:"placeId"`
			DistanceMeters   int    `json:"distanceMeters"`
			StructuredFormat struct {
				MainText      googleText `json:"mainText"`
				SecondaryText googleText `json:"secondaryText"`
			} `json:"structuredFormat"`
		} `json:"placePrediction"`
	} `json:"suggestions"`
}

// googleSearch returns up to 8 suggestions near the person. Items carry a Google place id and no
// coordinates; the client resolves the picked one with /geo/place.
func (a *App) googleSearch(ctx context.Context, q, session string, lat, lng float64, near bool) ([]map[string]any, error) {
	body := map[string]any{"input": q, "includedRegionCodes": []string{"in"}, "languageCode": "en", "regionCode": "in"}
	if googleSession.MatchString(session) {
		body["sessionToken"] = session
	}
	if near {
		pt := map[string]float64{"latitude": lat, "longitude": lng}
		body["locationBias"] = map[string]any{"circle": map[string]any{"center": pt, "radius": 30000.0}}
		body["origin"] = pt
	}
	var res googleAutocomplete
	if err := a.googleCall(ctx, http.MethodPost, a.cfg.GooglePlacesURL+"/v1/places:autocomplete", body,
		"suggestions.placePrediction.placeId,suggestions.placePrediction.structuredFormat,suggestions.placePrediction.distanceMeters", &res); err != nil {
		return nil, err
	}
	items := []map[string]any{}
	for _, s := range res.Suggestions {
		p := s.PlacePrediction
		if p == nil || !placeIDPattern.MatchString(p.PlaceID) || strings.TrimSpace(p.StructuredFormat.MainText.Text) == "" {
			continue
		}
		it := map[string]any{"id": p.PlaceID, "n": clean(p.StructuredFormat.MainText.Text, 80), "t": clean(p.StructuredFormat.SecondaryText.Text, 120), "src": "google"}
		if near && p.DistanceMeters > 0 {
			it["d"] = math.Round(float64(p.DistanceMeters)/100) / 10 // km, one decimal
		}
		items = append(items, it)
		if len(items) == 8 {
			break
		}
	}
	return items, nil
}

type googleComponent struct {
	LongText  string   `json:"longText"`
	LongName  string   `json:"long_name"` // Geocoding API spelling
	ShortText string   `json:"shortText"`
	Types     []string `json:"types"`
}

func (c googleComponent) text() string { return firstOf(c.LongText, c.LongName) }

// googleAddress turns address parts into our place shape: a local area, the city and the state.
func googleAddress(comps []googleComponent) (local, city, state, postcode string) {
	pick := map[string]string{}
	for _, c := range comps {
		for _, t := range c.Types {
			if _, done := pick[t]; !done && c.text() != "" {
				pick[t] = c.text()
			}
		}
	}
	local = firstOf(pick["sublocality_level_1"], pick["sublocality"], pick["neighborhood"], pick["sublocality_level_2"], pick["route"])
	city = firstOf(pick["locality"], pick["administrative_area_level_3"], pick["administrative_area_level_2"])
	return local, city, pick["administrative_area_level_1"], pick["postal_code"]
}

type googleDetails struct {
	ID                    string            `json:"id"`
	FormattedAddress      string            `json:"formattedAddress"`
	ShortFormattedAddress string            `json:"shortFormattedAddress"`
	AddressComponents     []googleComponent `json:"addressComponents"`
	Location              struct {
		Latitude  float64 `json:"latitude"`
		Longitude float64 `json:"longitude"`
	} `json:"location"`
}

// googlePlace looks up the coordinates and address of the suggestion the person picked
// (Place Details Essentials; this also closes the free autocomplete session).
func (a *App) googlePlace(ctx context.Context, id, session string) (geoPlace, error) {
	q := url.Values{"languageCode": {"en"}, "regionCode": {"in"}}
	if googleSession.MatchString(session) {
		q.Set("sessionToken", session)
	}
	var d googleDetails
	if err := a.googleCall(ctx, http.MethodGet, a.cfg.GooglePlacesURL+"/v1/places/"+url.PathEscape(id)+"?"+q.Encode(), nil,
		"id,location,formattedAddress,shortFormattedAddress,addressComponents", &d); err != nil {
		return geoPlace{}, err
	}
	lat, lng := d.Location.Latitude, d.Location.Longitude
	if !okLatLng(lat, lng) {
		return geoPlace{}, errNotFound
	}
	local, city, state, _ := googleAddress(d.AddressComponents)
	return geoPlace{
		N:     firstOf(local, city),
		T:     joinDistinct(", ", city, state),
		Label: joinDistinct(", ", local, city),
		Full:  clean(d.FormattedAddress, 160),
		City:  city,
		Lat:   math.Round(lat*1e5) / 1e5,
		Lng:   math.Round(lng*1e5) / 1e5,
	}, nil
}

type googleGeocode struct {
	Status  string `json:"status"`
	Results []struct {
		FormattedAddress  string            `json:"formatted_address"`
		AddressComponents []googleComponent `json:"address_components"`
	} `json:"results"`
}

// googleReverse names the area at a GPS point (Geocoding API). ok=false means "ask OpenStreetMap".
func (a *App) googleReverse(ctx context.Context, lat, lng float64) (geoPlace, bool) {
	q := url.Values{"latlng": {ftoa(lat) + "," + ftoa(lng)}, "language": {"en"}, "region": {"in"}}
	var res googleGeocode
	// The Geocoding web service takes the key as a query parameter; googleCall also sends the header.
	if err := a.googleCall(ctx, http.MethodGet, a.cfg.GoogleGeocodeURL+"/maps/api/geocode/json?"+q.Encode()+"&key="+url.QueryEscape(a.cfg.GoogleMapsKey), nil, "", &res); err != nil {
		return geoPlace{}, false
	}
	if res.Status != "OK" || len(res.Results) == 0 {
		if res.Status != "ZERO_RESULTS" {
			slog.Warn("google geocode refused", "status", res.Status)
		}
		return geoPlace{}, false
	}
	local, city, state, postcode := googleAddress(res.Results[0].AddressComponents)
	if local == "" && city == "" {
		return geoPlace{}, false
	}
	return geoPlace{
		N:     firstOf(local, city),
		T:     joinDistinct(", ", city, state),
		Label: joinDistinct(", ", local, city),
		Full:  clean(firstOf(res.Results[0].FormattedAddress, joinDistinct(", ", local, city, state, postcode)), 160),
		City:  city,
		Lat:   math.Round(lat*1e5) / 1e5,
		Lng:   math.Round(lng*1e5) / 1e5,
	}, true
}

// geoPlaceLookup: GET /v1/geo/place?id=&session=&src= resolves a picked suggestion that came without
// coordinates. src is "ola" or "google" (default, for app 1.9.0).
func (a *App) geoPlaceLookup(w http.ResponseWriter, r *http.Request) error {
	u := currentUser(r)
	q := r.URL.Query()
	id, session, src := q.Get("id"), q.Get("session"), q.Get("src")
	if !placeIDPattern.MatchString(id) || strings.Contains(id, "..") {
		return errNotFound
	}
	var budget *googleBudget
	limit := 0
	switch src {
	case "ola":
		if !a.olaOn() {
			return errNotFound
		}
		budget, limit = &a.geoOla, a.cfg.OlaMapsDailyCap
	case "", "google":
		if !a.googleOn() {
			return errNotFound
		}
		budget, limit = &a.geoGoogle, a.cfg.GoogleMapsDailyCap
	default:
		return errNotFound
	}
	if !a.rl.allow(fmt.Sprintf("geo:%d", u.ID), 20, 40) {
		return errRate
	}
	if !budget.take(limit) {
		return errf(http.StatusServiceUnavailable, "geo_busy", "Place search is busy right now. Choose the spot on the map instead.")
	}
	var p geoPlace
	var err error
	if src == "ola" {
		p, err = a.olaPlace(r.Context(), id)
	} else {
		p, err = a.googlePlace(r.Context(), id, session)
	}
	if err != nil {
		return err
	}
	return ok(w, p)
}
