# Food v1, Plan 1: Foundation Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The server can price a food order exactly as the spec says, switch services on and off, hold
checked restaurants with their menus, and let a customer browse them and get a bill quote.

**Architecture:** Pure money rules live in a dependency-free Go package (`server/internal/food/pricing`) so
they are unit-tested without a database. HTTP handlers and SQL follow the existing pattern in
`server/internal/app` (files prefixed `food_`), reusing `h`, `errf`, `a.begin`, `a.auditTx`, `a.rl.allow` and
the test harness in `app_test.go`. One forward-only migration adds the tables. No client (Flutter/web) work
in this plan.

**Tech Stack:** Go 1.24.7, chi, `database/sql` + lib/pq, PostgreSQL 16 + PostGIS, existing test helpers.

**Spec:** `docs/designs/food-delivery-v1.md` (sections 5, 6, 7.1, 7.2, 9.5). Roadmap: `2026-12-19-food-v1-roadmap.md`.

## Global Constraints

- Follow `.claude/skills/neighbordoor-change` and `.claude/skills/add-migration` for every task: branch
  `feat/food-foundation`, failing test first, never commit to `main`.
- Money is `BIGINT`/`int64` **paise** everywhere in new code. Never floats. Rates are basis points (`bps`).
- Rounding: every computed amount is rounded **half up to the paisa**; the platform's share is the remainder,
  so the parties always sum to what the customer paid.
- Spec values (defaults of `food_settings`): platform fee 1100 paise; GST on it 1800 bps; delivery 3000 paise
  up to 3000 m, then 800 paise per **started** km beyond; max distance 5000 m; commission cap 1700 bps; GST on
  commission 1800 bps; reel share 4/17 of the commission; food GST per item, default 500 bps.
- Statuses are `TEXT` + `CHECK`; ids are `BIGINT` identity with a random `public_id TEXT`; `IF NOT EXISTS`
  everywhere; the migration is `0029_food_foundation.sql` and old migrations are never edited.
- Every permission, price and state is checked in Go inside a transaction; admin changes call `a.auditTx` in
  the same transaction; expensive or abusable endpoints call `a.rl.allow`.
- User-visible errors are short, friendly English from `errf/badRequest/conflict`; brand is "NeighborDoor".
- **Production must not change when this merges**: existing services are seeded *enabled*, `food` is seeded
  *disabled*. (The spec's "all others start off" is done by the owner in the admin panel at launch.)
- Integration tests need `TEST_DATABASE_URL` (disposable PostGIS). On the owner's PC that needs Docker (see
  `.claude/skills/run-server-tests`); CI runs them on the PR either way. Zero skipped tests.

## Review Focus

1. Distance exactly on a boundary: 3000 m costs 3000 paise, 3001 m costs 3800, 5000 m costs 4600, 5001 m is
   refused with "too far". (Task 1 test.)
2. Hostile cart input: quantity 0, negative, or huge (overflow), an empty cart, a negative tip. The quote is
   refused with a friendly 400, never a wrong total. (Tasks 1 and 7 tests.)
3. A commission above the cap, set on a restaurant or on a single item, by an admin or by restaurant staff.
   Refused at the API and by a database `CHECK`. (Tasks 2, 5, 6 tests.)
4. Staff of restaurant A editing or reading the private data of restaurant B; a customer calling a
   restaurant-side or admin endpoint. 403/404, nothing changed. (Tasks 5, 6 tests.)
5. The `food` switch turned off while a customer is browsing: every `/v1/food/*` call returns 503
   `service_off` with a friendly message, and a restaurant that is not `live`, is closed or is outside the
   service area never appears. (Tasks 3, 7 tests.)

---

### Task 1: Pricing engine

**Files:**
- Create: `server/internal/food/pricing/pricing.go`
- Test: `server/internal/food/pricing/pricing_test.go`

