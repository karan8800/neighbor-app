package app

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// ---------- Segmented rides: trips, saved searches, plans, bookings ----------

const (
	maxOpenTrips  = 3
	maxOpenLegs   = 6
	tripLinger    = 3 * time.Hour // a trip stays matchable this long after it leaves (long rides)
	ridesAhead    = 20 * time.Hour
	homeRadiusKm  = 15 // where a trip or search may start, around your area
	minJourneyKm  = 0.8
	maxJourneyKm  = 200
	defaultDetour = 3.0
)

// segInfo is stored on each leg (a bike post) of a segmented journey.
type segInfo struct {
	Plan      string `json:"plan"`
	I         int    `json:"i"`
	N         int    `json:"n"`
	Trip      string `json:"trip"`
	TripTo    string `json:"tripTo"`
	Driver    string `json:"driver"`              // public id of the rider giving this leg
	OfferedBy string `json:"offeredBy,omitempty"` // set when the rider offered it (the passenger accepts)
	PickAt    int64  `json:"pickAt"`
	DropAt    int64  `json:"dropAt"`
	Door      bool   `json:"door,omitempty"`
	Vehicle   string `json:"vehicle"`
	Declined  bool   `json:"declined,omitempty"`
}

func degPad(lat, km float64) (float64, float64) {
	return km / 110.57, km / (111.32 * math.Cos(lat*math.Pi/180))
}

func roundGeo(g geoPt) geoPt { return geoPt{round5(g.Lat), round5(g.Lng)} }

func kmBetween(a, b geoPt) float64 { return haversineKm(a.Lat, a.Lng, b.Lat, b.Lng) }

// loadTrips returns open trips (with seats left) whose route box comes near the journey box.
func (a *App) loadTrips(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, from, to geoPt, after, before time.Time, padKm float64) ([]*rideTrip, error) {
	dLat, dLng := degPad((from.Lat+to.Lat)/2, padKm)
	rows, err := q.QueryContext(ctx, `
		SELECT t.id, t.public_id, t.user_id, u.public_id, u.name, t.vehicle,
		       t.seats - (SELECT COUNT(*) FROM posts p WHERE p.extra ? 'seg' AND p.extra->'seg'->>'trip' = t.public_id AND p.status = 'accepted'),
		       t.from_lat, t.from_lng, t.to_lat, t.to_lng, t.from_name, t.to_name, t.depart_at, t.max_detour_km
		FROM trips t JOIN users u ON u.id = t.user_id
		WHERE t.status = 'open' AND NOT u.paused AND t.depart_at BETWEEN $1 AND $2
		  AND GREATEST(t.from_lat, t.to_lat) >= $3 AND LEAST(t.from_lat, t.to_lat) <= $4
		  AND GREATEST(t.from_lng, t.to_lng) >= $5 AND LEAST(t.from_lng, t.to_lng) <= $6
		ORDER BY t.depart_at LIMIT 2000`, after, before,
		math.Min(from.Lat, to.Lat)-dLat, math.Max(from.Lat, to.Lat)+dLat, math.Min(from.Lng, to.Lng)-dLng, math.Max(from.Lng, to.Lng)+dLng)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*rideTrip
	for rows.Next() {
		t := &rideTrip{}
		var detour float64
		if err := rows.Scan(&t.ID, &t.Pub, &t.UserID, &t.UserPub, &t.Name, &t.Vehicle, &t.SeatsLeft, &t.From.Lat, &t.From.Lng, &t.To.Lat, &t.To.Lng,
			&t.FromName, &t.ToName, &t.Depart, &detour); err != nil {
			return nil, err
		}
		t.MaxDetourKm = detour
		out = append(out, t)
	}
	return out, rows.Err()
}

