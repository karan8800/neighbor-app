package app

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/neighbor-app/server/internal/food/pricing"
)

// The rider's side of food delivery (docs/designs/food-delivery-v1.md §8.3, §8.4, §9.3).
//
// A rider is an approved row of `captains`. Every action below is the rider's own: a task is reached only
// through "the task with this id whose rider is me", so another rider gets the same 404 as for a wrong id.
// The customer's phone and address are returned only while the rider holds the order.

var (
	errNotRider       = errf(http.StatusForbidden, "not_rider", "You're not a NeighborDoor rider yet.")
	errRiderSuspended = errf(http.StatusForbidden, "rider_suspended", "Your rider account is paused. Message Support if you think that's wrong.")
	errTaskMovedOn    = conflict("wrong_step", "This delivery has moved on. Pull down to refresh.")
)

type riderRow struct {
	UserID      int64
	Number      sql.NullInt64
	Vehicle     string
	Online      bool
	LocAt       sql.NullTime
	Battery     sql.NullInt64
	BreakUntil  sql.NullTime
	PausedUntil sql.NullTime
}

// loadRider returns the caller's rider row, or refuses when they are not an approved rider.
func loadRider(ctx context.Context, q rowQueryer, me *user, lock bool) (*riderRow, error) {
	if me.Paused {
		return nil, errf(http.StatusForbidden, "paused", "Your account is paused.")
	}
	query := `SELECT c.user_id, c.number, c.status, c.vehicle, c.online, c.loc_at, c.battery_pct, c.break_until, c.offers_paused_until
		FROM captains c WHERE c.user_id = $1`
	if lock {
		query += ` FOR UPDATE`
	}
	var x riderRow
	var status string
	err := q.QueryRowContext(ctx, query, me.ID).Scan(&x.UserID, &x.Number, &status, &x.Vehicle, &x.Online, &x.LocAt, &x.Battery, &x.BreakUntil, &x.PausedUntil)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, errNotRider
	case err != nil:
		return nil, err
	case status == "suspended":
		return nil, errRiderSuspended
	case status != "approved":
		return nil, errNotRider
	}
	return &x, nil
}

func futureTime(t sql.NullTime) any {
	if !t.Valid || !t.Time.After(time.Now()) {
		return nil
	}
	return t.Time.UTC().Format(time.RFC3339)
}

func (x *riderRow) json() map[string]any {
	j := map[string]any{"vehicle": x.Vehicle, "online": x.Online, "breakUntil": futureTime(x.BreakUntil),
		"offersPausedUntil": futureTime(x.PausedUntil), "battery": nil, "number": ""}
	if x.Number.Valid {
		j["number"] = fmt.Sprintf("CPT-%d", x.Number.Int64)
	}
	if x.Battery.Valid {
		j["battery"] = x.Battery.Int64
	}
	return j
}

// ---------- what the rider sees ----------

// riderTaskJSON is the rider's view of their delivery. Addresses and phone numbers are included only while the
// task is active; the pickup code only until the food is picked up.
func (a *App) riderTaskJSON(ctx context.Context, q rowQueryer, o *foodOrderRow, t *deliveryTask, s foodSettings) (map[string]any, error) {
	var restAddress, restPhone, customerName, customerPhone string
	var restLat, restLng float64
	var itemCount int
	var seal sql.NullString
	if err := q.QueryRowContext(ctx, `SELECT r.address, r.phone, ST_Y(r.loc::geometry), ST_X(r.loc::geometry), u.name, COALESCE(u.phone, ''),
			(SELECT COALESCE(sum(x.qty), 0) FROM food_order_items x WHERE x.order_id = o.id
				AND NOT EXISTS (SELECT 1 FROM food_order_item_removals rm WHERE rm.order_item_id = x.id)),
			(SELECT p.upload_id FROM order_photos p WHERE p.order_id = o.id AND p.kind = 'seal' ORDER BY p.id DESC LIMIT 1)
		FROM food_orders o JOIN restaurants r ON r.id = o.restaurant_id JOIN users u ON u.id = o.customer_id WHERE o.id = $1`, o.ID).
		Scan(&restAddress, &restPhone, &restLat, &restLng, &customerName, &customerPhone, &itemCount, &seal); err != nil {
		return nil, err
	}
	j := map[string]any{
		"id": t.PublicID, "status": t.Status, "ref": o.ref(), "orderStatus": o.Status, "itemCount": itemCount, "distanceM": t.DistanceM,
		"pay":        map[string]any{"feePaise": t.FeePaise, "tipPaise": t.TipPaise, "waitBonusPaise": t.WaitBonusPaise},
		"restaurant": map[string]any{"name": o.RestaurantName, "address": restAddress, "lat": restLat, "lng": restLng},
		"assignedAt": nullTime(t.AssignedAt), "atRestaurantAt": nullTime(t.AtRestaurantAt), "pickedAt": nullTime(t.PickedAt),
		"arrivedAt": nullTime(t.ArrivedAt), "closedAt": nullTime(t.ClosedAt),
	}
	if !deliveryActive(t.Status) {
		return j, nil
	}
	j["restaurant"].(map[string]any)["phone"] = restPhone
	j["note"] = o.Note
	// Until the food is in the rider's hands they need only the area: the flat and the customer's phone come
	// with the pickup, so accepting an order and dropping it reveals nothing.
	drop := map[string]any{"area": o.DropArea, "lat": o.DropLat, "lng": o.DropLng}
	customer := map[string]any{"name": firstName(customerName)}
	if t.Status == "picked_up" || t.Status == "at_door" {
		drop["flat"], drop["landmark"], customer["phone"] = o.DropFlat, o.DropLandmark, customerPhone
	}
	j["drop"], j["customer"] = drop, customer
	if seal.Valid {
		j["sealPhoto"] = seal.String
	}
	switch t.Status {
	case "assigned", "at_restaurant":
		j["pickupOtp"] = t.PickupOTP // the rider reads it out; the restaurant types it
	case "at_door":
		j["callTries"] = t.CallTries
		j["notFoundAt"] = t.ArrivedAt.Time.Add(time.Duration(s.NotFoundMinutes) * time.Minute).UTC().Format(time.RFC3339)
	}
	return j, nil
}