**Interfaces:**
- Produces:
  ```go
  package pricing

  type Settings struct {
      PlatformFeePaise  int64 // 1100
      PlatformGSTBps    int   // 1800
      BaseDeliveryPaise int64 // 3000
      BaseDistanceM     int   // 3000
      PerKmPaise        int64 // 800
      MaxDistanceM      int   // 5000
      CommissionCapBps  int   // 1700
      CommissionGSTBps  int   // 1800
      ReelShareNum      int   // 4
      ReelShareDen      int   // 17
  }
  func Defaults() Settings

  type Line struct {
      UnitPaise     int64
      Qty           int
      GSTBps        int // food GST for this item
      CommissionBps int // already resolved: item override or restaurant rate
  }

  type Bill struct {
      ItemTotal, DeliveryFee, FoodTax, PlatformFee, PlatformGST, Tip, ToPay int64
  }

  type Split struct {
      Commission, CommissionGST                          int64
      Restaurant, Rider, Tax, Creator, Gateway, Platform int64
  }

  var ErrTooFar, ErrBadLine, ErrBadTip, ErrEmpty error

  func DeliveryFee(distanceM int, s Settings) (int64, error)
  func Quote(lines []Line, distanceM int, tipPaise int64, s Settings) (Bill, error)
  func Settle(b Bill, lines []Line, fromReel bool, gatewayPaise int64, s Settings) Split
  ```
  Limits: `Qty` 1–50, `UnitPaise` 100–5_000_000, at most 50 lines, `tipPaise` 0–100_000,
  `CommissionBps` 0–`CommissionCapBps` (else `ErrBadLine`).

- [ ] **Step 1: Write the failing tests** in `pricing_test.go`