// placeName names a point ("Sector 15, Faridabad"), from the cache or the place service; "" if unknown.
func (a *App) placeName(ctx context.Context, g geoPt) string {
	key := fmt.Sprintf("r:%.4f,%.4f", g.Lat, g.Lng)
	if v, hit := geoMem.get(key); hit {
		if p, okp := v.(geoPlace); okp {
			return firstOf(p.Label, p.N)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	res, err := a.photon(ctx, "/reverse", url.Values{"lat": {ftoa(g.Lat)}, "lon": {ftoa(g.Lng)}, "limit": {"1"}})
	if err != nil || len(res.Features) == 0 {
		return ""
	}
	place := toPlace(res.Features[0].Properties, g.Lat, g.Lng)
	place.Lat, place.Lng = round5(g.Lat), round5(g.Lng)
	geoMem.put(key, place, 7*24*time.Hour)
	return firstOf(place.Label, place.N)
}

type ptIn struct {
	Lat  *float64 `json:"lat"`
	Lng  *float64 `json:"lng"`
	Name string   `json:"name"`
}

// startPoint: the given point if it's near your area, else your area.
func startPoint(u *user, p *ptIn) (geoPt, string, error) {
	near := effectiveNearby(u)
	if !near.Lat.Valid || !near.Lng.Valid {
		return geoPt{}, "", badRequest("Set your area first.")
	}
	home := geoPt{near.Lat.Float64, near.Lng.Float64}
	if p == nil || p.Lat == nil || p.Lng == nil {
		return home, firstOf(near.Area, "Your area"), nil
	}
	g := geoPt{*p.Lat, *p.Lng}
	if !okLatLng(g.Lat, g.Lng) || kmBetween(home, g) > homeRadiusKm {
		return geoPt{}, "", badRequest(fmt.Sprintf("The starting point must be within %d km of your area.", homeRadiusKm))
	}
	return roundGeo(g), firstOf(clean(p.Name, 60), "Starting point"), nil
}

func endPoint(p *ptIn) (geoPt, string, error) {
	if p == nil || p.Lat == nil || p.Lng == nil || !okLatLng(*p.Lat, *p.Lng) {
		return geoPt{}, "", badRequest("Choose where you want to go.")
	}
	return roundGeo(geoPt{*p.Lat, *p.Lng}), firstOf(clean(p.Name, 60), "Destination"), nil
}

// whenAt: an absolute time in ms, or minutes from now.
func whenAt(atMs int64, inMin int, now time.Time) (time.Time, error) {
	t := now.Add(time.Duration(inMin) * time.Minute)
	if atMs > 0 {
		t = time.UnixMilli(atMs)
	}
	if inMin < 0 || t.Before(now.Add(-5*time.Minute)) || t.After(now.Add(ridesAhead)) {
		return t, badRequest("Pick a time between now and tomorrow.")
	}
	if t.Before(now) {
		t = now
	}
	return t, nil
}

// ---------- trips ("I'm going to X at T, I can take someone along") ----------

type tripJSON struct {
	ID       string      `json:"id"`
	Vehicle  string      `json:"vehicle"`
	Seats    int         `json:"seats"`
	Left     int         `json:"seatsLeft"`
	From     geoPt       `json:"from"`
	FromName string      `json:"fromName"`
	To       geoPt       `json:"to"`
	ToName   string      `json:"toName"`
	Depart   int64       `json:"departAt"`
	Detour   float64     `json:"detourKm"`
	Note     string      `json:"note"`
	Matches  []matchJSON `json:"matches"`
}

type matchJSON struct {
	Want     string  `json:"want"`
	User     string  `json:"user"`
	Name     string  `json:"name"`
	FromName string  `json:"fromName"`
	ToName   string  `json:"toName"`
	At       int64   `json:"at"`
	PickAt   int64   `json:"pickAt"`
	Drop     geoPt   `json:"drop"`
	Km       float64 `json:"km"`
	Fare     int     `json:"fare"`
	Door     bool    `json:"door"`
	LeftKm   float64 `json:"leftKm"`
	Offered  bool    `json:"offered"`
}

type wantRow struct {
	ID       int64
	Pub      string
	UserID   int64
	UserPub  string
	Name     string
	From, To geoPt
	FromName string
	ToName   string
	At       time.Time
	Flex     time.Duration
}

func (a *App) loadWants(ctx context.Context, where string, args ...any) ([]wantRow, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT w.id, w.public_id, w.user_id, u.public_id, u.name, w.from_lat, w.from_lng, w.to_lat, w.to_lng, w.from_name, w.to_name, w.at, w.flex_min
		FROM ride_wants w JOIN users u ON u.id = w.user_id WHERE w.status = 'open' AND NOT u.paused AND `+where+` ORDER BY w.at LIMIT 500`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []wantRow
	for rows.Next() {
		var w wantRow
		var flex int
		if err := rows.Scan(&w.ID, &w.Pub, &w.UserID, &w.UserPub, &w.Name, &w.From.Lat, &w.From.Lng, &w.To.Lat, &w.To.Lng, &w.FromName, &w.ToName, &w.At, &flex); err != nil {
			return nil, err
		}
		w.Flex = time.Duration(flex) * time.Minute
		out = append(out, w)
	}
	return out, rows.Err()
}

// wantsFor lists saved searches this trip can serve (at least part of the way).
func (a *App) wantsFor(ctx context.Context, t *rideTrip, now time.Time) ([]wantRow, []rideLeg, error) {
	dLat, dLng := degPad(t.From.Lat, planSearchPadKm)
	ws, err := a.loadWants(ctx, `w.user_id <> $1 AND w.at BETWEEN $2 AND $3
		AND LEAST(w.from_lat, w.to_lat) <= $5 AND GREATEST(w.from_lat, w.to_lat) >= $4 AND LEAST(w.from_lng, w.to_lng) <= $7 AND GREATEST(w.from_lng, w.to_lng) >= $6`,
		t.UserID, t.Depart.Add(-4*time.Hour), t.Depart.Add(4*time.Hour),
		math.Min(t.From.Lat, t.To.Lat)-dLat, math.Max(t.From.Lat, t.To.Lat)+dLat, math.Min(t.From.Lng, t.To.Lng)-dLng, math.Max(t.From.Lng, t.To.Lng)+dLng)
	if err != nil {
		return nil, nil, err
	}
	var out []wantRow
	var legs []rideLeg
	for _, w := range ws {
		if leg, ok := legOn(newPlane(w.From), t, w.From, w.To, w.At, w.Flex, now); ok {
			out, legs = append(out, w), append(legs, leg)
		}
	}
	return out, legs, nil
}

// POST /v1/trips
func (a *App) createTrip(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		From     *ptIn   `json:"from"`
		To       *ptIn   `json:"to"`
		DepartAt int64   `json:"departAt"`
		InMin    int     `json:"inMin"`
		Vehicle  string  `json:"vehicle"`
		Seats    int     `json:"seats"`
		Detour   float64 `json:"detourKm"`
		Note     string  `json:"note"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), currentUser(r)
	if u.Paused {
		return errPaused
	}
	now := time.Now()
	from, fromName, err := startPoint(u, in.From)
	if err != nil {
		return err
	}
	to, toName, err := endPoint(in.To)
	if err != nil {
		return err
	}
	if d := kmBetween(from, to); d < 1 || d > maxJourneyKm {
		return badRequest("The trip must be between 1 and 200 km.")
	}
	at, err := whenAt(in.DepartAt, in.InMin, now)
	if err != nil {
		return err
	}
	if in.Vehicle != "car" {
		in.Vehicle, in.Seats = "bike", 1
	} else if in.Seats < 1 || in.Seats > 4 {
		return badRequest("A car can take 1 to 4 people.")
	}
	if in.Detour == 0 {
		in.Detour = defaultDetour
	}
	if in.Detour < 0.5 || in.Detour > 10 {
		return badRequest("Pick how far out of your way you can go (0.5 to 10 km).")
	}
	var open int
	if err := a.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM trips WHERE user_id = $1 AND status = 'open' AND depart_at > now() - interval '1 hour'`, u.ID).Scan(&open); err != nil {
		return err
	}
	if open >= maxOpenTrips {
		return conflict("limit", fmt.Sprintf("You already have %d trips planned. Remove one first.", maxOpenTrips))
	}
	if !a.rl.allow(fmt.Sprintf("trip:%d", u.ID), 3, 6) {
		return errRate
	}
	pub := newPublicID('t')
	var id int64
	if err := a.db.QueryRowContext(ctx, `INSERT INTO trips (public_id, user_id, vehicle, seats, from_lat, from_lng, from_name, to_lat, to_lng, to_name, depart_at, max_detour_km, note)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13) RETURNING id`,
		pub, u.ID, in.Vehicle, in.Seats, from.Lat, from.Lng, fromName, to.Lat, to.Lng, toName, at, in.Detour, clean(in.Note, 140)).Scan(&id); err != nil {
		return err
	}
	t := &rideTrip{ID: id, Pub: pub, UserID: u.ID, UserPub: u.PublicID, Name: u.Name, Vehicle: in.Vehicle, SeatsLeft: in.Seats, From: from, To: to,
		FromName: fromName, ToName: toName, Depart: at, MaxDetourKm: in.Detour}
	// tell the people already waiting for a ride this way
	wants, _, err := a.wantsFor(ctx, t, now)
	if err != nil {
		return err
	}
	var users []int64
	for _, wr := range wants {
		users = append(users, wr.UserID)
	}
	if len(users) > 0 {
		a.publish(context.WithoutCancel(ctx), event{Type: "ride", Post: pub, Users: users})
	}
	return ok(w, map[string]any{"ok": true, "id": pub, "matches": len(wants)})
}

// DELETE /v1/trips/{id}
func (a *App) deleteTrip(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), currentUser(r)
	pub := chi.URLParam(r, "id")
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id, owner int64
	if err := tx.QueryRowContext(ctx, `SELECT id, user_id FROM trips WHERE public_id = $1 FOR UPDATE`, pub).Scan(&id, &owner); err != nil || owner != u.ID {
		return errNotFound
	}
	var booked int
	_ = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM posts WHERE extra ? 'seg' AND extra->'seg'->>'trip' = $1 AND status = 'accepted'`, pub).Scan(&booked)
	if booked > 0 {
		return conflict("booked", "Someone is booked on this trip. Cancel that ride first.")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE trips SET status = 'closed' WHERE id = $1`, id); err != nil {
		return err
	}
	// requests still waiting on this trip can't happen any more
	rows, err := tx.QueryContext(ctx, `UPDATE posts SET status = 'closed', updated_at = now() WHERE extra ? 'seg' AND extra->'seg'->>'trip' = $1 AND status = 'open' RETURNING id, public_id`, pub)
	if err != nil {
		return err
	}
	type pp struct {
		id  int64
		pub string
	}
	var gone []pp
	for rows.Next() {
		var x pp
		if rows.Scan(&x.id, &x.pub) == nil {
			gone = append(gone, x)
		}
	}
	rows.Close()
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, g := range gone {
		a.changed(context.WithoutCancel(ctx), g.id, g.pub, false)
	}
	return ok(w, nil)
}

// GET /v1/rides: my trips (with the people they can take along) and my saved search
func (a *App) myRides(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), currentUser(r)
	now := time.Now()
	rows, err := a.db.QueryContext(ctx, `
		SELECT t.id, t.public_id, t.vehicle, t.seats, t.seats - (SELECT COUNT(*) FROM posts p WHERE p.extra ? 'seg' AND p.extra->'seg'->>'trip' = t.public_id AND p.status = 'accepted'),
		       t.from_lat, t.from_lng, t.from_name, t.to_lat, t.to_lng, t.to_name, t.depart_at, t.max_detour_km, t.note
		FROM trips t WHERE t.user_id = $1 AND t.status = 'open' AND t.depart_at > $2 ORDER BY t.depart_at LIMIT 10`, u.ID, now.Add(-tripLinger))
	if err != nil {
		return err
	}
	var trips []tripJSON
	var tr []*rideTrip
	for rows.Next() {
		var j tripJSON
		var id int64
		var at time.Time
		if err := rows.Scan(&id, &j.ID, &j.Vehicle, &j.Seats, &j.Left, &j.From.Lat, &j.From.Lng, &j.FromName, &j.To.Lat, &j.To.Lng, &j.ToName, &at, &j.Detour, &j.Note); err != nil {
			rows.Close()
			return err
		}
		j.Depart, j.Matches = ms(at), []matchJSON{}
		trips = append(trips, j)
		tr = append(tr, &rideTrip{ID: id, Pub: j.ID, UserID: u.ID, UserPub: u.PublicID, Name: u.Name, Vehicle: j.Vehicle, SeatsLeft: j.Left,
			From: j.From, To: j.To, FromName: j.FromName, ToName: j.ToName, Depart: at, MaxDetourKm: j.Detour})
	}
	rows.Close()
	for i, t := range tr {
		if t.SeatsLeft <= 0 {
			continue
		}
		wants, legs, err := a.wantsFor(ctx, t, now)
		if err != nil {
			return err
		}
		for k, wr := range wants {
			var offered bool
			_ = a.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM posts WHERE user_id = $1 AND extra ? 'seg' AND extra->'seg'->>'trip' = $2 AND status IN ('open', 'accepted'))`, wr.UserID, t.Pub).Scan(&offered)
			l := legs[k]
			trips[i].Matches = append(trips[i].Matches, matchJSON{Want: wr.Pub, User: wr.UserPub, Name: wr.Name, FromName: wr.FromName, ToName: wr.ToName,
				At: ms(wr.At), PickAt: ms(l.PickAt), Drop: roundGeo(l.Drop), Km: l.Km, Fare: l.Fare, Door: l.DoorDrop,
				LeftKm: math.Round(kmBetween(l.Drop, wr.To)*10) / 10, Offered: offered})
		}
	}
	out := map[string]any{"trips": trips}
	if trips == nil {
		out["trips"] = []tripJSON{}
	}
	ws, err := a.loadWants(ctx, `w.user_id = $1`, u.ID)
	if err != nil {
		return err
	}
	if len(ws) > 0 {
		x := ws[0]
		out["want"] = map[string]any{"id": x.Pub, "from": x.From, "fromName": x.FromName, "to": x.To, "toName": x.ToName, "at": ms(x.At), "flex": int(x.Flex.Minutes())}
	}
	return ok(w, out)
}

