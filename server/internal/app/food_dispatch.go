package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/lib/pq"
	"github.com/neighbor-app/server/internal/food/pricing"
)

// Dispatch: finding a rider for an accepted order (docs/designs/food-delivery-v1.md §8.4).
//
//   - A delivery task is created when the restaurant accepts, so the rider arrives as the food is ready.
//   - Riders are asked one at a time, nearest to the restaurant first. Each has food_settings.offer_seconds
//     to answer; then the next one is asked. A rider who declined or dropped this order is not asked again;
//     one who did not answer is asked again in the next round.
//   - Locks are always taken in the same order: the order row, then its task row, then one captain row
//     (claimed with SKIP LOCKED). The two partial unique indexes on delivery_offers are the final guard.
//   - Nothing here calls an outside service, so no row lock is ever held across the network.

const (
	riderOfferRadiusM  = 5000 // how far from the restaurant a rider may be to get the offer
	riderFreshSeconds  = 60   // a location older than this is not trusted for an offer
	riderMinBatteryPct = 15
	riderRetrySeconds  = 10 // nobody to ask: look again after this long
	riderNearM         = 300
	riderNearFreshSecs = 120
	riderDropsPerDay   = 3   // more drops than this in a day pause offers for an hour
	riderSilentSeconds = 180 // a rider coming for an order who sent no position for this long has lost it
	riderMissedOffers  = 3   // unanswered offers in a row before a rider is taken offline
	noRiderGiveUp      = 3   // the search ends after this many times food_settings.rider_alert_minutes
	deliveryOTPTries   = 3   // wrong codes before entry locks
	deliveryOTPLockFor = 2 * time.Minute
	riderCallGap       = 2 * time.Minute // between two calls that count towards "customer not found"
)

// deliveryActive are the task states in which a rider is carrying (or coming for) the order.
const deliveryActiveSQL = `('assigned', 'at_restaurant', 'picked_up', 'at_door')`

func deliveryActive(status string) bool {
	return status == "assigned" || status == "at_restaurant" || status == "picked_up" || status == "at_door"
}

type deliveryTask struct {
	ID                  int64
	PublicID            string
	OrderID             int64
	Status              string
	RiderID             sql.NullInt64
	FeePaise            int64
	TipPaise            int64
	WaitBonusPaise      int64
	DistanceM           int
	PickupOTP           string
	DeliveryOTP         string
	PickupLockedUntil   sql.NullTime
	DeliveryLockedUntil sql.NullTime
	CallTries           int
	LastCallAt          sql.NullTime
	OfferRound          int
	SearchStartedAt     time.Time
	StaffAlertedAt      sql.NullTime
	AssignedAt          sql.NullTime
	AtRestaurantAt      sql.NullTime
	PickedAt            sql.NullTime
	ArrivedAt           sql.NullTime
	ClosedAt            sql.NullTime
}

const deliveryTaskCols = `t.id, t.public_id, t.order_id, t.status, t.rider_id, t.fee_paise, t.tip_paise, t.wait_bonus_paise, t.distance_m,
	t.pickup_otp, t.delivery_otp, t.pickup_locked_until, t.delivery_locked_until, t.call_tries, t.last_call_at, t.offer_round, t.search_started_at,
	t.staff_alerted_at, t.assigned_at, t.at_restaurant_at, t.picked_at, t.arrived_at, t.closed_at`

