package app

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/lib/pq"
)

// Food home banners: promotions, featured restaurants/dishes, local sponsors and affiliate offers
// (Flipkart, Amazon, product launches). Managed from /ops so banners go live immediately with no APK update.
//
// Security and compliance:
//   - Only staff with manage_settings (Owner by default) can create, edit or remove banners; every change is audited.
//   - External links must be strict https:// URLs without credentials or whitespace and open outside the app.
//   - External links require a visible disclosure badge (ad, sponsored, affiliate, new or featured — never none).
//   - First-party view/click counts live in PostgreSQL with zero third-party ad trackers.

const (
	foodBannerMaxActive  = 8
	foodBannerMaxAdmin   = 100
	foodBannerMaxSeenIDs = 8
)

var (
	validBannerBadges = map[string]bool{
		"none": true, "ad": true, "sponsored": true, "affiliate": true, "new": true, "featured": true,
	}
	validBannerActions = map[string]bool{
		"none": true, "restaurant": true, "dish": true, "deals": true, "url": true,
	}
)

type foodBannerRow struct {
	ID           int64
	PublicID     string
	Title        string
	Subtitle     string
	Badge        string
	ImageID      string
	ActionType   string
	ActionTarget string
	SponsorName  string
	FeePaise     int64
	Lat          sql.NullFloat64
	Lng          sql.NullFloat64
	RadiusM      sql.NullInt32
	Priority     int
	StartsAt     sql.NullTime
	EndsAt       sql.NullTime
	Enabled      bool
	Impressions  int64
	Clicks       int64
	CreatedAt    time.Time
}

const foodBannerCols = `id, public_id, title, subtitle, badge, image_id, action_type, action_target,
	sponsor_name, fee_paise, ST_Y(loc::geometry), ST_X(loc::geometry), radius_m, priority,
	starts_at, ends_at, enabled, impressions, clicks, created_at`

func scanFoodBanner(s interface{ Scan(...any) error }) (*foodBannerRow, error) {
	var b foodBannerRow
	err := s.Scan(
		&b.ID, &b.PublicID, &b.Title, &b.Subtitle, &b.Badge, &b.ImageID, &b.ActionType, &b.ActionTarget,
		&b.SponsorName, &b.FeePaise, &b.Lat, &b.Lng, &b.RadiusM, &b.Priority,
		&b.StartsAt, &b.EndsAt, &b.Enabled, &b.Impressions, &b.Clicks, &b.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &b, nil
}

func (b *foodBannerRow) status(now time.Time) string {
	switch {
	case !b.Enabled:
		return "off"
	case b.EndsAt.Valid && !b.EndsAt.Time.After(now):
		return "ended"
	case b.StartsAt.Valid && b.StartsAt.Time.After(now):
		return "scheduled"
	default:
		return "live"
	}
}

func bannerCTR(impressions, clicks int64) float64 {
	if impressions <= 0 {
		return 0
	}
	return math.Round((float64(clicks)*10000)/float64(impressions)) / 100
}

// customerJSON strips sponsor billing fields and raw stats so customers only get what the carousel renders.
func (b *foodBannerRow) customerJSON() map[string]any {
	return map[string]any{
		"id":           b.PublicID,
		"title":        b.Title,
		"subtitle":     b.Subtitle,
		"badge":        b.Badge,
		"imageId":      b.ImageID,
		"actionType":   b.ActionType,
		"actionTarget": b.ActionTarget,
	}
}

func (b *foodBannerRow) adminJSON(now time.Time) map[string]any {
	var lat, lng, radius any
	if b.Lat.Valid && b.Lng.Valid && b.RadiusM.Valid {
		lat, lng, radius = b.Lat.Float64, b.Lng.Float64, int(b.RadiusM.Int32)
	}
	return map[string]any{
		"id":           b.PublicID,
		"title":        b.Title,
		"subtitle":     b.Subtitle,
		"badge":        b.Badge,
		"imageId":      b.ImageID,
		"actionType":   b.ActionType,
		"actionTarget": b.ActionTarget,
		"sponsorName":  b.SponsorName,
		"feePaise":     b.FeePaise,
		"lat":          lat,
		"lng":          lng,
		"radiusM":      radius,
		"priority":     b.Priority,
		"startsAt":     nullTime(b.StartsAt),
		"endsAt":       nullTime(b.EndsAt),
		"enabled":      b.Enabled,
		"status":       b.status(now),
		"impressions":  b.Impressions,
		"clicks":       b.Clicks,
		"ctrPct":       bannerCTR(b.Impressions, b.Clicks),
		"createdAt":    b.CreatedAt.UTC().Format(time.RFC3339),
	}
}

type foodBannerIn struct {
	Title        *string  `json:"title"`
	Subtitle     *string  `json:"subtitle"`
	Badge        *string  `json:"badge"`
	ImageID      *string  `json:"imageId"`
	ActionType   *string  `json:"actionType"`
	ActionTarget *string  `json:"actionTarget"`
	SponsorName  *string  `json:"sponsorName"`
	FeePaise     *int64   `json:"feePaise"`
	ClearArea    bool     `json:"clearArea"`
	Lat          *float64 `json:"lat"`
	Lng          *float64 `json:"lng"`
	RadiusM      *int     `json:"radiusM"`
	Priority     *int     `json:"priority"`
	StartsAt     *string  `json:"startsAt"` // RFC3339 or ""; empty clears
	EndsAt       *string  `json:"endsAt"`   // RFC3339 or ""; empty clears
	Enabled      *bool    `json:"enabled"`
	Reason       string   `json:"reason"`
}

func cleanBannerURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if len(s) == 0 || len(s) > 500 || strings.ContainsAny(s, " \t\r\n") {
		return "", badRequest("Enter a valid https:// link (up to 500 characters).")
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return "", badRequest("External banner links must start with https://.")
	}
	return s, nil
}

