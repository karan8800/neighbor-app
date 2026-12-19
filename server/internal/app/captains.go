package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// Captains are NeighborDoor's own delivery partners (docs/designs/delivery-captains.md, PR 1).
// A user applies from the customer side, an admin approves, and the user can then switch to the
// captain side of the app (session mode "captain"), go online with a location and, in PR 2, take
// delivery jobs. The captain's location is kept only for matching jobs near a shop; it is never
// shown to other users and never used for pricing.

var captainVehicles = map[string]bool{"bike": true, "scooter": true, "cycle": true, "walk": true}

type captainRow struct {
	UserID     int64
	UserPub    string
	Nick       string
	Area       string
	Number     sql.NullInt64
	Status     string
	Vehicle    string
	Note       string
	Online     bool
	HasLoc     bool
	LocAt      sql.NullTime
	Strikes    int
	AppliedAt  time.Time
	ApprovedAt sql.NullTime
}

const captainCols = `c.user_id, u.public_id, u.name, u.area, c.number, c.status, c.vehicle, c.note, c.online, c.loc IS NOT NULL, c.loc_at,
	c.strikes, c.applied_at, c.approved_at`
const captainFrom = ` FROM captains c JOIN users u ON u.id = c.user_id`

func scanCaptain(s interface{ Scan(...any) error }) (*captainRow, error) {
	c := &captainRow{}
	err := s.Scan(&c.UserID, &c.UserPub, &c.Nick, &c.Area, &c.Number, &c.Status, &c.Vehicle, &c.Note, &c.Online, &c.HasLoc, &c.LocAt,
		&c.Strikes, &c.AppliedAt, &c.ApprovedAt)
	return c, err
}

// ref is the public captain number ("CPT-1001"), empty until approval.
func (c *captainRow) ref() string {
	if !c.Number.Valid {
		return ""
	}
	return fmt.Sprintf("CPT-%d", c.Number.Int64)
}

// json is what the captain sees about themself and what the admin list shows (no coordinates).
func (c *captainRow) json() map[string]any {
	return map[string]any{"id": c.UserPub, "nick": c.Nick, "area": c.Area, "number": c.ref(), "status": c.Status,
		"vehicle": c.Vehicle, "note": c.Note, "online": c.Online, "strikes": c.Strikes,
		"appliedAt": ms(c.AppliedAt), "approvedAt": nullMs(c.ApprovedAt), "lastSeen": nullMs(c.LocAt)}
}

// myCaptain loads the viewer's captain row (nil when they never applied).
func (a *App) myCaptain(ctx context.Context, q queryer, uid int64) (*captainRow, error) {
	c, err := scanCaptain(q.QueryRowContext(ctx, `SELECT `+captainCols+captainFrom+` WHERE c.user_id = $1`, uid))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return c, err
}

