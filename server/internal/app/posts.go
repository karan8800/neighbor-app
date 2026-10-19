package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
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
		Cond    string   `json:"cond"`
		Drop    *dropIn  `json:"drop"`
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
	if !u.Lat.Valid || u.Name == "" {
		return badRequest("Set your name and area first.")
	}
	if !a.rl.allow(fmt.Sprintf("post:%d", u.ID), 1, 7.5) {
		return errRate
	}
	if in.Price < 0 || in.Price > 100000 {
		return badRequest("The price must be between ₹0 and ₹1,00,000.")
	}
	lat, lng, area := u.Lat.Float64, u.Lng.Float64, u.Area
	extra := map[string]any{}
	title, details := clean(in.Title, 80), clean(in.Details, 300)
	var drop map[string]any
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
		extra = map[string]any{"dur": in.Dur}
		details = clean(in.Details, 140)
	case "sell":
		if title == "" {
			return badRequest("Add the item name.")
		}
		if !condOpts[in.Cond] {
			in.Cond = "Good"
		}
		extra = map[string]any{"cond": in.Cond}
	}

	var open int
	if err := a.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM posts WHERE user_id = $1 AND kind = $2 AND status = 'open' AND expires_at > now()`, u.ID, in.Kind).Scan(&open); err != nil {
		return err
	}
	if open >= MaxOpenPerKind {
		return conflict("limit", fmt.Sprintf("You already have %d open requests here. Remove one first.", MaxOpenPerKind))
	}
	pub := newPublicID('p')
	var id int64
	err := a.db.QueryRowContext(ctx, `
		INSERT INTO posts (public_id, user_id, kind, loc, area, title, details, price, extra, drop_info, expires_at)
		VALUES ($1, $2, $3, ST_SetSRID(ST_MakePoint($5, $4), 4326)::geography, $6, $7, $8, $9, $10, $11, now() + $12::interval)
		RETURNING id`, pub, u.ID, in.Kind, lat, lng, area, title, details, in.Price, jsonb(extra), jsonb(drop), fmt.Sprintf("%d seconds", int(ttl.Seconds()))).Scan(&id)
	if err != nil {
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
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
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
	if p.UserID != u.ID {
		return errForbidden
	}
	near := false
	switch in.Action {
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
			expires_at = GREATEST(expires_at, now() + interval '1 hour') WHERE id = $1`, p.ID)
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
	if err := tx.Commit(); err != nil {
		return err
	}
	a.changed(context.WithoutCancel(ctx), p.ID, p.PublicID, near)
	return ok(w, nil)
}

