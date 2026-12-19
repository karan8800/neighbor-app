package app

import (
	"context"
	"database/sql"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/lib/pq"
)

// What NeighborDoor staff see of food orders (docs/designs/food-delivery-v1.md §9.5, plan 4a).
//
//   - Reads need `view_orders`. Phone numbers are masked unless the staff member also has `view_contacts`, and
//     every unmasked read is written to the audit log.
//   - The two hand-over codes are never returned here: a staff member who could read a code out could close a
//     delivery that never happened. Staff can unlock code entry (food_admin_actions.go), not bypass it.
//   - Lists are keyset-paginated on the order id and read the partial indexes of migration 0033, so they stay
//     fast however many closed orders there are.

const (
	foodLiveSQL   = `('placed', 'accepted', 'ready', 'picked_up', 'arrived')`
	foodReviewSQL = `('refused', 'not_found', 'failed')`
	adminFoodPage = 30
)

// foodFlagsSQL is why an order needs a person, computed for the aliases o (food_orders) and t (delivery_tasks):
//
//	no_rider       still searching after the "no rider yet" alert
//	late           in progress more than 10 minutes past the time the customer was promised
//	code_locked    a hand-over code is locked after wrong tries
//	review         it ended refused, not found or failed in the last 7 days and nobody has marked it reviewed
//	refund_failed  Razorpay would not take one of its refunds
const foodFlagsSQL = `array_remove(ARRAY[
	CASE WHEN t.status = 'searching' AND t.staff_alerted_at IS NOT NULL THEN 'no_rider' END,
	CASE WHEN o.status IN ` + foodLiveSQL + ` AND o.promised_at < now() - interval '10 minutes' THEN 'late' END,
	CASE WHEN o.status IN ` + foodLiveSQL + ` AND (t.pickup_locked_until > now() OR t.delivery_locked_until > now()) THEN 'code_locked' END,
	CASE WHEN o.status IN ` + foodReviewSQL + ` AND o.closed_at > now() - interval '7 days'
		AND NOT EXISTS (SELECT 1 FROM food_order_notes n WHERE n.order_id = o.id AND n.kind = 'reviewed') THEN 'review' END,
	CASE WHEN EXISTS (SELECT 1 FROM food_refunds f WHERE f.order_id = o.id AND f.status = 'failed') THEN 'refund_failed' END
], NULL)::text[]`

// foodAttentionSQL narrows to the few orders that can carry a flag at all, each through its own partial index.
const foodAttentionSQL = `o.id IN (SELECT id FROM food_orders WHERE status IN ` + foodLiveSQL + `
		UNION ALL SELECT id FROM food_orders WHERE status IN ` + foodReviewSQL + ` AND closed_at > now() - interval '7 days'
		UNION ALL SELECT order_id FROM food_refunds WHERE status = 'failed')
	AND cardinality(` + foodFlagsSQL + `) > 0`

var orderNumberRe = regexp.MustCompile(`^(?i:ND-?)?([0-9]{1,15})$`)

