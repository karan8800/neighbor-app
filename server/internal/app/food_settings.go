package app

import (
	"context"
	"database/sql"
	"net/http"

	"github.com/neighbor-app/server/internal/food/pricing"
)

// Food settings (docs/designs/food-delivery-v1.md §5, §7): the owner-editable numbers behind every bill.
// One row, changed only by staff with manage_settings, with the before and after values in the audit log.

type foodSettings struct {
	pricing.Settings
	DefaultFoodGSTBps int
	OrdersPaused      bool
	PayMinutes        int // how long an unpaid order waits for its payment
	AcceptMinutes     int // how long the restaurant has to answer a new order
	OfferSeconds      int // how long one rider has to answer an offer
	RiderAlertMinutes int // staff are told when no rider was found for this long
	NotFoundMinutes   int // how long a rider waits at the door before "customer not found"
	RideSpeedKmph     int // used for the promised time
	ItemChoiceMinutes int // how long the customer has to choose when a dish cannot be made
}

const foodSettingsCols = `platform_fee_paise, platform_gst_bps, base_delivery_paise, base_distance_m, per_km_paise,
	max_distance_m, commission_cap_bps, commission_gst_bps, reel_share_num, reel_share_den, default_food_gst_bps, orders_paused, pay_minutes, accept_minutes,
	rider_cancel_paise, wait_bonus_paise, wait_bonus_after_min, offer_seconds, rider_alert_minutes, not_found_minutes, ride_speed_kmph, item_choice_minutes`

type rowQueryer interface {
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
}

// loadFoodSettings reads the settings row; pass lock=true inside a transaction that will change it.
func loadFoodSettings(ctx context.Context, q rowQueryer, lock bool) (foodSettings, error) {
	query := `SELECT ` + foodSettingsCols + ` FROM food_settings WHERE id = 1`
	if lock {
		query += ` FOR UPDATE`
	}
	var s foodSettings
	err := q.QueryRowContext(ctx, query).Scan(&s.PlatformFeePaise, &s.PlatformGSTBps, &s.BaseDeliveryPaise, &s.BaseDistanceM,
		&s.PerKmPaise, &s.MaxDistanceM, &s.CommissionCapBps, &s.CommissionGSTBps, &s.ReelShareNum, &s.ReelShareDen,
		&s.DefaultFoodGSTBps, &s.OrdersPaused, &s.PayMinutes, &s.AcceptMinutes,
		&s.RiderCancelPaise, &s.WaitBonusPaise, &s.WaitBonusAfterMin, &s.OfferSeconds, &s.RiderAlertMinutes, &s.NotFoundMinutes, &s.RideSpeedKmph, &s.ItemChoiceMinutes)
	return s, err
}

func (s foodSettings) json() map[string]any {
	return map[string]any{
		"platformFeePaise": s.PlatformFeePaise, "platformGstBps": s.PlatformGSTBps,
		"baseDeliveryPaise": s.BaseDeliveryPaise, "baseDistanceM": s.BaseDistanceM, "perKmPaise": s.PerKmPaise,
		"maxDistanceM": s.MaxDistanceM, "commissionCapBps": s.CommissionCapBps, "commissionGstBps": s.CommissionGSTBps,
		"reelShareNum": s.ReelShareNum, "reelShareDen": s.ReelShareDen, "defaultFoodGstBps": s.DefaultFoodGSTBps,
		"ordersPaused": s.OrdersPaused, "payMinutes": s.PayMinutes, "acceptMinutes": s.AcceptMinutes,
		"riderCancelPaise": s.RiderCancelPaise, "waitBonusPaise": s.WaitBonusPaise, "waitBonusAfterMin": s.WaitBonusAfterMin,
		"offerSeconds": s.OfferSeconds, "riderAlertMinutes": s.RiderAlertMinutes, "notFoundMinutes": s.NotFoundMinutes, "rideSpeedKmph": s.RideSpeedKmph,
		"itemChoiceMinutes": s.ItemChoiceMinutes,
	}
}

// The hard ceilings. The database repeats them as CHECK constraints.
const (
	hardCommissionCapBps = 1700
	maxGSTBps            = pricing.MaxGSTBps
)