func (a *App) blockIfPaid(ctx context.Context, tx *sql.Tx, postID int64) error {
	var confirmed bool
	_ = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM payments WHERE post_id = $1 AND state = 'confirmed')`, postID).Scan(&confirmed)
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
	p, err := loadPost(ctx, a.db, chi.URLParam(r, "id"), false)
	if err != nil {
		return err
	}
	if p.UserID == u.ID {
		return badRequest("You can't offer on your own request.")
	}
	if p.Kind == "sell" || p.Hidden {
		return errNotFound
	}
	if p.Status != "open" || p.ExpiresAt.Before(time.Now()) {
		return conflict("taken", "This request is no longer open.")
	}
	price, eta := p.Price, 0
	if p.Kind == "food" {
		if in.Price < 0 || in.Price > 100000 {
			return badRequest("The price must be between ₹0 and ₹1,00,000.")
		}
		if !etaOpts[in.Eta] {
			return badRequest("Pick when it'll be ready.")
		}
		price, eta = in.Price, in.Eta
	}
	_, err = a.db.ExecContext(ctx, `
		INSERT INTO offers (post_id, user_id, price, eta_min, note) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (post_id, user_id) DO UPDATE SET price = $3, eta_min = $4, note = $5, created_at = now()`,
		p.ID, u.ID, price, eta, clean(in.Note, 140))
	if err != nil {
		return err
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
	p, err := loadPost(ctx, a.db, chi.URLParam(r, "id"), false)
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
	_ = a.db.QueryRowContext(ctx, `SELECT stage FROM track_updates WHERE post_id = $1 ORDER BY created_at DESC LIMIT 1`, p.ID).Scan(&cur)
	if cur.Valid && idx < stageIndex(cur.String) {
		return conflict("stageback", "That step is already done. Pick the current step or a later one.")
	}
	if in.Eta < 0 || in.Eta > 600 {
		return badRequest("Pick a valid time.")
	}
	if in.Photo != "" {
		var mine bool
		if !uploadIDRe.MatchString(in.Photo) {
			return badRequest("That photo isn't valid.")
		}
		_ = a.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM uploads WHERE id = $1 AND user_id = $2)`, in.Photo, u.ID).Scan(&mine)
		if !mine {
			return badRequest("That photo isn't valid.")
		}
	}
	if _, err := a.db.ExecContext(ctx, `INSERT INTO track_updates (post_id, stage, note, eta_min, photo) VALUES ($1, $2, $3, $4, $5)`,
		p.ID, in.Stage, clean(in.Note, 140), in.Eta, in.Photo); err != nil {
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
	tx, err := a.db.BeginTx(ctx, nil)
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
		// The receiver confirming the money is the last step: it also completes the order for both sides.
		feeFor := func(m string, amt int) (int, error) {
			if m != "upi" {
				return 0, nil
			}
			cfg, cerr := a.configFresh(ctx)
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
		if _, err := tx.ExecContext(ctx, `UPDATE posts SET status = 'done', done_at = now(), updated_at = now() WHERE id = $1`, p.ID); err != nil {
			return err
		}
		// last line of the chat, from the person who received the money
		if _, err := tx.ExecContext(ctx, `INSERT INTO messages (post_id, helper_id, sender_id, body) VALUES ($1, $2, $3, $4)`,
			p.ID, p.HelperID.Int64, u.ID, fmt.Sprintf("✅ Payment of ₹%d received. Order completed. Thank you!", p.Price)); err != nil {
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
	tx, err := a.db.BeginTx(ctx, nil)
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
		if err := a.db.QueryRowContext(r.Context(), `SELECT id FROM users WHERE public_id = $1`, with).Scan(&helperID); err != nil || helperID == u.ID {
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
		SELECT * FROM (SELECT m.id, su.public_id, m.body, m.created_at FROM messages m JOIN users su ON su.id = m.sender_id
		WHERE m.post_id = $1 AND m.helper_id = $2 AND NOT su.paused ORDER BY m.id DESC LIMIT 200) t ORDER BY id`, p.ID, hid)
	if err != nil {
		return err
	}
	defer rows.Close()
	msgs := []msgJSON{}
	for rows.Next() {
		var m msgJSON
		var at time.Time
		if err := rows.Scan(&m.ID, &m.By, &m.T, &at); err != nil {
			return err
		}
		m.At = ms(at)
		msgs = append(msgs, m)
	}
	return ok(w, map[string]any{"messages": msgs})
}

func (a *App) sendMessage(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		With string `json:"with"`
		Body string `json:"body"`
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
	if body == "" {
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
	var id int64
	var at time.Time
	if err := a.db.QueryRowContext(ctx, `INSERT INTO messages (post_id, helper_id, sender_id, body) VALUES ($1, $2, $3, $4) RETURNING id, created_at`,
		p.ID, hid, u.ID, body).Scan(&id, &at); err != nil {
		return err
	}
	var hidPub string
	_ = a.db.QueryRowContext(ctx, `SELECT public_id FROM users WHERE id = $1`, hid).Scan(&hidPub)
	m := &msgJSON{ID: id, By: u.PublicID, T: body, At: ms(at), Post: p.PublicID}
	a.publish(context.WithoutCancel(ctx), event{Type: "message", Post: p.PublicID, Hid: hidPub, Msg: m, Users: []int64{u.ID, other}})
	return ok(w, map[string]any{"ok": true, "message": m})
}

// ---------- photo uploads (local disk; use S3 in production) ----------

var allowedImages = map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp"}

func (a *App) upload(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), currentUser(r)
	if u.Paused {
		return errPaused
	}
	if !a.rl.allow(fmt.Sprintf("upload:%d", u.ID), 5, 10) {
		return errRate
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 6<<20+1))
	if err != nil {
		return badRequest("Upload failed.")
	}
	if len(data) > 6<<20 {
		return errf(http.StatusRequestEntityTooLarge, "toolarge", "That photo is too big. Pick one under 6 MB.")
	}
	mime := http.DetectContentType(data) // sniff the real type; never trust the header
	if _, ok := allowedImages[mime]; !ok {
		return badRequest("Please choose a photo (JPG, PNG or WebP).")
	}
	id := randToken(20)
	if err := os.WriteFile(filepath.Join(a.cfg.UploadDir, id), data, 0o640); err != nil {
		return err
	}
	if _, err := a.db.ExecContext(ctx, `INSERT INTO uploads (id, user_id, mime, size_bytes) VALUES ($1, $2, $3, $4)`, id, u.ID, mime, len(data)); err != nil {
		return err
	}
	return ok(w, map[string]any{"ok": true, "id": id})
}

// getUpload serves a photo only to its uploader and the two people in the order it belongs to.
func (a *App) getUpload(w http.ResponseWriter, r *http.Request) error {
	u := currentUser(r)
	id := chi.URLParam(r, "id")
	if u == nil {
		return errUnauthorized
	}
	if !uploadIDRe.MatchString(id) {
		return errNotFound
	}
	var mime string
	var allowed bool
	err := a.db.QueryRowContext(r.Context(), `
		SELECT up.mime, (up.user_id = $2 OR $3 OR EXISTS (SELECT 1 FROM track_updates t JOIN posts p ON p.id = t.post_id WHERE t.photo = up.id AND (p.user_id = $2 OR p.helper_id = $2)))
		FROM uploads up WHERE up.id = $1`, id, u.ID, u.isAdmin()).Scan(&mime, &allowed)
	if err != nil || !allowed {
		return errNotFound
	}
	f, err := os.Open(filepath.Join(a.cfg.UploadDir, id))
	if err != nil {
		return errNotFound
	}
	defer f.Close()
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("Content-Disposition", "inline")
	_, _ = io.Copy(w, f)
	return nil
}