// ---------- plans ("take me there") ----------

type legJSON struct {
	Trip     string  `json:"trip"`
	Driver   string  `json:"driver"`
	Name     string  `json:"name"`
	Vehicle  string  `json:"vehicle"`
	TripTo   string  `json:"tripTo"`
	Pick     geoPt   `json:"pick"`
	Drop     geoPt   `json:"drop"`
	PickAt   int64   `json:"pickAt"`
	DropAt   int64   `json:"dropAt"`
	Km       float64 `json:"km"`
	Fare     int     `json:"fare"`
	Door     bool    `json:"door"`
	DetourKm float64 `json:"detourKm"`
}

type planJSON struct {
	Legs     []legJSON `json:"legs"`
	ArriveAt int64     `json:"arriveAt"`
	LeftKm   float64   `json:"leftKm"`
	Fare     int       `json:"fare"`
	Complete bool      `json:"complete"`
	Save     int       `json:"save"` // rupees saved against a bike taxi for the same journey
}

type planIn struct {
	From  *ptIn    `json:"from"`
	To    *ptIn    `json:"to"`
	At    int64    `json:"at"`
	InMin int      `json:"inMin"`
	Flex  int      `json:"flex"`
	Save  bool     `json:"save"`
	Trips []string `json:"trips"` // book: the rides of the chosen plan, in order
}