// loadDeliveryTask reads an order's task; nil when the order has none (it was never accepted). Lock it only
// while the order row is already locked.
func loadDeliveryTask(ctx context.Context, q rowQueryer, lock bool, orderID int64) (*deliveryTask, error) {
	query := `SELECT ` + deliveryTaskCols + ` FROM delivery_tasks t WHERE t.order_id = $1`
	if lock {
		query += ` FOR UPDATE`
	}
	var t deliveryTask
	err := q.QueryRowContext(ctx, query, orderID).Scan(&t.ID, &t.PublicID, &t.OrderID, &t.Status, &t.RiderID, &t.FeePaise, &t.TipPaise,
		&t.WaitBonusPaise, &t.DistanceM, &t.PickupOTP, &t.DeliveryOTP, &t.PickupLockedUntil, &t.DeliveryLockedUntil, &t.CallTries, &t.LastCallAt,
		&t.OfferRound, &t.SearchStartedAt, &t.StaffAlertedAt, &t.AssignedAt, &t.AtRestaurantAt, &t.PickedAt, &t.ArrivedAt, &t.ClosedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &t, err
}

// pricingSettings is the snapshot of the money rules this order was priced with.
func (o *foodOrderRow) pricingSettings() (pricing.Settings, error) {
	var s pricing.Settings
	if err := json.Unmarshal(o.Settings, &s); err != nil {
		return s, fmt.Errorf("order %s: settings snapshot: %w", o.PublicID, err)
	}
	return s, nil
}

// startDeliveryTx creates the order's delivery task and asks the first rider. The order row is locked.
func (a *App) startDeliveryTx(ctx context.Context, tx *sql.Tx, o *foodOrderRow, s foodSettings) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO delivery_tasks (public_id, order_id, fee_paise, tip_paise, distance_m, pickup_otp, delivery_otp)
		VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT (order_id) DO NOTHING`,
		newPublicID('d'), o.ID, o.Bill.DeliveryFee, o.Bill.Tip, o.DistanceM, randomDigits(4), randomDigits(4)); err != nil {
		return err
	}
	t, err := loadDeliveryTask(ctx, tx, true, o.ID)
	if err != nil || t == nil {
		return errors.Join(err, errors.New("delivery task missing after insert"))
	}
	return a.offerNextTx(ctx, tx, o, t, s)
}

// offerNextTx asks the nearest rider who can take the order now. The order and task rows are locked and the
// task is `searching` with no open offer. When nobody can be asked, the task is looked at again shortly.
func (a *App) offerNextTx(ctx context.Context, tx *sql.Tx, o *foodOrderRow, t *deliveryTask, s foodSettings) error {
	var riderID int64
	err := tx.QueryRowContext(ctx, `SELECT c.user_id
		FROM restaurants r
		JOIN captains c ON c.status = 'approved' AND c.online AND c.loc IS NOT NULL AND ST_DWithin(c.loc, r.loc, $3)
		JOIN users u ON u.id = c.user_id AND NOT u.paused
		WHERE r.id = $1 AND c.user_id <> $2
		  AND c.loc_at > now() - make_interval(secs => $4)
		  AND COALESCE(c.battery_pct, 0) >= $5
		  AND (c.break_until IS NULL OR c.break_until <= now())
		  AND (c.offers_paused_until IS NULL OR c.offers_paused_until <= now())
		  AND NOT EXISTS (SELECT 1 FROM delivery_tasks x WHERE x.rider_id = c.user_id AND x.status IN `+deliveryActiveSQL+`)
		  AND NOT EXISTS (SELECT 1 FROM restaurant_staff s WHERE s.restaurant_id = r.id AND s.user_id = c.user_id)
		  AND NOT EXISTS (SELECT 1 FROM delivery_jobs j WHERE j.captain_id = c.user_id AND j.status IN ('assigned', 'picked'))
		  AND NOT EXISTS (SELECT 1 FROM delivery_offers f WHERE f.rider_id = c.user_id AND f.result = 'open')
		  AND NOT EXISTS (SELECT 1 FROM delivery_offers f WHERE f.task_id = $6 AND f.rider_id = c.user_id
				AND (f.result IN ('declined', 'dropped') OR f.round = $7))
		ORDER BY ST_Distance(c.loc, r.loc), c.user_id LIMIT 1 FOR UPDATE OF c SKIP LOCKED`,
		o.RestaurantID, o.CustomerID, riderOfferRadiusM, riderFreshSeconds, riderMinBatteryPct, t.ID, t.OfferRound).Scan(&riderID)
	if errors.Is(err, sql.ErrNoRows) {
		// Nobody left in this round: start the next one, so riders who did not answer are asked again.
		_, err = tx.ExecContext(ctx, `UPDATE delivery_tasks t SET next_offer_at = now() + make_interval(secs => $2), updated_at = now(),
				offer_round = t.offer_round + CASE WHEN EXISTS (SELECT 1 FROM delivery_offers f WHERE f.task_id = t.id AND f.round = t.offer_round) THEN 1 ELSE 0 END
			WHERE t.id = $1`, t.ID, riderRetrySeconds)
		return err
	}
	if err != nil {
		return err
	}
	offerID := newPublicID('q')
	res, err := tx.ExecContext(ctx, `INSERT INTO delivery_offers (public_id, task_id, rider_id, round, expires_at)
		VALUES ($1, $2, $3, $4, now() + make_interval(secs => $5)) ON CONFLICT DO NOTHING`, offerID, t.ID, riderID, t.OfferRound, s.OfferSeconds)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// Another delivery asked this rider in the same instant. Look again in a moment.
		_, err = tx.ExecContext(ctx, `UPDATE delivery_tasks SET next_offer_at = now() + interval '2 seconds', updated_at = now() WHERE id = $1`, t.ID)
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE delivery_tasks SET next_offer_at = now() + make_interval(secs => $2), updated_at = now() WHERE id = $1`,
		t.ID, s.OfferSeconds); err != nil {
		return err
	}
	return a.enqueuePushTx(ctx, tx, []int64{riderID}, pushNote{Kind: "deal", Tag: "food-offer-" + offerID,
		Title: "New delivery · " + paiseText(t.FeePaise+t.TipPaise),
		Body:  fmt.Sprintf("Pick up from %s. Answer in %d seconds.", o.RestaurantName, s.OfferSeconds),
		Data:  map[string]string{"foodOffer": offerID}})
}