// riderOfferJSON is the offer the rider is being asked about right now, or nil. It shows what the delivery
// pays and both distances, but not the customer's exact address.
func riderOfferJSON(ctx context.Context, q rowQueryer, riderID int64) (map[string]any, error) {
	var id, restName, restAddress, dropArea, orderStatus string
	var expires time.Time
	var promised sql.NullTime
	var fee, tip int64
	var distanceM int
	var toRestaurant float64
	err := q.QueryRowContext(ctx, `SELECT f.public_id, f.expires_at, t.fee_paise, t.tip_paise, t.distance_m, r.name, r.address, o.drop_area,
			o.status, o.promised_at, COALESCE(ST_Distance(c.loc, r.loc), 0)
		FROM delivery_offers f JOIN delivery_tasks t ON t.id = f.task_id JOIN food_orders o ON o.id = t.order_id
		JOIN restaurants r ON r.id = o.restaurant_id JOIN captains c ON c.user_id = f.rider_id
		WHERE f.rider_id = $1 AND f.result = 'open' AND f.expires_at > now()`, riderID).
		Scan(&id, &expires, &fee, &tip, &distanceM, &restName, &restAddress, &dropArea, &orderStatus, &promised, &toRestaurant)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"id": id, "expiresAt": expires.UTC().Format(time.RFC3339), "payPaise": fee + tip, "feePaise": fee, "tipPaise": tip,
		"orderStatus": orderStatus, "promisedAt": nullTime(promised),
		"restaurant": map[string]any{"name": restName, "address": restAddress}, "dropArea": dropArea,
		"toRestaurantM": int(math.Ceil(toRestaurant * roadFactor)), "distanceM": distanceM}, nil
}

const istDayStart = `(date_trunc('day', now() AT TIME ZONE 'Asia/Kolkata') AT TIME ZONE 'Asia/Kolkata')`

// GET /v1/food/rider: the rider's home screen in one call: profile, the delivery in hand, an offer waiting
// for an answer, and today's numbers from the ledger.
func (a *App) riderHome(w http.ResponseWriter, r *http.Request) error {
	me, ctx := currentUser(r), r.Context()
	if !a.rl.allow("rider:"+me.PublicID, 60, 60) {
		return errRate
	}
	rider, err := loadRider(ctx, a.db, me, false)
	if err != nil {
		return err
	}
	out := map[string]any{"rider": rider.json(), "task": nil, "offer": nil}
	var orderID int64
	err = a.db.QueryRowContext(ctx, `SELECT order_id FROM delivery_tasks WHERE rider_id = $1 AND status IN `+deliveryActiveSQL, me.ID).Scan(&orderID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		o, err := loadFoodOrder(ctx, a.db, false, `o.id = $1`, orderID)
		if err != nil {
			return err
		}
		t, err := loadDeliveryTask(ctx, a.db, false, orderID)
		if err != nil {
			return err
		}
		s, err := loadFoodSettings(ctx, a.db, false)
		if err != nil {
			return err
		}
		if t != nil && t.RiderID.Int64 == me.ID { // it may have changed hands between the two reads
			if out["task"], err = a.riderTaskJSON(ctx, a.db, o, t, s); err != nil {
				return err
			}
		}
	} else if offer, err := riderOfferJSON(ctx, a.db, me.ID); err != nil {
		return err
	} else if offer != nil {
		out["offer"] = offer
	}
	var deliveries int
	var earned int64
	if err := a.db.QueryRowContext(ctx, `SELECT count(DISTINCT order_id), COALESCE(sum(amount_paise), 0) FROM food_ledger
		WHERE party = 'rider' AND party_ref = $1 AND created_at >= `+istDayStart, me.ID).Scan(&deliveries, &earned); err != nil {
		return err
	}
	out["today"] = map[string]any{"deliveries": deliveries, "earnedPaise": earned}
	return ok(w, out)
}

