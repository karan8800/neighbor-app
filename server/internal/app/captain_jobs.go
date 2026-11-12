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
	"github.com/lib/pq"
)

// Captain jobs for store orders (docs/designs/store-orders.md). When every bag of an order is packed, one job is
// offered to approved, online captains near the store; the first to accept gets it, collects each bag with the
// code its shop reads out, and hands the order over with the customer's OTP. Delivery writes the ledger rows.

const (
	jobOfferRadiusM = 3000
	jobReofferAfter = 5 * time.Minute
	jobMaxTries     = 5
	jobLockFor      = 10 * time.Minute
	jobMaxOffers    = 12 // about an hour of re-offers; after that the job waits in the list without pushes
)

// offerJob creates the order's job and pushes it to captains near the store (the order row is locked).
func (a *App) offerJob(ctx context.Context, tx *sql.Tx, o *storeOrderRow) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO delivery_jobs (public_id, order_id, fee, payout, offers) VALUES ($1, $2, $3, $4, 1)
		ON CONFLICT (order_id) DO NOTHING`, newPublicID('j'), o.ID, o.DeliveryFee, o.RiderFee); err != nil {
		return err
	}
	return a.pushJobOffer(ctx, tx, o.ID)
}

func (a *App) pushJobOffer(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, orderID int64) error {
	rows, err := q.QueryContext(ctx, `SELECT c.user_id, j.payout FROM store_orders o JOIN stores st ON st.id = o.store_id JOIN delivery_jobs j ON j.order_id = o.id
		JOIN captains c ON c.online AND c.status = 'approved' AND c.loc IS NOT NULL AND ST_DWithin(c.loc, st.loc, $2)
		JOIN users u ON u.id = c.user_id AND NOT u.paused
		WHERE o.id = $1 AND c.user_id <> o.customer_id
		  AND NOT EXISTS (SELECT 1 FROM delivery_jobs x WHERE x.captain_id = c.user_id AND x.status IN ('assigned', 'picked'))`, orderID, jobOfferRadiusM)
	if err != nil {
		return err
	}
	var users []int64
	payout := 0
	for rows.Next() {
		var u int64
		if err := rows.Scan(&u, &payout); err != nil {
			rows.Close()
			return err
		}
		users = append(users, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(users) == 0 {
		return err
	}
	tx, okTx := q.(*sql.Tx)
	if !okTx {
		return nil
	}
	return a.enqueuePushTx(ctx, tx, users, pushNote{Kind: "deal", Tag: fmt.Sprintf("job-%d", orderID), Title: "🛵 Delivery near you · " + rupees(payout),
		Body: "Pick up a NeighborDoor order from the store and deliver it. First to accept gets it.",
		Data: map[string]string{"type": "job", "side": "captain"}})
}

// reofferJobs: the sweep pushes jobs nobody took again every few minutes. Safe on several servers.
func (a *App) reofferJobs(ctx context.Context) error {
	rows, err := a.db.QueryContext(ctx, `SELECT order_id FROM delivery_jobs WHERE status = 'offered' AND offers < $2 AND updated_at < now() - $1::interval LIMIT 50`,
		fmt.Sprintf("%d seconds", int(jobReofferAfter.Seconds())), jobMaxOffers)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		tx, err := a.begin(ctx, "sweep")
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE delivery_jobs SET offers = offers + 1, updated_at = now()
			WHERE order_id = $1 AND status = 'offered' AND offers < $3 AND updated_at < now() - $2::interval`, id, fmt.Sprintf("%d seconds", int(jobReofferAfter.Seconds())), jobMaxOffers)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 1 {
				err = a.pushJobOffer(ctx, tx, id)
			}
		}
		if err == nil {
			err = tx.Commit()
		}
		tx.Rollback()
		if err != nil {
			return err
		}
	}
	return rows.Err()
}

// ---------- the captain's view ----------

type jobRow struct {
	ID                    int64
	PublicID, Status      string
	OrderID, CaptainID    int64
	Fee, Payout           int
	CodeTries, OTPTries   int
	LockedUntil           sql.NullTime
	AssignedAt, PickedAt  sql.NullTime
	DeliveredAt, ClosedAt sql.NullTime
	OfferedAt             time.Time
}