// dispatcher runs the rider search every few seconds: an offer lasts 30 seconds, so the 30-second sweep is too slow.
func (a *App) dispatcher(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if _, err := a.dispatchFood(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("food dispatch failed", "err", err)
		}
	}
}

// dispatchFood moves every delivery that is due: an unanswered offer times out and the next rider is asked.
// Safe on several servers at once: each order is claimed with SKIP LOCKED.
func (a *App) dispatchFood(ctx context.Context) (int, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT order_id FROM delivery_tasks WHERE status = 'searching' AND next_offer_at <= now()
		ORDER BY next_offer_at LIMIT 100`)
	if err != nil {
		return 0, err
	}
	var due []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		due = append(due, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	moved := 0
	if n, err := a.releaseBlockedRiders(ctx); err != nil {
		return 0, err
	} else {
		moved += n
	}
	for _, orderID := range due {
		did, err := a.dispatchOne(ctx, orderID)
		if err != nil {
			if ctx.Err() != nil {
				return moved, err
			}
			slog.Error("food dispatch: order skipped", "order", orderID, "err", err)
			continue
		}
		if did {
			moved++
			a.foodChanged(ctx, orderID)
		}
	}
	return moved, nil
}

// releaseBlockedRiders frees deliveries whose rider, before picking the food up, was suspended or paused, went
// offline or stopped sending a position, so the order is not left with someone who is not coming. Food already picked up stays with its rider to finish.
func (a *App) releaseBlockedRiders(ctx context.Context) (int, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT t.order_id FROM delivery_tasks t JOIN captains c ON c.user_id = t.rider_id JOIN users u ON u.id = t.rider_id
		WHERE t.status IN ('assigned', 'at_restaurant') AND (c.status <> 'approved' OR u.paused OR NOT c.online OR c.loc_at IS NULL
			OR c.loc_at < now() - make_interval(secs => $1)) LIMIT 50`, riderSilentSeconds)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	freed := 0
	for _, orderID := range ids {
		rider, err := a.releaseBlockedRider(ctx, orderID)
		if err != nil {
			if ctx.Err() != nil {
				return freed, err
			}
			slog.Error("food dispatch: blocked rider not released", "order", orderID, "err", err)
			continue
		}
		if rider != 0 {
			freed++
			a.foodChanged(ctx, orderID, rider)
		}
	}
	return freed, nil
}

