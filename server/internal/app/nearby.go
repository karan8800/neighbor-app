package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strings"
	"time"
)

const nearbyMaxAge = 30 * time.Minute

// nearbyState is request-private session state. It must never replace the saved
// user fields: those still describe a public profile and may be used by admins.
type nearbyState struct {
	Context               string
	Mode                  string
	Revision              int64
	Area                  string
	Lat, Lng              sql.NullFloat64
	ObservedAt, UpdatedAt sql.NullTime
}

type nearbyPoint struct {
	Lat, Lng     sql.NullFloat64
	Area, Source string
}

func effectiveNearby(u *user) nearbyPoint {
	n := u.Nearby
	if n.Lat.Valid && n.Lng.Valid && (n.Mode == "manual" || (n.Mode == "auto" && n.ObservedAt.Valid && time.Since(n.ObservedAt.Time) <= nearbyMaxAge)) {
		source := "gps"
		if n.Mode == "manual" {
			source = "manual"
		}
		return nearbyPoint{n.Lat, n.Lng, firstOf(n.Area, "Nearby area"), source}
	}
	return nearbyPoint{u.Lat, u.Lng, u.Area, "saved"}
}

func nearbyJSON(u *user) map[string]any {
	p, n := effectiveNearby(u), u.Nearby
	m := map[string]any{"context": n.Context, "mode": firstOf(n.Mode, "auto"), "revision": n.Revision, "area": p.Area, "lat": nil, "lng": nil, "source": p.Source, "updatedAt": nil}
	if p.Lat.Valid && p.Lng.Valid {
		m["lat"], m["lng"] = p.Lat.Float64, p.Lng.Float64
	}
	if n.UpdatedAt.Valid {
		m["updatedAt"] = n.UpdatedAt.Time.UnixMilli()
	}
	return m
}

// lockNearby rechecks authentication after acquiring the lock, not just at the
// middleware snapshot. An old request cannot write after logout or replacement.
func lockNearby(ctx context.Context, tx *sql.Tx, u *user, s *session) (nearbyState, error) {
	var n nearbyState
	var revoked sql.NullTime
	var expires time.Time
	err := tx.QueryRowContext(ctx, `SELECT nearby_mode, nearby_revision, nearby_area, ST_Y(nearby_loc::geometry), ST_X(nearby_loc::geometry),
		nearby_observed_at, nearby_updated_at, revoked_at, expires_at FROM sessions WHERE token_hash=$1 AND user_id=$2 FOR UPDATE`, s.TokenHash, u.ID).
		Scan(&n.Mode, &n.Revision, &n.Area, &n.Lat, &n.Lng, &n.ObservedAt, &n.UpdatedAt, &revoked, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return n, errUnauthorized
	}
	if err != nil {
		return n, err
	}
	if revoked.Valid {
		return n, errSignedOutElsewhere
	}
	if !expires.After(time.Now()) {
		return n, errUnauthorized
	}
	n.Context = sha("nearby:" + s.TokenHash)
	return n, nil
}

func (a *App) updateNearby(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Context        string          `json:"context"`
		Mode           string          `json:"mode"`
		Revision       *int64          `json:"revision"`
		Lat            json.RawMessage `json:"lat"`
		Lng            json.RawMessage `json:"lng"`
		Area           json.RawMessage `json:"area"`
		ObservedAt     json.RawMessage `json:"observedAt"`
		AccuracyMeters json.RawMessage `json:"accuracyMeters"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if (in.Mode != "auto" && in.Mode != "manual") || in.Revision == nil || *in.Revision < 0 {
		return badRequest("Refresh your nearby area and try again.")
	}
	hasPoint := len(in.Lat) > 0 || len(in.Lng) > 0
	var lat, lng, accuracy float64
	var observedMS int64
	var area string
	// Raw fields distinguish omitted values from null: only mode + revision +
	// context is a mode change, never an incomplete or null coordinate pair.
	if hasPoint && (!nearbyValue(in.Lat, &lat) || !nearbyValue(in.Lng, &lng) || !okLatLng(lat, lng)) {
		return badRequest("Choose a valid nearby location.")
	}
	if !hasPoint && (len(in.Area) > 0 || len(in.ObservedAt) > 0 || len(in.AccuracyMeters) > 0) {
		return badRequest("Choose a nearby location or change its mode.")
	}
	if hasPoint && in.Mode == "manual" && (len(in.ObservedAt) > 0 || len(in.AccuracyMeters) > 0) {
		return badRequest("Manual locations cannot include GPS readings.")
	}
	var observed sql.NullTime
	if len(in.Area) > 0 && !nearbyValue(in.Area, &area) {
		return badRequest("Choose a valid nearby area name.")
	}
	if hasPoint && in.Mode == "auto" {
		if !nearbyValue(in.ObservedAt, &observedMS) || !nearbyValue(in.AccuracyMeters, &accuracy) || math.IsNaN(accuracy) || accuracy <= 0 || accuracy > 500 {
			return badRequest("Wait for a more accurate location and try again.")
		}
		observed = sql.NullTime{Time: time.UnixMilli(observedMS), Valid: true}
	}
	u, s := currentUser(r), currentSession(r)
	if in.Context != sha("nearby:"+s.TokenHash) {
		return conflict("location_changed", "Your nearby area changed. Refresh it and try again.")
	}
	if !a.rl.allow("nearby:"+s.TokenHash, 6, 6) {
		return errRate
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	n, err := lockNearby(ctx, tx, u, s)
	if err != nil {
		return err
	}
	if n.Revision != *in.Revision || (hasPoint && in.Mode == "auto" && n.Mode != "auto") {
		return conflict("location_changed", "Your nearby area changed. Refresh it and try again.")
	}
	now := time.Now()
	if observed.Valid {
		if observed.Time.Before(now.Add(-2*time.Minute)) || observed.Time.After(now.Add(30*time.Second)) {
			return badRequest("Get a fresh location and try again.")
		}
		if n.ObservedAt.Valid && !observed.Time.After(n.ObservedAt.Time) {
			return conflict("location_changed", "Your nearby area changed. Refresh it and try again.")
		}
	}
	n.Mode, n.Revision, n.Area, n.Lat, n.Lng, n.ObservedAt, n.UpdatedAt = in.Mode, n.Revision+1, "", sql.NullFloat64{}, sql.NullFloat64{}, observed, sql.NullTime{Time: now, Valid: true}
	if hasPoint {
		n.Lat = sql.NullFloat64{Float64: math.Round(lat*1000) / 1000, Valid: true}
		n.Lng = sql.NullFloat64{Float64: math.Round(lng*1000) / 1000, Valid: true}
		n.Area = clean(area, 60)
	}
	_, err = tx.ExecContext(ctx, `UPDATE sessions SET nearby_mode=$2,nearby_revision=$3,nearby_area=$4,
		nearby_loc=CASE WHEN $5::float8 IS NULL THEN NULL ELSE ST_SetSRID(ST_MakePoint($6::float8,$5::float8),4326)::geography END,
		nearby_observed_at=$7,nearby_updated_at=$8 WHERE token_hash=$1`, s.TokenHash, n.Mode, n.Revision, n.Area, n.Lat, n.Lng, n.ObservedAt, n.UpdatedAt)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	u.Nearby = n
	// Session location is not broadcast to other users or written to event logs.
	return ok(w, meJSON(u))
}

func nearbyValue(raw json.RawMessage, dst any) bool {
	return len(raw) > 0 && strings.TrimSpace(string(raw)) != "null" && json.Unmarshal(raw, dst) == nil
}
