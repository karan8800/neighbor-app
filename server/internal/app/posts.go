package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

type dropIn struct {
	Landmark string   `json:"landmark"`
	Lat      *float64 `json:"lat"`
	Lng      *float64 `json:"lng"`
}

// cleanDrop validates delivery details; the exact pin must be within 10 km of the post.
func cleanDrop(d *dropIn, nearLat, nearLng float64) (map[string]any, error) {
	if d == nil {
		return nil, nil
	}
	lm := clean(d.Landmark, 140)
	out := map[string]any{"landmark": lm, "lat": nil, "lng": nil}
	if d.Lat != nil && d.Lng != nil {
		if !okLatLng(*d.Lat, *d.Lng) || haversineKm(nearLat, nearLng, *d.Lat, *d.Lng) > 10 {
			return nil, badRequest("The delivery location must be within 10 km of your area.")
		}
		out["lat"], out["lng"] = round5(*d.Lat), round5(*d.Lng)
	}
	if lm == "" && out["lat"] == nil {
		return nil, nil
	}
	return out, nil
}

func jsonb(v any) any {
	if v == nil {
		return nil
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// ---------- create ----------

func (a *App) createPost(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Kind    string   `json:"kind"`
		Title   string   `json:"title"`
		Details string   `json:"details"`
		Price   int      `json:"price"`
		Lat     *float64 `json:"lat"`
		Lng     *float64 `json:"lng"`
		Area    string   `json:"area"`
		ToName  string   `json:"toName"`
		ToLat   *float64 `json:"toLat"`
		ToLng   *float64 `json:"toLng"`
		When    string   `json:"when"`
		Plates  int      `json:"plates"`
		Until   string   `json:"until"`
		Dur     string   `json:"dur"`
		Need    string   `json:"need"` // rent: needed within this time; the request lasts that long
		Cond    string   `json:"cond"`
		Drop    *dropIn  `json:"drop"`
		// home food listing
		Items     []dishItemIn `json:"items"`
		Photos    []string     `json:"photos"`
		CookedAgo int          `json:"cookedAgo"`
		Avail     string       `json:"avail"`
		Veg       string       `json:"veg"`
		Pickup    bool         `json:"pickup"`
		Delivery  bool         `json:"delivery"`
		// marketplace listing
		Cat    string   `json:"cat"`
		Age    string   `json:"age"`
		Neg    bool     `json:"neg"`
		Thumbs []string `json:"thumbs"`
		Bill   string   `json:"bill"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), currentUser(r)
	if u.Paused {
		return errPaused
	}
	ttl, okKind := kinds[in.Kind]
	if !okKind {
		return badRequest("Pick a section.")
	}
	near := effectiveNearby(u)
	if !near.Lat.Valid || !near.Lng.Valid || u.Name == "" {
		return badRequest("Set your name and area first.")
	}
	if in.Price < 0 || in.Price > 100000 {
		return badRequest("The price must be between ₹0 and ₹1,00,000.")
	}
	lat, lng, area := near.Lat.Float64, near.Lng.Float64, near.Area
	extra := map[string]any{}
	title, details := clean(in.Title, 80), clean(in.Details, 300)
	var drop map[string]any
	var keepPublic, keepPrivate []string // uploaded files this post uses
	switch in.Kind {
	case "bike":
		if in.Lat != nil && in.Lng != nil { // a different pickup point
			if !okLatLng(*in.Lat, *in.Lng) || haversineKm(lat, lng, *in.Lat, *in.Lng) > 10 {
				return badRequest("Pickup must be within 10 km of your area.")
			}
			lat, lng, area = round5(*in.Lat), round5(*in.Lng), clean(in.Area, 60)
		}
		if in.ToLat == nil || in.ToLng == nil || !okLatLng(*in.ToLat, *in.ToLng) {
			return badRequest("Choose where you want to go.")
		}
		d := haversineKm(lat, lng, *in.ToLat, *in.ToLng)
		if d < 0.2 || d > 60 {
			return badRequest("The destination must be between 200 m and 60 km away.")
		}
		if in.Price < 10 || in.Price > 5000 {
			return badRequest("The fare must be between ₹10 and ₹5,000.")
		}
		if !whenOpts[in.When] {
			in.When = "Now"
		}
		road := math.Round(d*1.3*10) / 10
		extra = map[string]any{"toName": clean(in.ToName, 60), "toLat": round5(*in.ToLat), "toLng": round5(*in.ToLng), "roadKm": road,
			"rapido": int(math.Round(math.Max(30, 20+8.5*road))), "when": in.When}
		if extra["toName"] == "" {
			extra["toName"] = "Destination"
		}
		details = clean(in.Details, 140)
	case "food":
		if title == "" {
			return badRequest("Tell neighbors what you want to eat.")
		}
		if in.Plates < 1 || in.Plates > 20 {
			return badRequest("Plates must be between 1 and 20.")
		}
		if !untilOpts[in.Until] {
			return badRequest("Pick when you need it.")
		}
		extra = map[string]any{"plates": in.Plates, "until": in.Until}
		var err error
		if drop, err = cleanDrop(in.Drop, lat, lng); err != nil {
			return err
		}
	case "rent":
		if title == "" {
			return badRequest("Tell neighbors what you need.")
		}
		if !durOpts[in.Dur] {
			return badRequest("Pick for how long.")
		}
		if in.Need == "" {
			in.Need = "30 min"
		}
		if _, okNeed := rentNeed[in.Need]; !okNeed {
			return badRequest("Pick when you need it.")
		}
		extra = map[string]any{"dur": in.Dur, "need": in.Need}
		ttl = requestTTL("rent", in.Need)
		details = clean(in.Details, 140)
	case "dish":
		var err error
		var minPrice int
		if extra, minPrice, ttl, err = a.buildDish(ctx, u, title, details, in.Items, in.Photos, in.CookedAgo, in.Avail, in.Veg, in.Pickup, in.Delivery); err != nil {
			return err
		}
		in.Price = minPrice
	case "sell":
		var err error
		if extra, keepPublic, keepPrivate, err = a.buildListing(ctx, u, title, in.Price, listingIn{Cat: in.Cat, Cond: in.Cond, Age: in.Age, Neg: in.Neg,
			Photos: in.Photos, Thumbs: in.Thumbs, Bill: in.Bill}); err != nil {
			return err
		}
		details = clean(in.Details, 600)
	}

	var open int
	if err := a.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM posts WHERE user_id = $1 AND kind = $2 AND status = 'open' AND expires_at > now()`, u.ID, in.Kind).Scan(&open); err != nil {
		return err
	}
	if in.Kind == "sell" && open >= marketMaxOpen {
		return conflict("limit", fmt.Sprintf("You already have %d items for sale. Mark one sold or remove it first.", marketMaxOpen))
	}
	if in.Kind != "sell" && open >= MaxOpenPerKind {
		return conflict("limit", fmt.Sprintf("You already have %d open requests here. Remove one first.", MaxOpenPerKind))
	}
	// spend the posting budget only on valid posts, so fixing a form mistake doesn't make people wait
	if !a.rl.allow(fmt.Sprintf("post:%d", u.ID), 1, 7.5) {
		return errRate
	}
	pub := newPublicID('p')
	var id int64
	err := a.db.QueryRowContext(ctx, `
		INSERT INTO posts (public_id, user_id, kind, loc, area, title, details, price, extra, drop_info, expires_at, search_key)
		VALUES ($1, $2, $3, ST_SetSRID(ST_MakePoint($5, $4), 4326)::geography, $6, $7, $8, $9, $10, $11, now() + $12::interval, $13)
		RETURNING id`, pub, u.ID, in.Kind, lat, lng, area, title, details, in.Price, jsonb(extra), jsonb(drop), fmt.Sprintf("%d seconds", int(ttl.Seconds())),
		postSearchKey(title, details, extra)).Scan(&id)
	if err != nil {
		return err
	}
	if in.Kind == "dish" {
		keepPublic = in.Photos
	}
	// listing photos become visible to neighbors; a bill stays private
	if err := markUsed(ctx, a.db, u.ID, keepPublic, true); err != nil {
		return err
	}
	if err := markUsed(ctx, a.db, u.ID, keepPrivate, false); err != nil {
		return err
	}
	a.changed(context.WithoutCancel(ctx), id, pub, true)
	return ok(w, map[string]any{"ok": true, "id": pub})
}

// ---------- owner actions ----------

func (a *App) postAction(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Action string  `json:"action"` // close | done | reopen | choose | rate | drop
		Helper string  `json:"helper"`
		Stars  int     `json:"stars"`
		Drop   *dropIn `json:"drop"`
		Left   []int   `json:"left"`
		Price  *int    `json:"price"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), currentUser(r)
	tx, err := a.begin(ctx, "")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := loadPost(ctx, tx, chi.URLParam(r, "id"), true)
	if err != nil {
		return err
	}
	if p.UserID != u.ID {
		return errForbidden
	}
	if p.Kind == "dish" && in.Action != "close" && in.Action != "stock" {
		return badRequest("That doesn't apply to a food listing.")
	}
	if p.Extra.FromDish != "" && (in.Action == "reopen" || in.Action == "choose" || in.Action == "close") {
		return badRequest("Use Cancel order for orders from a listing.")
	}
	if p.Extra.Seg != nil && (in.Action == "reopen" || in.Action == "choose" || (in.Action == "close" && p.Status != "open")) {
		return badRequest("Use Cancel ride for a segmented ride.")
	}
	near := false
	var autos []autoMsg
	switch in.Action {
	case "price", "renew", "decline":
		autos, err = a.marketAction(ctx, tx, u, p, in.Action, in.Helper, in.Price)
		near = in.Action != "decline"
	case "stock": // the cook updates portions left (cooked more, or some ran out)
		if p.Kind != "dish" || p.Status != "open" {
			return conflict("state", "This listing is closed.")
		}
		if len(in.Left) != len(p.Extra.Items) {
			return badRequest("Update every dish.")
		}
		ex := p.Extra
		for i, n := range in.Left {
			if n < 0 || n > dishMaxQty {
				return badRequest(fmt.Sprintf("Portions must be between 0 and %d.", dishMaxQty))
			}
			ex.Items[i].Left = n
		}
		_, err = tx.ExecContext(ctx, `UPDATE posts SET extra = $2, updated_at = now() WHERE id = $1`, p.ID, jsonb(ex))
		near = true
	case "close":
		if p.Status != "open" && p.Status != "accepted" {
			return conflict("state", "This request is already finished.")
		}
		if err := a.blockIfPaid(ctx, tx, p.ID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE posts SET status = 'closed', updated_at = now() WHERE id = $1`, p.ID)
	case "done":
		if p.Status != "accepted" {
			return conflict("state", "Only a confirmed deal can be marked done.")
		}
		_, err = tx.ExecContext(ctx, `UPDATE posts SET status = 'done', done_at = now(), updated_at = now() WHERE id = $1`, p.ID)
	case "reopen":
		if p.Status != "accepted" {
			return conflict("state", "Only a confirmed deal can be reopened.")
		}
		if err := a.blockIfPaid(ctx, tx, p.ID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM payments WHERE post_id = $1`, p.ID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE posts SET status = 'open', helper_id = NULL, deal_at = NULL, updated_at = now(),
			expires_at = GREATEST(expires_at, now() + interval '30 minutes') WHERE id = $1`, p.ID)
		near = true
	case "choose":
		if p.Status != "open" {
			return conflict("taken", "This request is no longer open.")
		}
		if p.Kind != "sell" && p.ExpiresAt.Before(time.Now()) {
			return conflict("expired", "This request has expired.")
		}
		var hid int64
		var paused bool
		if err := tx.QueryRowContext(ctx, `SELECT id, paused FROM users WHERE public_id = $1`, in.Helper).Scan(&hid, &paused); err != nil {
			return badRequest("That person isn't available.")
		}
		if hid == u.ID || paused {
			return badRequest("That person isn't available.")
		}
		var offerPrice sql.NullInt64
		_ = tx.QueryRowContext(ctx, `SELECT price FROM offers WHERE post_id = $1 AND user_id = $2`, p.ID, hid).Scan(&offerPrice)
		var talked bool
		_ = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM messages WHERE post_id = $1 AND helper_id = $2)`, p.ID, hid).Scan(&talked)
		price := p.Price
		switch {
		case p.Kind == "sell" && offerPrice.Valid: // accepting a buyer's request: the deal is at their price
			price = int(offerPrice.Int64)
		case p.Kind == "food":
			if !offerPrice.Valid {
				return conflict("nooffer", "This cook has withdrawn the offer.")
			}
			price = int(offerPrice.Int64)
		case !offerPrice.Valid && !talked:
			return badRequest("Pick someone who offered or messaged you.")
		}
		var drop any // keep the saved delivery details unless new ones came with the choice
		if p.Drop != nil {
			drop = string(p.Drop)
		}
		if in.Drop != nil {
			d, derr := cleanDrop(in.Drop, p.Lat, p.Lng)
			if derr != nil {
				return derr
			}
			drop = jsonb(d)
		}
		_, err = tx.ExecContext(ctx, `UPDATE posts SET status = 'accepted', helper_id = $2, price = $3, deal_at = now(), drop_info = $4, updated_at = now() WHERE id = $1`,
			p.ID, hid, price, drop)
	case "rate":
		if p.Status != "done" || !p.HelperID.Valid || p.Kind == "sell" {
			return conflict("state", "You can rate once the deal is done.")
		}
		if p.Rating.Valid {
			return conflict("rated", "You've already rated this.")
		}
		if in.Stars < 1 || in.Stars > 5 {
			return badRequest("Pick 1 to 5 stars.")
		}
		_, err = tx.ExecContext(ctx, `UPDATE posts SET rating = $2, updated_at = now() WHERE id = $1`, p.ID, in.Stars)
	case "drop":
		if p.Kind != "food" || (p.Status != "open" && p.Status != "accepted") {
			return conflict("state", "Delivery details can't be changed now.")
		}
		drop, derr := cleanDrop(in.Drop, p.Lat, p.Lng)
		if derr != nil {
			return derr
		}
		_, err = tx.ExecContext(ctx, `UPDATE posts SET drop_info = $2, updated_at = now() WHERE id = $1`, p.ID, jsonb(drop))
	default:
		return badRequest("Unknown action.")
	}
	if err != nil {
		return err
	}
	if in.Action == "choose" && p.Kind != "sell" { // the market sends its own chat message
		var hid int64
		var hidPub string
		if err := tx.QueryRowContext(ctx, `SELECT id, public_id FROM users WHERE public_id = $1`, in.Helper).Scan(&hid, &hidPub); err != nil {
			return err
		}
		if err := a.enqueuePushTx(ctx, tx, []int64{hid}, pushNote{
			Kind: "deal", Title: "✅ You've been chosen!",
			Body: fmt.Sprintf("%s picked you for “%s”. Open the chat to sort out the details.", pushName(u), p.Title),
			Tag:  "deal-" + p.PublicID, Data: map[string]string{"type": "chat", "post": p.PublicID, "with": hidPub},
		}); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.sendAuto(context.WithoutCancel(ctx), p, autos)
	a.changed(context.WithoutCancel(ctx), p.ID, p.PublicID, near)
	return ok(w, nil)
}

func (a *App) blockIfPaid(ctx context.Context, tx *sql.Tx, postID int64) error {
	if pending, err := hasOnlinePaymentReview(ctx, tx, postID); err != nil {
		return err
	} else if pending {
		return errPaymentReview
	}
	var confirmed bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM payments WHERE post_id = $1 AND state = 'confirmed')`, postID).Scan(&confirmed); err != nil {
		return err
	}
	if confirmed {
		return conflict("paid", "The payment is already confirmed, so this can't be undone.")
	}
	return nil
}