func (a *App) releaseBlockedRider(ctx context.Context, orderID int64) (int64, error) {
	tx, err := a.begin(ctx, "dispatch")
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var locked int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM food_orders WHERE id = $1 FOR UPDATE SKIP LOCKED`, orderID).Scan(&locked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil
		}
		return 0, err
	}
	o, err := loadFoodOrder(ctx, tx, false, `o.id = $1`, orderID)
	if err != nil {
		return 0, err
	}
	t, err := loadDeliveryTask(ctx, tx, true, orderID)
	if err != nil || t == nil || (t.Status != "assigned" && t.Status != "at_restaurant") {
		return 0, err
	}
	var blocked, silent bool
	if err := tx.QueryRowContext(ctx, `SELECT c.status <> 'approved' OR u.paused,
			NOT c.online OR c.loc_at IS NULL OR c.loc_at < now() - make_interval(secs => $2)
		FROM captains c JOIN users u ON u.id = c.user_id WHERE c.user_id = $1`, t.RiderID.Int64, riderSilentSeconds).Scan(&blocked, &silent); err != nil || (!blocked && !silent) {
		return 0, err
	}
	rider := t.RiderID.Int64
	s, err := loadFoodSettings(ctx, tx, false)
	if err != nil {
		return 0, err
	}
	// A rider who simply went silent has dropped the order; one who was paused by staff has not.
	if err := a.releaseDeliveryTx(ctx, tx, o, t, s, "sent no position", !blocked); err != nil {
		return 0, err
	}
	return rider, tx.Commit()
}

func (a *App) dispatchOne(ctx context.Context, orderID int64) (bool, error) {
	tx, err := a.begin(ctx, "dispatch")
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var locked int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM food_orders WHERE id = $1 FOR UPDATE SKIP LOCKED`, orderID).Scan(&locked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil // someone is acting on this order right now; the next tick sees the result
		}
		return false, err
	}
	o, err := loadFoodOrder(ctx, tx, false, `o.id = $1`, orderID)
	if err != nil {
		return false, err
	}
	t, err := loadDeliveryTask(ctx, tx, true, orderID)
	if err != nil {
		return false, err
	}
	if t == nil || t.Status != "searching" || (o.Status != "accepted" && o.Status != "ready") {
		return false, nil
	}
	var silent sql.NullInt64
	if err := tx.QueryRowContext(ctx, `UPDATE delivery_offers SET result = 'timeout', answered_at = now()
		WHERE task_id = $1 AND result = 'open' AND expires_at <= now() RETURNING rider_id`, t.ID).Scan(&silent); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if silent.Valid {
		if err := restRiderAfterMissedOffersTx(ctx, tx, silent.Int64); err != nil {
			return false, err
		}
	}
	var openUntil sql.NullTime
	if err := tx.QueryRowContext(ctx, `SELECT max(expires_at) FROM delivery_offers WHERE task_id = $1 AND result = 'open'`, t.ID).Scan(&openUntil); err != nil {
		return false, err
	}
	if openUntil.Valid { // a rider is still deciding
		if _, err := tx.ExecContext(ctx, `UPDATE delivery_tasks SET next_offer_at = $2 WHERE id = $1`, t.ID, openUntil.Time); err != nil {
			return false, err
		}
		return false, tx.Commit()
	}
	s, err := loadFoodSettings(ctx, tx, false)
	if err != nil {
		return false, err
	}
	if time.Since(t.SearchStartedAt) >= noRiderGiveUp*time.Duration(s.RiderAlertMinutes)*time.Minute {
		// Nobody came. The customer is not left waiting for ever: everything goes back, and the kitchen is
		// still paid for the food it cooked, as it was told.
		if err := a.closeFoodOrderTx(ctx, tx, o, "cancelled", "system", "No rider could be found.", pricing.EndNoRider, nil); err != nil {
			return false, err
		}
		if err := a.enqueuePushTx(ctx, tx, []int64{o.CustomerID}, foodNote(o, "Order "+o.ref()+" cancelled", "We couldn't find a rider. Your payment is being refunded in full.")); err != nil {
			return false, err
		}
		staff, err := restaurantStaffIDs(ctx, tx, o.RestaurantID)
		if err != nil {
			return false, err
		}
		if err := a.enqueuePushTx(ctx, tx, staff, foodNote(o, "No rider for "+o.ref(), "The order is cancelled. You are paid for the food.")); err != nil {
			return false, err
		}
		if err := tx.Commit(); err != nil {
			return false, err
		}
		a.kickFoodRefunds()
		return true, nil
	}
	if !t.StaffAlertedAt.Valid && time.Since(t.SearchStartedAt) >= time.Duration(s.RiderAlertMinutes)*time.Minute {
		if err := a.alertNoRiderTx(ctx, tx, o, t); err != nil {
			return false, err
		}
	}
	if err := a.offerNextTx(ctx, tx, o, t, s); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// alertNoRiderTx tells staff that an order has waited too long for a rider, and tells the kitchen it will
// still be paid (design §8.2). It happens once per search.
func (a *App) alertNoRiderTx(ctx context.Context, tx *sql.Tx, o *foodOrderRow, t *deliveryTask) error {
	if _, err := tx.ExecContext(ctx, `UPDATE delivery_tasks SET staff_alerted_at = now() WHERE id = $1`, t.ID); err != nil {
		return err
	}
	ops, err := foodOpsIDs(ctx, tx)
	if err != nil {
		return err
	}
	if err := a.enqueuePushTx(ctx, tx, ops, foodNote(o, "No rider yet for "+o.ref(), o.RestaurantName+" is waiting. Please find a rider.")); err != nil {
		return err
	}
	staff, err := restaurantStaffIDs(ctx, tx, o.RestaurantID)
	if err != nil {
		return err
	}
	return a.enqueuePushTx(ctx, tx, staff, foodNote(o, "Still finding a rider for "+o.ref(), "You will be paid for this order either way."))
}

