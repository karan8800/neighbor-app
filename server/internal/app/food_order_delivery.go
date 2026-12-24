package app

import (
	"context"
	"database/sql"
	"errors"

	"github.com/neighbor-app/server/internal/food/pricing"
)

// What the customer and the kitchen may see of an order's delivery (docs/designs/food-delivery-v1.md §8.3,
// §9.4, §11). Each party gets only its own code: the customer the delivery code, the rider the pickup code
// (food_rider.go), the kitchen neither. The rider's phone and position are shown only while they hold the order.

type deliveryView struct {
	Status      string
	DeliveryOTP string
	HasRider    bool
	NoRiderLong bool // still searching after the "no rider yet" alert
	RiderName   string
	RiderPhone  string
	Lat, Lng    sql.NullFloat64
	LocAt       sql.NullTime
	Seal        sql.NullString
}

// loadDeliveryView reads the delivery of an order for display; nil when the kitchen has not accepted yet.
func loadDeliveryView(ctx context.Context, q rowQueryer, orderID int64) (*deliveryView, error) {
	var d deliveryView
	err := q.QueryRowContext(ctx, `SELECT t.status, t.delivery_otp, t.rider_id IS NOT NULL, t.status = 'searching' AND t.staff_alerted_at IS NOT NULL, COALESCE(u.name, ''), COALESCE(u.phone, ''),
			ST_Y(c.loc::geometry), ST_X(c.loc::geometry), c.loc_at,
			(SELECT p.upload_id FROM order_photos p WHERE p.order_id = t.order_id AND p.kind = 'seal' ORDER BY p.id DESC LIMIT 1)
		FROM delivery_tasks t LEFT JOIN users u ON u.id = t.rider_id LEFT JOIN captains c ON c.user_id = t.rider_id
		WHERE t.order_id = $1`, orderID).Scan(&d.Status, &d.DeliveryOTP, &d.HasRider, &d.NoRiderLong, &d.RiderName, &d.RiderPhone, &d.Lat, &d.Lng, &d.LocAt, &d.Seal)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &d, err
}

func (d *deliveryView) customerJSON() map[string]any {
	j := map[string]any{"status": d.Status, "rider": nil}
	if !d.HasRider {
		return j
	}
	rider := map[string]any{"name": firstName(d.RiderName)}
	if deliveryActive(d.Status) {
		rider["phone"] = d.RiderPhone
		if d.Lat.Valid && d.Lng.Valid {
			rider["lat"], rider["lng"], rider["locAt"] = d.Lat.Float64, d.Lng.Float64, nullTime(d.LocAt)
		}
	}
	j["rider"] = rider
	return j
}

// foodOrderDetail is the customer's full view of their own order: the bill, the delivery, the code to tell
// the rider, the seal photo, and what a cancellation would give back right now.
func (a *App) foodOrderDetail(ctx context.Context, o *foodOrderRow) (map[string]any, error) {
	items, err := loadFoodOrderItems(ctx, a.db, o.ID)
	if err != nil {
		return nil, err
	}
	j := o.customerJSON(items)
	var hasReel bool
	if err := a.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM reels WHERE source_order_id = $1 AND status <> 'removed')`, o.ID).Scan(&hasReel); err != nil {
		return nil, err
	}
	j["hasReel"] = hasReel
	d, err := loadDeliveryView(ctx, a.db, o.ID)
	if err != nil {
		return nil, err
	}
	if d != nil {
		j["delivery"] = d.customerJSON()
		if !foodOrderFinal[o.Status] {
			j["deliveryOtp"] = d.DeliveryOTP
		}
		if d.Seal.Valid {
			j["sealPhoto"] = d.Seal.String
		}
	}
	switch o.Status {
	case "placed":
		j["cancelRefundPaise"] = o.Bill.ToPay
	case "accepted", "ready":
		s, err := o.pricingSettings()
		if err != nil {
			return nil, err
		}
		holds := d != nil && d.HasRider && deliveryActive(d.Status)
		j["cancelRefundPaise"] = pricing.Close(o.Bill, nil, pricing.Closing{Ending: pricing.EndCustomerCancel, RiderAssigned: holds}, s).Refund
		if d != nil && d.NoRiderLong {
			j["cancelRefundPaise"] = o.Bill.ToPay
		}
	}
	return map[string]any{"order": j}, nil
}
