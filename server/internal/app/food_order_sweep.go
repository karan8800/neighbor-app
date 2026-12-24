package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
)

// The timers that act when nobody does (docs/designs/food-delivery-v1.md §7.3, §8.2). They run in the
// existing sweep and are safe on several servers at once: every row is claimed with FOR UPDATE SKIP LOCKED.

func (a *App) sweepFoodOrders(ctx context.Context) {
	for _, step := range []struct {
		name string
		run  func(context.Context) (int, error)
	}{
		{"late payments found", a.reconcileUnpaidFoodOrders},
		{"unpaid orders expired", func(ctx context.Context) (int, error) {
			return a.closeDueFoodOrders(ctx, `o.status = 'pending_payment' AND o.pay_by < now()`, "expired", "Payment was not completed in time.", "", "")
		}},
		{"unanswered orders missed", func(ctx context.Context) (int, error) {
			return a.closeDueFoodOrders(ctx, `o.status = 'placed' AND o.accept_by < now() AND o.hold_until IS NULL`, "missed", "The restaurant did not answer in time.",
				"Order %s not accepted", "The restaurant didn't answer. Your payment is being refunded in full.")
		}},
		{"unanswered item choices cancelled", func(ctx context.Context) (int, error) {
			return a.closeDueFoodOrders(ctx, `o.status = 'placed' AND o.hold_until < now()`, "cancelled", "No answer about the dish that wasn't available.",
				"Order %s cancelled", "We didn't hear from you about the missing dish. Your payment is being refunded in full.")
		}},
		{"refunds sent", a.sendFoodRefunds},
	} {
		if n, err := step.run(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("food sweep failed", "step", step.name, "err", err)
		} else if n > 0 {
			slog.Info("food sweep", "step", step.name, "n", n)
		}
	}
}

// reconcileUnpaidFoodOrders asks Razorpay about every unpaid order that is about to expire. The app's answer
// and the webhook can both be lost (a closed app, a failed commit after a capture), and money must never be
// taken without either an order or a refund. A payment that is found goes through finishFoodPayment like any
// other. While Razorpay cannot be asked, the order is kept open a little longer instead of being expired blind.
func (a *App) reconcileUnpaidFoodOrders(ctx context.Context) (int, error) {
	if !a.rzpOn() {
		return 0, nil
	}
	rows, err := a.db.QueryContext(ctx, `SELECT o.id, p.rzp_order_id FROM food_orders o JOIN food_payments p ON p.order_id = o.id
		WHERE o.status = 'pending_payment' AND o.pay_by < now() AND p.status = 'created' AND p.method <> 'test' ORDER BY o.pay_by LIMIT 100`)
	if err != nil {
		return 0, err
	}
	type due struct {
		id  int64
		rzp string
	}
	var list []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.id, &d.rzp); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	found := 0
	for _, d := range list {
		res, err := a.rzp(ctx, http.MethodGet, "/v1/orders/"+url.PathEscape(d.rzp)+"/payments", nil, "")
		if err != nil {
			if _, uerr := a.db.ExecContext(ctx, `UPDATE food_orders SET pay_by = now() + interval '2 minutes' WHERE id = $1 AND status = 'pending_payment'`, d.id); uerr != nil {
				return found, uerr
			}
			continue
		}
		items, _ := res["items"].([]any)
		for _, it := range items {
			pay, _ := it.(map[string]any)
			if st := jstr(pay, "status"); st != "captured" && st != "authorized" {
				continue
			}
			err := a.finishFoodPayment(ctx, d.rzp, jstr(pay, "id"))
			var ae *apiError
			if err != nil && !errors.As(err, &ae) {
				return found, err
			}
			if err == nil {
				found++
			}
			break
		}
	}
	return found, nil
}

