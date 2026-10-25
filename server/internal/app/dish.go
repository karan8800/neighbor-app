package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/lib/pq"
)

// Home food: a neighbour lists what they cooked today (photos, items, price per portion, portions left).
// People within 3 km see it and order. An order becomes a normal confirmed food deal between buyer
// and cook, so cooking stages, chat, payment, history and the app fee all work the same way.

type dishItemIn struct {
	Name  string `json:"name"`
	Price int    `json:"price"`
	Qty   int    `json:"qty"`
}

var (
	dishAvail     = map[string]time.Duration{"1 hour": time.Hour, "2 hours": 2 * time.Hour, "4 hours": 4 * time.Hour, "Until tonight": 0}
	dishVeg       = set("veg", "nonveg", "egg")
	dishCookedAt  = map[int]bool{0: true, 30: true, 60: true, 120: true, 180: true}
	dishRequestID = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)
)

const (
	dishMaxItems  = 8
	dishMaxPhotos = 4
	dishMaxQty    = 50
)

// untilTonight is 11 pm India time today (at least 2 hours from now).
func untilTonight(now time.Time) time.Duration {
	ist := time.FixedZone("IST", 5*3600+1800)
	n := now.In(ist)
	end := time.Date(n.Year(), n.Month(), n.Day(), 23, 0, 0, 0, ist)
	if d := end.Sub(n); d > 2*time.Hour {
		return d
	}
	return 2 * time.Hour
}