func (s foodSettings) validate() error {
	switch {
	case s.PlatformFeePaise < 0 || s.PlatformFeePaise > 10000:
		return badRequest("The platform fee must be between ₹0 and ₹100.")
	case s.BaseDeliveryPaise < 0 || s.BaseDeliveryPaise > 20000:
		return badRequest("The base delivery fee must be between ₹0 and ₹200.")
	case s.PerKmPaise < 0 || s.PerKmPaise > 5000:
		return badRequest("The per-km fee must be between ₹0 and ₹50.")
	case s.BaseDistanceM < 500 || s.BaseDistanceM > 10000:
		return badRequest("The base distance must be between 0.5 km and 10 km.")
	case s.MaxDistanceM < s.BaseDistanceM || s.MaxDistanceM > 15000:
		return badRequest("The longest delivery must be at least the base distance and at most 15 km.")
	case s.CommissionCapBps < 0 || s.CommissionCapBps > hardCommissionCapBps:
		return badRequest("Commission can never be more than 17%.")
	case s.PlatformGSTBps < 0 || s.PlatformGSTBps > maxGSTBps || s.CommissionGSTBps < 0 || s.CommissionGSTBps > maxGSTBps ||
		s.DefaultFoodGSTBps < 0 || s.DefaultFoodGSTBps > maxGSTBps:
		return badRequest("GST must be between 0% and 28%.")
	case s.ReelShareNum < 0 || s.ReelShareDen < 1 || s.ReelShareDen > 10000 || s.ReelShareNum > s.ReelShareDen:
		return badRequest("The reel share must be a fraction between 0 and 1.")
	case s.PayMinutes < 5 || s.PayMinutes > 60:
		return badRequest("Time to pay must be between 5 and 60 minutes.")
	case s.AcceptMinutes < 2 || s.AcceptMinutes > 30:
		return badRequest("Time for the restaurant to answer must be between 2 and 30 minutes.")
	case s.RiderCancelPaise < 0 || s.RiderCancelPaise > 10000 || s.WaitBonusPaise < 0 || s.WaitBonusPaise > 10000:
		return badRequest("Rider extras must be between ₹0 and ₹100.")
	case s.WaitBonusAfterMin < 1 || s.WaitBonusAfterMin > 60:
		return badRequest("The wait before a bonus must be between 1 and 60 minutes.")
	case s.OfferSeconds < 10 || s.OfferSeconds > 120:
		return badRequest("A rider's time to answer must be between 10 and 120 seconds.")
	case s.RiderAlertMinutes < 2 || s.RiderAlertMinutes > 60:
		return badRequest("The no-rider alert must be between 2 and 60 minutes.")
	case s.NotFoundMinutes < 2 || s.NotFoundMinutes > 30:
		return badRequest("The wait at the door must be between 2 and 30 minutes.")
	case s.RideSpeedKmph < 5 || s.RideSpeedKmph > 60:
		return badRequest("The ride speed must be between 5 and 60 km/h.")
	case s.ItemChoiceMinutes < 1 || s.ItemChoiceMinutes > 15:
		return badRequest("The time to choose must be between 1 and 15 minutes.")
	}
	return nil
}

// GET /v1/admin/food/settings
func (a *App) adminFoodSettings(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_settings"); err != nil {
		return err
	}
	s, err := loadFoodSettings(r.Context(), a.db, false)
	if err != nil {
		return err
	}
	return ok(w, s.json())
}

