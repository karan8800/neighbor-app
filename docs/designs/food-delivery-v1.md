# Design: NeighborDoor Food v1 (restaurants, own riders, honest reviews)

Status: **draft for the owner's approval** (2026-12-18). Nothing in this document is built yet.
Sources: the owner's decisions in this conversation (recorded in `.claude/README.md` when this is approved),
the Customer App handoff PDF of 18 Dec 2026, and the Penpot file "New File 1" (pages "Page 1",
"Partner app • Restaurant", "Rider app • Delivery", "Wiring • Customer", "Wiring • Restaurant",
"Wiring • Rider", "Wiring • Ek order (teeno apps)").

Every line marked **(call)** is the designer's decision, not the owner's. The owner can change any of them.
Section 15 lists what was decided on the open questions.

## 1. Intent

NeighborDoor becomes a food delivery service first. Customers in a small area (Noida Sector 62 to start, 2027)
order from a short list of restaurants that NeighborDoor has checked in person, a NeighborDoor rider brings
the sealed bag, and the customer can trust what they read: every rating, review and reel comes from a
delivered order. The owner's words: honest reviews are the whole game; win on service and trust, not on
discounts; be profitable per order from the first day.

All other sections (Bike, Rent, Secondhand, Bazaar/Stores, old Food requests) are switched off, not deleted,
and come back one at a time later.

## 2. Goals, non-goals, anti-goals

Goals
- A customer can find a dish, pay online, watch the order (kitchen photos, rider on a map) and receive a
  sealed bag against an OTP, with a bill that shows every rupee.
- A restaurant can accept, pack with a seal photo, hand over against an OTP, see earnings and deductions.
- A rider can go online, take one order at a time, and see exactly what each order pays.
- Staff can run the day from an admin panel with levels, permissions, 2FA and a full audit trail.
- Reviews and reels exist only for delivered orders; fake ones can be found, held and punished.
- Every money movement is in an append-only ledger that always adds up to what the customer paid.

Non-goals for v1 (the database leaves room for each; none is built)
- Home kitchens (owner: restaurants only at launch). The kitchen type field and the Home/Restaurant filter
  stay hidden.
- Cash on delivery. **(call)** The "customer not found = no refund" rule only works when the order is prepaid.
- Paid "Watch live", live kitchen reels, snaps, tiffin plans, scheduled orders, multi-restaurant carts.
- "Forgot anything?" add-ons after the order, comments on reels, saved cards/UPI ids inside the app. **(call)**
- Order batching (one rider, several orders), surge pricing, iPhone app, a customer website.
- Automatic bank payouts. v1 computes what is owed; a finance user pays and records it (section 7.6).
- Masked phone calls through a telephony provider (section 9.4).

Anti-goals (these would make v1 a failure even if it works)
- A charge the customer did not see in the bill before paying.
- A review, rating or reel that does not belong to a delivered order.
- A rupee that moves without a ledger row, or a refund decided by the phone app.
- A promise in the UI that the server cannot keep (for example "refund in 5 minutes in your bank").

## 3. Constraints

- The existing stack stays: Go 1.24 API (`server/internal/app`), Neon PostgreSQL 16 + PostGIS without a
  pooler (realtime uses LISTEN/NOTIFY), Render, Razorpay, FCM, GitHub Actions. No Supabase, no trackers.
- All rules in `CLAUDE.md` hold: the server decides inside a transaction with row locks; migrations only go
  forward (next is `0029`); money history and status history are append-only; rate limits; audit in the
  same transaction; push through `enqueuePushTx`; friendly error text.
- MVP first: no paid infrastructure until real orders need it. Media is the exception (section 10).
- Existing users and the Android package `com.aitainment.neighbor` stay; the customer app is an update.
- The fixes from the review of 2026-12-03 (phase 1 security, phase 2 reliability) are a precondition for
  launch and are planned separately; this design assumes database timeouts and idempotent POSTs exist.

## 4. Approaches

Three ways to build this were considered.

| | A. Rebuild on Supabase as the briefs describe | B. Stretch the existing tables (`posts`, `orders`, `store_orders`) | **C. New food module inside the existing Go server (chosen)** |
|---|---|---|---|
| What it is | New backend, RLS, Vercel dashboard | Add food columns and statuses to what exists | New `food_*` tables and a new Go package beside the old code, reusing login, push, files, support, admin, audit |
| For | Matches the pasted briefs word for word | Least new code | Clean model in paise; old code untouched and switchable; one deploy |
| Against | Throws away a tested server, login and payments; RLS puts rules in two places | Old tables are in rupees, carry deal/bazaar rules and 28 migrations of history; every food rule would fight them | More tables than B |

The owner handed over the "how" and asked for fast, secure, organised and future-proof. **C** was picked:
the table design of the briefs is adopted, the server and database stay. Microservices are not used: one
server with clear module boundaries (section 5) can be split later along those boundaries if load requires.