// buildDish validates a new listing and returns its extra fields, title/details, the lowest price and how long it stays up.
func (a *App) buildDish(ctx context.Context, u *user, title, details string, items []dishItemIn, photos []string, cookedAgo int, avail, veg string, pickup, delivery bool) (map[string]any, int, time.Duration, error) {
	if len([]rune(title)) < 3 {
		return nil, 0, 0, badRequest("Tell neighbors what you cooked.")
	}
	if len(items) == 0 || len(items) > dishMaxItems {
		return nil, 0, 0, badRequest(fmt.Sprintf("Add 1 to %d dishes with a price.", dishMaxItems))
	}
	out := make([]dishItem, 0, len(items))
	minPrice := 0
	seen := map[string]bool{}
	for _, it := range items {
		name := clean(it.Name, 40)
		if name == "" {
			return nil, 0, 0, badRequest("Every dish needs a name.")
		}
		if seen[strings.ToLower(name)] {
			return nil, 0, 0, badRequest("Each dish name should be listed once.")
		}
		seen[strings.ToLower(name)] = true
		if it.Price < 1 || it.Price > 5000 {
			return nil, 0, 0, badRequest("Each price must be between ₹1 and ₹5,000.")
		}
		if it.Qty < 1 || it.Qty > dishMaxQty {
			return nil, 0, 0, badRequest(fmt.Sprintf("Portions must be between 1 and %d.", dishMaxQty))
		}
		if minPrice == 0 || it.Price < minPrice {
			minPrice = it.Price
		}
		out = append(out, dishItem{Name: name, Price: it.Price, Left: it.Qty})
	}
	if len(photos) == 0 || len(photos) > dishMaxPhotos {
		return nil, 0, 0, badRequest(fmt.Sprintf("Add 1 to %d photos of the food.", dishMaxPhotos))
	}
	for _, id := range photos {
		if !uploadIDRe.MatchString(id) {
			return nil, 0, 0, badRequest("One of the photos didn't upload. Please add it again.")
		}
	}
	var mine int
	if err := a.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM uploads WHERE id = ANY($1) AND user_id = $2 AND mime LIKE 'image/%'`, pq.Array(photos), u.ID).Scan(&mine); err != nil {
		return nil, 0, 0, err
	}
	if mine != len(uniq(photos)) || len(uniq(photos)) != len(photos) {
		return nil, 0, 0, badRequest("Use photos you uploaded yourself.")
	}
	if !dishCookedAt[cookedAgo] {
		return nil, 0, 0, badRequest("Pick when it was cooked.")
	}
	ttl, okAvail := dishAvail[avail]
	if !okAvail {
		return nil, 0, 0, badRequest("Pick how long it's available.")
	}
	if avail == "Until tonight" {
		ttl = untilTonight(time.Now())
	}
	if !dishVeg[veg] {
		return nil, 0, 0, badRequest("Mark it veg, non-veg or egg.")
	}
	if !pickup && !delivery {
		return nil, 0, 0, badRequest("Choose pickup, delivery or both.")
	}
	extra := map[string]any{"items": out, "photos": photos, "cookedAt": time.Now().Add(-time.Duration(cookedAgo) * time.Minute).UnixMilli(),
		"veg": veg, "pickup": pickup, "delivery": delivery, "avail": avail}
	_ = details
	return extra, minPrice, ttl, nil
}

func uniq(v []string) []string {
	m := map[string]bool{}
	out := []string{}
	for _, s := range v {
		if !m[s] {
			m[s] = true
			out = append(out, s)
		}
	}
	return out
}

// placeOrder: a neighbour orders portions from a listing. Stock is taken under a row lock, so two
// people can never buy the same last plate.
func (a *App) placeOrder(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Items []struct {
			I   int `json:"i"`
			Qty int `json:"qty"`
		} `json:"items"`
		Mode      string  `json:"mode"` // pickup | delivery
		Drop      *dropIn `json:"drop"`
		Note      string  `json:"note"`
		RequestID string  `json:"requestId"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), currentUser(r)
	requestID := in.RequestID
	var requestHash [sha256.Size]byte
	if requestID != "" {
		if !dishRequestID.MatchString(requestID) {
			return badRequest("The order request ID is invalid. Please reopen the order form.")
		}
		// Hash the parsed payload so JSON whitespace and field order do not matter.
		// Keep all order details in the hash; a key must never place a different order.
		in.RequestID = ""
		body, err := json.Marshal(in)
		if err != nil {
			return err
		}
		requestHash = sha256.Sum256(body)
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	d, err := loadPost(ctx, tx, chi.URLParam(r, "id"), true)
	if err != nil {
		return err
	}
	if requestID != "" {
		// The listing lock serializes even simultaneous retries across API instances.
		// Replay before mutable checks: the original order may have used the last
		// portion, or the listing/account may have been closed or paused since then.
		var previousHash []byte
		var previousID string
		var previousTotal int
		err := tx.QueryRowContext(ctx, `SELECT request_hash, order_public_id, total
			FROM food_order_requests WHERE buyer_id = $1 AND dish_id = $2 AND request_id = $3`,
			u.ID, d.ID, requestID).Scan(&previousHash, &previousID, &previousTotal)
		if err == nil {
			if !bytes.Equal(previousHash, requestHash[:]) {
				return conflict("request_conflict", "This order request was already used with different details. Please start a new order.")
			}
			if err := tx.Commit(); err != nil {
				return err
			}
			return ok(w, map[string]any{"ok": true, "id": previousID, "total": previousTotal})
		}
		if err != sql.ErrNoRows {
			return err
		}
	}
	if u.Paused {
		return errPaused
	}
	near := effectiveNearby(u)
	if !near.Lat.Valid || !near.Lng.Valid || u.Name == "" {
		return badRequest("Set your name and area first.")
	}
	if !a.rl.allow(fmt.Sprintf("order:%d", u.ID), 4, 12) {
		return errRate
	}
	if d.Kind != "dish" || d.Hidden {
		return errNotFound
	}
	if d.UserID == u.ID {
		return badRequest("You can't order your own food.")
	}
	if d.Status != "open" || d.ExpiresAt.Before(time.Now()) {
		return conflict("soldout", "This food is no longer available.")
	}
	var sellerPaused bool
	var sellerName string
	if err := tx.QueryRowContext(ctx, `SELECT paused, name FROM users WHERE id = $1`, d.UserID).Scan(&sellerPaused, &sellerName); err != nil {
		return err
	}
	if sellerPaused {
		return conflict("soldout", "This cook isn't taking orders right now.")
	}
	if haversineKm(near.Lat.Float64, near.Lng.Float64, d.Lat, d.Lng) > float64(RadiusMeters)/1000+0.5 {
		return badRequest("This kitchen is too far from your area.")
	}
	mode := in.Mode
	if mode != "pickup" && mode != "delivery" {
		return badRequest("Choose pickup or delivery.")
	}
	if (mode == "pickup" && (d.Extra.Pickup == nil || !*d.Extra.Pickup)) || (mode == "delivery" && (d.Extra.Delivery == nil || !*d.Extra.Delivery)) {
		return badRequest("The cook doesn't offer " + mode + " for this.")
	}
	if len(in.Items) == 0 || len(in.Items) > dishMaxItems {
		return badRequest("Pick at least one dish.")
	}
	items := d.Extra.Items
	ordered := []dishItem{}
	total, plates := 0, 0
	taken := map[int]bool{}
	for _, it := range in.Items {
		if it.I < 0 || it.I >= len(items) || taken[it.I] {
			return badRequest("Pick dishes from the list.")
		}
		taken[it.I] = true
		if it.Qty < 1 || it.Qty > 20 {
			return badRequest("You can order 1 to 20 portions of each dish.")
		}
		if items[it.I].Left < it.Qty {
			if items[it.I].Left == 0 {
				return conflict("soldout", items[it.I].Name+" is sold out.")
			}
			return conflict("soldout", fmt.Sprintf("Only %d portions of %s are left.", items[it.I].Left, items[it.I].Name))
		}
		items[it.I].Left -= it.Qty
		total += it.Qty * items[it.I].Price
		plates += it.Qty
		ordered = append(ordered, dishItem{Name: items[it.I].Name, Price: items[it.I].Price, Qty: it.Qty})
	}
	if total > 100000 {
		return badRequest("That order is too large.")
	}
	var drop map[string]any
	if mode == "delivery" {
		if drop, err = cleanDrop(in.Drop, near.Lat.Float64, near.Lng.Float64); err != nil {
			return err
		}
		if drop == nil {
			return badRequest("Add a landmark or your location for delivery.")
		}
	}
	parts := make([]string, 0, len(ordered))
	for _, o := range ordered {
		parts = append(parts, fmt.Sprintf("%d× %s", o.Qty, o.Name))
	}
	title := clean(strings.Join(parts, ", "), 80)
	extraDish := d.Extra
	extraDish.Items = items
	if _, err := tx.ExecContext(ctx, `UPDATE posts SET extra = $2, updated_at = now() WHERE id = $1`, d.ID, jsonb(extraDish)); err != nil {
		return err
	}
	if plates > 20 {
		plates = 20
	}
	orderExtra := map[string]any{"plates": plates, "until": "Within 1 hour", "fromDish": d.PublicID, "mode": mode, "items": ordered, "photos": d.Extra.Photos, "veg": d.Extra.Veg}
	pub := newPublicID('p')
	var oid int64
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO posts (public_id, user_id, kind, status, loc, area, title, details, price, extra, helper_id, deal_at, drop_info, from_dish, expires_at)
		VALUES ($1, $2, 'food', 'accepted', ST_SetSRID(ST_MakePoint($4, $3), 4326)::geography, $5, $6, $7, $8, $9, $10, now(), $11, $12, now() + interval '24 hours')
		RETURNING id`, pub, u.ID, near.Lat.Float64, near.Lng.Float64, near.Area, title, clean(in.Note, 300), total, jsonb(orderExtra), d.UserID, jsonb(drop), d.ID).Scan(&oid); err != nil {
		return err
	}
	how := "Pickup"
	if mode == "delivery" {
		how = "Delivery"
		if lm, _ := drop["landmark"].(string); lm != "" {
			how += " to " + lm
		}
	}
	msg := fmt.Sprintf("🍲 New order: %s · %s · %s", title, rupees(total), how)
	if note := clean(in.Note, 200); note != "" {
		msg += " · Note: " + note
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO messages (post_id, helper_id, sender_id, body) VALUES ($1, $2, $3, $4)`, oid, d.UserID, u.ID, clean(msg, MsgMaxLen)); err != nil {
		return err
	}
	if requestID != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO food_order_requests (buyer_id, dish_id, request_id, request_hash, order_public_id, total)
			VALUES ($1, $2, $3, $4, $5, $6)`, u.ID, d.ID, requestID, requestHash[:], pub, total); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	bg := context.WithoutCancel(ctx)
	a.changed(bg, d.ID, d.PublicID, true)
	a.changed(bg, oid, pub, false)
	return ok(w, map[string]any{"ok": true, "id": pub, "total": total})
}

// cancelOrder: buyer or cook can cancel an order from a listing before any money is recorded.
// The portions go back on the listing.
func (a *App) cancelOrder(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), currentUser(r)
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	o, err := loadPost(ctx, tx, chi.URLParam(r, "id"), true)
	if err != nil {
		return err
	}
	if o.Extra.FromDish == "" || (o.UserID != u.ID && (!o.HelperID.Valid || o.HelperID.Int64 != u.ID)) {
		return errNotFound
	}
	dish, err := cancelFoodOrderTx(ctx, tx, o)
	if err != nil {
		return err
	}
	who := "the buyer"
	if o.HelperID.Valid && o.HelperID.Int64 == u.ID {
		who = "the cook"
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO messages (post_id, helper_id, sender_id, body) VALUES ($1, $2, $3, $4)`,
		o.ID, o.HelperID.Int64, u.ID, "❌ Order cancelled by "+who+"."); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	bg := context.WithoutCancel(ctx)
	a.changed(bg, o.ID, o.PublicID, false)
	if dish != nil {
		a.changed(bg, dish.ID, dish.PublicID, true)
	}
	return ok(w, nil)
}