// GET /v1/food/rider/earnings?after=<id>: the rider's ledger rows, newest first. What is shown here is
// exactly what will be paid.
func (a *App) riderEarnings(w http.ResponseWriter, r *http.Request) error {
	me, ctx := currentUser(r), r.Context()
	if !a.rl.allow("rider:"+me.PublicID, 60, 60) {
		return errRate
	}
	if _, err := loadRider(ctx, a.db, me, false); err != nil {
		return err
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	const page = 30
	rows, err := a.db.QueryContext(ctx, `SELECT l.id, l.kind, l.amount_paise, l.created_at, o.number FROM food_ledger l JOIN food_orders o ON o.id = l.order_id
		WHERE l.party = 'rider' AND l.party_ref = $1 AND ($2 <= 0 OR l.id < $2) ORDER BY l.id DESC LIMIT $3`, me.ID, after, page+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	next := ""
	for rows.Next() {
		var id, amount, number int64
		var kind string
		var at time.Time
		if err := rows.Scan(&id, &kind, &amount, &at, &number); err != nil {
			return err
		}
		if len(items) == page {
			next = items[len(items)-1]["id"].(string)
			break
		}
		items = append(items, map[string]any{"id": strconv.FormatInt(id, 10), "kind": kind, "amountPaise": amount,
			"ref": fmt.Sprintf("ND-%d", number), "at": at.UTC().Format(time.RFC3339)})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ok(w, map[string]any{"items": items, "next": next})
}

// ---------- online, location, break ----------

// PUT /v1/food/rider/online {online, lat, lng, battery}
func (a *App) riderSetOnline(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Online  *bool   `json:"online"`
		Lat     float64 `json:"lat"`
		Lng     float64 `json:"lng"`
		Battery *int    `json:"battery"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	me, ctx := currentUser(r), r.Context()
	if in.Online == nil {
		return badRequest("Say whether you're online.")
	}
	if !a.rl.allow("rider-online:"+me.PublicID, 6, 12) {
		return errRate
	}
	tx, err := a.begin(ctx, "rider")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rider, err := loadRider(ctx, tx, me, true)
	if err != nil {
		return err
	}
	if *in.Online {
		switch {
		case !okLatLng(in.Lat, in.Lng) || (in.Lat == 0 && in.Lng == 0):
			return badRequest("Turn on location to go online.")
		case in.Battery == nil || *in.Battery < 0 || *in.Battery > 100:
			return badRequest("We couldn't read your battery level. Please try again.")
		case *in.Battery < riderMinBatteryPct:
			return conflict("battery_low", fmt.Sprintf("Charge your phone above %d%% to go online.", riderMinBatteryPct))
		}
		if _, err := tx.ExecContext(ctx, `UPDATE captains SET online = true, loc = ST_SetSRID(ST_MakePoint($2, $3), 4326)::geography, loc_at = now(),
			battery_pct = $4, updated_at = now() WHERE user_id = $1`, me.ID, in.Lng, in.Lat, *in.Battery); err != nil {
			return err
		}
	} else {
		var number int64
		err := tx.QueryRowContext(ctx, `SELECT o.number FROM delivery_tasks t JOIN food_orders o ON o.id = t.order_id
			WHERE t.rider_id = $1 AND t.status IN `+deliveryActiveSQL, me.ID).Scan(&number)
		if err == nil {
			return conflict("has_task", fmt.Sprintf("Finish delivery ND-%d before you go offline.", number))
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if ref, err := activeJobOrder(ctx, tx, me.ID); err != nil {
			return err
		} else if ref != "" {
			return conflict("has_task", "Finish delivery "+ref+" before you go offline.")
		}
		// Offline: the location has no further use and is not kept.
		if _, err := tx.ExecContext(ctx, `UPDATE captains SET online = false, loc = NULL, loc_at = NULL, break_until = NULL, updated_at = now()
			WHERE user_id = $1`, me.ID); err != nil {
			return err
		}
	}
	if *in.Online != rider.Online {
		kind := "offline"
		if *in.Online {
			kind = "online"
		}
		if err := captainEvent(ctx, tx, me.ID, kind, "food", me.ID); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if rider, err = loadRider(ctx, a.db, me, false); err != nil {
		return err
	}
	return ok(w, map[string]any{"rider": rider.json()})
}

// PUT /v1/food/rider/loc {lat, lng, battery}: the rider app's position ping while online. One row per rider
// is updated; during a delivery a point is also kept about every 20 seconds, and the customer of that
// delivery is told at most every 5 seconds.
func (a *App) riderSetLoc(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Lat     float64 `json:"lat"`
		Lng     float64 `json:"lng"`
		Battery *int    `json:"battery"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	me, ctx := currentUser(r), r.Context()
	if !okLatLng(in.Lat, in.Lng) || (in.Lat == 0 && in.Lng == 0) || (in.Battery != nil && (*in.Battery < 0 || *in.Battery > 100)) {
		return badRequest("That location doesn't look right.")
	}
	if !a.rl.allow("rider-loc:"+me.PublicID, 10, 30) {
		return errRate
	}
	var battery any
	if in.Battery != nil {
		battery = *in.Battery
	}
	res, err := a.db.ExecContext(ctx, `UPDATE captains SET loc = ST_SetSRID(ST_MakePoint($2, $3), 4326)::geography, loc_at = now(),
		battery_pct = COALESCE($4, battery_pct) WHERE user_id = $1 AND ((status = 'approved' AND online AND NOT $5)
			OR EXISTS (SELECT 1 FROM delivery_tasks t WHERE t.rider_id = $1 AND t.status IN ('picked_up', 'at_door')))`,
		me.ID, in.Lng, in.Lat, battery, me.Paused) // a paused rider still carrying food keeps sending, so it can be handed over and tracked
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return conflict("offline", "Go online first.")
	}
	if _, err := a.db.ExecContext(ctx, `WITH due AS (
			UPDATE delivery_tasks SET last_track_at = now() WHERE rider_id = $1 AND status IN `+deliveryActiveSQL+`
				AND (last_track_at IS NULL OR last_track_at <= now() - interval '20 seconds') RETURNING id)
		INSERT INTO rider_track (task_id, rider_id, loc) SELECT id, $1, ST_SetSRID(ST_MakePoint($2, $3), 4326)::geography FROM due`,
		me.ID, in.Lng, in.Lat); err != nil {
		return err
	}
	if a.rl.allow("rider-loc-push:"+me.PublicID, 1, 12) {
		var orderPID string
		var customerID int64
		err := a.db.QueryRowContext(ctx, `SELECT o.public_id, o.customer_id FROM delivery_tasks t JOIN food_orders o ON o.id = t.order_id
			WHERE t.rider_id = $1 AND t.status IN `+deliveryActiveSQL, me.ID).Scan(&orderPID, &customerID)
		if err == nil {
			a.publish(ctx, event{Type: "food_loc", Food: orderPID, Loc: []float64{in.Lat, in.Lng}, Users: []int64{customerID}})
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	return ok(w, map[string]any{"ok": true})
}

// PUT /v1/food/rider/break {minutes: 15 | 30 | 0}: no new offers until the break ends. 0 ends it now.
func (a *App) riderBreak(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Minutes int `json:"minutes"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if in.Minutes != 0 && in.Minutes != 15 && in.Minutes != 30 {
		return badRequest("A break is 15 or 30 minutes.")
	}
	me, ctx := currentUser(r), r.Context()
	if !a.rl.allow("rider-online:"+me.PublicID, 6, 12) {
		return errRate
	}
	tx, err := a.begin(ctx, "rider")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := loadRider(ctx, tx, me, true); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE captains SET break_until = CASE WHEN $2 = 0 THEN NULL ELSE now() + make_interval(mins => $2) END,
		updated_at = now() WHERE user_id = $1`, me.ID, in.Minutes); err != nil {
		return err
	}
	if err := captainEvent(ctx, tx, me.ID, "break", strconv.Itoa(in.Minutes)+" min", me.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	rider, err := loadRider(ctx, a.db, me, false)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"rider": rider.json()})
}

// ---------- answering an offer ----------

var errOfferGone = conflict("offer_gone", "This offer has ended.")

// POST /v1/food/rider/offers/{id} {action: accept | decline}
func (a *App) riderOfferAction(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Action string `json:"action"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if in.Action != "accept" && in.Action != "decline" {
		return badRequest("Unknown action.")
	}
	me, ctx := currentUser(r), r.Context()
	if !a.rl.allow("rider-act:"+me.PublicID, 60, 60) {
		return errRate
	}
	tx, err := a.begin(ctx, "rider")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// The order row is locked first, as in every transition; the offer is the rider's own or it is a 404.
	o, err := loadFoodOrder(ctx, tx, true, `o.id = (SELECT t.order_id FROM delivery_offers f JOIN delivery_tasks t ON t.id = f.task_id
		WHERE f.public_id = $1 AND f.rider_id = $2)`, chi.URLParam(r, "id"), me.ID)
	if err != nil {
		return err
	}
	t, err := loadDeliveryTask(ctx, tx, true, o.ID)
	if err != nil || t == nil {
		return errors.Join(err, errNotFound)
	}
	var offerID int64
	var result string
	var live bool
	if err := tx.QueryRowContext(ctx, `SELECT id, result, expires_at > now() FROM delivery_offers WHERE public_id = $1 AND rider_id = $2 FOR UPDATE`,
		chi.URLParam(r, "id"), me.ID).Scan(&offerID, &result, &live); err != nil {
		return err
	}
	s, err := loadFoodSettings(ctx, tx, false)
	if err != nil {
		return err
	}
	if in.Action == "decline" {
		if result == "open" {
			if _, err := tx.ExecContext(ctx, `UPDATE delivery_offers SET result = 'declined', answered_at = now() WHERE id = $1`, offerID); err != nil {
				return err
			}
			if t.Status == "searching" && (o.Status == "accepted" || o.Status == "ready") {
				if err := a.offerNextTx(ctx, tx, o, t, s); err != nil {
					return err
				}
			}
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		a.foodChanged(ctx, o.ID)
		return ok(w, map[string]any{"task": nil})
	}
	if result == "accepted" && t.RiderID.Valid && t.RiderID.Int64 == me.ID && deliveryActive(t.Status) {
		out, err := a.riderTaskJSON(ctx, tx, o, t, s) // a second tap on Accept changes nothing
		if err != nil {
			return err
		}
		return ok(w, map[string]any{"task": out})
	}
	if result != "open" || !live || t.Status != "searching" || (o.Status != "accepted" && o.Status != "ready") {
		return errOfferGone
	}
	rider, err := loadRider(ctx, tx, me, false) // no captain lock here: the order is held, and captains are only ever claimed with SKIP LOCKED after it
	if err != nil {
		return err
	}
	if !rider.Online {
		return conflict("offline", "Go online to take deliveries.")
	}
	if ref, err := activeJobOrder(ctx, tx, me.ID); err != nil {
		return err
	} else if ref != "" {
		return conflict("has_task", "Finish delivery "+ref+" first.")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE delivery_offers SET result = 'accepted', answered_at = now() WHERE id = $1`, offerID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE delivery_tasks SET status = 'assigned', rider_id = $2, assigned_at = now(), updated_at = now() WHERE id = $1`,
		t.ID, me.ID); err != nil {
		if isUniqueViolation(err) {
			return conflict("has_task", "Finish the delivery you already have first.")
		}
		return err
	}
	t.Status, t.RiderID, t.AssignedAt = "assigned", sql.NullInt64{Int64: me.ID, Valid: true}, sql.NullTime{Time: time.Now(), Valid: true}
	out, err := a.riderTaskJSON(ctx, tx, o, t, s)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.foodChanged(ctx, o.ID)
	return ok(w, map[string]any{"task": out})
}

// ---------- the delivery itself ----------

// riderNearTx reports whether the rider's last known position is fresh and within riderNearM of the
// restaurant ("restaurant") or of the customer's door ("drop") of this order. The server decides this, so a
// tap from far away cannot start the waiting clock.
func riderNearTx(ctx context.Context, tx *sql.Tx, riderID int64, o *foodOrderRow, place string) (bool, error) {
	target := `(SELECT loc FROM restaurants WHERE id = $2)`
	arg := o.RestaurantID
	if place == "drop" {
		target, arg = `(SELECT drop_loc FROM food_orders WHERE id = $2)`, o.ID
	}
	var near bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM captains c WHERE c.user_id = $1 AND c.loc IS NOT NULL
		AND c.loc_at > now() - make_interval(secs => $3) AND ST_DWithin(c.loc, `+target+`, $4))`, riderID, arg, riderNearFreshSecs, riderNearM).Scan(&near)
	return near, err
}

func otpLockedErr(until sql.NullTime) error {
	if until.Valid && until.Time.After(time.Now()) {
		return conflict("otp_locked", "Too many wrong codes. Wait 2 minutes and try again, or use Help.")
	}
	return nil
}

func otpEqual(given, want string) bool {
	return len(given) == len(want) && subtle.ConstantTimeCompare([]byte(given), []byte(want)) == 1
}

// otpWrongTx counts a wrong hand-over code on the task; the third locks entry for two minutes and starts a
// fresh count. which is "pickup" or "delivery" (a fixed word, never user input). The caller must commit so
// the count is kept, then return the first value to the user.
func otpWrongTx(ctx context.Context, tx *sql.Tx, taskID int64, which string) (error, error) {
	msg := "That code is wrong. Ask the rider to read it again."
	if which == "delivery" {
		msg = "That code is wrong. Ask the customer for the 4-digit code on their order."
	}
	var tries int
	if err := tx.QueryRowContext(ctx, `UPDATE delivery_tasks SET `+which+`_tries = `+which+`_tries + 1, updated_at = now() WHERE id = $1
		RETURNING `+which+`_tries`, taskID).Scan(&tries); err != nil {
		return nil, err
	}
	if tries < deliveryOTPTries {
		return conflict("otp_wrong", msg), nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE delivery_tasks SET `+which+`_tries = 0, `+which+`_locked_until = now() + make_interval(secs => $2) WHERE id = $1`,
		taskID, int(deliveryOTPLockFor.Seconds())); err != nil {
		return nil, err
	}
	return conflict("otp_locked", "Too many wrong codes. Wait 2 minutes and try again, or use Help."), nil
}

// addOrderPhotoTx attaches a photo to an order as evidence. The photo must be the user's own upload, taken for
// this order (uploaded after the kitchen accepted it) and not used for anything else: an old picture of some
// other sealed bag proves nothing. The unique index on order_photos.upload_id is the final guard.
func (a *App) addOrderPhotoTx(ctx context.Context, tx *sql.Tx, o *foodOrderRow, kind, uploadID string, by int64, note string) error {
	if !uploadIDRe.MatchString(uploadID) {
		return badRequest("Take the photo again.")
	}
	var fresh bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM uploads WHERE id = $1 AND user_id = $2 AND mime LIKE 'image/%' AND NOT used
		AND created_at >= $3)`, uploadID, by, o.AcceptedAt.Time).Scan(&fresh); err != nil {
		return err
	}
	if !fresh || !o.AcceptedAt.Valid {
		return badRequest("Take a new photo of this order's bag.")
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO order_photos (order_id, kind, upload_id, by_id, note) VALUES ($1, $2, $3, $4, $5)`,
		o.ID, kind, uploadID, by, note); err != nil {
		return err
	}
	return markUsed(ctx, tx, by, []string{uploadID}, false)
}

// POST /v1/food/rider/tasks/{id} {action, otp, photoId, note}
//
//	at_restaurant  the rider reached the kitchen (checked against their position)
//	seal_problem   the bag is not sealed properly: photo + note, the kitchen must seal and photograph it again
//	arrived        the rider reached the customer's door (checked against their position)
//	called         the rider called the customer from the door
//	deliver        hand over with the customer's 4-digit code
//	not_found      after the wait at the door and two calls
//	refused        the customer refused the bag: photo + note, full refund, staff review
//	drop           give the order back before pickup, with a reason
func (a *App) riderTaskAction(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Action  string `json:"action"`
		OTP     string `json:"otp"`
		PhotoID string `json:"photoId"`
		Note    string `json:"note"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	note := clean(in.Note, 200)
	needsNote := in.Action == "seal_problem" || in.Action == "refused" || in.Action == "drop"
	if needsNote && len([]rune(note)) < 3 {
		return badRequest("Tell us what happened, in a few words.")
	}
	if (in.Action == "seal_problem" || in.Action == "refused") && !uploadIDRe.MatchString(in.PhotoID) {
		return badRequest("Take a photo of the bag first.")
	}
	me, ctx := currentUser(r), r.Context()
	if !a.rl.allow("rider-act:"+me.PublicID, 60, 60) {
		return errRate
	}
	tx, err := a.begin(ctx, "rider")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	o, err := loadFoodOrder(ctx, tx, true, `o.id = (SELECT order_id FROM delivery_tasks WHERE public_id = $1 AND rider_id = $2)`, chi.URLParam(r, "id"), me.ID)
	if err != nil {
		return err
	}
	t, err := loadDeliveryTask(ctx, tx, true, o.ID)
	if err != nil {
		return err
	}
	if t == nil || !t.RiderID.Valid || t.RiderID.Int64 != me.ID {
		return errNotFound
	}
	if !deliveryActive(t.Status) {
		return conflict("wrong_step", "This delivery has ended.")
	}
	// A rider who was paused while carrying food must still be able to hand it over.
	if _, err := loadRider(ctx, tx, me, false); err != nil && t.Status != "picked_up" && t.Status != "at_door" {
		return err
	}
	s, err := loadFoodSettings(ctx, tx, false)
	if err != nil {
		return err
	}
	var notes []func() error // notifications, queued in this transaction once the change is made
	push := func(users []int64, n pushNote) {
		notes = append(notes, func() error { return a.enqueuePushTx(ctx, tx, users, n) })
	}
	refunds := false
	switch in.Action {
	case "at_restaurant":
		if t.Status != "assigned" {
			return errTaskMovedOn
		}
		if near, err := riderNearTx(ctx, tx, me.ID, o, "restaurant"); err != nil {
			return err
		} else if !near {
			return conflict("not_there", "You're not at the restaurant yet. Tap again when you reach it.")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE delivery_tasks SET status = 'at_restaurant', at_restaurant_at = now(), updated_at = now() WHERE id = $1`, t.ID); err != nil {
			return err
		}
		t.Status, t.AtRestaurantAt = "at_restaurant", sql.NullTime{Time: time.Now(), Valid: true}
		staff, err := restaurantStaffIDs(ctx, tx, o.RestaurantID)
		if err != nil {
			return err
		}
		push(staff, foodNote(o, "Rider is here for "+o.ref(), "Hand over the sealed bag and enter the rider's code."))
	case "seal_problem":
		if t.Status != "at_restaurant" || o.Status != "ready" {
			return errTaskMovedOn
		}
		if err := a.addOrderPhotoTx(ctx, tx, o, "seal_problem", in.PhotoID, me.ID, note); err != nil {
			return err
		}
		// Back to the kitchen: "Ready" needs a new seal photo.
		if _, err := tx.ExecContext(ctx, `UPDATE food_orders SET status = 'accepted', ready_at = NULL, updated_at = now() WHERE id = $1`, o.ID); err != nil {
			return err
		}
		o.Status, o.ReadyAt = "accepted", sql.NullTime{}
		staff, err := restaurantStaffIDs(ctx, tx, o.RestaurantID)
		if err != nil {
			return err
		}
		push(staff, foodNote(o, "Seal problem on "+o.ref(), "The rider can't take the bag like this. Seal it again and take a new photo."))
	case "arrived":
		if t.Status != "picked_up" {
			return errTaskMovedOn
		}
		if near, err := riderNearTx(ctx, tx, me.ID, o, "drop"); err != nil {
			return err
		} else if !near {
			return conflict("not_there", "You're not at the customer's address yet. Tap again when you reach it.")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE delivery_tasks SET status = 'at_door', arrived_at = now(), updated_at = now() WHERE id = $1`, t.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE food_orders SET status = 'arrived', arrived_at = now(), updated_at = now() WHERE id = $1`, o.ID); err != nil {
			return err
		}
		now := sql.NullTime{Time: time.Now(), Valid: true}
		t.Status, t.ArrivedAt, o.Status, o.ArrivedAt = "at_door", now, "arrived", now
		push([]int64{o.CustomerID}, foodNote(o, "Your rider is at the door", "Tell the rider the 4-digit code on your order "+o.ref()+"."))
	case "called":
		if t.Status != "at_door" {
			return errTaskMovedOn
		}
		if t.LastCallAt.Valid && time.Since(t.LastCallAt.Time) < riderCallGap {
			return conflict("call_wait", "Give the customer a couple of minutes, then call again.")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE delivery_tasks SET call_tries = LEAST(call_tries + 1, 20), last_call_at = now(), updated_at = now() WHERE id = $1`, t.ID); err != nil {
			return err
		}
		t.CallTries++
		push([]int64{o.CustomerID}, foodNote(o, "Your rider is calling you", "Please pick up, or come to the door for order "+o.ref()+"."))
	case "deliver":
		if t.Status != "at_door" && t.Status != "picked_up" {
			return errTaskMovedOn
		}
		if err := otpLockedErr(t.DeliveryLockedUntil); err != nil {
			return err
		}
		if !otpEqual(in.OTP, t.DeliveryOTP) {
			wrong, err := otpWrongTx(ctx, tx, t.ID, "delivery")
			if err != nil {
				return err
			}
			if err := tx.Commit(); err != nil {
				return err
			}
			return wrong
		}
		if err := a.closeFoodOrderTx(ctx, tx, o, "delivered", "", "", pricing.EndDelivered, &me.ID); err != nil {
			return err
		}
		push([]int64{o.CustomerID}, foodNote(o, "Delivered", "Enjoy your food from "+o.RestaurantName+"!"))
	case "not_found":
		if t.Status != "at_door" {
			return errTaskMovedOn
		}
		if t.CallTries < 2 {
			return conflict("call_first", "Call the customer twice before you mark this.")
		}
		if left := time.Until(t.ArrivedAt.Time.Add(time.Duration(s.NotFoundMinutes) * time.Minute)); left > 0 {
			return conflict("wait_more", fmt.Sprintf("Please wait %d more minutes at the door.", int(left.Minutes())+1))
		}
		if near, err := riderNearTx(ctx, tx, me.ID, o, "drop"); err != nil {
			return err
		} else if !near {
			return conflict("not_there", "You need to be at the customer's address to mark this.")
		}
		if err := a.closeFoodOrderTx(ctx, tx, o, "not_found", "", "The rider waited at the door and called, but could not find the customer.",
			pricing.EndDelivered, &me.ID); err != nil {
			return err
		}
		push([]int64{o.CustomerID}, foodNote(o, "We couldn't find you", "Your rider waited and called for order "+o.ref()+". It can't be refunded."))
		ops, err := foodOpsIDs(ctx, tx)
		if err != nil {
			return err
		}
		push(ops, foodNote(o, "Customer not found · "+o.ref(), "The rider waited and called. Please check this order."))
	case "refused":
		if t.Status != "at_door" {
			return errTaskMovedOn
		}
		if err := a.addOrderPhotoTx(ctx, tx, o, "refused", in.PhotoID, me.ID, note); err != nil {
			return err
		}
		if err := a.closeFoodOrderTx(ctx, tx, o, "refused", "", note, pricing.EndRefused, &me.ID); err != nil {
			return err
		}
		refunds = true
		push([]int64{o.CustomerID}, foodNote(o, "Order "+o.ref()+" refused", "Your payment is being refunded in full."))
		ops, err := foodOpsIDs(ctx, tx)
		if err != nil {
			return err
		}
		push(ops, foodNote(o, "Bag refused · "+o.ref(), "Check the photos and decide who is at fault."))
	case "drop":
		if t.Status != "assigned" && t.Status != "at_restaurant" {
			return conflict("cant_drop", "You've picked up the food. Use Help if something is wrong.")
		}
		if err := a.releaseDeliveryTx(ctx, tx, o, t, s, note, true); err != nil {
			return err
		}
	default:
		return badRequest("Unknown action.")
	}
	for _, send := range notes {
		if err := send(); err != nil {
			return err
		}
	}
	var out any
	if deliveryActive(t.Status) && in.Action != "drop" && !foodOrderFinal[o.Status] {
		if out, err = a.riderTaskJSON(ctx, tx, o, t, s); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if refunds {
		a.kickFoodRefunds()
	}
	a.foodChanged(ctx, o.ID, me.ID)
	return ok(w, map[string]any{"task": out})
}

// releaseDeliveryTx takes an order that was not picked up yet away from its rider and starts the search
// again. The rider is not asked about this order again. When the rider dropped it themself (byRider), the
// drop is recorded, and more than riderDropsPerDay drops in a day pause their offers for an hour.
func (a *App) releaseDeliveryTx(ctx context.Context, tx *sql.Tx, o *foodOrderRow, t *deliveryTask, s foodSettings, reason string, byRider bool) error {
	riderID := t.RiderID.Int64
	if _, err := tx.ExecContext(ctx, `UPDATE delivery_tasks SET status = 'searching', rider_id = NULL, assigned_at = NULL, at_restaurant_at = NULL,
		pickup_otp = $2, pickup_tries = 0, pickup_locked_until = NULL, search_started_at = now(), staff_alerted_at = NULL, next_offer_at = now(),
		updated_at = now() WHERE id = $1`, t.ID, randomDigits(4)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE delivery_offers SET result = 'dropped', answered_at = now() WHERE task_id = $1 AND rider_id = $2 AND result = 'accepted'`,
		t.ID, riderID); err != nil {
		return err
	}
	if byRider {
		if err := captainEvent(ctx, tx, riderID, "food_drop", clean(o.ref()+": "+reason, 200), riderID); err != nil {
			return err
		}
		var drops int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM captain_events WHERE captain_id = $1 AND kind = 'food_drop' AND created_at >= `+istDayStart,
			riderID).Scan(&drops); err != nil {
			return err
		}
		if drops > riderDropsPerDay {
			if _, err := tx.ExecContext(ctx, `UPDATE captains SET offers_paused_until = now() + interval '1 hour', updated_at = now() WHERE user_id = $1`, riderID); err != nil {
				return err
			}
		}
	}
	fresh, err := loadDeliveryTask(ctx, tx, true, o.ID)
	if err != nil || fresh == nil {
		return errors.Join(err, errNotFound)
	}
	*t = *fresh
	return a.offerNextTx(ctx, tx, o, t, s)
}