## 5. Shape of the system

```
Customer app (Android, Flutter)   ─┐
Partner app  (Android, Flutter)   ─┼─►  Go API  /v1/food/...  ─►  Neon Postgres + PostGIS
Rider app    (Android, Flutter)   ─┤        │  realtime (SSE/WebSocket hub, existing)
Admin panel  (web, admin.<domain>) ─┘        ├─► Razorpay (payments, refunds)
                                             ├─► Object storage + video service (media)
                                             └─► FCM (push)
```

- **One Flutter codebase, three Android apps** (customer `com.aitainment.neighbor`, partner, rider) built as
  flavors that share `core/` (API client, auth, design system) and each ship only their own `features/`.
  **(call)** The restaurant screens in Penpot are a phone app with a loud new-order alert, which a web page
  cannot do reliably when it is closed; the earlier "web dashboard" brief is replaced by the partner app.
  The admin panel is web only.
- **Server modules** (Go packages under `server/internal/food/`, each owning its tables and exposing a small
  interface to the others): `catalog` (restaurants, menus, moods), `cart`, `orders` (state machine), `dispatch`
  (riders, offers, tracking), `billing` (pricing, payments, refunds, ledger, payouts), `trust` (ratings,
  reviews, complaints, flags, strikes), `reels`, `adminx` (RBAC, 2FA, approvals). Existing packages keep
  login, sessions, push, files, support desk and audit. A module never writes another module's tables.
- **Service switches.** A `services` table (`key`, `enabled`, `updated_by`) holds `food`, `bike`, `rent`,
  `market`, `bazaar`, `store`. The server refuses calls to a disabled service with a friendly message and the
  apps hide its entry points. All switches except `food` start off. An admin "pause all orders" switch stops
  new food orders without touching running ones. Switching a service off stops new posts and orders only:
  deals already running can be finished and dues can still be paid. `web/index.html` keeps the legal pages,
  login and those running deals, and otherwise becomes a page that points to the app. **(call)** This
  replaces `CLAUDE.md` rule 3 ("web and Android in sync") for food; the rule is reworded when this design
  is approved.
- **Settings are data.** Platform fee, GST rates, delivery fee rule, max distance, commission cap, reel share,
  timers and limits live in `food_settings` (one typed row, audited on change). Every order stores a snapshot
  of the values used, so a later change never alters an old bill.

## 6. Data model