// ---------- offers ----------

func (a *App) putOffer(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Price int    `json:"price"`
		Eta   int    `json:"eta"`
		Note  string `json:"note"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), currentUser(r)
	if u.Paused {
		return errPaused
	}
	if !a.rl.allow(fmt.Sprintf("offer:%d", u.ID), 5, 20) {
		return errRate
	}
	tx, err := a.begin(ctx, "")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := loadPost(ctx, tx, chi.URLParam(r, "id"), true)
	if err != nil {
		return err
	}
	if p.UserID == u.ID {
		return badRequest("You can't offer on your own request.")
	}
	if p.Kind == "dish" || p.Hidden || p.Extra.Seg != nil {
		return errNotFound
	}
	if p.Status != "open" || p.ExpiresAt.Before(time.Now()) {
		if p.Kind == "sell" {
			return conflict("taken", "This item isn't for sale any more.")
		}
		return conflict("taken", "This request is no longer open.")
	}
	price, eta := p.Price, 0
	var hadOffer bool
	if p.Kind == "sell" { // a request to buy, at the price the buyer wants to pay
		if in.Price < 0 || in.Price > 100000 {
			return badRequest("The price must be between ₹0 and ₹1,00,000.")
		}
		near := effectiveNearby(u)
		if !near.Lat.Valid || !near.Lng.Valid || haversineKm(near.Lat.Float64, near.Lng.Float64, p.Lat, p.Lng) > RadiusMeters/1000.0+0.5 {
			return badRequest("This item is too far from your area.")
		}
		price = in.Price
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM offers WHERE post_id = $1 AND user_id = $2)`, p.ID, u.ID).Scan(&hadOffer); err != nil {
			return err
		}
	}
	if p.Kind == "food" {
		if in.Price < 0 || in.Price > 100000 {
			return badRequest("The price must be between ₹0 and ₹1,00,000.")
		}
		if !etaOpts[in.Eta] {
			return badRequest("Pick when it'll be ready.")
		}
		price, eta = in.Price, in.Eta
	}
	var fresh bool // a new offer, not a change to an earlier one
	err = tx.QueryRowContext(ctx, `
		INSERT INTO offers (post_id, user_id, price, eta_min, note) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (post_id, user_id) DO UPDATE SET price = $3, eta_min = $4, note = $5, created_at = now()
		RETURNING (xmax = 0)`,
		p.ID, u.ID, price, eta, clean(in.Note, 140)).Scan(&fresh)
	if err != nil {
		return err
	}
	if isRequest(p.Kind) { // someone said yes: give the poster time to confirm before the request expires
		if _, err := tx.ExecContext(ctx, `UPDATE posts SET expires_at = GREATEST(expires_at, now() + $2::interval) WHERE id = $1 AND status = 'open'`, p.ID, interval(offerGrace)); err != nil {
			return err
		}
	}
	if fresh && p.Kind != "sell" {
		if err := a.enqueuePushTx(ctx, tx, []int64{p.UserID}, offerPush(p, u, price, eta)); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if p.Kind == "sell" { // the seller sees the request in chat too
		body := fmt.Sprintf("🙋 I'd like to buy this for %s.", rupees(price))
		if hadOffer {
			body = fmt.Sprintf("🙋 I've changed my offer to %s.", rupees(price))
		}
		if note := clean(in.Note, 140); note != "" {
			body += " " + note
		}
		a.sendAuto(context.WithoutCancel(ctx), p, []autoMsg{{hid: u.ID, from: u.ID, body: body}})
	}
	a.changed(context.WithoutCancel(ctx), p.ID, p.PublicID, false)
	return ok(w, nil)
}