```go
func TestDeliveryFeeBoundaries(t *testing.T) {
    s := Defaults()
    for _, c := range []struct{ m int; want int64 }{
        {0, 3000}, {3000, 3000}, {3001, 3800}, {4000, 3800}, {4200, 4600}, {5000, 4600},
    } {
        got, err := DeliveryFee(c.m, s)
        if err != nil || got != c.want { t.Fatalf("%d m: got %d, %v; want %d", c.m, got, err, c.want) }
    }
    if _, err := DeliveryFee(5001, s); !errors.Is(err, ErrTooFar) { t.Fatalf("5001 m: %v", err) }
    if _, err := DeliveryFee(-1, s); err == nil { t.Fatal("negative distance accepted") }
}

func TestQuoteMatchesSpecExample(t *testing.T) { // spec 7.1
    lines := []Line{{UnitPaise: 9900, Qty: 1, GSTBps: 500, CommissionBps: 1700},
                    {UnitPaise: 4500, Qty: 2, GSTBps: 500, CommissionBps: 1700}}
    b, err := Quote(lines, 2100, 0, Defaults())
    want := Bill{ItemTotal: 18900, DeliveryFee: 3000, FoodTax: 945, PlatformFee: 1100, PlatformGST: 198, ToPay: 24143}
    if err != nil || b != want { t.Fatalf("got %+v, %v", b, err) }
}

func TestSettleMatchesSpecExample(t *testing.T) { // spec 7.2
    lines := []Line{{9900, 1, 500, 1700}, {4500, 2, 500, 1700}}
    b, _ := Quote(lines, 2100, 0, Defaults())
    s := Settle(b, lines, false, 483, Defaults())
    want := Split{Commission: 3213, CommissionGST: 578, Restaurant: 15109, Rider: 3000, Tax: 1721, Gateway: 483, Platform: 3830}
    if s != want { t.Fatalf("got %+v", s) }
    r := Settle(b, lines, true, 483, Defaults())
    if r.Creator != 756 || r.Platform != 3074 { t.Fatalf("reel: %+v", r) }
}

func TestSettleAlwaysSumsToPaid(t *testing.T) { // rounding never loses a paisa
    for unit := int64(100); unit < 40000; unit += 337 {
        for _, bps := range []int{0, 800, 1000, 1700} {
            lines := []Line{{unit, 3, 500, bps}, {unit + 13, 1, 1200, bps}}
            b, err := Quote(lines, 4200, 2000, Defaults())
            if err != nil { t.Fatal(err) }
            s := Settle(b, lines, true, b.ToPay*2/100, Defaults())
            if sum := s.Restaurant + s.Rider + s.Tax + s.Creator + s.Gateway + s.Platform; sum != b.ToPay {
                t.Fatalf("unit %d bps %d: parts %d != paid %d", unit, bps, sum, b.ToPay)
            }
        }
    }
}

func TestQuoteRejectsBadInput(t *testing.T) {
    s := Defaults(); ok := Line{9900, 1, 500, 1700}
    for name, c := range map[string]struct{ l []Line; tip int64; want error }{
        "empty":     {nil, 0, ErrEmpty},
        "zero qty":  {[]Line{{9900, 0, 500, 1700}}, 0, ErrBadLine},
        "neg qty":   {[]Line{{9900, -2, 500, 1700}}, 0, ErrBadLine},
        "huge qty":  {[]Line{{9900, 51, 500, 1700}}, 0, ErrBadLine},
        "free item": {[]Line{{0, 1, 500, 1700}}, 0, ErrBadLine},
        "over cap":  {[]Line{{9900, 1, 500, 1701}}, 0, ErrBadLine},
        "neg tip":   {[]Line{ok}, -1, ErrBadTip},
    } {
        if _, err := Quote(c.l, 1000, c.tip, s); !errors.Is(err, c.want) { t.Fatalf("%s: %v", name, err) }
    }
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `cd server && go test ./internal/food/pricing/ -count=1`
Expected: FAIL (package does not compile: undefined `Defaults`, `Quote`, …)

- [ ] **Step 3: Implement `pricing.go`** with the signatures above.

Rules the tests do not fully pin:
```
half-up:        round(x*bps/10000) = (x*bps + 5000) / 10000   (int64, x ≥ 0)
DeliveryFee:    base if d ≤ BaseDistanceM, else base + PerKm * ceil((d-BaseDistanceM)/1000)
FoodTax:        Σ per line: halfUp(unit*qty * GSTBps)
Commission:     Σ per line: halfUp(unit*qty * CommissionBps)
CommissionGST:  halfUp(Commission * CommissionGSTBps)
Creator:        fromReel ? halfUp(Commission * ReelShareNum / ReelShareDen) : 0
Restaurant:     ItemTotal - Commission - CommissionGST
Rider:          DeliveryFee + Tip
Tax:            FoodTax + PlatformGST + CommissionGST
Gateway:        gatewayPaise
Platform:       ToPay - Restaurant - Rider - Tax - Creator - Gateway   (the remainder)
```

- [ ] **Step 4: Run to verify they pass**

Run: `cd server && go vet ./internal/food/... && go test ./internal/food/pricing/ -race -count=1`
Expected: `ok  github.com/neighbor-app/server/internal/food/pricing`

- [ ] **Step 5: Commit** — `git add server/internal/food && git commit -m "Food: pricing engine (bill, delivery fee, settlement split) in paise"`

### Task 2: Migration 0029, the foundation tables

**Files:**
- Create: `server/internal/db/migrations/0029_food_foundation.sql`
- Test: `server/internal/app/food_schema_test.go`

**Interfaces:**
- Produces these tables (columns beyond `id`, `public_id`, `created_at`, `updated_at`):
  - `services(key TEXT PRIMARY KEY, enabled BOOLEAN, updated_by BIGINT, updated_at)`; seeded rows:
    `bike, rent, market, bazaar, store, oldfood` = true, `food` = false.
  - `food_settings(id INT PRIMARY KEY CHECK (id = 1), platform_fee_paise, platform_gst_bps,
    base_delivery_paise, base_distance_m, per_km_paise, max_distance_m, commission_cap_bps CHECK (≤ 1700),
    commission_gst_bps, reel_share_num, reel_share_den, default_food_gst_bps, orders_paused BOOLEAN)`; one
    seeded row with the Global Constraints values.
  - `service_areas(name, area GEOGRAPHY(POLYGON,4326), enabled)` with a GiST index.
  - `restaurants(name, kind CHECK IN ('restaurant','home') DEFAULT 'restaurant', status CHECK IN
    ('draft','inspected','live','paused','suspended','closed') DEFAULT 'draft', loc GEOGRAPHY(POINT,4326),
    address, fssai_no, gstin, commission_bps CHECK (BETWEEN 0 AND 1700), min_order_paise, prep_minutes
    CHECK (BETWEEN 5 AND 120), is_open BOOLEAN DEFAULT false, busy_until, busy_extra_min, rating_sum,
    rating_count, archived_at)`; GiST on `loc` `WHERE status = 'live'`.
  - `restaurant_staff(restaurant_id, user_id, role CHECK IN ('owner','staff'), UNIQUE(restaurant_id,user_id))`.
  - `restaurant_hours(restaurant_id, weekday 0–6, opens TIME, closes TIME)`,
    `restaurant_holidays(restaurant_id, day DATE, UNIQUE)`.
  - `restaurant_inspections(restaurant_id, inspector_id, visited_at, checklist JSONB, passed BOOLEAN, note)`
    (append-only via `append_only()`).
  - `menu_categories(restaurant_id, name, sort)`.
  - `menu_items(restaurant_id, category_id, name, description, price_paise CHECK (BETWEEN 100 AND 5000000),
    is_veg BOOLEAN, portion TEXT CHECK (char_length(btrim(portion)) BETWEEN 2 AND 60), photos TEXT[],
    available BOOLEAN DEFAULT true, commission_bps INT NULL CHECK (BETWEEN 0 AND 1700), gst_bps INT DEFAULT 500,
    tags TEXT[], archived_at)`; index `(restaurant_id) WHERE archived_at IS NULL`.

- [ ] **Step 1: Write the failing test** `TestFoodFoundationSchema` using `setup(t)` and the test DB handle the
  other `*_test.go` files use: assert `SELECT enabled FROM services WHERE key='food'` is false and `'bike'` is
  true; `food_settings` has `platform_fee_paise = 1100`, `per_km_paise = 800`, `commission_cap_bps = 1700`;
  inserting a restaurant with `commission_bps = 1701` fails; inserting a menu item with `portion = ''` fails;
  `UPDATE restaurant_inspections` fails (append-only); `UPDATE food_settings SET commission_cap_bps = 1800` fails.
- [ ] **Step 2: Run** `cd server && go test ./internal/app/ -run TestFoodFoundationSchema -count=1` — Expected: FAIL (relation "services" does not exist).
- [ ] **Step 3: Write the migration** per the Interfaces block and `.claude/skills/add-migration`.
- [ ] **Step 4: Run the same command** — Expected: PASS. Then `go test ./internal/db/... -count=1` — PASS.
- [ ] **Step 5: Commit** — `"Food: migration 0029 (services, settings, areas, restaurants, menu)"`

### Task 3: Service switches

**Files:**
- Create: `server/internal/app/services.go`, `server/internal/app/services_test.go`
- Modify: `server/internal/app/app.go` (routes), `server/internal/app/google.go` (`authConfig` adds `services`)

**Interfaces:**
- Consumes: `services` table (Task 2).
- Produces:
  - `func (a *App) serviceOn(ctx context.Context, key string) bool` (cached in memory for 5 s, cache cleared
    on change).
  - `func (a *App) requireService(key string) func(http.Handler) http.Handler` → 503
    `errf(503, "service_off", "This service is not available right now.")`.
  - `GET /v1/auth/config` response gains `"services": {"food": false, "bike": true, …}`.
  - `GET /v1/admin/services` and `PUT /v1/admin/services/{key}` body `{"enabled": bool, "reason": string}`;
    permission `manage_settings`; audited as `service.set`.
  - A new route group `r.Route("/food", …)` under the logged-in group, wrapped in `requireService("food")`.
  - Existing routes are **not** wrapped in this plan (no production change); that is a launch task.

- [ ] **Step 1: Failing test** `TestServiceSwitch`: config shows `food=false`; `GET /v1/food/home` → 503
  `service_off`; a non-admin `PUT /v1/admin/services/food` → 403; the owner (after
  `POST /v1/admin/pin/unlock` with `testPin`) without a reason → 400; with a reason → 200, config shows
  `food=true`, `/v1/food/home` is no longer 503, and `audit_log` has one `service.set` row with the reason;
  unknown key → 404.
- [ ] **Step 2: Run** `go test ./internal/app/ -run TestServiceSwitch -count=1` — Expected: FAIL (404 on the routes).
- [ ] **Step 3: Implement** per Interfaces (`/v1/food/home` may return `{}` until Task 7).
- [ ] **Step 4: Run** — Expected: PASS.
- [ ] **Step 5: Commit** — `"Food: service switches with audited admin control"`

### Task 4: Food settings

**Files:**
- Create: `server/internal/app/food_settings.go`, `server/internal/app/food_settings_test.go`
- Modify: `server/internal/app/app.go`

**Interfaces:**
- Consumes: `pricing.Settings` (Task 1), `food_settings` (Task 2).
- Produces:
  - `func (a *App) foodSettings(ctx context.Context, q querier) (pricing.Settings, foodFlags, error)` where
    `foodFlags{OrdersPaused bool; DefaultFoodGSTBps int}`; `querier` is the smallest interface satisfied by
    both `*sql.DB` and `*sql.Tx`.
  - `GET /v1/admin/food/settings`, `PUT /v1/admin/food/settings` (partial body with the column names in
    camelCase plus required `reason`); permission `manage_settings`; row locked `FOR UPDATE`; audited as
    `food.settings` with before/after.
  - Validation: `platformFeePaise` 0–10000; `baseDeliveryPaise` 0–20000; `perKmPaise` 0–5000;
    `baseDistanceM` 500–10000; `maxDistanceM` ≥ `baseDistanceM` and ≤ 15000; `commissionCapBps` 0–1700;
    GST bps 0–2800; `reelShareNum` ≥ 0, `reelShareDen` ≥ 1, `num ≤ den`.

- [ ] **Step 1: Failing test** `TestFoodSettings`: defaults equal `pricing.Defaults()`; non-admin → 403;
  `commissionCapBps: 1701` → 400; `maxDistanceM` below `baseDistanceM` → 400; a valid change of
  `perKmPaise` to 900 persists, is audited with before 800 / after 900, and needs a reason.
- [ ] **Step 2: Run** `-run TestFoodSettings` — FAIL. **Step 3: Implement.** **Step 4: Run** — PASS.
- [ ] **Step 5: Commit** — `"Food: audited settings for fees, distance and commission cap"`

### Task 5: Restaurants (admin onboarding)

**Files:**
- Create: `server/internal/app/food_restaurants.go`, `server/internal/app/food_restaurants_test.go`
- Modify: `server/internal/app/app.go`, `server/internal/app/admin_permissions.go` (new permission
  `manage_restaurants`, granted to owner and operations)

**Interfaces:**
- Produces:
  - `POST /v1/admin/food/restaurants` `{name, address, lat, lng, fssaiNo, gstin, commissionBps, minOrderPaise, prepMinutes, ownerPhone}` → restaurant JSON with `id` (public id), `status: "draft"`. The owner phone must belong to an existing user; a `restaurant_staff` row with role `owner` is created.
  - `PATCH /v1/admin/food/restaurants/{id}` (same fields, partial, with `reason`).
  - `POST /v1/admin/food/restaurants/{id}/inspection` `{passed, checklist, note}` → on `passed` a `draft` restaurant becomes `inspected`.
  - `POST /v1/admin/food/restaurants/{id}/status` `{to, reason}` with allowed moves: `inspected→live`, `live↔paused`, `live|paused→suspended`, `suspended→live`, any→`closed`. `draft→live` is refused with 409 `not_inspected` "Inspect the kitchen before it goes live."
  - `GET /v1/admin/food/restaurants?status=` (keyset-paginated, 50 per page).
  - `func (a *App) restaurantForStaff(ctx, q querier, userID int64, publicID string) (*restaurantRow, error)` → 404 when the user is not staff of it (used by Task 6).
  - All writes: one transaction, row lock, `a.auditTx` (`food.restaurant.create|update|inspect|status`).

- [ ] **Step 1: Failing test** `TestRestaurantOnboarding`: non-admin → 403 on each endpoint; `commissionBps: 1701`
  → 400 with a friendly message; unknown `ownerPhone` → 400; create → `draft`; `status to live` → 409
  `not_inspected`; failed inspection keeps `draft`; passed inspection → `inspected`; `to live` → `live`;
  `live → draft` → 409; every successful write leaves one audit row; list filtered by `status=live` returns it.
- [ ] **Step 2: Run** `-run TestRestaurantOnboarding` — FAIL. **Step 3: Implement.** **Step 4: Run** — PASS.
- [ ] **Step 5: Commit** — `"Food: restaurant onboarding with inspection gate and audited status"`

### Task 6: Menu (restaurant side)

**Files:**
- Create: `server/internal/app/food_menu.go`, `server/internal/app/food_menu_test.go`
- Modify: `server/internal/app/app.go`

**Interfaces:**
- Consumes: `restaurantForStaff` (Task 5).
- Produces (all under `/v1/food/partner/restaurants/{id}`, staff of that restaurant only, rate-limited
  `a.rl.allow("menu:"+uid, 30, 60)`):
  - `GET /menu` → `{categories: [{id, name, items: [...]}]}` including unavailable and commission fields.
  - `POST /categories` `{name}`; `POST /items` `{categoryId, name, description, pricePaise, isVeg, portion, photos, gstBps?, tags?}`; `PATCH /items/{itemId}`; `PUT /items/{itemId}/available` `{available}`; `DELETE /items/{itemId}` (sets `archived_at`).
  - `PUT /open` `{open}` (only when status is `live`).
  - Staff can never set `commissionBps`; only `PATCH /v1/admin/food/restaurants/{id}/items/{itemId}/commission` `{commissionBps|null, reason}` (admin, audited, ≤ cap) can.
  - Item JSON shape used by Task 7: `{id, name, description, pricePaise, isVeg, portion, photos, available}`.

- [ ] **Step 1: Failing test** `TestMenuManagement`: staff of A creates a category and an item; item without
  `portion` → 400 "Tell customers how much they get, for example '250 g · serves 1'."; `pricePaise: 50` → 400;
  staff of B on A's item → 404 and nothing changed; a customer → 404; staff sending `commissionBps` → field
  ignored (stays NULL); admin sets item commission 1701 → 400, 1200 → 200 and audited; availability off then
  on; delete archives (row still exists, hidden from `GET /menu`); `PUT /open` on a `draft` restaurant → 409.
- [ ] **Step 2: Run** `-run TestMenuManagement` — FAIL. **Step 3: Implement.** **Step 4: Run** — PASS.
- [ ] **Step 5: Commit** — `"Food: restaurant-side menu with required portion and availability switch"`

### Task 7: Customer browse and quote

**Files:**
- Create: `server/internal/app/food_browse.go`, `server/internal/app/food_browse_test.go`
- Modify: `server/internal/app/app.go`

**Interfaces:**
- Consumes: `pricing.Quote`, `pricing.DeliveryFee` (Task 1), `foodSettings` (Task 4), item JSON (Task 6).
- Produces (under `/v1/food`, behind `requireService("food")`, logged-in users):
  - `GET /home?lat=&lng=` → `{served: bool, area: string, restaurants: [{id, name, distanceM, isOpen, prepMinutes, minOrderPaise, rating}]}`. `served=false` (and an empty list) when the point is in no enabled `service_areas` polygon. Only `status='live'`, not archived, within `max_distance_m`; open ones first, then nearest. Rate limit `a.rl.allow("fhome:"+uid, 60, 120)`.
  - `GET /restaurants/{id}` → restaurant + menu (only non-archived items; unavailable items included with `available:false`; never commission, GSTIN or staff).
  - `GET /items/{id}` → item + its restaurant summary.
  - `POST /quote` `{restaurantId, lat, lng, tipPaise, lines: [{itemId, qty}]}` → `{bill: {itemTotal, deliveryFee, foodTax, platformFee, platformGst, tip, toPay}, distanceM, belowMinimumBy}`. Distance for this plan = PostGIS straight line × 1.3, rounded up to the metre (road distance arrives in plan 3 behind the same function `func (a *App) foodDistanceM(ctx, from, to point) (int, error)`). Errors: unknown/archived/other-restaurant item → 400; unavailable item → 409 `item_unavailable` naming it; restaurant not live or closed → 409 `restaurant_closed`; beyond max distance → 409 `too_far` "This restaurant is too far to deliver hot food to you."; `ErrBadLine/ErrBadTip/ErrEmpty` → 400; `orders_paused` → 503 `orders_paused`.

- [ ] **Step 1: Failing test** `TestFoodBrowseAndQuote`: with `food` on, one service area around the test
  point, one live open restaurant ≈ 1.5 km away with Masala Popcorn (9900, "250 g · serves 1") and Gulab Jamun
  (4500): `home` from inside → `served:true`, one restaurant; from far outside → `served:false`, empty;
  a `draft` restaurant never appears; restaurant detail has `portion` on every item and no `commission`
  key anywhere in the JSON; quote for 1 + 2 → `itemTotal 18900, deliveryFee 3000, foodTax 945, platformFee 1100,
  platformGst 198, toPay 24143`; `qty: 0` → 400; `qty: 51` → 400; `tipPaise: -5` → 400; an item of another
  restaurant → 400; item switched unavailable → 409 `item_unavailable`; restaurant closed → 409
  `restaurant_closed`; a point 6 km away → 409 `too_far`; `food` switched off → 503 `service_off` on all four.
- [ ] **Step 2: Run** `-run TestFoodBrowseAndQuote` — FAIL. **Step 3: Implement.** **Step 4: Run** — PASS.
- [ ] **Step 5: Commit** — `"Food: customer browse and server-side bill quote"`

### Task 8: Full checks and documentation

**Files:**
- Modify: `docs/api.md` (new endpoints), `docs/HANDOFF.md` (version history, status table, migration 0029),
  `CLAUDE.md` (latest migration is `0029_food_foundation.sql`; rule 3 reworded per spec section 5: food has
  no customer website, web keeps legal pages and running deals), `.claude/README.md` (owner decisions of
  2026-12-03 to 2026-12-19: food only, restaurants only, money model, one Owner, no coupons, Refer & Earn).

- [ ] **Step 1:** Run `make test-server` (needs `TEST_DATABASE_URL`; in Docker per `.claude/skills/run-server-tests`) — Expected: all pass, zero skipped.
- [ ] **Step 2:** Run `make test-web` — Expected: pass (no web change; confirms nothing broke).
- [ ] **Step 3:** Break-it pass, each as a new test in the task's test file if it finds anything: staff of one
  restaurant against another's ids; a customer against `/v1/admin/food/*`; concurrent `PUT` of the same
  setting; quote with 51 lines; a restaurant suspended between `home` and `quote`.
- [ ] **Step 4:** Update the four documents listed above.
- [ ] **Step 5:** Commit, push the branch, open the PR ("Food v1, plan 1: foundation"), wait for the Quality
  gate, then report to the owner in Hinglish per `neighbordoor-change`.