// cancelFoodOrderTx is shared by the customer and admin cancellation paths.
// Callers must lock the order first. Its status makes retries restore stock once;
// the listing row lock serializes stock changes with other orders/cancellations.
func cancelFoodOrderTx(ctx context.Context, tx *sql.Tx, o *postRow) (*postRow, error) {
	if o.Extra.FromDish == "" {
		return nil, badRequest("This request is not an order from a food listing.")
	}
	if o.Status != "accepted" {
		return nil, conflict("state", "This order can't be cancelled now.")
	}
	if err := requireUnpaidCancellation(ctx, tx, o.ID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE posts SET status = 'closed', updated_at = now() WHERE id = $1`, o.ID); err != nil {
		return nil, err
	}
	var dishID sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT from_dish FROM posts WHERE id = $1`, o.ID).Scan(&dishID); err != nil {
		return nil, err
	}
	if !dishID.Valid {
		return nil, nil // a legacy listing may have been removed before archival existed
	}
	d, err := loadPostByID(ctx, tx, dishID.Int64)
	if err != nil {
		return nil, err
	}
	if d.Status != "open" {
		return nil, nil
	}
	ex := d.Extra
	for _, oi := range o.Extra.Items {
		for i := range ex.Items {
			if ex.Items[i].Name == oi.Name {
				ex.Items[i].Left += oi.Qty
				if ex.Items[i].Left > dishMaxQty {
					ex.Items[i].Left = dishMaxQty
				}
				break
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE posts SET extra = $2, updated_at = now() WHERE id = $1`, d.ID, jsonb(ex)); err != nil {
		return nil, err
	}
	return d, nil
}