func parseBannerTime(raw string) (sql.NullTime, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return sql.NullTime{}, nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return sql.NullTime{Time: t.UTC(), Valid: true}, nil
	}
	return sql.NullTime{}, badRequest("Pick a valid start or end date.")
}

func (in *foodBannerIn) apply(ctx context.Context, tx *sql.Tx, b *foodBannerRow) error {
	if in.Title != nil {
		b.Title = clean(*in.Title, 80)
	}
	if in.Subtitle != nil {
		b.Subtitle = clean(*in.Subtitle, 120)
	}
	if in.Badge != nil {
		b.Badge = strings.ToLower(strings.TrimSpace(*in.Badge))
	}
	if in.ImageID != nil {
		b.ImageID = strings.TrimSpace(*in.ImageID)
	}
	if in.ActionType != nil {
		b.ActionType = strings.ToLower(strings.TrimSpace(*in.ActionType))
	}
	if in.ActionTarget != nil {
		b.ActionTarget = strings.TrimSpace(*in.ActionTarget)
	}
	if in.SponsorName != nil {
		b.SponsorName = clean(*in.SponsorName, 80)
	}
	if in.FeePaise != nil {
		b.FeePaise = *in.FeePaise
	}
	if in.Priority != nil {
		b.Priority = *in.Priority
	}
	if in.Enabled != nil {
		b.Enabled = *in.Enabled
	}
	if in.StartsAt != nil {
		t, err := parseBannerTime(*in.StartsAt)
		if err != nil {
			return err
		}
		b.StartsAt = t
	}
	if in.EndsAt != nil {
		t, err := parseBannerTime(*in.EndsAt)
		if err != nil {
			return err
		}
		b.EndsAt = t
	}
	if in.ClearArea {
		b.Lat, b.Lng, b.RadiusM = sql.NullFloat64{}, sql.NullFloat64{}, sql.NullInt32{}
	} else if in.Lat != nil || in.Lng != nil || in.RadiusM != nil {
		if in.Lat == nil || in.Lng == nil || in.RadiusM == nil {
			return badRequest("Enter latitude, longitude and radius together for area targeting.")
		}
		if !okLatLng(*in.Lat, *in.Lng) {
			return badRequest("Pick a valid location for this banner.")
		}
		if *in.RadiusM < 500 || *in.RadiusM > 100000 {
			return badRequest("Banner radius must be between 0.5 km and 100 km.")
		}
		b.Lat = sql.NullFloat64{Float64: *in.Lat, Valid: true}
		b.Lng = sql.NullFloat64{Float64: *in.Lng, Valid: true}
		b.RadiusM = sql.NullInt32{Int32: int32(*in.RadiusM), Valid: true}
	}

	switch {
	case len([]rune(b.Title)) < 2:
		return badRequest("Give the banner a short title.")
	case !validBannerBadges[b.Badge]:
		return badRequest("Choose a valid badge.")
	case !uploadIDRe.MatchString(b.ImageID):
		return badRequest("Upload a banner photo first.")
	case !validBannerActions[b.ActionType]:
		return badRequest("Choose where this banner should go.")
	case b.FeePaise < 0 || b.FeePaise > 1000000000:
		return badRequest("Sponsor fee must be between ₹0 and ₹1 crore.")
	case b.Priority < -100 || b.Priority > 1000:
		return badRequest("Priority must be between -100 and 1000.")
	case b.StartsAt.Valid && b.EndsAt.Valid && !b.EndsAt.Time.After(b.StartsAt.Time):
		return badRequest("The end date must be after the start date.")
	}

	switch b.ActionType {
	case "none", "deals":
		b.ActionTarget = ""
	case "url":
		u, err := cleanBannerURL(b.ActionTarget)
		if err != nil {
			return err
		}
		b.ActionTarget = u
		if b.Badge == "none" {
			return badRequest("External links need an Ad, Sponsored, Affiliate, New or Featured badge.")
		}
	case "restaurant":
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM restaurants WHERE public_id = $1 AND archived_at IS NULL)`, b.ActionTarget).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return badRequest("That restaurant was not found.")
		}
	case "dish":
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM menu_items WHERE public_id = $1 AND archived_at IS NULL)`, b.ActionTarget).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return badRequest("That dish was not found.")
		}
	}
	return nil
}

