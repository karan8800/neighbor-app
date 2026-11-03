package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Ola Maps (Krutrim) for place search and addresses, used first when OLA_MAPS_KEY is set. Its Places
// API follows Google's shapes (predictions, place_id, structured_formatting, address_components), so it
// shares the address parsing with geo_google.go. The key stays on this server. A daily budget keeps us
// inside the free allowance; any error, an unset key or a used-up budget falls through to Google (if
// set up) and then to OpenStreetMap, so search never stops working.

func (a *App) olaOn() bool { return a.cfg.OlaMapsKey != "" }

// olaGet calls one Ola Maps endpoint. The key travels as the api_key parameter and is never logged.
func (a *App) olaGet(ctx context.Context, path string, q url.Values, out any) error {
	q.Set("api_key", a.cfg.OlaMapsKey)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.cfg.OlaMapsURL+path+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Request-Id", randToken(16))
	res, err := geoClient.Do(req)
	if err != nil {
		return errf(http.StatusBadGateway, "geo_down", "Couldn't reach place search. Check your internet and try again.")
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		slog.Warn("ola maps call failed", "status", res.StatusCode, "path", path, "body", strings.TrimSpace(string(data[:min(len(data), 300)])))
		if res.StatusCode == http.StatusNotFound {
			return errNotFound
		}
		return errf(http.StatusBadGateway, "geo_down", "Place search isn't working right now. Try again soon.")
	}
	if err := json.Unmarshal(data, out); err != nil {
		return errf(http.StatusBadGateway, "geo_down", "Place search sent something unexpected. Try again.")
	}
	return nil
}

type olaPoint struct {
	Location struct {
		Lat float64 `json:"lat"`
		Lng float64 `json:"lng"`
	} `json:"location"`
}

type olaAutocomplete struct {
	Predictions []struct {
		PlaceID              string   `json:"place_id"`
		Description          string   `json:"description"`
		DistanceMeters       float64  `json:"distance_meters"`
		Geometry             olaPoint `json:"geometry"`
		StructuredFormatting struct {
			MainText      string `json:"main_text"`
			SecondaryText string `json:"secondary_text"`
		} `json:"structured_formatting"`
	} `json:"predictions"`
}

// olaSearch returns up to 8 suggestions near the person. When Ola sends a suggestion's coordinates the
// item carries them (no second call); otherwise it carries the place id to resolve on pick.
func (a *App) olaSearch(ctx context.Context, q string, lat, lng float64, near bool) ([]map[string]any, error) {
	params := url.Values{"input": {q}, "language": {"en"}}
	if near {
		pt := ftoa(lat) + "," + ftoa(lng)
		params.Set("location", pt)
		params.Set("origin", pt)
		params.Set("radius", "30000")
	}
	var res olaAutocomplete
	if err := a.olaGet(ctx, "/places/v1/autocomplete", params, &res); err != nil {
		return nil, err
	}
	items := []map[string]any{}
	for _, p := range res.Predictions {
		name := strings.TrimSpace(firstOf(p.StructuredFormatting.MainText, strings.Split(p.Description, ",")[0]))
		if name == "" {
			continue
		}
		sub := p.StructuredFormatting.SecondaryText
		if sub == "" && strings.Contains(p.Description, ",") {
			sub = strings.TrimSpace(p.Description[strings.Index(p.Description, ",")+1:])
		}
		it := map[string]any{"n": clean(name, 80), "t": clean(sub, 120), "src": "ola"}
		if pl, pg := p.Geometry.Location.Lat, p.Geometry.Location.Lng; okLatLng(pl, pg) {
			it["lat"], it["lng"] = math.Round(pl*1e5)/1e5, math.Round(pg*1e5)/1e5
		} else if placeIDPattern.MatchString(p.PlaceID) {
			it["id"] = p.PlaceID
		} else {
			continue
		}
		if near && p.DistanceMeters > 0 {
			it["d"] = math.Round(p.DistanceMeters/100) / 10
		}
		items = append(items, it)
		if len(items) == 8 {
			break
		}
	}
	return items, nil
}

type olaAddress struct {
	Name              string            `json:"name"`
	FormattedAddress  string            `json:"formatted_address"`
	AddressComponents []googleComponent `json:"address_components"`
	Geometry          olaPoint          `json:"geometry"`
}

func olaToPlace(r olaAddress, lat, lng float64) (geoPlace, bool) {
	local, city, state, _ := googleAddress(r.AddressComponents)
	if local == "" && city == "" {
		local, city, state = addressFromText(r.FormattedAddress)
	}
	if local == "" && city == "" {
		return geoPlace{}, false
	}
	return geoPlace{
		N:     firstOf(local, city),
		T:     joinDistinct(", ", city, state),
		Label: joinDistinct(", ", local, city),
		Full:  clean(r.FormattedAddress, 160),
		City:  city,
		Lat:   math.Round(lat*1e5) / 1e5,
		Lng:   math.Round(lng*1e5) / 1e5,
	}, true
}

// addressFromText reads "…, Koramangala, Bengaluru, Karnataka, 560034, India" as the local area, the
// city and the state, for answers that come without address parts.
var trailingPIN = regexp.MustCompile(`\s+\d{6}$`) // "Karnataka 560034" -> "Karnataka"

func addressFromText(s string) (local, city, state string) {
	var parts []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(trailingPIN.ReplaceAllString(p, ""))
		if p == "" || strings.EqualFold(p, "India") || strings.Trim(p, "0123456789 ") == "" {
			continue // the country and the PIN code
		}
		parts = append(parts, p)
	}
	n := len(parts)
	if n >= 3 {
		return parts[n-3], parts[n-2], parts[n-1]
	}
	if n == 2 {
		return parts[0], parts[1], ""
	}
	return "", "", ""
}

// olaPlace looks up the coordinates and address of a picked suggestion that came without them.
func (a *App) olaPlace(ctx context.Context, id string) (geoPlace, error) {
	var res struct {
		Result olaAddress `json:"result"`
	}
	if err := a.olaGet(ctx, "/places/v1/details", url.Values{"place_id": {id}, "language": {"en"}}, &res); err != nil {
		return geoPlace{}, err
	}
	lat, lng := res.Result.Geometry.Location.Lat, res.Result.Geometry.Location.Lng
	if !okLatLng(lat, lng) {
		return geoPlace{}, errNotFound
	}
	p, found := olaToPlace(res.Result, lat, lng)
	if !found {
		p = geoPlace{Full: clean(res.Result.FormattedAddress, 160), Lat: math.Round(lat*1e5) / 1e5, Lng: math.Round(lng*1e5) / 1e5}
	}
	return p, nil
}

// olaReverse names the area at a GPS point. ok=false means "ask the next provider".
func (a *App) olaReverse(ctx context.Context, lat, lng float64) (geoPlace, bool) {
	var res struct {
		Results []olaAddress `json:"results"`
	}
	if err := a.olaGet(ctx, "/places/v1/reverse-geocode", url.Values{"latlng": {ftoa(lat) + "," + ftoa(lng)}, "language": {"en"}}, &res); err != nil {
		return geoPlace{}, false
	}
	for _, r := range res.Results {
		if p, found := olaToPlace(r, lat, lng); found {
			return p, true
		}
	}
	return geoPlace{}, false
}