func (a *App) planInput(r *http.Request, in *planIn) (planQuery, string, string, error) {
	u := currentUser(r)
	from, fromName, err := startPoint(u, in.From)
	if err != nil {
		return planQuery{}, "", "", err
	}
	to, toName, err := endPoint(in.To)
	if err != nil {
		return planQuery{}, "", "", err
	}
	if d := kmBetween(from, to); d < minJourneyKm || d > maxJourneyKm {
		return planQuery{}, "", "", badRequest("Your destination must be between 1 and 200 km away.")
	}
	at, err := whenAt(in.At, in.InMin, time.Now())
	if err != nil {
		return planQuery{}, "", "", err
	}
	if in.Flex == 0 {
		in.Flex = 30
	}
	if in.Flex < 5 || in.Flex > 240 {
		return planQuery{}, "", "", badRequest("Pick how flexible your time is.")
	}
	return planQuery{From: from, To: to, At: at, Flex: time.Duration(in.Flex) * time.Minute, Exclude: u.ID}, fromName, toName, nil
}

func toPlanJSON(q planQuery, p ridePlan) planJSON {
	j := planJSON{ArriveAt: ms(p.ArriveAt), LeftKm: p.LeftKm, Fare: p.Fare, Complete: p.Complete}
	for _, l := range p.Legs {
		j.Legs = append(j.Legs, legJSON{Trip: l.Trip.Pub, Driver: l.Trip.UserPub, Name: l.Trip.Name, Vehicle: l.Trip.Vehicle, TripTo: l.Trip.ToName,
			Pick: roundGeo(l.Pick), Drop: roundGeo(l.Drop), PickAt: ms(l.PickAt), DropAt: ms(l.DropAt), Km: l.Km, Fare: l.Fare, Door: l.DoorDrop, DetourKm: l.Detour})
	}
	rest := 0
	if !p.Complete {
		rest = cabFare(p.LeftKm * roadFactor)
	}
	if s := cabFare(kmBetween(q.From, q.To)*roadFactor) - (p.Fare + rest); s > 0 {
		j.Save = s
	}
	return j
}