func rfc(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// queryMaps runs a query and turns each row into a JSON object.
func queryMaps(ctx context.Context, q queryer, scan func(*sql.Rows) (map[string]any, error), query string, args ...any) ([]map[string]any, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		m, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// GET /v1/admin/food/orders?view=attention|live|closed|all&q=&after=<order id>
//
// q is an order number ("ND-100012" or "100012"), an order id, or part of a restaurant's name.
func (a *App) adminFoodOrders(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "view_orders"); err != nil {
		return err
	}
	var args []any
	arg := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
	view := r.URL.Query().Get("view")
	var where []string
	switch view {
	case "", "attention":
		view = "attention"
		where = append(where, foodAttentionSQL)
	case "live":
		where = append(where, `o.status IN `+foodLiveSQL)
	case "closed":
		where = append(where, `o.closed_at IS NOT NULL`)
	case "all":
	default:
		return badRequest("Unknown filter.")
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len([]rune(q)) > 60 {
		return badRequest("Search must be 60 characters or fewer.")
	}
	if m := orderNumberRe.FindStringSubmatch(q); m != nil {
		n, _ := strconv.ParseInt(m[1], 10, 64)
		where = append(where, `o.number = `+arg(n))
	} else if q != "" {
		p := arg(q)
		where = append(where, `(o.public_id = `+p+` OR o.restaurant_id IN (SELECT id FROM restaurants WHERE strpos(lower(name), lower(`+p+`)) > 0))`)
	}
	if after := r.URL.Query().Get("after"); after != "" {
		where = append(where, `o.id < (SELECT id FROM food_orders WHERE public_id = `+arg(after)+`)`)
	}
	if len(where) == 0 {
		where = append(where, `TRUE`)
	}
	items, err := queryMaps(r.Context(), a.db, func(rows *sql.Rows) (map[string]any, error) {
		var customer, delivery, rider string
		var flags pq.StringArray
		o, err := scanFoodOrder(rows, &customer, &delivery, &rider, &flags)
		if err != nil {
			return nil, err
		}
		return map[string]any{"id": o.PublicID, "ref": o.ref(), "status": o.Status,
			"restaurant": map[string]any{"id": o.RestaurantPID, "name": o.RestaurantName}, "customer": firstName(customer),
			"toPayPaise": o.Bill.ToPay, "refundedPaise": o.RefundedPaise, "createdAt": rfc(o.CreatedAt), "placedAt": nullTime(o.PlacedAt),
			"promisedAt": nullTime(o.PromisedAt), "closedAt": nullTime(o.ClosedAt), "cancelBy": o.CancelBy,
			"delivery": delivery, "rider": firstName(rider), "flags": []string(append(pq.StringArray{}, flags...))}, nil
	}, `SELECT `+foodOrderCols+`, cu.name, COALESCE(t.status, ''), COALESCE(ru.name, ''), `+foodFlagsSQL+foodOrderFrom+`
		JOIN users cu ON cu.id = o.customer_id LEFT JOIN delivery_tasks t ON t.order_id = o.id LEFT JOIN users ru ON ru.id = t.rider_id
		WHERE `+strings.Join(where, ` AND `)+` ORDER BY o.id DESC LIMIT `+arg(adminFoodPage+1), args...)
	if err != nil {
		return err
	}
	next := ""
	if len(items) > adminFoodPage {
		items = items[:adminFoodPage]
		next = items[adminFoodPage-1]["id"].(string)
	}
	return ok(w, map[string]any{"view": view, "items": items, "next": next})
}

// staffPhone shows a phone number to staff: whole with `view_contacts`, masked otherwise.
func (a *App) staffPhone(r *http.Request, phone string) string {
	if a.hasAdminPermission(currentUser(r), "view_contacts") {
		return phone
	}
	return maskPhone(phone)
}

// GET /v1/admin/food/orders/{id}: everything about one order except the hand-over codes.
func (a *App) adminFoodOrder(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "view_orders"); err != nil {
		return err
	}
	ctx := r.Context()
	o, err := loadFoodOrder(ctx, a.db, false, `o.public_id = $1`, chi.URLParam(r, "id"))
	if err != nil {
		return err
	}
	out, err := a.adminFoodOrderJSON(r, o)
	if err != nil {
		return err
	}
	if a.hasAdminPermission(currentUser(r), "view_contacts") {
		if err := a.auditAdminRead(r, "admin.food.order.contacts", o.PublicID, 1); err != nil {
			return err
		}
	}
	return ok(w, out)
}

func (a *App) adminFoodOrderJSON(r *http.Request, o *foodOrderRow) (map[string]any, error) {
	ctx, me := r.Context(), currentUser(r)
	items, err := loadFoodOrderItems(ctx, a.db, o.ID)
	if err != nil {
		return nil, err
	}
	j := o.customerJSON(items)
	delete(j, "canCancel")
	delete(j, "refundNote")
	var custPID, custName, custPhone, restPhone, payStatus, payMethod, rzpOrder, rzpPayment string
	var payAmount, payGateway, staffRefunded int64
	var flags pq.StringArray
	if err := a.db.QueryRowContext(ctx, `SELECT cu.public_id, cu.name, COALESCE(cu.phone, ''), r.phone, COALESCE(p.status, ''), COALESCE(p.method, ''),
			COALESCE(p.amount_paise, 0), COALESCE(p.gateway_paise, 0), COALESCE(p.rzp_order_id, ''), COALESCE(p.rzp_payment_id, ''),
			(SELECT COALESCE(sum(f.amount_paise), 0) FROM food_refunds f WHERE f.order_id = o.id AND f.reason LIKE 'staff\_%'), `+foodFlagsSQL+foodOrderFrom+`
		JOIN users cu ON cu.id = o.customer_id LEFT JOIN food_payments p ON p.order_id = o.id LEFT JOIN delivery_tasks t ON t.order_id = o.id
		WHERE o.id = $1`, o.ID).Scan(&custPID, &custName, &custPhone, &restPhone, &payStatus, &payMethod, &payAmount, &payGateway, &rzpOrder, &rzpPayment,
		&staffRefunded, &flags); err != nil {
		return nil, err
	}
	j["flags"] = []string(append(pq.StringArray{}, flags...))
	j["customer"] = map[string]any{"id": custPID, "name": custName, "phone": a.staffPhone(r, custPhone)}
	j["restaurant"] = map[string]any{"id": o.RestaurantPID, "name": o.RestaurantName, "phone": restPhone}
	j["payment"] = nil
	if payStatus != "" {
		j["payment"] = map[string]any{"status": payStatus, "method": payMethod, "amountPaise": payAmount, "gatewayPaise": payGateway,
			"rzpOrderId": rzpOrder, "rzpPaymentId": rzpPayment}
	}
	t, err := loadDeliveryTask(ctx, a.db, false, o.ID)
	if err != nil {
		return nil, err
	}
	j["delivery"] = nil
	if t != nil {
		d := map[string]any{"id": t.PublicID, "status": t.Status, "rider": nil, "feePaise": t.FeePaise, "tipPaise": t.TipPaise,
			"waitBonusPaise": t.WaitBonusPaise, "distanceM": t.DistanceM, "offerRound": t.OfferRound, "callTries": t.CallTries,
			"pickupLockedUntil": futureTime(t.PickupLockedUntil), "deliveryLockedUntil": futureTime(t.DeliveryLockedUntil),
			"searchStartedAt": rfc(t.SearchStartedAt), "staffAlertedAt": nullTime(t.StaffAlertedAt), "assignedAt": nullTime(t.AssignedAt),
			"atRestaurantAt": nullTime(t.AtRestaurantAt), "pickedAt": nullTime(t.PickedAt), "arrivedAt": nullTime(t.ArrivedAt), "closedAt": nullTime(t.ClosedAt)}
		if t.RiderID.Valid {
			var pid, name, phone string
			if err := a.db.QueryRowContext(ctx, `SELECT public_id, name, COALESCE(phone, '') FROM users WHERE id = $1`, t.RiderID.Int64).Scan(&pid, &name, &phone); err != nil {
				return nil, err
			}
			d["rider"] = map[string]any{"id": pid, "name": name, "phone": a.staffPhone(r, phone)}
		}
		if d["offers"], err = queryMaps(ctx, a.db, func(rows *sql.Rows) (map[string]any, error) {
			var name, result string
			var round int
			var offered time.Time
			var answered sql.NullTime
			err := rows.Scan(&name, &round, &result, &offered, &answered)
			return map[string]any{"rider": name, "round": round, "result": result, "offeredAt": rfc(offered), "answeredAt": nullTime(answered)}, err
		}, `SELECT u.name, f.round, f.result, f.offered_at, f.answered_at FROM delivery_offers f JOIN users u ON u.id = f.rider_id
			WHERE f.task_id = $1 ORDER BY f.id DESC LIMIT 50`, t.ID); err != nil {
			return nil, err
		}
		j["delivery"] = d
	}
	if j["refunds"], err = queryMaps(ctx, a.db, scanAdminRefund, `SELECT `+adminRefundCols+adminRefundFrom+` WHERE f.order_id = $1 ORDER BY f.id`, o.ID); err != nil {
		return nil, err
	}
	if j["ledger"], err = queryMaps(ctx, a.db, func(rows *sql.Rows) (map[string]any, error) {
		var party, kind string
		var amount int64
		var at time.Time
		err := rows.Scan(&party, &kind, &amount, &at)
		return map[string]any{"party": party, "kind": kind, "amountPaise": amount, "at": rfc(at)}, err
	}, `SELECT party, kind, amount_paise, created_at FROM food_ledger WHERE order_id = $1 ORDER BY id`, o.ID); err != nil {
		return nil, err
	}
	if j["events"], err = queryMaps(ctx, a.db, func(rows *sql.Rows) (map[string]any, error) {
		var from, to, source, by string
		var at time.Time
		err := rows.Scan(&from, &to, &source, &by, &at)
		return map[string]any{"from": from, "to": to, "source": source, "by": by, "at": rfc(at)}, err
	}, `SELECT e.from_status, e.to_status, e.source, COALESCE(u.name, ''), e.created_at FROM food_order_events e LEFT JOIN users u ON u.id = e.actor_id
		WHERE e.order_id = $1 ORDER BY e.id`, o.ID); err != nil {
		return nil, err
	}
	// Reading a photo itself needs `view_private_files` (files.go); the list only says what exists.
	if j["photos"], err = queryMaps(ctx, a.db, func(rows *sql.Rows) (map[string]any, error) {
		var kind, upload, note, by string
		var at time.Time
		err := rows.Scan(&kind, &upload, &note, &by, &at)
		return map[string]any{"kind": kind, "uploadId": upload, "note": note, "by": by, "at": rfc(at)}, err
	}, `SELECT p.kind, p.upload_id, p.note, u.name, p.created_at FROM order_photos p JOIN users u ON u.id = p.by_id WHERE p.order_id = $1 ORDER BY p.id`, o.ID); err != nil {
		return nil, err
	}
	if j["notes"], err = queryMaps(ctx, a.db, func(rows *sql.Rows) (map[string]any, error) {
		var kind, body, by string
		var at time.Time
		err := rows.Scan(&kind, &body, &by, &at)
		return map[string]any{"kind": kind, "body": body, "by": by, "at": rfc(at)}, err
	}, `SELECT n.kind, n.body, u.name, n.created_at FROM food_order_notes n JOIN users u ON u.id = n.by_id WHERE n.order_id = $1 ORDER BY n.id`, o.ID); err != nil {
		return nil, err
	}
	// What this staff member could do right now. The action itself checks everything again.
	actions := []string{"note"}
	manage := a.hasAdminPermission(me, "manage_orders")
	switch {
	case foodOrderFinal[o.Status]:
		if manage {
			actions = append(actions, "reviewed")
		}
	case o.Status == "picked_up" || o.Status == "arrived":
		if manage {
			actions = append(actions, "fail", "unlock")
		}
	default:
		if manage {
			actions = append(actions, "cancel")
			if t != nil && (t.Status == "assigned" || t.Status == "at_restaurant") {
				actions = append(actions, "reassign", "unlock")
			}
		}
	}
	refundable := foodRefundable(o, payStatus == "captured")
	limit := a.staffRefundLimit(me) - staffRefunded
	if refundable > 0 && limit > 0 && a.hasAdminPermission(me, "refund_orders") {
		actions = append(actions, "refund")
	}
	j["actions"], j["refundablePaise"], j["refundLimitPaise"] = actions, refundable, max(min(limit, refundable), 0)
	return map[string]any{"order": j}, nil
}

// foodRefundable is what staff could still give back on a closed, paid order: what the customer paid less what
// has already gone back.
func foodRefundable(o *foodOrderRow, captured bool) int64 {
	if !captured || !foodOrderFinal[o.Status] || !o.SettledAt.Valid {
		return 0
	}
	return max(o.Bill.ToPay+o.RemovedPaise-o.RefundedPaise, 0)
}

// ---------- refunds ----------

const adminRefundCols = `f.public_id, o.public_id, o.number, f.amount_paise, f.reason, f.status, f.tries, f.last_error, COALESCE(f.rzp_refund_id, ''),
	COALESCE(u.name, ''), f.created_at, f.updated_at`
const adminRefundFrom = ` FROM food_refunds f JOIN food_orders o ON o.id = f.order_id LEFT JOIN users u ON u.id = f.decided_by`

func scanAdminRefund(rows *sql.Rows) (map[string]any, error) {
	var id, orderID, reason, status, lastErr, rzp, by string
	var number, amount int64
	var tries int
	var created, updated time.Time
	err := rows.Scan(&id, &orderID, &number, &amount, &reason, &status, &tries, &lastErr, &rzp, &by, &created, &updated)
	return map[string]any{"id": id, "order": map[string]any{"id": orderID, "ref": "ND-" + strconv.FormatInt(number, 10)}, "amountPaise": amount,
		"reason": reason, "status": status, "tries": tries, "lastError": lastErr, "rzpRefundId": rzp, "by": by,
		"createdAt": rfc(created), "updatedAt": rfc(updated)}, err
}

// GET /v1/admin/food/refunds?view=failed|open|all&after=<refund id>
//
// failed: Razorpay refused it 12 times and a person must look. open: decided but not yet confirmed by Razorpay.
func (a *App) adminFoodRefunds(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "view_orders"); err != nil {
		return err
	}
	view, where := r.URL.Query().Get("view"), ""
	switch view {
	case "", "failed":
		view, where = "failed", `f.status = 'failed'`
	case "open":
		where = `f.status IN ('pending', 'started')`
	case "all":
		where = `TRUE`
	default:
		return badRequest("Unknown filter.")
	}
	items, err := queryMaps(r.Context(), a.db, scanAdminRefund, `SELECT `+adminRefundCols+adminRefundFrom+`
		WHERE `+where+` AND ($1 = '' OR f.id < (SELECT id FROM food_refunds WHERE public_id = $1)) ORDER BY f.id DESC LIMIT $2`,
		r.URL.Query().Get("after"), adminFoodPage+1)
	if err != nil {
		return err
	}
	next := ""
	if len(items) > adminFoodPage {
		items = items[:adminFoodPage]
		next = items[adminFoodPage-1]["id"].(string)
	}
	return ok(w, map[string]any{"view": view, "items": items, "next": next})
}