func loadFoodBanner(ctx context.Context, q rowQueryer, publicID string, lock bool) (*foodBannerRow, error) {
	query := `SELECT ` + foodBannerCols + ` FROM food_banners WHERE public_id = $1 AND archived_at IS NULL`
	if lock {
		query += ` FOR UPDATE`
	}
	b, err := scanFoodBanner(q.QueryRowContext(ctx, query, publicID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	return b, err
}

// ---------- customer endpoints (behind requireService("food")) ----------

// GET /v1/food/banners?lat=&lng=: up to 8 active banners matching the caller's spot (or global banners).
func (a *App) foodBanners(w http.ResponseWriter, r *http.Request) error {
	me := currentUser(r)
	if !a.rl.allow("fban:"+me.PublicID, 60, 120) {
		return errRate
	}
	lat, lng, hasPoint := latLngParams(r)
	rows, err := a.db.QueryContext(r.Context(), `
		SELECT `+foodBannerCols+` FROM food_banners
		WHERE enabled AND archived_at IS NULL
		  AND (starts_at IS NULL OR starts_at <= now())
		  AND (ends_at IS NULL OR ends_at > now())
		  AND (loc IS NULL OR ($1::bool AND ST_DWithin(loc, ST_SetSRID(ST_MakePoint($2::float8, $3::float8), 4326)::geography, radius_m::float8)))
		ORDER BY priority DESC, id DESC
		LIMIT $4::int`, hasPoint, lng, lat, foodBannerMaxActive)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		b, err := scanFoodBanner(rows)
		if err != nil {
			return err
		}
		items = append(items, b.customerJSON())
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ok(w, map[string]any{"items": items})
}

// POST /v1/food/banners/seen {ids: [...]}: records first-party impressions in one batched transaction.
func (a *App) foodBannerSeen(w http.ResponseWriter, r *http.Request) error {
	me := currentUser(r)
	if !a.rl.allow("bseen:"+me.PublicID, 20, 10) {
		return errRate
	}
	var in struct {
		IDs []string `json:"ids"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	seen := map[string]bool{}
	ids := make([]string, 0, min(len(in.IDs), foodBannerMaxSeenIDs))
	for _, raw := range in.IDs {
		id := strings.TrimSpace(raw)
		if id == "" || len(id) > 40 || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
		if len(ids) >= foodBannerMaxSeenIDs {
			break
		}
	}
	if len(ids) == 0 {
		return ok(w, map[string]any{"counted": 0})
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `
		UPDATE food_banners SET impressions = impressions + 1
		WHERE public_id = ANY($1::text[]) AND enabled AND archived_at IS NULL
		  AND (starts_at IS NULL OR starts_at <= now())
		  AND (ends_at IS NULL OR ends_at > now())
		RETURNING id`, pq.Array(ids))
	if err != nil {
		return err
	}
	var dbIDs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		dbIDs = append(dbIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(dbIDs) > 0 {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO food_banner_daily_stats (banner_id, day, impressions)
			SELECT unnest($1::bigint[]), (now() AT TIME ZONE 'Asia/Kolkata')::date, 1
			ON CONFLICT (banner_id, day) DO UPDATE SET impressions = food_banner_daily_stats.impressions + 1`,
			pq.Array(dbIDs)); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, map[string]any{"counted": len(dbIDs)})
}

// POST /v1/food/banners/{id}/click: logs a click (throttled per user+banner) and returns the target.
func (a *App) foodBannerClick(w http.ResponseWriter, r *http.Request) error {
	me := currentUser(r)
	if !a.rl.allow("bclick:"+me.PublicID, 20, 12) {
		return errRate
	}
	id := chi.URLParam(r, "id")
	ctx := r.Context()
	var dbID int64
	var actionType, actionTarget string
	err := a.db.QueryRowContext(ctx, `
		SELECT id, action_type, action_target FROM food_banners
		WHERE public_id = $1 AND enabled AND archived_at IS NULL
		  AND (starts_at IS NULL OR starts_at <= now())
		  AND (ends_at IS NULL OR ends_at > now())`, id).Scan(&dbID, &actionType, &actionTarget)
	if errors.Is(err, sql.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	// Spam guard: rapid repeat taps still navigate cleanly, but don't inflate sponsor click numbers.
	if a.rl.allow("bclk:"+me.PublicID+":"+id, 2, 1) {
		tx, err := a.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, `UPDATE food_banners SET clicks = clicks + 1 WHERE id = $1`, dbID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO food_banner_daily_stats (banner_id, day, clicks)
			VALUES ($1, (now() AT TIME ZONE 'Asia/Kolkata')::date, 1)
			ON CONFLICT (banner_id, day) DO UPDATE SET clicks = food_banner_daily_stats.clicks + 1`, dbID); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return ok(w, map[string]any{"actionType": actionType, "actionTarget": actionTarget})
}

// ---------- staff endpoints (/ops -> Banners, manage_settings) ----------

// GET /v1/admin/food/banners
func (a *App) adminFoodBanners(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_settings"); err != nil {
		return err
	}
	rows, err := a.db.QueryContext(r.Context(), `
		SELECT `+foodBannerCols+` FROM food_banners
		WHERE archived_at IS NULL
		ORDER BY enabled DESC, priority DESC, id DESC
		LIMIT $1::int`, foodBannerMaxAdmin)
	if err != nil {
		return err
	}
	defer rows.Close()
	now := time.Now()
	items := []map[string]any{}
	var totalImpr, totalClicks, totalFee int64
	var liveCount int
	for rows.Next() {
		b, err := scanFoodBanner(rows)
		if err != nil {
			return err
		}
		if b.status(now) == "live" {
			liveCount++
		}
		totalImpr += b.Impressions
		totalClicks += b.Clicks
		totalFee += b.FeePaise
		items = append(items, b.adminJSON(now))
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ok(w, map[string]any{
		"items": items,
		"totals": map[string]any{
			"live":        liveCount,
			"impressions": totalImpr,
			"clicks":      totalClicks,
			"ctrPct":      bannerCTR(totalImpr, totalClicks),
			"feePaise":    totalFee,
		},
	})
}

// POST /v1/admin/food/banners
func (a *App) adminCreateFoodBanner(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_settings"); err != nil {
		return err
	}
	var in foodBannerIn
	if err := readJSON(r, &in); err != nil {
		return err
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := a.adminFoodTx(r, "manage_settings")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	b := &foodBannerRow{PublicID: newPublicID('b'), Badge: "none", ActionType: "none", Enabled: true}
	if err := in.apply(ctx, tx, b); err != nil {
		return err
	}
	if err := a.menuPhotos(ctx, tx, currentUser(r).ID, nil, []string{b.ImageID}); err != nil {
		return err
	}
	var lat, lng, radius any
	if b.Lat.Valid && b.Lng.Valid && b.RadiusM.Valid {
		lat, lng, radius = b.Lat.Float64, b.Lng.Float64, int(b.RadiusM.Int32)
	}
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO food_banners (
			public_id, title, subtitle, badge, image_id, action_type, action_target,
			sponsor_name, fee_paise, loc, radius_m, priority, starts_at, ends_at, enabled, created_by
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8, $9,
			CASE WHEN $10::float8 IS NULL THEN NULL ELSE ST_SetSRID(ST_MakePoint($11::float8, $10::float8), 4326)::geography END,
			$12::int, $13::int, $14, $15, $16, $17
		) RETURNING id, created_at`,
		b.PublicID, b.Title, b.Subtitle, b.Badge, b.ImageID, b.ActionType, b.ActionTarget,
		b.SponsorName, b.FeePaise, lat, lng, radius, b.Priority, b.StartsAt, b.EndsAt, b.Enabled, currentUser(r).ID,
	).Scan(&b.ID, &b.CreatedAt); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "food.banner.create", b.PublicID, map[string]any{
		"title": b.Title, "badge": b.Badge, "actionType": b.ActionType, "feePaise": b.FeePaise, "reason": reason,
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, b.adminJSON(time.Now()))
}

// PATCH /v1/admin/food/banners/{id}
func (a *App) adminUpdateFoodBanner(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_settings"); err != nil {
		return err
	}
	var in foodBannerIn
	if err := readJSON(r, &in); err != nil {
		return err
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := a.adminFoodTx(r, "manage_settings")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	b, err := loadFoodBanner(ctx, tx, chi.URLParam(r, "id"), true)
	if err != nil {
		return err
	}
	oldImage := b.ImageID
	if err := in.apply(ctx, tx, b); err != nil {
		return err
	}
	if b.ImageID != oldImage {
		if err := a.menuPhotos(ctx, tx, currentUser(r).ID, []string{oldImage}, []string{b.ImageID}); err != nil {
			return err
		}
	}
	var lat, lng, radius any
	if b.Lat.Valid && b.Lng.Valid && b.RadiusM.Valid {
		lat, lng, radius = b.Lat.Float64, b.Lng.Float64, int(b.RadiusM.Int32)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE food_banners SET
			title = $2, subtitle = $3, badge = $4, image_id = $5, action_type = $6, action_target = $7,
			sponsor_name = $8, fee_paise = $9,
			loc = CASE WHEN $10::float8 IS NULL THEN NULL ELSE ST_SetSRID(ST_MakePoint($11::float8, $10::float8), 4326)::geography END,
			radius_m = $12::int, priority = $13::int, starts_at = $14, ends_at = $15, enabled = $16, updated_at = now()
		WHERE id = $1`,
		b.ID, b.Title, b.Subtitle, b.Badge, b.ImageID, b.ActionType, b.ActionTarget,
		b.SponsorName, b.FeePaise, lat, lng, radius, b.Priority, b.StartsAt, b.EndsAt, b.Enabled,
	); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "food.banner.update", b.PublicID, map[string]any{
		"title": b.Title, "enabled": b.Enabled, "priority": b.Priority, "actionType": b.ActionType, "reason": reason,
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, b.adminJSON(time.Now()))
}

// DELETE /v1/admin/food/banners/{id} {reason}: soft archive (keeps history and billing stats).
func (a *App) adminArchiveFoodBanner(w http.ResponseWriter, r *http.Request) error {
	if err := a.requireAdminPermission(r, "manage_settings"); err != nil {
		return err
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	reason, err := adminReason(in.Reason)
	if err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := a.adminFoodTx(r, "manage_settings")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	b, err := loadFoodBanner(ctx, tx, chi.URLParam(r, "id"), true)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE food_banners SET enabled = false, archived_at = now(), updated_at = now() WHERE id = $1`, b.ID); err != nil {
		return err
	}
	if err := a.auditTx(r, tx, "food.banner.archive", b.PublicID, map[string]any{"title": b.Title, "reason": reason}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ok(w, map[string]any{"id": b.PublicID, "archived": true})
}