func (a *App) deleteOffer(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), currentUser(r)
	p, err := loadPost(ctx, a.db, chi.URLParam(r, "id"), false)
	if err != nil {
		return err
	}
	if p.Status == "accepted" && p.HelperID.Valid && p.HelperID.Int64 == u.ID {
		return conflict("state", "You're already confirmed for this. Ask the poster to choose someone else.")
	}
	if _, err := a.db.ExecContext(ctx, `DELETE FROM offers WHERE post_id = $1 AND user_id = $2`, p.ID, u.ID); err != nil {
		return err
	}
	a.changed(context.WithoutCancel(ctx), p.ID, p.PublicID, false)
	return ok(w, nil)
}

// ---------- cooking steps ----------

func (a *App) addTrack(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Stage string `json:"stage"`
		Note  string `json:"note"`
		Eta   int    `json:"eta"`
		Photo string `json:"photo"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), currentUser(r)
	if u.Paused {
		return errPaused
	}
	// Validate file ownership before taking a transaction connection.
	if in.Photo != "" {
		if _, err := a.ownFile(ctx, u.ID, in.Photo, "img"); err != nil {
			return badRequest("That photo isn't valid.")
		}
	}
	tx, err := a.begin(ctx, "")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := loadPost(ctx, tx, chi.URLParam(r, "id"), true)
	if err != nil {
		return err
	}
	if p.Kind != "food" || p.Status != "accepted" || !p.HelperID.Valid || p.HelperID.Int64 != u.ID {
		return errf(http.StatusForbidden, "notcook", "Only the cook for this order can update it.")
	}
	idx := stageIndex(in.Stage)
	if idx < 0 {
		return badRequest("Pick a step.")
	}
	var cur sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT stage FROM track_updates WHERE post_id = $1 ORDER BY created_at DESC LIMIT 1`, p.ID).Scan(&cur); err != nil && err != sql.ErrNoRows {
		return err
	}
	if cur.Valid && idx < stageIndex(cur.String) {
		return conflict("stageback", "That step is already done. Pick the current step or a later one.")
	}
	if in.Eta < 0 || in.Eta > 600 {
		return badRequest("Pick a valid time.")
	}
	if in.Photo != "" {
		if err := markUsed(ctx, tx, u.ID, []string{in.Photo}, false); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO track_updates (post_id, stage, note, eta_min, photo) VALUES ($1, $2, $3, $4, $5)`,
		p.ID, in.Stage, clean(in.Note, 140), in.Eta, in.Photo); err != nil {
		return err
	}
	body := clean(in.Note, 140)
	if body == "" {
		body = fmt.Sprintf("%s updated your order “%s”.", pushName(u), p.Title)
	}
	if err := a.enqueuePushTx(ctx, tx, []int64{p.UserID}, pushNote{
		Kind: "deal", Title: "🍲 " + stageLabels[in.Stage], Body: body,
		Tag: "track-" + p.PublicID, Data: map[string]string{"type": "post", "post": p.PublicID},
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.changed(context.WithoutCancel(ctx), p.ID, p.PublicID, false)
	return ok(w, nil)
}

// ---------- payments ----------

func (a *App) pay(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Role   string `json:"role"`   // payer | payee
		Method string `json:"method"` // cash | upi
		Ref    string `json:"ref"`
		State  string `json:"state"` // payee: confirmed | notreceived
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), currentUser(r)
	tx, err := a.begin(ctx, "")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := loadPost(ctx, tx, chi.URLParam(r, "id"), true)
	if err != nil {
		return err
	}
	if !p.inDeal() {
		return conflict("nodeal", "Payment opens once the deal is confirmed.")
	}
	if pending, err := hasOnlinePaymentReview(ctx, tx, p.ID); err != nil {
		return err
	} else if pending {
		return errPaymentReview
	}
	var state, method string
	var amount int
	err = tx.QueryRowContext(ctx, `SELECT state, method, amount FROM payments WHERE post_id = $1`, p.ID).Scan(&state, &method, &amount)
	exists := err == nil
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if state == "confirmed" {
		return conflict("paydone", "This payment is already confirmed.")
	}
	switch in.Role {
	case "payer":
		if u.ID != p.payerID() {
			return errf(http.StatusForbidden, "notpayer", "Only the person paying can mark this as paid.")
		}
		if in.Method != "cash" && in.Method != "upi" {
			return badRequest("Pick cash or UPI.")
		}
		ref := strings.ReplaceAll(in.Ref, " ", "")
		if !refRe.MatchString(ref) {
			return badRequest("The reference should be letters and numbers only.")
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO payments (post_id, payer_id, payee_id, method, state, amount, ref, paid_at) VALUES ($1, $2, $3, $4, 'paid', $5, $6, now())
			ON CONFLICT (post_id) DO UPDATE SET method = $4, state = 'paid', amount = $5, ref = $6, paid_at = now(), updated_at = now()`,
			p.ID, p.payerID(), p.payeeID(), in.Method, p.Price, ref)
	case "payee":
		if u.ID != p.payeeID() {
			return errf(http.StatusForbidden, "notpayee", "Only the person receiving the money can confirm it.")
		}
		// Confirm payment now; rides remain active until the passenger finishes the trip.
		feeFor := func(m string, amt int) (int, error) {
			if m != "upi" {
				return 0, nil
			}
			cfg, cerr := readConfig(ctx, tx)
			if cerr != nil {
				return 0, cerr
			}
			return int(math.Round(float64(amt) * cfg.feePctNow() / 100)), nil // the server decides the fee, never the client
		}
		switch {
		case in.State == "confirmed" && !exists: // received without the payer marking it (cash in hand, or UPI they saw arrive)
			m := in.Method
			if m != "upi" {
				m = "cash"
			}
			fee, ferr := feeFor(m, p.Price)
			if ferr != nil {
				return ferr
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO payments (post_id, payer_id, payee_id, method, state, amount, fee, confirmed_at) VALUES ($1, $2, $3, $4, 'confirmed', $5, $6, now())`,
				p.ID, p.payerID(), p.payeeID(), m, p.Price, fee)
		case in.State == "confirmed":
			if in.Method == "cash" || in.Method == "upi" {
				method = in.Method // the receiver knows how the money actually arrived
			}
			fee, ferr := feeFor(method, amount)
			if ferr != nil {
				return ferr
			}
			_, err = tx.ExecContext(ctx, `UPDATE payments SET state = 'confirmed', method = $2, fee = $3, confirmed_at = now(), updated_at = now() WHERE post_id = $1`, p.ID, method, fee)
		case in.State == "notreceived" && exists && state == "paid":
			_, err = tx.ExecContext(ctx, `UPDATE payments SET state = 'notreceived', updated_at = now() WHERE post_id = $1`, p.ID)
		default:
			return badRequest("Nothing to confirm yet.")
		}
	default:
		return badRequest("Unknown role.")
	}
	if err != nil {
		return err
	}
	if in.Role == "payee" && in.State == "confirmed" && p.Status == "accepted" {
		message := fmt.Sprintf("✅ Payment of %s received. Order completed. Thank you!", rupees(p.Price))
		if p.Kind == "bike" {
			message = fmt.Sprintf("✅ Payment of %s received. The ride stays booked until the passenger taps Mark done after the trip.", rupees(p.Price))
		} else {
			if _, err := tx.ExecContext(ctx, `UPDATE posts SET status = 'done', done_at = now(), updated_at = now() WHERE id = $1`, p.ID); err != nil {
				return err
			}
		}
		// Confirm the money in chat without closing a ride's conversation early.
		if _, err := tx.ExecContext(ctx, `INSERT INTO messages (post_id, helper_id, sender_id, body) VALUES ($1, $2, $3, $4)`,
			p.ID, p.HelperID.Int64, u.ID, message); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.changed(context.WithoutCancel(ctx), p.ID, p.PublicID, false)
	return ok(w, nil)
}

// payFee records that the earner paid the app fee for one completed order to the admin's UPI ID.
// The admin still checks their UPI app and confirms it in the admin panel.
func (a *App) payFee(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Ref string `json:"ref"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ref := strings.ReplaceAll(in.Ref, " ", "")
	if !refRe.MatchString(ref) {
		return badRequest("The reference should be letters and numbers only.")
	}
	ctx, u := r.Context(), currentUser(r)
	tx, err := a.begin(ctx, "")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := loadPost(ctx, tx, chi.URLParam(r, "id"), true)
	if err != nil {
		return err
	}
	var payee int64
	var state string
	var fee int
	var paidAt sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT payee_id, state, fee, fee_paid_at FROM payments WHERE post_id = $1 FOR UPDATE`, p.ID).Scan(&payee, &state, &fee, &paidAt)
	if err == sql.ErrNoRows {
		return conflict("nofee", "There's no app fee on this order.")
	}
	if err != nil {
		return err
	}
	if payee != u.ID {
		return errf(http.StatusForbidden, "notpayee", "Only the person who earned this order pays its app fee.")
	}
	if state != "confirmed" || fee <= 0 {
		return conflict("nofee", "There's no app fee on this order.")
	}
	if paidAt.Valid {
		return conflict("feepaid", "You've already paid the app fee for this order.")
	}
	// an earlier "I've paid my dues" may already cover this fee; mark it paid instead of charging it twice
	due, err := duesLeft(ctx, tx, u.ID)
	if err != nil {
		return err
	}
	if due < fee {
		if _, err := tx.ExecContext(ctx, `UPDATE payments SET fee_paid_at = now(), fee_ref = 'dues', updated_at = now() WHERE post_id = $1`, p.ID); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		a.changed(context.WithoutCancel(ctx), p.ID, p.PublicID, false)
		return conflict("feepaid", "Your earlier dues payment already covers this app fee.")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE payments SET fee_paid_at = now(), fee_ref = $2, updated_at = now() WHERE post_id = $1`, p.ID, ref); err != nil {
		return err
	}
	// keeps the running "dues" total (Your earnings card, admin ledger) in step
	if _, err := tx.ExecContext(ctx, `UPDATE users SET dues_claimed = dues_claimed + $2 WHERE id = $1`, u.ID, fee); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.audit(r, "fee.paid", p.PublicID, map[string]any{"fee": fee, "ref": ref})
	a.changed(context.WithoutCancel(ctx), p.ID, p.PublicID, false)
	return ok(w, nil)
}