// closeDueFoodOrders closes up to 100 orders matching `due`, one transaction each, with a full refund of
// anything that was paid. pushTitle may hold one %s for the order ref; empty means no notification.
// An order that fails to close is logged and skipped, so one bad row never holds up the ones behind it.
func (a *App) closeDueFoodOrders(ctx context.Context, due, status, reason, pushTitle, pushBody string) (int, error) {
	closed := 0
	var last int64
	for i := 0; i < 100; i++ {
		var id int64
		err := func() error {
			tx, err := a.begin(ctx, "sweep")
			if err != nil {
				return err
			}
			defer tx.Rollback()
			if err := tx.QueryRowContext(ctx, `SELECT o.id FROM food_orders o WHERE `+due+` AND o.id > $1 ORDER BY o.id LIMIT 1 FOR UPDATE SKIP LOCKED`, last).Scan(&id); err != nil {
				return err
			}
			o, err := loadFoodOrder(ctx, tx, true, `o.id = $1`, id)
			if err != nil {
				return err
			}
			if err := a.closeFoodOrderTx(ctx, tx, o, status, "system", reason, settleRefundAll, nil); err != nil {
				return err
			}
			if status == "missed" {
				if err := a.countMissTx(ctx, tx, o); err != nil {
					return err
				}
			}
			if pushTitle != "" {
				if err := a.enqueuePushTx(ctx, tx, []int64{o.CustomerID}, foodNote(o, fmt.Sprintf(pushTitle, o.ref()), pushBody)); err != nil {
					return err
				}
			}
			return tx.Commit()
		}()
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if id == 0 && err != nil {
			return closed, err // could not even pick a row: the database is unwell
		}
		last = id
		if err != nil {
			if ctx.Err() != nil {
				return closed, err
			}
			slog.Error("food order could not be closed", "order", id, "to", status, "err", err)
			continue
		}
		a.foodChanged(ctx, id)
		closed++
	}
	return closed, nil
}

const kitchenMissesPerDay = 3

// countMissTx closes the kitchen after its third missed order of the day and alerts staff (design §8.2). The
// order row is locked and already `missed`. The restaurant row is locked before counting, so two misses that
// are swept at the same moment cannot both see "only two".
func (a *App) countMissTx(ctx context.Context, tx *sql.Tx, o *foodOrderRow) error {
	var open bool
	if err := tx.QueryRowContext(ctx, `SELECT is_open FROM restaurants WHERE id = $1 FOR UPDATE`, o.RestaurantID).Scan(&open); err != nil {
		return err
	}
	var misses int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM food_orders WHERE restaurant_id = $1 AND status = 'missed' AND closed_at >= `+istDayStart,
		o.RestaurantID).Scan(&misses); err != nil {
		return err
	}
	if !open || misses < kitchenMissesPerDay {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE restaurants SET is_open = false, updated_at = now() WHERE id = $1`, o.RestaurantID); err != nil {
		return err
	}
	staff, err := restaurantStaffIDs(ctx, tx, o.RestaurantID)
	if err != nil {
		return err
	}
	if err := a.enqueuePushTx(ctx, tx, staff, pushNote{Kind: "deal", Tag: "food-kitchen-" + o.RestaurantPID, Title: "Your kitchen is closed for now",
		Body: fmt.Sprintf("%d orders were not answered today. Open it again when you're ready.", misses), Data: map[string]string{"foodRestaurant": o.RestaurantPID}}); err != nil {
		return err
	}
	ops, err := foodOpsIDs(ctx, tx)
	if err != nil {
		return err
	}
	return a.enqueuePushTx(ctx, tx, ops, pushNote{Kind: "deal", Tag: "food-kitchen-" + o.RestaurantPID, Title: o.RestaurantName + " closed after missed orders",
		Body: fmt.Sprintf("%d orders were not answered today. Please call the restaurant.", misses), Data: map[string]string{"foodRestaurant": o.RestaurantPID}})
}

// purgeRiderTrack deletes rider positions older than 90 days (design §11), a batch at a time.
func (a *App) purgeRiderTrack(ctx context.Context) {
	if _, err := a.db.ExecContext(ctx, `DELETE FROM rider_track WHERE id IN (SELECT id FROM rider_track WHERE at < now() - interval '90 days' LIMIT 5000)`); err != nil && ctx.Err() == nil {
		slog.Warn("rider track purge failed", "err", err)
	}
}