// PUT /v1/admin/food/settings {reason, …any of the fields}: only the fields that are sent change.
func (a *App) adminSetFoodSettings(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_settings"); err != nil {
		return err
	}
	var in struct {
		Reason            string `json:"reason"`
		PlatformFeePaise  *int64 `json:"platformFeePaise"`
		PlatformGSTBps    *int   `json:"platformGstBps"`
		BaseDeliveryPaise *int64 `json:"baseDeliveryPaise"`
		BaseDistanceM     *int   `json:"baseDistanceM"`
		PerKmPaise        *int64 `json:"perKmPaise"`
		MaxDistanceM      *int   `json:"maxDistanceM"`
		CommissionCapBps  *int   `json:"commissionCapBps"`
		CommissionGSTBps  *int   `json:"commissionGstBps"`
		ReelShareNum      *int   `json:"reelShareNum"`
		ReelShareDen      *int   `json:"reelShareDen"`
		DefaultFoodGSTBps *int   `json:"defaultFoodGstBps"`
		OrdersPaused      *bool  `json:"ordersPaused"`
		PayMinutes        *int   `json:"payMinutes"`
		AcceptMinutes     *int   `json:"acceptMinutes"`
		RiderCancelPaise  *int64 `json:"riderCancelPaise"`
		WaitBonusPaise    *int64 `json:"waitBonusPaise"`
		WaitBonusAfterMin *int   `json:"waitBonusAfterMin"`
		OfferSeconds      *int   `json:"offerSeconds"`
		RiderAlertMinutes *int   `json:"riderAlertMinutes"`
		NotFoundMinutes   *int   `json:"notFoundMinutes"`
		RideSpeedKmph     *int   `json:"rideSpeedKmph"`
		ItemChoiceMinutes *int   `json:"itemChoiceMinutes"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := a.begin(ctx, "admin")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := a.requireAdminPermissionTx(r, tx, "manage_settings"); err != nil {
		return err
	}
	before, err := loadFoodSettings(ctx, tx, true)
	if err != nil {
		return err
	}
	after := before
	setInt64(&after.PlatformFeePaise, in.PlatformFeePaise)
	setInt(&after.PlatformGSTBps, in.PlatformGSTBps)
	setInt64(&after.BaseDeliveryPaise, in.BaseDeliveryPaise)
	setInt(&after.BaseDistanceM, in.BaseDistanceM)
	setInt64(&after.PerKmPaise, in.PerKmPaise)
	setInt(&after.MaxDistanceM, in.MaxDistanceM)
	setInt(&after.CommissionCapBps, in.CommissionCapBps)
	setInt(&after.CommissionGSTBps, in.CommissionGSTBps)
	setInt(&after.ReelShareNum, in.ReelShareNum)
	setInt(&after.ReelShareDen, in.ReelShareDen)
	setInt(&after.DefaultFoodGSTBps, in.DefaultFoodGSTBps)
	setInt(&after.PayMinutes, in.PayMinutes)
	setInt(&after.AcceptMinutes, in.AcceptMinutes)
	setInt64(&after.RiderCancelPaise, in.RiderCancelPaise)
	setInt64(&after.WaitBonusPaise, in.WaitBonusPaise)
	setInt(&after.WaitBonusAfterMin, in.WaitBonusAfterMin)
	setInt(&after.OfferSeconds, in.OfferSeconds)
	setInt(&after.RiderAlertMinutes, in.RiderAlertMinutes)
	setInt(&after.NotFoundMinutes, in.NotFoundMinutes)
	setInt(&after.RideSpeedKmph, in.RideSpeedKmph)
	setInt(&after.ItemChoiceMinutes, in.ItemChoiceMinutes)
	if in.OrdersPaused != nil {
		after.OrdersPaused = *in.OrdersPaused
	}
	if after == before {
		return badRequest("Nothing to change.")
	}
	if err := after.validate(); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE food_settings SET platform_fee_paise = $1, platform_gst_bps = $2, base_delivery_paise = $3,
		base_distance_m = $4, per_km_paise = $5, max_distance_m = $6, commission_cap_bps = $7, commission_gst_bps = $8,
		reel_share_num = $9, reel_share_den = $10, default_food_gst_bps = $11, orders_paused = $12, updated_by = $13, pay_minutes = $14, accept_minutes = $15,
		rider_cancel_paise = $16, wait_bonus_paise = $17, wait_bonus_after_min = $18, offer_seconds = $19, rider_alert_minutes = $20,
		not_found_minutes = $21, ride_speed_kmph = $22, item_choice_minutes = $23, updated_at = now()
		WHERE id = 1`,
		after.PlatformFeePaise, after.PlatformGSTBps, after.BaseDeliveryPaise, after.BaseDistanceM, after.PerKmPaise,
		after.MaxDistanceM, after.CommissionCapBps, after.CommissionGSTBps, after.ReelShareNum, after.ReelShareDen,
		after.DefaultFoodGSTBps, after.OrdersPaused, currentUser(r).ID, after.PayMinutes, after.AcceptMinutes,
		after.RiderCancelPaise, after.WaitBonusPaise, after.WaitBonusAfterMin, after.OfferSeconds, after.RiderAlertMinutes,
		after.NotFoundMinutes, after.RideSpeedKmph, after.ItemChoiceMinutes); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "food.settings", "food_settings", map[string]any{"before": before.json(), "after": after.json(), "reason": reason}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, after.json())
}

func setInt(dst *int, v *int) {
	if v != nil {
		*dst = *v
	}
}

func setInt64(dst *int64, v *int64) {
	if v != nil {
		*dst = *v
	}
}