const jobCols = `j.id, j.public_id, j.status, j.order_id, COALESCE(j.captain_id, 0), j.fee, j.payout, j.code_tries, j.otp_tries, j.locked_until,
	j.assigned_at, j.picked_at, j.delivered_at, j.closed_at, j.offered_at FROM delivery_jobs j`

func scanJob(sc rowScanner) (*jobRow, error) {
	j := &jobRow{}
	err := sc.Scan(&j.ID, &j.PublicID, &j.Status, &j.OrderID, &j.CaptainID, &j.Fee, &j.Payout, &j.CodeTries, &j.OTPTries, &j.LockedUntil,
		&j.AssignedAt, &j.PickedAt, &j.DeliveredAt, &j.ClosedAt, &j.OfferedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	return j, err
}

type jobBag struct {
	ShopCode, ShopName, ShopAddress, Status string
	Lat, Lng                                float64
	Items                                   int
}

func (a *App) jobBags(ctx context.Context, q queryer, orderID int64) ([]jobBag, error) {
	rows, err := q.QueryContext(ctx, `SELECT s.shop_type || '-' || s.shop_no, s.name, s.address, b.status, ST_Y(s.loc::geometry), ST_X(s.loc::geometry),
			(SELECT COALESCE(sum(i.qty), 0) FROM store_order_items i WHERE i.bag_id = b.id)
		FROM store_bags b JOIN shops s ON s.id = b.shop_id WHERE b.order_id = $1 AND b.status IN ('placed', 'packed', 'picked') ORDER BY s.shop_no`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []jobBag
	for rows.Next() {
		var b jobBag
		if err := rows.Scan(&b.ShopCode, &b.ShopName, &b.ShopAddress, &b.Status, &b.Lat, &b.Lng, &b.Items); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// jobJSON: an offer shows where to pick up, how far, what it pays and whether there is cash to collect; the drop
// address and the customer's name only once every bag is picked.
func (a *App) jobJSON(ctx context.Context, q queryer, j *jobRow, me *user) (map[string]any, error) {
	o, err := scanStoreOrder(q.QueryRowContext(ctx, `SELECT `+storeOrderCols+` WHERE o.id = $1`, j.OrderID))
	if err != nil {
		return nil, err
	}
	bags, err := a.jobBags(ctx, q, o.ID)
	if err != nil {
		return nil, err
	}
	m := jobOfferJSON(j, o, len(bags))
	if j.CaptainID != me.ID || j.Status == "offered" {
		return m, nil
	}
	list := make([]map[string]any, 0, len(bags))
	for _, b := range bags {
		list = append(list, map[string]any{"code": o.ref() + " · " + b.ShopCode, "shopCode": b.ShopCode, "shop": b.ShopName,
			"address": b.ShopAddress, "lat": b.Lat, "lng": b.Lng, "status": b.Status, "items": b.Items})
	}
	m["bags"] = list
	if j.Status == "picked" || j.Status == "delivered" {
		m["drop"] = map[string]any{"name": firstName(o.CustomerName), "address": o.Address, "landmark": o.Landmark, "note": o.Note,
			"lat": o.DropLat, "lng": o.DropLng}
	}
	if j.LockedUntil.Valid && j.LockedUntil.Time.After(time.Now()) {
		m["lockedUntil"] = j.LockedUntil.Time.UnixMilli()
	}
	return m, nil
}

// jobOfferJSON: what every captain near the store sees of a job before taking it.
func jobOfferJSON(j *jobRow, o *storeOrderRow, bagCount int) map[string]any {
	m := map[string]any{"id": j.PublicID, "status": j.Status, "order": o.ref(), "pay": j.Payout, "payment": o.PayMethod,
		"store":  map[string]any{"code": fmt.Sprintf("SP%d", o.StoreNumber), "name": o.StoreName, "area": o.StoreArea, "lat": o.StoreLat, "lng": o.StoreLng},
		"dropKm": roundKm(haversineKm(o.StoreLat, o.StoreLng, o.DropLat, o.DropLng)), "bagCount": bagCount, "offeredAt": j.OfferedAt.UnixMilli()}
	if o.PayMethod == "cash" && o.PayState == "unpaid" {
		m["collect"] = o.Total
	}
	return m
}

// offersJSON builds the offer list with three queries in all (captains refresh it every few seconds).
func (a *App) offersJSON(ctx context.Context, q queryer, jobs []*jobRow) ([]map[string]any, error) {
	out := []map[string]any{}
	if len(jobs) == 0 {
		return out, nil
	}
	ids := make([]int64, 0, len(jobs))
	for _, j := range jobs {
		ids = append(ids, j.OrderID)
	}
	orders := make(map[int64]*storeOrderRow, len(jobs))
	rows, err := q.QueryContext(ctx, `SELECT `+storeOrderCols+` WHERE o.id = ANY($1)`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		o, err := scanStoreOrder(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		orders[o.ID] = o
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	counts := make(map[int64]int, len(jobs))
	rows, err = q.QueryContext(ctx, `SELECT order_id, count(*) FROM store_bags WHERE order_id = ANY($1) AND status IN ('placed', 'packed', 'picked') GROUP BY 1`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			rows.Close()
			return nil, err
		}
		counts[id] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, j := range jobs {
		if o := orders[j.OrderID]; o != nil {
			out = append(out, jobOfferJSON(j, o, counts[j.OrderID]))
		}
	}
	return out, nil
}

func roundKm(km float64) float64 { return float64(int(km*10+0.5)) / 10 }

// captainJobs: GET /v1/me/captain/jobs — the captain's active job and, while online, offers near them.
func (a *App) captainJobs(w http.ResponseWriter, r *http.Request) error {
	me, ctx := currentUser(r), r.Context()
	c, err := a.approvedCaptain(ctx, a.db, me)
	if err != nil {
		return err
	}
	out := map[string]any{"active": nil, "offers": []any{}}
	if j, err := scanJob(a.db.QueryRowContext(ctx, `SELECT `+jobCols+` WHERE j.captain_id = $1 AND j.status IN ('assigned', 'picked')`, me.ID)); err == nil {
		if out["active"], err = a.jobJSON(ctx, a.db, j, me); err != nil {
			return err
		}
	} else if !errors.Is(err, errNotFound) {
		return err
	}
	if c.Online && out["active"] == nil && !me.Paused { // a paused account takes no new deliveries
		rows, err := a.db.QueryContext(ctx, `SELECT `+jobCols+` JOIN store_orders o ON o.id = j.order_id JOIN stores st ON st.id = o.store_id
			JOIN captains c ON c.user_id = $1
			WHERE j.status = 'offered' AND o.customer_id <> $1 AND c.loc IS NOT NULL AND ST_DWithin(c.loc, st.loc, $2)
			ORDER BY j.offered_at LIMIT 20`, me.ID, jobOfferRadiusM)
		if err != nil {
			return err
		}
		var jobs []*jobRow
		for rows.Next() {
			j, err := scanJob(rows)
			if err != nil {
				rows.Close()
				return err
			}
			jobs = append(jobs, j)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		offers, err := a.offersJSON(ctx, a.db, jobs)
		if err != nil {
			return err
		}
		out["offers"] = offers
	}
	return ok(w, out)
}

// captainJobAction: POST /v1/me/captain/jobs/{id} {action: accept | pickup {shop, code} | deliver {otp}}.
func (a *App) captainJobAction(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Action string `json:"action"`
		Shop   string `json:"shop"`
		Code   string `json:"code"`
		OTP    string `json:"otp"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	me, ctx := currentUser(r), r.Context()
	if !a.rl.allow(fmt.Sprintf("job:%d", me.ID), 20, 60) {
		return errRate
	}
	pub := chi.URLParam(r, "id")
	if !strings.HasPrefix(pub, "j_") || len(pub) > 40 {
		return errNotFound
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
	// lock order: the captain, the order, then its job. Holding the captain's row makes two accepts by the same
	// captain run one after the other, so the second one sees "busy" instead of hitting the unique index.
	if _, err := tx.ExecContext(ctx, `SELECT 1 FROM captains WHERE user_id = $1 FOR UPDATE`, me.ID); err != nil {
		return err
	}
	var orderID int64
	if err := tx.QueryRowContext(ctx, `SELECT order_id FROM delivery_jobs WHERE public_id = $1`, pub).Scan(&orderID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound
		}
		return err
	}
	o, err := a.loadStoreOrder(ctx, tx, orderID, true)
	if err != nil {
		return err
	}
	j, err := scanJob(tx.QueryRowContext(ctx, `SELECT `+jobCols+` WHERE j.order_id = $1 FOR UPDATE`, orderID))
	if err != nil {
		return err
	}
	var fail error // a wrong code: the try is saved (commit), then the error is answered
	switch in.Action {
	case "accept":
		switch {
		case me.Paused:
			return errf(http.StatusForbidden, "paused", "Your account is paused, so you can't take new deliveries. Message Support if you think that's wrong.")
		case j.Status != "offered":
			return conflict("taken", "Another captain took this one.")
		case !c.Online:
			return conflict("offline", "Go online to take deliveries.")
		case o.CustomerID == me.ID:
			return conflict("own_order", "You can't deliver your own order.")
		}
		var near bool
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(ST_DWithin(c.loc, st.loc, $3), false) FROM captains c, stores st WHERE c.user_id = $1 AND st.id = $2`,
			me.ID, o.StoreID, jobOfferRadiusM).Scan(&near); err != nil {
			return err
		}
		if !near {
			return conflict("too_far", "This delivery is too far from where you are.")
		}
		var busy bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM delivery_jobs WHERE captain_id = $1 AND status IN ('assigned', 'picked'))`, me.ID).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return conflict("busy", "Finish your current delivery first.")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE delivery_jobs SET status = 'assigned', captain_id = $2, assigned_at = now(), updated_at = now() WHERE id = $1`, j.ID, me.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE store_orders SET rider_id = $2, updated_at = now() WHERE id = $1`, o.ID, me.ID); err != nil {
			return err
		}
		if err := a.enqueuePushTx(ctx, tx, []int64{o.CustomerID}, pushNote{Kind: "deal", Tag: "order-" + o.ref(),
			Title: "🛵 " + c.ref() + " is collecting your order", Body: "Your NeighborDoor order " + o.ref() + " is packed. The captain is picking it up.",
			Data: map[string]string{"type": "order", "order": o.ref()}}); err != nil {
			return err
		}
	case "pickup":
		if j.Status != "assigned" || j.CaptainID != me.ID {
			return conflict("wrong_step", "This delivery isn't waiting for a pickup.")
		}
		if err := jobLocked(j); err != nil {
			return err
		}
		code, _, _ := parseShopCode(in.Shop)
		var bagID int64
		var bagStatus, pickup string
		err := tx.QueryRowContext(ctx, `SELECT b.id, b.status, b.pickup_code FROM store_bags b JOIN shops s ON s.id = b.shop_id
			WHERE b.order_id = $1 AND s.shop_type || '-' || s.shop_no = $2 AND b.status IN ('placed', 'packed', 'picked') FOR UPDATE OF b`, o.ID, code).Scan(&bagID, &bagStatus, &pickup)
		if errors.Is(err, sql.ErrNoRows) {
			return errf(http.StatusNotFound, "no_bag", "This order has no bag at that shop.")
		}
		if err != nil {
			return err
		}
		if bagStatus != "packed" {
			return conflict("wrong_step", "That bag is not ready for pickup.")
		}
		if strings.TrimSpace(in.Code) != pickup {
			if fail, err = a.jobWrongTry(ctx, tx, j, "code"); err != nil {
				return err
			}
			break
		}
		if _, err := tx.ExecContext(ctx, `UPDATE store_bags SET status = 'picked', picked_at = now(), updated_at = now() WHERE id = $1`, bagID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE delivery_jobs SET code_tries = 0, locked_until = NULL, updated_at = now() WHERE id = $1`, j.ID); err != nil {
			return err
		}
		var left int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM store_bags WHERE order_id = $1 AND status IN ('placed', 'packed')`, o.ID).Scan(&left); err != nil {
			return err
		}
		if left == 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE delivery_jobs SET status = 'picked', picked_at = now(), updated_at = now() WHERE id = $1`, j.ID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE store_orders SET status = 'picked', picked_at = now(), updated_at = now() WHERE id = $1`, o.ID); err != nil {
				return err
			}
			if err := a.enqueuePushTx(ctx, tx, []int64{o.CustomerID}, pushNote{Kind: "deal", Tag: "order-" + o.ref(),
				Title: "🛵 Your order is on the way", Body: "Share your 4-digit code with " + c.ref() + " when it arrives.",
				Data: map[string]string{"type": "order", "order": o.ref()}}); err != nil {
				return err
			}
		}
	case "deliver":
		if j.Status != "picked" || j.CaptainID != me.ID {
			return conflict("wrong_step", "Pick up every bag first.")
		}
		if err := jobLocked(j); err != nil {
			return err
		}
		if strings.TrimSpace(in.OTP) != o.OTP {
			if fail, err = a.jobWrongTry(ctx, tx, j, "otp"); err != nil {
				return err
			}
			break
		}
		if err := a.deliverStoreOrder(ctx, tx, o, j); err != nil {
			return err
		}
	default:
		return badRequest("Unknown action.")
	}
	if j, err = scanJob(tx.QueryRowContext(ctx, `SELECT `+jobCols+` WHERE j.id = $1`, j.ID)); err != nil {
		return err
	}
	out, err := a.jobJSON(ctx, tx, j, me)
	if err != nil {
		return err
	}
	if o, err = a.loadStoreOrder(ctx, tx, o.ID, false); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if fail != nil {
		return fail
	}
	a.storeOrderChanged(ctx, o)
	return ok(w, out)
}

// activeJobOrder is the order number (ND-…) of the captain's assigned or picked delivery, or "".
func activeJobOrder(ctx context.Context, q queryer, captainID int64) (string, error) {
	var no int64
	err := q.QueryRowContext(ctx, `SELECT o.number FROM delivery_jobs j JOIN store_orders o ON o.id = j.order_id
		WHERE j.captain_id = $1 AND j.status IN ('assigned', 'picked')`, captainID).Scan(&no)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return fmt.Sprintf("ND-%d", no), err
}

// releaseCaptainJob (admin suspends a captain): a delivery not picked up yet goes back to other captains; one
// already picked up must be finished first, because the captain holds the customer's goods.
func (a *App) releaseCaptainJob(ctx context.Context, tx *sql.Tx, captainID int64) error {
	var orderID int64
	err := tx.QueryRowContext(ctx, `SELECT order_id FROM delivery_jobs WHERE captain_id = $1 AND status IN ('assigned', 'picked')`, captainID).Scan(&orderID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// lock order: the order, then its job
	o, err := a.loadStoreOrder(ctx, tx, orderID, true)
	if err != nil {
		return err
	}
	var jobID int64
	var status string
	if err := tx.QueryRowContext(ctx, `SELECT id, status FROM delivery_jobs WHERE order_id = $1 FOR UPDATE`, orderID).Scan(&jobID, &status); err != nil {
		return err
	}
	if status == "picked" {
		return conflict("has_job", "This captain is carrying order "+o.ref()+". Suspend them after it is delivered.")
	}
	if status != "assigned" {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE delivery_jobs SET status = 'offered', captain_id = NULL, assigned_at = NULL, code_tries = 0, locked_until = NULL,
		offers = offers + 1, updated_at = now() WHERE id = $1`, jobID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE store_orders SET rider_id = NULL, updated_at = now() WHERE id = $1`, orderID); err != nil {
		return err
	}
	return a.pushJobOffer(ctx, tx, orderID)
}

func jobLocked(j *jobRow) error {
	if j.LockedUntil.Valid && j.LockedUntil.Time.After(time.Now()) {
		mins := int(time.Until(j.LockedUntil.Time).Minutes()) + 1
		return conflict("locked", fmt.Sprintf("Too many wrong codes. Try again in %d minutes.", mins))
	}
	return nil
}

// jobWrongTry counts a wrong pickup code or OTP; the 5th locks the job for 10 minutes and starts a fresh count.
func (a *App) jobWrongTry(ctx context.Context, tx *sql.Tx, j *jobRow, which string) (error, error) {
	col, msg := "code_tries", "That pickup code is wrong. Ask the shop to read it again."
	if which == "otp" {
		col, msg = "otp_tries", "That code is wrong. Ask the customer for the 4-digit code on their order."
	}
	var tries int
	if err := tx.QueryRowContext(ctx, `UPDATE delivery_jobs SET `+col+` = `+col+` + 1, updated_at = now() WHERE id = $1 RETURNING `+col, j.ID).Scan(&tries); err != nil {
		return nil, err
	}
	if tries >= jobMaxTries {
		if _, err := tx.ExecContext(ctx, `UPDATE delivery_jobs SET `+col+` = 0, locked_until = now() + $2::interval WHERE id = $1`, j.ID,
			fmt.Sprintf("%d seconds", int(jobLockFor.Seconds()))); err != nil {
			return nil, err
		}
		return conflict("locked", fmt.Sprintf("Too many wrong codes. Try again in %d minutes.", int(jobLockFor.Minutes()))), nil
	}
	code := "wrong_code"
	if which == "otp" {
		code = "otp_wrong"
	}
	return conflict(code, msg), nil
}

// deliverStoreOrder closes a delivered order and writes the ledger: each shop's share, the captain's fee and,
// for cash, the cash the captain now holds for NeighborDoor.
func (a *App) deliverStoreOrder(ctx context.Context, tx *sql.Tx, o *storeOrderRow, j *jobRow) error {
	if _, err := tx.ExecContext(ctx, `UPDATE delivery_jobs SET status = 'delivered', otp_tries = 0, locked_until = NULL, delivered_at = now(), closed_at = now(), updated_at = now()
		WHERE id = $1`, j.ID); err != nil {
		return err
	}
	paid := ""
	if o.PayMethod == "cash" {
		paid = ", payment_state = 'paid', paid_at = now()"
	}
	if _, err := tx.ExecContext(ctx, `UPDATE store_orders SET status = 'delivered', delivered_at = now(), closed_at = now(), updated_at = now()`+paid+` WHERE id = $1`, o.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE store_bags SET closed_at = now(), updated_at = now() WHERE order_id = $1 AND status = 'picked'`, o.ID); err != nil {
		return err
	}
	actor := j.CaptainID
	if _, err := tx.ExecContext(ctx, `INSERT INTO store_ledger (party, party_id, order_id, kind, amount, actor_id)
		SELECT 'shop', b.shop_id, b.order_id, 'shop_share', b.share, $2 FROM store_bags b WHERE b.order_id = $1 AND b.status = 'picked' AND b.share > 0`, o.ID, actor); err != nil {
		return err
	}
	if j.Payout > 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO store_ledger (party, party_id, order_id, kind, amount, actor_id) VALUES ('captain', $1, $2, 'rider_fee', $3, $1)`,
			j.CaptainID, o.ID, j.Payout); err != nil {
			return err
		}
	}
	if o.PayMethod == "cash" && o.PayState == "unpaid" && o.Total > 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO store_ledger (party, party_id, order_id, kind, amount, actor_id) VALUES ('captain', $1, $2, 'cash_collected', $3, $1)`,
			j.CaptainID, o.ID, -o.Total); err != nil {
			return err
		}
	}
	return a.enqueuePushTx(ctx, tx, []int64{o.CustomerID}, pushNote{Kind: "deal", Tag: "order-" + o.ref(), Title: "🎉 Delivered",
		Body: "Your NeighborDoor order " + o.ref() + " was delivered. Thank you!", Data: map[string]string{"type": "order", "order": o.ref()}})
}