// foodOpsIDs are the staff who run day-to-day operations (the Owner and operations staff).
func foodOpsIDs(ctx context.Context, q queryer) ([]int64, error) {
	rows, err := q.QueryContext(ctx, `SELECT id FROM users WHERE role = 'admin' AND admin_scope = 'operations' AND NOT paused ORDER BY id LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// closeDeliveryTaskTx ends the delivery of an order that has just reached a final state. The order row is
// locked and already settled. A rider who was holding a cancelled order is told, with what they are paid.
func (a *App) closeDeliveryTaskTx(ctx context.Context, tx *sql.Tx, o *foodOrderRow) error {
	t, err := loadDeliveryTask(ctx, tx, true, o.ID)
	if err != nil || t == nil || t.ClosedAt.Valid {
		return err
	}
	status := "cancelled"
	switch o.Status {
	case "delivered", "not_found", "refused", "failed":
		status = o.Status
	}
	if _, err := tx.ExecContext(ctx, `UPDATE delivery_tasks SET status = $2, closed_at = now(), updated_at = now() WHERE id = $1`, t.ID, status); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE delivery_offers SET result = 'withdrawn', answered_at = now() WHERE task_id = $1 AND result = 'open'`, t.ID); err != nil {
		return err
	}
	if status != "cancelled" || !t.RiderID.Valid {
		return nil
	}
	body := "You don't need to go for this order."
	if s, err := o.pricingSettings(); err == nil && s.RiderCancelPaise > 0 {
		body = "You get " + paiseText(s.RiderCancelPaise) + " for coming."
	}
	return a.enqueuePushTx(ctx, tx, []int64{t.RiderID.Int64}, foodNote(o, "Order "+o.ref()+" was cancelled", body))
}

// foodChanged tells everyone on an order (customer, kitchen, rider, a rider being asked) to refetch it.
// The notice carries the order id only. Call it after the transaction has committed. Best effort.
func (a *App) foodChanged(ctx context.Context, orderID int64, also ...int64) {
	var publicID string
	var users pq.Int64Array
	err := a.db.QueryRowContext(ctx, `SELECT o.public_id, ARRAY(
			SELECT o.customer_id
			UNION SELECT s.user_id FROM restaurant_staff s WHERE s.restaurant_id = o.restaurant_id
			UNION SELECT t.rider_id FROM delivery_tasks t WHERE t.order_id = o.id AND t.rider_id IS NOT NULL
			UNION SELECT f.rider_id FROM delivery_offers f JOIN delivery_tasks t ON t.id = f.task_id WHERE t.order_id = o.id AND f.result = 'open')
		FROM food_orders o WHERE o.id = $1`, orderID).Scan(&publicID, &users)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("food notice failed", "order", orderID, "err", err)
		}
		return
	}
	a.publish(ctx, event{Type: "food", Food: publicID, Users: append([]int64(users), also...)})
}

func isUniqueViolation(err error) bool {
	var pe *pq.Error
	return errors.As(err, &pe) && pe.Code == "23505"
}

// restRiderAfterMissedOffersTx takes a rider offline when their last riderMissedOffers offers all ran out
// unanswered: the phone is online but nobody is looking at it, and every such offer costs an order 30 seconds.
func restRiderAfterMissedOffersTx(ctx context.Context, tx *sql.Tx, riderID int64) error {
	var missed int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE x.result = 'timeout') FROM (
		SELECT result FROM delivery_offers WHERE rider_id = $1 ORDER BY id DESC LIMIT $2) x`, riderID, riderMissedOffers).Scan(&missed); err != nil {
		return err
	}
	if missed < riderMissedOffers {
		return nil
	}
	res, err := tx.ExecContext(ctx, `UPDATE captains SET online = false, loc = NULL, loc_at = NULL, updated_at = now() WHERE user_id = $1 AND online`, riderID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	return captainEvent(ctx, tx, riderID, "offline", "did not answer offers", 0)
}

// noRiderLong reports whether a delivery is still without a rider after the "no rider yet" alert was raised.
func noRiderLong(t *deliveryTask) bool { return t.Status == "searching" && t.StaffAlertedAt.Valid }