// POST /v1/rides/plan
func (a *App) planRide(w http.ResponseWriter, r *http.Request) error {
	var in planIn
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), currentUser(r)
	if !a.rl.allow(fmt.Sprintf("plan:%d", u.ID), 10, 30) {
		return errRate
	}
	q, fromName, toName, err := a.planInput(r, &in)
	if err != nil {
		return err
	}
	now := time.Now()
	trips, err := a.loadTrips(ctx, a.db, q.From, q.To, now.Add(-tripLinger), q.At.Add(q.Flex+6*time.Hour), planSearchPadKm)
	if err != nil {
		return err
	}
	plans := planRides(q, trips, now)
	out := []planJSON{}
	for _, p := range plans {
		out = append(out, toPlanJSON(q, p))
	}
	res := map[string]any{"plans": out, "directKm": math.Round(kmBetween(q.From, q.To)*roadFactor*10) / 10, "cabFare": cabFare(kmBetween(q.From, q.To) * roadFactor),
		"from": q.From, "fromName": fromName, "to": q.To, "toName": toName, "at": ms(q.At)}
	if in.Save { // keep this search so new trips going this way can find you
		if u.Paused {
			return errPaused
		}
		tx, err := a.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, `UPDATE ride_wants SET status = 'closed' WHERE user_id = $1 AND status = 'open'`, u.ID); err != nil {
			return err
		}
		wp := newPublicID('w')
		if _, err := tx.ExecContext(ctx, `INSERT INTO ride_wants (public_id, user_id, from_lat, from_lng, from_name, to_lat, to_lng, to_name, at, flex_min) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
			wp, u.ID, q.From.Lat, q.From.Lng, fromName, q.To.Lat, q.To.Lng, toName, q.At, int(q.Flex.Minutes())); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		res["want"] = wp
	}
	return ok(w, res)
}

// DELETE /v1/rides/want
func (a *App) deleteWant(w http.ResponseWriter, r *http.Request) error {
	_, err := a.db.ExecContext(r.Context(), `UPDATE ride_wants SET status = 'closed' WHERE user_id = $1 AND status = 'open'`, currentUser(r).ID)
	if err != nil {
		return err
	}
	return ok(w, nil)
}

// createLeg writes one leg as a bike post owned by the passenger, waiting for invitee to accept.
func (a *App) createLeg(ctx context.Context, tx *sql.Tx, passenger int64, plan string, i, n int, l rideLeg, pickName, dropName, invite, offeredBy string) (int64, string, error) {
	seg := segInfo{Plan: plan, I: i, N: n, Trip: l.Trip.Pub, TripTo: l.Trip.ToName, Driver: l.Trip.UserPub, OfferedBy: offeredBy,
		PickAt: ms(l.PickAt), DropAt: ms(l.DropAt), Door: l.DoorDrop, Vehicle: l.Trip.Vehicle}
	extra := map[string]any{"toName": dropName, "toLat": round5(l.Drop.Lat), "toLng": round5(l.Drop.Lng), "roadKm": l.Km, "rapido": cabFare(l.Km),
		"when": "Now", "seg": seg, "invite": invite}
	exp := l.PickAt.Add(10 * time.Minute)
	if exp.Before(time.Now().Add(15 * time.Minute)) {
		exp = time.Now().Add(15 * time.Minute)
	}
	pub := newPublicID('p')
	var id int64
	err := tx.QueryRowContext(ctx, `INSERT INTO posts (public_id, user_id, kind, loc, area, title, details, price, extra, expires_at)
		VALUES ($1, $2, 'bike', ST_SetSRID(ST_MakePoint($4, $3), 4326)::geography, $5, '', $6, $7, $8, $9) RETURNING id`,
		pub, passenger, l.Pick.Lat, l.Pick.Lng, pickName, fmt.Sprintf("Part %d of %d", i+1, n), l.Fare, jsonb(extra), exp).Scan(&id)
	return id, pub, err
}

func clock(t time.Time) string {
	loc, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		loc = time.FixedZone("IST", 19800)
	}
	return strings.ToLower(t.In(loc).Format("3:04 PM"))
}

// POST /v1/rides/book: request every ride of a plan. The plan is worked out again on the server.
func (a *App) bookRide(w http.ResponseWriter, r *http.Request) error {
	var in planIn
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), currentUser(r)
	if u.Paused {
		return errPaused
	}
	if len(in.Trips) < 1 || len(in.Trips) > maxLegs {
		return badRequest("Pick a plan.")
	}
	q, fromName, toName, err := a.planInput(r, &in)
	if err != nil {
		return err
	}
	if !a.rl.allow(fmt.Sprintf("book:%d", u.ID), 3, 6) {
		return errRate
	}
	var openLegs int
	if err := a.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM posts WHERE user_id = $1 AND extra ? 'seg' AND status IN ('open', 'accepted')`, u.ID).Scan(&openLegs); err != nil {
		return err
	}
	if openLegs+len(in.Trips) > maxOpenLegs {
		return conflict("limit", "You already have rides booked. Finish or cancel them first.")
	}
	now := time.Now()
	trips, err := a.loadTrips(ctx, a.db, q.From, q.To, now.Add(-tripLinger), q.At.Add(q.Flex+6*time.Hour), planSearchPadKm)
	if err != nil {
		return err
	}
	byPub := map[string]*rideTrip{}
	for _, t := range trips {
		byPub[t.Pub] = t
	}
	pl := newPlane(q.From)
	var legs []rideLeg
	at, ready, flex := q.From, q.At, q.Flex
	if ready.Before(now) {
		ready = now
	}
	for i, tp := range in.Trips {
		t := byPub[tp]
		if t == nil || t.UserID == u.ID || t.SeatsLeft <= 0 {
			return conflict("gone", "One of these rides isn't available any more. Search again.")
		}
		if i > 0 {
			ready, flex = legs[i-1].DropAt.Add(2*time.Minute), transferWait
		}
		l, okLeg := legOn(pl, t, at, q.To, ready, flex, now)
		if !okLeg {
			return conflict("gone", "The timing of one of these rides changed. Search again.")
		}
		legs = append(legs, l)
		at = l.Drop
	}
	names := make([]string, len(legs)+1)
	names[0] = fromName
	for i, l := range legs {
		if l.DoorDrop {
			names[i+1] = toName
		} else if n := a.placeName(ctx, l.Drop); n != "" {
			names[i+1] = n
		} else {
			names[i+1] = "On the way to " + toName
		}
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	plan := randToken(8)
	type made struct {
		id     int64
		pub    string
		driver int64
	}
	var out []made
	for i, l := range legs {
		id, pub, err := a.createLeg(ctx, tx, u.ID, plan, i, len(legs), l, names[i], names[i+1], l.Trip.UserPub, "")
		if err != nil {
			return err
		}
		body := fmt.Sprintf("🧩 Ride request: can you pick me up at %s at %s and drop me at %s? It's on your way to %s. %s for %.1f km.",
			names[i], clock(l.PickAt), names[i+1], l.Trip.ToName, rupees(l.Fare), l.Km)
		if _, err := tx.ExecContext(ctx, `INSERT INTO messages (post_id, helper_id, sender_id, body) VALUES ($1, $2, $3, $4)`, id, l.Trip.UserID, u.ID, clean(body, MsgMaxLen)); err != nil {
			return err
		}
		out = append(out, made{id, pub, l.Trip.UserID})
	}
	if _, err := tx.ExecContext(ctx, `UPDATE ride_wants SET status = 'closed' WHERE user_id = $1 AND status = 'open'`, u.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	ids := []string{}
	for _, m := range out {
		a.changed(context.WithoutCancel(ctx), m.id, m.pub, false)
		ids = append(ids, m.pub)
	}
	return ok(w, map[string]any{"ok": true, "plan": plan, "legs": ids})
}

// POST /v1/trips/{id}/offer {want}: the rider offers to take someone part of the way.
func (a *App) offerTrip(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Want string `json:"want"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), currentUser(r)
	if u.Paused {
		return errPaused
	}
	if !a.rl.allow(fmt.Sprintf("tripoffer:%d", u.ID), 5, 10) {
		return errRate
	}
	now := time.Now()
	tpub := chi.URLParam(r, "id")
	var t *rideTrip
	var owner int64
	if err := a.db.QueryRowContext(ctx, `SELECT user_id FROM trips WHERE public_id = $1 AND status = 'open'`, tpub).Scan(&owner); err != nil || owner != u.ID {
		return errNotFound
	}
	ws, err := a.loadWants(ctx, `w.public_id = $1`, in.Want)
	if err != nil {
		return err
	}
	if len(ws) == 0 {
		return conflict("gone", "This neighbor doesn't need the ride any more.")
	}
	want := ws[0]
	trips, err := a.loadTrips(ctx, a.db, want.From, want.To, now.Add(-tripLinger), now.Add(ridesAhead+tripLinger), planSearchPadKm)
	if err != nil {
		return err
	}
	for _, x := range trips {
		if x.Pub == tpub {
			t = x
		}
	}
	if t == nil || t.SeatsLeft <= 0 {
		return conflict("full", "This trip has no seats left.")
	}
	l, okLeg := legOn(newPlane(want.From), t, want.From, want.To, want.At, want.Flex, now)
	if !okLeg {
		return conflict("gone", "Your trip doesn't fit this neighbor's time or way any more.")
	}
	var dup bool
	_ = a.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM posts WHERE user_id = $1 AND extra ? 'seg' AND extra->'seg'->>'trip' = $2 AND status IN ('open', 'accepted'))`, want.UserID, tpub).Scan(&dup)
	if dup {
		return conflict("dup", "You've already offered this neighbor a ride.")
	}
	dropName := want.ToName
	if !l.DoorDrop {
		if n := a.placeName(ctx, l.Drop); n != "" {
			dropName = n
		} else {
			dropName = "On the way to " + want.ToName
		}
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	id, pub, err := a.createLeg(ctx, tx, want.UserID, randToken(8), 0, 1, l, want.FromName, dropName, want.UserPub, u.PublicID)
	if err != nil {
		return err
	}
	body := fmt.Sprintf("🛵 I'm going to %s and can take you from %s at %s to %s. %s for %.1f km. Accept it in Bike → Segmented ride.",
		t.ToName, want.FromName, clock(l.PickAt), dropName, rupees(l.Fare), l.Km)
	if _, err := tx.ExecContext(ctx, `INSERT INTO messages (post_id, helper_id, sender_id, body) VALUES ($1, $2, $3, $4)`, id, u.ID, u.ID, clean(body, MsgMaxLen)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.changed(context.WithoutCancel(ctx), id, pub, false)
	return ok(w, map[string]any{"ok": true, "id": pub})
}

// POST /v1/posts/{id}/respond {accept}: the invited person says yes or no to a leg.
func (a *App) respondLeg(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Accept bool `json:"accept"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), currentUser(r)
	if u.Paused {
		return errPaused
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := loadPost(ctx, tx, chi.URLParam(r, "id"), true)
	if err != nil {
		return err
	}
	seg := p.Extra.Seg
	if seg == nil || p.Extra.Invite != u.PublicID {
		return errNotFound
	}
	if p.Status != "open" || p.ExpiresAt.Before(time.Now()) {
		return conflict("gone", "This ride request isn't open any more.")
	}
	var driverID int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM users WHERE public_id = $1`, seg.Driver).Scan(&driverID); err != nil {
		return errNotFound
	}
	ex := p.Extra
	var body string
	if in.Accept {
		var tripID, seats int64
		var tstatus string
		if err := tx.QueryRowContext(ctx, `SELECT id, seats, status FROM trips WHERE public_id = $1 FOR UPDATE`, seg.Trip).Scan(&tripID, &seats, &tstatus); err != nil || tstatus != "open" {
			return conflict("gone", "This trip was cancelled.")
		}
		var taken int64
		_ = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM posts WHERE extra ? 'seg' AND extra->'seg'->>'trip' = $1 AND status = 'accepted'`, seg.Trip).Scan(&taken)
		if taken >= seats {
			return conflict("full", "This trip is full now.")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE posts SET status = 'accepted', helper_id = $2, deal_at = now(), updated_at = now() WHERE id = $1`, p.ID, driverID); err != nil {
			return err
		}
		if seg.OfferedBy != "" { // the passenger took a rider's offer: their search is done
			if _, err := tx.ExecContext(ctx, `UPDATE ride_wants SET status = 'closed' WHERE user_id = $1 AND status = 'open'`, p.UserID); err != nil {
				return err
			}
		}
		body = fmt.Sprintf("✅ Confirmed! Pick-up at %s at %s, drop at %s.", p.Area, clock(time.UnixMilli(seg.PickAt)), p.Extra.ToName)
	} else {
		ex.Seg.Declined = true
		if _, err := tx.ExecContext(ctx, `UPDATE posts SET status = 'closed', extra = $2, updated_at = now() WHERE id = $1`, p.ID, jsonb(ex)); err != nil {
			return err
		}
		body = "Sorry, I can't make this ride. Please find another one in Segmented ride."
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO messages (post_id, helper_id, sender_id, body) VALUES ($1, $2, $3, $4)`, p.ID, driverID, u.ID, body); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.changed(context.WithoutCancel(ctx), p.ID, p.PublicID, false)
	return ok(w, nil)
}

// POST /v1/posts/{id}/cancel-ride: either person calls off a confirmed leg (before any payment).
func (a *App) cancelRide(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), currentUser(r)
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := loadPost(ctx, tx, chi.URLParam(r, "id"), true)
	if err != nil {
		return err
	}
	if p.Extra.Seg == nil || (p.UserID != u.ID && (!p.HelperID.Valid || p.HelperID.Int64 != u.ID)) {
		return errNotFound
	}
	if p.Status != "open" && p.Status != "accepted" {
		return conflict("state", "This ride can't be cancelled now.")
	}
	if pending, err := hasOnlinePaymentReview(ctx, tx, p.ID); err != nil {
		return err
	} else if pending {
		return errPaymentReview
	}
	var payState sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT state FROM payments WHERE post_id = $1`, p.ID).Scan(&payState); err != nil && err != sql.ErrNoRows {
		return err
	}
	if payState.Valid && payState.String != "notreceived" {
		return conflict("paid", "A payment is recorded on this ride. Sort it out in chat first.")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE posts SET status = 'closed', updated_at = now() WHERE id = $1`, p.ID); err != nil {
		return err
	}
	var driverID int64
	_ = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE public_id = $1`, p.Extra.Seg.Driver).Scan(&driverID)
	who := "the passenger"
	if u.ID == driverID {
		who = "the rider"
	}
	if driverID != 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO messages (post_id, helper_id, sender_id, body) VALUES ($1, $2, $3, $4)`, p.ID, driverID, u.ID, "❌ Ride cancelled by "+who+"."); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.changed(context.WithoutCancel(ctx), p.ID, p.PublicID, false)
	return ok(w, nil)
}

// closeOldRides ends trips long gone and saved searches whose time has passed.
func (a *App) closeOldRides(ctx context.Context) error {
	if _, err := a.db.ExecContext(ctx, `UPDATE trips SET status = 'closed' WHERE status = 'open' AND depart_at < now() - $1::interval`, interval(tripLinger)); err != nil {
		return err
	}
	_, err := a.db.ExecContext(ctx, `UPDATE ride_wants SET status = 'closed' WHERE status = 'open' AND at + make_interval(mins => flex_min) < now()`)
	return err
}