// ---------- chat ----------

// threadFor works out which conversation the viewer means and whether they belong in it.
func (a *App) threadFor(r *http.Request, p *postRow, with string) (helperID int64, other int64, err error) {
	u := currentUser(r)
	if p.UserID == u.ID {
		// the poster can only talk to someone who already offered, messaged, or is the chosen helper
		var linked bool
		err := a.db.QueryRowContext(r.Context(), `
			SELECT u.id, (p.helper_id = u.id OR EXISTS (SELECT 1 FROM offers o WHERE o.post_id = p.id AND o.user_id = u.id)
				OR EXISTS (SELECT 1 FROM messages m WHERE m.post_id = p.id AND m.helper_id = u.id))
			FROM users u, posts p WHERE u.public_id = $1 AND p.id = $2`, with, p.ID).Scan(&helperID, &linked)
		if err != nil || helperID == u.ID || !linked {
			return 0, 0, badRequest("Pick who to talk to.")
		}
		return helperID, helperID, nil
	}
	if p.Hidden || (p.Status == "closed") {
		return 0, 0, errNotFound
	}
	return u.ID, p.UserID, nil
}

func (a *App) listMessages(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	p, err := loadPost(ctx, a.db, chi.URLParam(r, "id"), false)
	if err != nil {
		return err
	}
	hid, _, err := a.threadFor(r, p, r.URL.Query().Get("with"))
	if err != nil {
		return err
	}
	rows, err := a.db.QueryContext(ctx, `
		SELECT * FROM (SELECT m.id AS mid, su.public_id, m.body, m.created_at, up.id AS att_id, COALESCE(up.mime, ''), COALESCE(up.name, ''), COALESCE(up.size_bytes, 0), COALESCE(up.dur_s, 0)
		FROM messages m JOIN users su ON su.id = m.sender_id LEFT JOIN uploads up ON up.id = m.att
		WHERE m.post_id = $1 AND m.helper_id = $2 AND NOT su.paused ORDER BY m.id DESC LIMIT 200) t ORDER BY mid`, p.ID, hid)
	if err != nil {
		return err
	}
	defer rows.Close()
	msgs := []msgJSON{}
	for rows.Next() {
		var m msgJSON
		var at time.Time
		var attID sql.NullString
		var f attJSON
		var mime string
		if err := rows.Scan(&m.ID, &m.By, &m.T, &at, &attID, &mime, &f.N, &f.S, &f.D); err != nil {
			return err
		}
		m.At = ms(at)
		if attID.Valid {
			f.ID, f.K = attID.String, fileKindOf(mime)
			m.A = &f
		}
		msgs = append(msgs, m)
	}
	return ok(w, map[string]any{"messages": msgs})
}