// ---------- the day at a glance ----------

// GET /v1/admin/food/overview
func (a *App) adminFoodOverview(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "view_orders"); err != nil {
		return err
	}
	var live, attention, refundsFailed, refundsOpen, ridersOnline, ridersBusy, kitchensOpen, placed, delivered, ended int
	var paused bool
	if err := a.db.QueryRowContext(r.Context(), `SELECT
			(SELECT count(*) FROM food_orders WHERE status IN `+foodLiveSQL+`),
			(SELECT count(*) FROM food_orders o LEFT JOIN delivery_tasks t ON t.order_id = o.id WHERE `+foodAttentionSQL+`),
			(SELECT count(*) FROM food_refunds WHERE status = 'failed'),
			(SELECT count(*) FROM food_refunds WHERE status = 'pending'),
			(SELECT count(*) FROM captains WHERE status = 'approved' AND online),
			(SELECT count(*) FROM delivery_tasks WHERE status IN `+deliveryActiveSQL+`),
			(SELECT count(*) FROM restaurants WHERE status = 'live' AND is_open AND archived_at IS NULL),
			(SELECT orders_paused FROM food_settings WHERE id = 1),
			count(*), count(*) FILTER (WHERE status = 'delivered'), count(*) FILTER (WHERE closed_at IS NOT NULL AND status <> 'delivered')
		FROM food_orders WHERE placed_at >= `+istDayStart).Scan(&live, &attention, &refundsFailed, &refundsOpen, &ridersOnline, &ridersBusy, &kitchensOpen,
		&paused, &placed, &delivered, &ended); err != nil {
		return err
	}
	return ok(w, map[string]any{"live": live, "attention": attention, "refundsFailed": refundsFailed, "refundsPending": refundsOpen,
		"ridersOnline": ridersOnline, "ridersBusy": ridersBusy, "kitchensOpen": kitchensOpen, "ordersPaused": paused,
		"today": map[string]int{"placed": placed, "delivered": delivered, "endedOtherwise": ended}})
}