func captainEvent(ctx context.Context, tx *sql.Tx, captainID int64, kind, note string, actor int64) error {
	var actorID any
	if actor != 0 {
		actorID = actor
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO captain_events (captain_id, kind, note, actor_id) VALUES ($1, $2, $3, $4)`, captainID, kind, note, actorID)
	return err
}

// applyCaptain: POST /v1/me/captain/apply {vehicle, note} — ask to become a captain (customer side).
func (a *App) applyCaptain(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Vehicle string `json:"vehicle"`
		Note    string `json:"note"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	me, ctx := currentUser(r), r.Context()
	if !captainVehicles[in.Vehicle] {
		return badRequest("Pick how you'll deliver: bike, scooter, cycle or on foot.")
	}
	if me.Paused {
		return errf(http.StatusForbidden, "paused", "Your account is paused.")
	}
	if !a.rl.allow("captain-apply:"+me.PublicID, 3, 3) {
		return errRate
	}
	tx, err := a.begin(ctx, "customer")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	existing, err := a.myCaptain(ctx, tx, me.ID)
	if err != nil {
		return err
	}
	if existing != nil {
		switch existing.Status {
		case "suspended":
			return conflict("suspended", "Your captain account is suspended. Message Support if you think that's wrong.")
		default:
			return conflict("already_applied", "You've already applied. We'll tell you when it's approved.")
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO captains (user_id, vehicle, note) VALUES ($1, $2, $3)`, me.ID, in.Vehicle, clean(in.Note, 200)); err != nil {
		return err
	}
	if err := captainEvent(ctx, tx, me.ID, "applied", in.Vehicle, me.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	c, err := a.myCaptain(ctx, a.db, me.ID)
	if err != nil {
		return err
	}
	return ok(w, c.json())
}

// approvedCaptain loads the viewer's captain row for the captain side and refuses when it is not approved.
func (a *App) approvedCaptain(ctx context.Context, q queryer, me *user) (*captainRow, error) {
	c, err := a.myCaptain(ctx, q, me.ID)
	if err != nil {
		return nil, err
	}
	switch {
	case c == nil:
		return nil, conflict("not_registered", "Apply as a captain first.")
	case c.Status == "suspended":
		return nil, conflict("suspended", "Your captain account is suspended. Message Support if you think that's wrong.")
	case c.Status != "approved":
		return nil, conflict("not_registered", "Your application is still being checked.")
	}
	return c, nil
}

// getMyCaptain: GET /v1/me/captain — the captain's own profile and today's numbers (captain side).
func (a *App) getMyCaptain(w http.ResponseWriter, r *http.Request) error {
	me, ctx := currentUser(r), r.Context()
	// a suspended captain still sees their own profile (number, the pause banner); only going online is refused
	c, err := a.myCaptain(ctx, a.db, me.ID)
	if err != nil {
		return err
	}
	if c == nil || c.Status == "pending" {
		return conflict("not_registered", "Your application is still being checked.")
	}
	out := c.json()
	var drops, earned int
	if err := a.db.QueryRowContext(ctx, `SELECT count(*), COALESCE(sum(payout), 0) FROM delivery_jobs
		WHERE captain_id = $1 AND status = 'delivered' AND delivered_at >= date_trunc('day', now() AT TIME ZONE 'Asia/Kolkata') AT TIME ZONE 'Asia/Kolkata'`,
		me.ID).Scan(&drops, &earned); err != nil {
		return err
	}
	out["today"] = map[string]any{"drops": drops, "earned": earned}
	return ok(w, out)
}

// setCaptainOnline: PUT /v1/me/captain/online {online, lat, lng} — go online (with where you are) or offline.
// PUT /v1/me/captain/loc {lat, lng} refreshes the location while online.
func (a *App) setCaptainOnline(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Online *bool   `json:"online"`
		Lat    float64 `json:"lat"`
		Lng    float64 `json:"lng"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	me, ctx := currentUser(r), r.Context()
	locOnly := strings.HasSuffix(r.URL.Path, "/loc")
	if !a.rl.allow("captain-ping:"+me.PublicID, 6, 12) {
		return errRate
	}
	tx, err := a.begin(ctx, "captain")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	c, err := a.approvedCaptain(ctx, tx, me)
	if err != nil {
		return err
	}
	online := c.Online
	if !locOnly {
		if in.Online == nil {
			return badRequest("Say whether you're online.")
		}
		online = *in.Online
	}
	if online {
		if !okLatLng(in.Lat, in.Lng) {
			return badRequest("We need your location to offer deliveries near you.")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE captains SET online = true, loc = ST_SetSRID(ST_MakePoint($2, $3), 4326)::geography, loc_at = now(), updated_at = now() WHERE user_id = $1`,
			me.ID, in.Lng, in.Lat); err != nil {
			return err
		}
	} else {
		if ref, err := activeJobOrder(ctx, tx, me.ID); err != nil {
			return err
		} else if ref != "" {
			return conflict("has_job", "Finish delivery "+ref+" before you go offline.")
		}
		var foodNo int64
		if err := tx.QueryRowContext(ctx, `SELECT o.number FROM delivery_tasks t JOIN food_orders o ON o.id = t.order_id
			WHERE t.rider_id = $1 AND t.status IN `+deliveryActiveSQL, me.ID).Scan(&foodNo); err == nil {
			return conflict("has_job", fmt.Sprintf("Finish delivery ND-%d before you go offline.", foodNo))
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		// offline: forget the location too; it has no use and should not linger
		if _, err := tx.ExecContext(ctx, `UPDATE captains SET online = false, loc = NULL, loc_at = NULL, updated_at = now() WHERE user_id = $1`, me.ID); err != nil {
			return err
		}
	}
	if !locOnly && online != c.Online {
		kind := "offline"
		if online {
			kind = "online"
		}
		if err := captainEvent(ctx, tx, me.ID, kind, "", me.ID); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	c, err = a.myCaptain(ctx, a.db, me.ID)
	if err != nil {
		return err
	}
	return ok(w, c.json())
}

// adminCaptains: GET /v1/admin/captains?view=pending|approved|suspended|all — the owner's captain desk.
func (a *App) adminCaptains(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "view_users"); err != nil {
		return err
	}
	view, where, order := r.URL.Query().Get("view"), "", "c.applied_at ASC"
	switch view {
	case "", "pending":
		view, where = "pending", "c.status = 'pending'"
	case "approved":
		where, order = "c.status = 'approved'", "c.online DESC, c.number ASC"
	case "suspended":
		where, order = "c.status = 'suspended'", "c.updated_at DESC"
	case "all":
		where, order = "TRUE", "c.applied_at DESC"
	default:
		return badRequest("Unknown filter.")
	}
	rows, err := a.db.QueryContext(r.Context(), `SELECT `+captainCols+captainFrom+` WHERE `+where+` ORDER BY `+order+` LIMIT 200`)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		c, err := scanCaptain(rows)
		if err != nil {
			return err
		}
		items = append(items, c.json())
	}
	var pending, approved, online int
	if err := a.db.QueryRowContext(r.Context(), `SELECT count(*) FILTER (WHERE status = 'pending'), count(*) FILTER (WHERE status = 'approved'),
		count(*) FILTER (WHERE status = 'approved' AND online) FROM captains`).Scan(&pending, &approved, &online); err != nil {
		return err
	}
	return ok(w, map[string]any{"view": view, "items": items, "counts": map[string]int{"pending": pending, "approved": approved, "online": online}})
}

// adminCaptainAction: POST /v1/admin/captains/{id} {action: approve|suspend|reinstate, reason}
// {id} is the user's public id. Audited in the same transaction as the change.
func (a *App) adminCaptainAction(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Action string `json:"action"`
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	switch in.Action {
	case "approve", "suspend", "reinstate":
	default:
		return badRequest("Unknown action.")
	}
	if err := a.requireAdminPermission(r, "manage_users"); err != nil {
		return err
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	ctx, me := r.Context(), currentUser(r)
	tx, err := a.begin(ctx, "admin")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := a.requireAdminPermissionTx(r, tx, "manage_users"); err != nil {
		return err
	}
	var uid int64
	if err := tx.QueryRowContext(ctx, `SELECT user_id FROM captains c JOIN users u ON u.id = c.user_id WHERE u.public_id = $1 FOR UPDATE OF c`, chi.URLParam(r, "id")).Scan(&uid); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound
		}
		return err
	}
	c, err := a.myCaptain(ctx, tx, uid)
	if err != nil {
		return err
	}
	switch in.Action {
	case "approve":
		if c.Status != "pending" {
			return conflict("wrong_step", "This captain is already "+c.Status+".")
		}
		_, err = tx.ExecContext(ctx, `UPDATE captains SET status = 'approved', number = COALESCE(number, nextval('captain_no')), approved_at = now(), approved_by = $2, updated_at = now() WHERE user_id = $1`, uid, me.ID)
	case "suspend":
		if c.Status != "approved" {
			return conflict("wrong_step", "Only an approved captain can be suspended.")
		}
		if err = a.releaseCaptainJob(ctx, tx, uid); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE captains SET status = 'suspended', online = false, loc = NULL, loc_at = NULL, updated_at = now() WHERE user_id = $1`, uid)
	case "reinstate":
		if c.Status != "suspended" {
			return conflict("wrong_step", "Only a suspended captain can be reinstated.")
		}
		_, err = tx.ExecContext(ctx, `UPDATE captains SET status = 'approved', strikes = 0, updated_at = now() WHERE user_id = $1`, uid)
	}
	if err != nil {
		return err
	}
	kind := map[string]string{"approve": "approved", "suspend": "suspended", "reinstate": "reinstated"}[in.Action]
	if err := captainEvent(ctx, tx, uid, kind, reason, me.ID); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "admin.captain."+in.Action, c.UserPub, map[string]any{"reason": reason, "before": c.Status, "number": c.ref()}); err != nil {
		return err
	}
	note := pushNote{Kind: "deal", Tag: "captain-" + c.UserPub, Data: map[string]string{"type": "captain"}}
	switch in.Action {
	case "approve":
		note.Title, note.Body = "🛵 You're a NeighborDoor captain", "Switch to your captain account and go online to get deliveries."
	case "suspend":
		note.Title, note.Body = "Captain account paused", "Message Support from Chats if you think that's wrong."
	case "reinstate":
		note.Title, note.Body = "Captain account is back", "You can go online again."
	}
	if err := a.enqueuePushTx(ctx, tx, []int64{uid}, note); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	c, err = a.myCaptain(ctx, a.db, uid)
	if err != nil {
		return err
	}
	return ok(w, c.json())
}