func (a *App) sendMessage(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		With string `json:"with"`
		Body string `json:"body"`
		Att  string `json:"att"` // an uploaded photo, PDF or voice note
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), currentUser(r)
	if u.Paused {
		return errPaused
	}
	if !a.rl.allow(fmt.Sprintf("msg:%d", u.ID), 8, 60) {
		return errRate
	}
	body := clean(in.Body, MsgMaxLen)
	if body == "" && in.Att == "" {
		return badRequest("Type a message.")
	}
	p, err := loadPost(ctx, a.db, chi.URLParam(r, "id"), false)
	if err != nil {
		return err
	}
	hid, other, err := a.threadFor(r, p, in.With)
	if err != nil {
		return err
	}
	// Chat stays open while the deal is being made. Once the order is complete, or it went to
	// someone else, nobody can send new messages (the history stays readable).
	if p.Status == "done" || p.Status == "closed" {
		return conflict("chat_closed", "This order is completed, so the chat is closed.")
	}
	if p.Status == "accepted" && p.HelperID.Valid && hid != p.HelperID.Int64 {
		return conflict("chat_closed", "This request went to someone else, so this chat is closed.")
	}
	var att *attJSON
	var attID any
	if in.Att != "" {
		if att, err = a.ownFile(ctx, u.ID, in.Att, "img", "pdf", "voice"); err != nil {
			return err
		}
		attID = att.ID
	}
	tx, err := a.begin(ctx, "")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	var at time.Time
	if err := tx.QueryRowContext(ctx, `INSERT INTO messages (post_id, helper_id, sender_id, body, att) VALUES ($1, $2, $3, $4, $5) RETURNING id, created_at`,
		p.ID, hid, u.ID, body, attID).Scan(&id, &at); err != nil {
		return err
	}
	if att != nil {
		if err := markUsed(ctx, tx, u.ID, []string{att.ID}, false); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	var hidPub string
	_ = a.db.QueryRowContext(ctx, `SELECT public_id FROM users WHERE id = $1`, hid).Scan(&hidPub)
	m := &msgJSON{ID: id, By: u.PublicID, T: body, At: ms(at), Post: p.PublicID, A: att}
	a.publish(context.WithoutCancel(ctx), event{Type: "message", Post: p.PublicID, Hid: hidPub, Msg: m, Users: []int64{u.ID, other}})
	return ok(w, map[string]any{"ok": true, "message": m})
}