// GET /v1/admin/food/riders: approved riders who are online or carrying an order, with where they are and what
// they did today. For the live map and for finding a rider by hand when an order has none.
func (a *App) adminFoodRiders(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "view_orders"); err != nil {
		return err
	}
	items, err := queryMaps(r.Context(), a.db, func(rows *sql.Rows) (map[string]any, error) {
		var pid, name, phone, vehicle, taskStatus, orderPID string
		var number, orderNo sql.NullInt64
		var online bool
		var lat, lng sql.NullFloat64
		var locAt, breakUntil, pausedUntil sql.NullTime
		var battery sql.NullInt64
		var done, drops int
		if err := rows.Scan(&pid, &name, &phone, &number, &vehicle, &online, &lat, &lng, &locAt, &battery, &breakUntil, &pausedUntil,
			&taskStatus, &orderPID, &orderNo, &done, &drops); err != nil {
			return nil, err
		}
		m := map[string]any{"id": pid, "name": name, "phone": a.staffPhone(r, phone), "vehicle": vehicle, "online": online, "lastSeen": nullTime(locAt),
			"battery": nil, "breakUntil": futureTime(breakUntil), "offersPausedUntil": futureTime(pausedUntil), "task": nil,
			"today": map[string]int{"delivered": done, "drops": drops}}
		if number.Valid {
			m["number"] = "CPT-" + strconv.FormatInt(number.Int64, 10)
		}
		if battery.Valid {
			m["battery"] = battery.Int64
		}
		if lat.Valid && lng.Valid {
			m["lat"], m["lng"] = lat.Float64, lng.Float64
		}
		if taskStatus != "" {
			m["task"] = map[string]any{"status": taskStatus, "order": map[string]any{"id": orderPID, "ref": "ND-" + strconv.FormatInt(orderNo.Int64, 10)}}
		}
		return m, nil
	}, `SELECT u.public_id, u.name, COALESCE(u.phone, ''), c.number, c.vehicle, c.online, ST_Y(c.loc::geometry), ST_X(c.loc::geometry), c.loc_at,
			c.battery_pct, c.break_until, c.offers_paused_until, COALESCE(t.status, ''), COALESCE(o.public_id, ''), o.number,
			(SELECT count(*) FROM delivery_tasks d WHERE d.rider_id = c.user_id AND d.status = 'delivered' AND d.closed_at >= `+istDayStart+`),
			(SELECT count(*) FROM captain_events e WHERE e.captain_id = c.user_id AND e.kind = 'food_drop' AND e.created_at >= `+istDayStart+`)
		FROM captains c JOIN users u ON u.id = c.user_id
		LEFT JOIN delivery_tasks t ON t.rider_id = c.user_id AND t.status IN `+deliveryActiveSQL+`
		LEFT JOIN food_orders o ON o.id = t.order_id
		WHERE c.status = 'approved' AND (c.online OR t.id IS NOT NULL)
		ORDER BY (t.id IS NULL) DESC, c.loc_at DESC NULLS LAST, c.user_id LIMIT 200`)
	if err != nil {
		return err
	}
	if a.hasAdminPermission(currentUser(r), "view_contacts") && len(items) > 0 {
		if err := a.auditAdminRead(r, "admin.food.riders.contacts", "", len(items)); err != nil {
			return err
		}
	}
	return ok(w, map[string]any{"items": items})
}