Conventions **(call)**: `BIGINT` identity keys plus a random `public_id TEXT` for anything shown outside
(matches the existing schema and its foreign keys to `users`); money as `BIGINT` **paise**; status as `TEXT`
with a `CHECK` (matches existing migrations and avoids enum locks); `created_at/updated_at`; soft delete with
`archived_at`; PostGIS `GEOGRAPHY(POINT)`; every `*_events` and ledger table append-only through the existing
`append_only()` trigger. No monthly partitioning (owner's decision); time-ordered indexes are designed so
partitioning can be added later without changing queries.

People and places
- `users` (existing) gains `handle` (unique, for reels), `avatar`, `trust_score`, `deleted_at`.
- `addresses`: user, label (home/work/other), flat (required), landmark, area text, `loc`, `archived_at`.
- `service_areas`: name, polygon, `enabled`. Sector 62 is the first row. An address outside every enabled
  area gets "We don't deliver here yet" and can join `area_waitlist`.

Restaurants and menu
- `restaurants`: name, `kind` (`restaurant` | `home`, only `restaurant` in v1), `status`
  (`draft → inspected → live → paused → suspended → closed`), `loc`, address, `fssai_no`, `gstin`,
  `commission_bps` (≤ cap), `min_order_paise`, `prep_minutes`, `is_open`, `busy_until`, `busy_extra_min`,
  rating aggregates (`rating_sum`, `rating_count`), `health_score`, missed-order counter.
- `restaurant_staff`: user ↔ restaurant with role (`owner` | `staff`).
- `restaurant_hours` (weekday, open, close) and `restaurant_holidays` (date).
- `restaurant_documents`: kind, private file id, expiry, verified by/at. `restaurant_inspections`: who visited,
  when, checklist JSON, photos, result. A restaurant cannot go `live` without a passed inspection.
- `menu_categories`, `menu_items`: name, description, `price_paise`, `is_veg`, **`portion`** (text such as
  "250 g · serves 1", required: this is the "quantity is clear" promise), photos, `available`,
  `commission_bps` (optional override), `gst_bps`, tags, `archived_at`.
- `moods` (Eat spicy, Sweet treat, Chai time, Rainy mood, Movie Bites; admin-curated, with art) and
  `mood_items`. `banners` (image, target, order, schedule) for the Home carousel.
- `item_alerts`: "tell me when it is back" per user and item.

Cart and orders
- `carts`: one open cart per user, one restaurant per cart; `cart_items`. The cart lives on the server so
  the price is always the server's and the app can be reinstalled without losing it.
- `food_orders`: `number` (shared `order_no` sequence, shown as `ND-1043`), customer, restaurant, status,
  address snapshot + `drop_loc`, `distance_m`, cooking note, `source_reel_id`, seal code (= order ref), pickup OTP
  hash, delivery OTP hash, promised time, the **bill** (section 7.1) and the **split** (7.2) as separate paise
  columns with `CHECK`s that they add up, the settings snapshot, cancel reason/actor, timeline timestamps,
  `idempotency_key` (unique per customer).
- `food_order_items`: append-only snapshot per line (item id, name, portion, veg, unit price, qty, GST rate,
  commission rate, status `ok` | `unavailable`).
- `food_order_events`: append-only, written by trigger on every status change with actor and source.
- `order_photos`: kitchen progress photos (ingredients, prep, cooking, packing) and the mandatory seal photo.

Delivery
- Riders are the existing `captains` table with new columns (break state, battery/GPS health, rating
  aggregates), not a second table; the `dispatch` module takes ownership of `captains` and `captain_events`.
  The existing rule (3 strikes in 30 days = suspended) stays, and the daily rule in 8.4 is added beside it.
  `rider_documents` (DL, RC, insurance; private; expiry blocks going online).
- `delivery_tasks`: one per order: status, rider, fee, tip, wait bonus, distance, offer round, tries/locks for
  wrong OTPs, timeline. Unique partial index: one active task per rider.
- `delivery_offers`: task, rider, offered_at, expires_at, result (`accepted` | `declined` | `timeout`).
- Current location is **one row per rider** (`captains.loc`, `loc_at`). `rider_track`: sampled points (about every 20–30 s, only
  while a task is active), purged after 90 days. Nothing is stored while offline.

Money
- `food_payments`: order, Razorpay order/payment ids, amount, status, method label. Never card, UPI or bank
  details. `food_refunds`: payment, amount, reason code, who/what decided, Razorpay refund id, status.
- `food_ledger`: append-only double-sided rows per order: `party` (`customer` | `restaurant` | `rider` |
  `creator` | `platform` | `tax` | `gateway`), `kind`, signed `amount_paise`, order, actor. A unique index
  makes each automatic row post once. Balance of a party = sum of its rows.
- `payout_accounts` (party, method, masked account label, gateway beneficiary id, verified_at; a change waits
  24 h before use), `payout_runs` and `payout_lines` (what was owed, what was paid, bank reference, who paid).
- `tips`: order, amount, when (`checkout` | `after`), payment id.

Trust
- `order_ratings`: one per delivered order: food stars, tags, rider stars, `packaging_intact`. This private
  1-tap rating is the source of the restaurant and rider averages.
- `reviews`: one per delivered order, within 48 h, optional text, media (in-app camera only), status
  (`visible` | `held` | `removed`), restaurant reply. Shown with "Verified order". The restaurant can reply and
  report; it can never delete.
- `complaints`: order, type, required photo, status (`open → resolved_refund | resolved_remake | disputed →
  decided`), restaurant deadline, amounts, decision and who made it.
- `account_links`: pairs of accounts that share a phone, device, payout account or address, with the signal.
- `trust_flags`: subject (review | reel | user | restaurant | rider), signal, score, state, reviewer.
- `strikes` and `suspensions` (subject, reason, evidence, from/until, appeal text, appeal decision).
- `mystery_orders`: staff test orders, excluded from ratings and commission, with their findings.

Reels
- `reels`: creator (user or restaurant), **`order_id` required for customer reels**, menu item, video asset id,
  poster, caption, kind (`customer` | `chef`), status (`processing → visible | held | removed`), counters.
- `reel_likes`, `reel_saves`, `follows` (user → user or restaurant), `reel_views` (sampled), `reel_reports`.
- `reel_commissions`: order, reel, creator, amount, state (`pending → earned | reversed | forfeited`).

Admin
- `admin_users` (level 0–3, status, 2FA secret encrypted, recovery code hashes), `admin_roles`,
  `admin_permissions`, `admin_role_permissions` (with JSON limits such as `refund_max_paise`),
  `admin_overrides` (with expiry), `admin_scopes`, `admin_invites`, `approval_requests`.
- `audit_log` (existing) gains before/after JSON with personal data masked, and the reveal log.

## 7. Money

### 7.1 What the customer pays (all computed by the server, shown line by line before payment)

| Line | Rule | Example |
|---|---|---|
| Item total | Σ unit price × qty | ₹189.00 |
| Delivery fee | Road distance restaurant → address. Up to 3 km: ₹30. Above: ₹30 + ₹8 for every started km beyond 3. Orders beyond 5 km are refused. **(call: road distance, round up, 5 km limit)** | ₹30.00 |
| Taxes on food | Item GST rate (5% today) on item total | ₹9.45 |
| Platform fee | ₹11 + 18% GST = ₹12.98, shown as one line "Platform fee ₹12.98 (incl. GST)" | ₹12.98 |
| Tip (optional) | ₹10 / ₹20 / custom, at checkout or after delivery | ₹0 |
| **To pay** | | **₹241.43** |

No other charge exists. The line "No hidden fees" stays true; "No platform fee" is removed from the design.
A 4.2 km order pays ₹30 + 2 × ₹8 = ₹46 delivery.

### 7.2 Where it goes (ledger rows written when the order is delivered)

| Party | Rule | Example |
|---|---|---|
| Restaurant | Item total − commission − 18% GST on the commission (commission = Σ line total × that line's rate; rate ≤ 17%, set per restaurant, optional per item) | ₹189.00 − ₹32.13 − ₹5.78 = ₹151.09 |
| Rider | Delivery fee + tip + any wait bonus. The rider's pay equals the customer's delivery fee; the leg to the restaurant is not paid separately. **(call)** | ₹30.00 |
| Tax | Food GST + GST on the platform fee + GST on the commission | ₹9.45 + ₹1.98 + ₹5.78 = ₹17.21 |
| Reel creator | Only if the order came from a reel: the order's commission × `reel_share` (a setting, default 4/17 = 23.5%, so 17% → 4.0% and 10% → 2.35% of the item total). Computed on the whole order, not only the reel's dish. **(call: proportional; the owner's example is 4 of 17)** | ₹7.56 |
| Gateway | Razorpay's actual fee and its GST, read from the captured payment (about 2%) | ≈ ₹4.83 |
| **NeighborDoor** | Commission + ₹11 − gateway − creator share | ≈ ₹38.30, or ≈ ₹30.74 from a reel |

The parties sum to the ₹241.43 paid. Until the accountant answers (section 15), the food GST is held under
the `tax` party (NeighborDoor deposits it); if the answer is "the restaurant deposits it", one setting moves
that amount into the restaurant's row. Whether the delivery fee carries GST is the same kind of setting.

Rows per final state (the creator is paid only on `delivered`):

| Final state | Restaurant | Rider | Customer refund | Tip paid at checkout |
|---|---|---|---|---|
| `delivered` | net as above | fee + tip + bonus | – | to rider |
| `rejected`, `missed`, cancelled before Accept, `expired` | – | – | everything | refunded |
| cancelled by customer after Accept | net as above (commission applies) | ₹20 if already assigned | delivery fee, minus ₹20 if a rider was assigned | refunded |
| cancelled by restaurant after Accept | – | ₹20 if already assigned | everything | refunded |
| `not_found` | net as above | fee + tip | – | to rider |
| `refused` (bag problem), `failed` (accident) | net as above unless review finds its packing at fault | fee, unless at fault | everything | refunded |

A fully refunded order still leaves the gateway fee as a cost row of `platform`. A tip given after delivery
is its own payment with its own rows (customer → rider, gateway fee to `platform`).

### 7.3 Paying

- Online only, through Razorpay's own checkout (UPI apps, cards). The app never sees or stores card or UPI
  details; the "Add card" and "Add UPI ID" screens are not built. **(call)**
- `POST /v1/food/orders` with an idempotency key creates the order in `pending_payment` and a Razorpay order
  for the server's total. The order becomes `placed` only after signature check plus a re-fetch from Razorpay
  (existing `finishOnline` pattern), from either the app's callback or the webhook, whichever arrives first.
- `pending_payment` expires after 15 minutes. A payment that arrives for an expired order, or for an order
  that can no longer be made (the restaurant closed or an item ran out between cart and payment), is
  refunded in full automatically within 5 minutes. An item that runs out *after* the order is placed
  follows the customer's choice in 7.4.
- Reuse from `razorpay.go`: the API client, signature check and re-fetch. New for food: its own finish
  function bound to `food_orders` (the existing one is bound to `posts`), refunds, and the Razorpay checkout
  SDK inside the Flutter app. Razorpay Route transfers are not used in v1 (payouts are in 7.6).

### 7.4 Cancellations and refunds

| Situation | Customer | Restaurant | Rider | NeighborDoor |
|---|---|---|---|---|
| Restaurant rejects, or does not answer in 5 min | Full refund | ₹0, miss counted | – | bears gateway fee |
| Customer cancels before Accept | Full refund | ₹0 | – | bears gateway fee |
| Customer cancels after Accept | Delivery fee back; food, tax and platform fee kept **(call on platform fee)** | Food − commission | ₹20 if already assigned | commission + fee |
| Restaurant cancels after Accept | Full refund | ₹0, counted on its record | ₹20 if on the way | bears it |
| One item unavailable | Chooses within 3 min: send the rest (item + its tax refunded) or cancel all (full refund). No answer = cancel all | Paid for what is sent | – | – |
| Customer not found (rider waited 10 min, called twice) | No refund | Paid | Paid in full | Paid |
| Bag open / seal broken at the door (photo required) | Full refund | Paid if its seal photo was good | Paid if seal was intact at pickup | bears it, or the party at fault after review |
| Accident / food spilled | New order free or full refund | Paid | Not charged | bears it |
| Complaint after delivery (photo required) | Refund or remake within 15 min; auto refund of the affected items if the restaurant is silent | Deducted from payout; can dispute with its packing photo, decided by staff in 24 h | – | – |

Refund wording in the apps **(call)**: "Refund started. It usually reaches a UPI account within a few hours;
your bank may take up to 5–7 working days." The server controls when a refund starts, not when a bank credits
it. A refund tracker shows started / processed with the gateway reference.

Limits on automatic refunds **(call)**: a photo is always required; the automatic amount is capped by a
setting (start ₹300); a customer with repeated complaints, or with a low trust score, goes to a staff queue
instead of auto-refund; staff refund limits follow the admin role (agent ₹500, lead ₹1,000, above that an
approval). These limits win over the 15-minute rule: when the restaurant is silent and the case is over the
cap or the customer is low-trust, it goes to staff, and the silence is still counted against the restaurant.

Remake and replacement **(call)**: a remake is a new order linked to the first, ₹0 to the customer. When the
restaurant chose it for its own mistake, the food is the restaurant's cost and the second delivery fee is
deducted from its payout (shown before it chooses). After an accident, NeighborDoor pays the restaurant and
the rider for the replacement.

### 7.5 The ledger

Every row is append-only and belongs to an order or a payout. For each order the rows of all parties sum to
zero against the customer's payment; a nightly check and a test assert this. Corrections are new rows.
Restaurant and rider screens ("Kamai", deductions, "Order ki kamai") read from the ledger, so what they see
is exactly what they will be paid.

### 7.6 Payouts

Balances close daily; the apps show "Next payout: tomorrow 10 am". In v1 the admin panel produces the payout
list (party, amount, verified account), a finance user pays through the bank and enters the reference, and
the run is recorded with two-person approval above a limit. **(call)** Automatic payouts through Razorpay
Route/RazorpayX replace the manual step later without a schema change. A changed bank/UPI account is held for
24 h and re-verified before it is used.

## 8. The order

### 8.1 States

```
pending_payment → placed → accepted → ready → picked_up → arrived → delivered
        │           │          │         │         │          │
        └ expired   ├ rejected ├ cancelled (customer | restaurant | admin)
                    └ missed   └ ...                          ├ not_found
                                                              └ refused (bag problem)
```

Who may cancel **(call)**: the customer until `picked_up` (free before Accept, the 7.4 rule after); the
restaurant until `picked_up`; staff at any point before a final state. After pickup only staff can end an
order (`failed` for an accident, with the 7.4 outcome). A rider cannot drop an order after pickup in the
app; SOS or Help brings in staff, who reassign or fail it. "Item unavailable" is not a state: the order
stays `placed` with a `hold_until` time, the restaurant's 5-minute timer pauses, and after the customer's
choice the order continues even if the remaining total is below the minimum. "No rider yet" is the delivery
task's state, not the order's. `failed` joins the final states.

One transition = one transaction: lock the order row, check the actor and the current state, write the
change, the event (trigger), ledger rows, the push outbox rows and the realtime notice. Illegal transitions
return 409 with a friendly message.

### 8.2 Timers (all server-side, in the existing sweep, values in settings)

- Restaurant must answer a new order: louder alert at 2 min, auto `missed` + full refund at 5 min. Three
  misses in a day close the kitchen and alert staff.
- Item-unavailable choice: 3 min for the customer.
- Restaurant may extend the time once (+5 or +10 min); busy mode adds +10/+20 min for one hour.
- Rider offer: 30 s per rider, then the next nearest. No rider in 10 min: staff alert, the restaurant is told
  it will still be paid.
- Rider waiting at the restaurant more than 10 min: wait bonus (₹10). Customer not found: 10 min and two
  call attempts before `not_found`.
- Complaint: 15 min for the restaurant. Review window: 48 h after delivery.

### 8.3 Seal and OTPs

The restaurant seals the bag with a tamper sticker carrying the order ref (shown as `ND-1043`; the Penpot
example `NB-1043` becomes `ND-…` to match existing refs) and must take the seal photo before "Ready". At
pickup the rider checks the seal and **tells the restaurant the pickup OTP shown in the rider app**; the
restaurant enters it. At the door **the customer tells the rider the delivery OTP shown in the customer app**;
the rider enters it. OTPs are 4 digits, stored as text because the apps must show them for the whole order
(as `store_orders.delivery_otp` does today), returned only to the one party that should see each, with
attempt counts and a lock (existing `delivery_jobs` pattern): three wrong tries lock entry for 2 minutes and
point to Help; staff can unlock. Note the pickup direction is the wiring's (rider tells, restaurant enters),
the reverse of the old store-bag code.

Promised time **(call)** = restaurant `prep_minutes` + busy-mode extra + ride time (road distance at a
settings speed, start 20 km/h) + 5 minutes, shown as a 5-minute range and re-computed on each late event.

Road distance and the maps in the apps use the map providers the server already has configured (Ola Maps /
Google keys in `config.go`), so no new outside domain is added; if the provider fails, the fee falls back to
straight-line distance × 1.3. The builder confirms which provider's route API is enabled.

### 8.4 Dispatch

A rider is searched as soon as the restaurant accepts, so they arrive as the food is ready. Offers go to
approved, online riders with no active task, fresh location (< 60 s), enough battery and valid documents,
nearest first, one at a time **(call: sequential as the rider wiring shows; the old store design used
first-accept-wins broadcast)**. A rider who drops an order after accepting gives a reason; more than three
drops in a day pauses offers for an hour. The rider app sends location every few seconds while a task is
active; customers receive it over the existing realtime hub at most every 5 s, and only for their own order.

### 8.5 Address

The address is fixed when the order is placed, because the delivery fee and the 5 km check depend on it.
**(call)** The handoff PDF says this; the customer wiring's "change before pickup" is not built.

## 9. The four front ends

### 9.1 Customer app (Penpot "Page 1" + "Wiring • Customer")

Built to the design system in the handoff (DM Sans; primary `#1147C5`, accent `#FFD53B`, background `#F7F6F2`;
radius 8/12/16/pill; spacing 4–32; 20 px side margin), with a dark theme derived from it.
Tabs: Home · Reels · Deals · Waiting (owner decision, 21 December 2026). Profile opens from the round button at the top of Home. Deals is a "coming soon" page until its rules are designed.

- **Login**: phone + OTP, name on first use (existing login; Google sign-in stays).
- **Home**: location, search, banner carousel (5 s), Order by mood, Food Gallery. Mood card → that mood's dish
  list (the "Movie Bites" layout is the template for every mood). Banner targets are set per banner in admin.
- **Food Gallery / search**: photo grid with **price and portion on every card**, veg filter, category chips,
  unavailable dishes greyed with "tell me when it's back". Search covers dishes and restaurants, using the
  existing Postgres search (trigram + synonyms).
- **Dish detail**: photos, restaurant, description, **portion**, price, ADD → stepper, "You may also like",
  reviews for that dish. One restaurant per cart with the "Replace cart?" sheet.
- **Cart**: items, cooking note, tip, full bill (7.1), address, minimum-order message, "Proceed to pay".
  No coupon line (section 15).
- **Payment → Processing → Order placed** (auto-forward after 3 s).
- **Waiting**: before Accept (cancel = full refund), kitchen photo updates, rider on the map with name, Call
  and Help, the **delivery OTP** when the rider is near, "bag problem" with photo, late notices with the
  reason. A progress strip shows on every tab while an order is active. With no active order the tab shows the
  last order with "Reorder" and a link to order history.
- **Delivered**: stars, tip, reorder, complaint. **Rate**: food stars + tags, rider stars, text, in-app
  photo/video, "share as a reel".
- **Profile**: personal details, orders, addresses, saved items, help chat (existing support desk), about,
  reels profile, log out, **delete my account** (DPDP).
- Hidden in v1 behind switches: Watch live, live reels, add-ons after ordering, comments, saved payment
  methods, coupons and offers, the Home Food chip.

### 9.2 Partner app (Penpot "Partner app • Restaurant" + "Wiring • Restaurant")

Tabs: Orders · Menu · Kamai · More. New-order sheet with a countdown and a repeating loud alert (a
high-priority notification channel with its own sound); Accept / Reject with reason / "one dish is not
available". Order detail → "Packed · take photo" → seal photo → Ready → enter rider's OTP → on the way →
delivered. Kitchen open/closed switch, busy mode, dish availability switch, hours and holidays. Complaints
with a 15-minute timer (refund / remake / "my side" with the packing photo attached automatically). Reviews
with reply and report. Kamai: today's orders, each order's **food value, commission, GST on commission and
net**, deductions with a "question this" link to help chat, payout status, bank/UPI change.
The wiring's "₹198 is yours" texts change to the net amount after commission.

### 9.3 Rider app (Penpot "Rider app • Delivery" + "Wiring • Rider")

Tabs: Home · Kamai · More. Deliberately small: no feed, no images beyond the map and the seal photo.
Online switch (blocked by expired documents, GPS off, battery < 15%), break (15/30 min), new-order sheet
(what it pays, both distances, 30 s), to restaurant, pickup check (seal + OTP, "seal problem" with photo),
to customer (address, note, call), hand over (OTP, "not found" with a 10-minute timer, "refused" with photo),
done. SOS on every order screen (sends location to staff, shortcuts to 112 and support). Kamai from the
ledger. Background location runs only during an active task, with Android's foreground-service notice.

### 9.4 Calls

v1 has no masked calling **(call)**: it needs a paid telephony provider. Instead the rider and customer see
each other's number only while the order is active (the API stops returning it at delivery), and both have
in-app Help. Masked calling can be added behind the same "Call" button.

### 9.5 Admin panel (web, own subdomain)

As in the Admin Panel brief, on this server (permission checks in the page and again in Go; no RLS):
invite-only accounts, levels 0–3, role permissions with limits, expiring overrides, scopes, mandatory TOTP with
recovery codes, short sessions and fresh 2FA for high-risk actions, PII masked by default with a logged
"reveal", private documents only through short-lived signed links, two-person approval, append-only audit
with before/after, exports only for Owner and Finance.

- **Exactly one Owner** (the owner's decision). Owner identity comes from the server's `OWNER_PHONES` /
  `OWNER_EMAILS` settings, not from the panel, so nobody can create a second one. Today those lists accept
  several entries; the server will refuse to start the admin panel when they name more than one person. The
  new `admin_users`, levels and TOTP replace `users.role`, `admin_scope` and the admin PIN unlock: a
  migration maps today's staff to the seeded roles, and the old checks are removed in the same release so
  two permission systems never run side by side. The Owner's own high-risk
  actions need fresh 2FA and a reason instead of a second approver; the Owner can delegate approval to one
  person for a limited time and amount.
- Nobody can act on their own account, order, payout or review.
- Build order: Team & roles → Restaurants (onboarding, inspection, documents, commission, menu review) →
  Riders → Orders & Live map → Refunds & complaints → Reviews/reels moderation, flags, strikes, appeals →
  Payouts & ledger → Settings & service switches → Audit. Seeded roles: Owner, Operations, Support agent,
  Support lead, Finance.

## 10. Reviews, reels and trust

- **Rating** (one tap, every delivered order) feeds the averages. **Review** (optional, 48 h, in-app camera
  only) is public with "Verified order". Ratings from mystery orders, refunded-as-fraud orders and linked
  accounts do not count.
- **Reels**: a customer reel can only be posted from a delivered order and is tied to that order's dish; a
  restaurant can post chef reels for its own dishes. Every reel has "Order · ₹…" which opens the dish and
  records `source_reel_id` on the order. A reel whose creator earns shows a small "Creator earns from orders"
  label.
- **Creator commission**: created `pending` when a reel-sourced order is delivered, `earned` after the
  complaint window closes without a refund, `reversed` on refund. None for the creator's own orders or
  orders from linked accounts. `forfeited`, with a strike, if the reel is found to be fake.
- **Signals** (written to `trust_flags`): shared phone/device/payout account/address between reviewer and
  restaurant staff; bursts of 5-star reviews; reviewers who only ever review one restaurant; orders placed
  and reviewed unusually fast; media reused across reviews. A flagged item is held for a human, never
  auto-deleted.
- **Consequences**: a strike ladder for restaurants, customers and riders (warning → temporary suspension →
  removal) with evidence attached and an appeal that a different staff member decides. A restaurant found
  buying reviews can be paused or suspended (the owner's rule). Restaurant health score, customer trust
  score and rider score are computed from ledger and trust tables and shown in admin.
- **Media**: photos and videos are not stored in the database. Photos go to S3-compatible object storage
  through short-lived signed upload links, with server-side type/size checks and resizing; reels go to a
  managed video service that transcodes to adaptive streams and gives a poster image. **(call)** These are the
  first paid services; the choice of vendor is made in the plan with current prices. Private documents
  (rider and restaurant papers) sit in a separate private bucket and are read only through signed links that
  are logged.

## 11. Security and privacy

- Everything in sections 7–10 is decided by the server; apps only display.
- Rate limits on login, cart, order placement, OTP entry, complaint, review and reel upload.
- Idempotency keys on every money-moving POST; webhook signatures verified; Razorpay state re-fetched.
- Role checks per endpoint family: customer, restaurant staff (own restaurant only), rider (own task only),
  admin (permission key + limit + scope). Tests try each role against the others' endpoints.
- Personal data: collect only what is needed; phone numbers and addresses are visible to a rider or restaurant
  only for an active order; document numbers are encrypted at rest; rider tracks are purged after 90 days;
  account deletion anonymises the user while keeping the financial records the law requires (DPDP).
- The admin panel is a separate origin with its own strict CSP, no third-party scripts.
- Database: statement and lock timeouts, no external call while holding a row lock, daily backups and
  point-in-time recovery on the paid Neon plan before launch.

## 12. Speed and scale

- Read paths are single indexed queries: restaurants by area (GiST), menu by restaurant, open orders by
  party (partial indexes on open rows), ledger by party. List endpoints are keyset-paginated.
- Aggregates (rating averages, reel counters) are maintained incrementally, not recounted.
- Menus, moods and banners are cached in memory per restaurant/area with a version stamp, invalidated on
  change; images are served from the storage CDN in sized variants.
- Realtime notices carry ids only (small NOTIFY payloads); clients fetch the changed row.
- Flutter: screens rebuild only what changed, images are cached and sized to the widget, reels preload one
  ahead and release the rest, startup shows cached Home first.
- Growth path, in order, each only when measurements ask for it: a paid always-on server, a second server
  instance behind the host's load balancer with a small Redis for shared rate limits and realtime fan-out,
  read replicas, monthly partitions for events/tracks, then splitting `dispatch` or `reels` into their own
  service along the module lines of section 5.

## 13. Delivery plan (order of work; the detailed plan follows approval)

0. Preconditions: Docker test setup, phase 1 security and phase 2 reliability fixes of the existing app.
1. Service switches; settings; migrations for the food tables.
2. Catalog + cart + pricing + orders + payments + refunds + ledger, with tests for every row of 7.4.
3. Dispatch (offers, OTPs, tracking) and the sweep timers.
4. Admin panel foundation (RBAC, 2FA, audit) and the Restaurants/Riders/Orders modules.
5. Flutter flavors and shared design system; customer app; partner app; rider app.
6. Ratings, reviews, complaints; then reels and creator commission; then trust signals and moderation.
7. Payout runs, reports, exports. Load test, break-it review by an independent reviewer, closed beta.

Each step ships behind the `food` switch (off in production until the closed beta) with tests first, per
`neighbordoor-change`.

## 14. Sharing and Refer & Earn (owner's decision, 2026-12-18: both are in v1)

- **Share on every dish, restaurant and reel.** The link is on NeighborDoor's own address, for example
  `https://<site>/d/<dish public id>`, `/r/<restaurant>`, `/reel/<id>`, `/i/<invite code>`. **(call)**
  - App installed: Android App Links open the app directly on that dish or restaurant (the site serves
    `/.well-known/assetlinks.json` for the app's signing certificate).
  - App not installed: the link opens a small page with the dish photo, name, price and restaurant, and one
    button, "Get the app". Chat apps show the same photo and name as a preview card.
  - "Get the app" downloads the current APK through the existing update channel (`docs/APP_UPDATES.md`), so
    the link never changes between versions. A Google Drive link was the owner's first idea; it is kept only
    as a fallback setting (`app_download_url`), because Drive links change with every upload, show a
    virus-scan warning for large files, and cannot open a dish. When the app is on Play Store the same
    button points there.
  - After a fresh install, opening the same link again lands on the dish. The page also keeps the invite
    code and shows it, and the app's first-run screen has "Have an invite code?" (pre-filled from Play's
    install referrer once the app is on Play Store).
- **Refer & Earn.** Each user has an invite code and link. The reward is **account credit**, not a coupon:
  `credits` is an append-only table (user, signed paise, reason, order, expiry) and credit is used
  automatically at checkout as a visible bill line. Defaults, all settings **(call; the owner has not fixed
  amounts)**: the friend gets ₹20 credit for their first order, the inviter gets ₹30 credit when that first
  order is **delivered** and its complaint window has passed without a refund.
  Guards: one reward per new phone number and device; none between linked accounts (section 10); a monthly
  cap per inviter; credit is reversed if the order is refunded as fraud; credit cannot be cashed out.
  The credit is NeighborDoor's cost and has its own ledger row (`platform` → `customer`), so restaurant and
  rider amounts never change because of it.

## 15. Decisions closed on 2026-12-18

1. **Coupons and the Offers screen are not in v1** (owner). No coupon engine is built.
2. **Rider extras** (owner: designer's choice, adjustable later): ₹20 when an order is cancelled after the
   rider was assigned, ₹10 for waiting more than 10 minutes at the restaurant, daily bonus built but switched
   off. All three are settings.
3. **Customer cancels after Accept with a rider already assigned** **(call)**: the delivery fee is refunded
   minus ₹20, shown before the customer confirms.
4. **Commission applies** when the restaurant is paid for a cancelled-after-Accept or not-found order **(call)**.
5. Still open, for the accountant before launch: who deposits the 5% food GST (platform or restaurant), and
   whether GST is due on the delivery fee.

## 16. Left to the builder

Endpoint names and payload shapes; index details; exact Go package layout inside `server/internal/food/`;
state-management choices inside Flutter consistent with `mobile/AGENTS.md`; the storage and video vendors
(with a cost note for the owner); push texts (short, friendly, per rule 9); the dark theme palette derived
from the design system; test names. Hi-fi screens that exist only as wiring are built from the wiring using
the design system's components.