// GET /v1/admin/food/kitchens/health?days=7: how each kitchen treated its orders lately. A kitchen that often
// says "not available", rejects or misses orders is a kitchen to talk to.
func (a *App) adminFoodKitchenHealth(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "view_orders"); err != nil {
		return err
	}
	days := 7
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 90 {
			return badRequest("Days must be between 1 and 90.")
		}
		days = n
	}
	items, err := queryMaps(r.Context(), a.db, func(rows *sql.Rows) (map[string]any, error) {
		var pid, name, status string
		var orders, delivered, rejected, missed, cancelled, unavailable int
		var accept sql.NullFloat64
		if err := rows.Scan(&pid, &name, &status, &orders, &delivered, &rejected, &missed, &cancelled, &unavailable, &accept); err != nil {
			return nil, err
		}
		m := map[string]any{"id": pid, "name": name, "status": status, "orders": orders, "delivered": delivered, "rejected": rejected,
			"missed": missed, "cancelledByKitchen": cancelled, "unavailable": unavailable, "acceptSeconds": nil}
		if accept.Valid {
			m["acceptSeconds"] = int(accept.Float64)
		}
		return m, nil
	}, `SELECT r.public_id, r.name, r.status, count(*), count(*) FILTER (WHERE o.status = 'delivered'),
			count(*) FILTER (WHERE o.status = 'rejected'), count(*) FILTER (WHERE o.status = 'missed'),
			count(*) FILTER (WHERE o.status = 'cancelled' AND o.cancel_by = 'restaurant'),
			count(*) FILTER (WHERE o.removed_paise > 0 OR EXISTS (SELECT 1 FROM food_order_item_removals x WHERE x.order_id = o.id)),
			avg(EXTRACT(EPOCH FROM o.accepted_at - o.placed_at)) FILTER (WHERE o.accepted_at IS NOT NULL)
		FROM food_orders o JOIN restaurants r ON r.id = o.restaurant_id
		WHERE o.placed_at >= now() - make_interval(days => $1)
		GROUP BY r.id ORDER BY count(*) FILTER (WHERE o.status IN ('rejected', 'missed') OR o.cancel_by = 'restaurant' OR o.removed_paise > 0) DESC, r.id LIMIT 200`, days)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"days": days, "items": items})
}
