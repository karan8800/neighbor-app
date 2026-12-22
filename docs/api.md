# API (v1)

All endpoints are under `/v1`, take and return JSON, and answer errors as
`{"error": {"code": "...", "message": "..."}}` where `message` is safe to show to users.

**Auth:** the website uses the HttpOnly `nb_session` cookie set at login. Mobile apps send
`Authorization: Bearer <token>` (the token is returned by `/auth/verify`).
**CSRF:** every non-GET request must send `X-Requested-With: neighbor`; cross-site origins are refused.

## Android app updates (public)

These routes work before login and do not read sessions or the database.

| Method | Path | Result |
|---|---|---|
| GET | `/app-update` | `{available:false}` when disabled or no published release exists; otherwise `{available:true, release:{...}}` below. |
| GET | `/app-update/apk/{releaseID}/{assetID}` | The vetted current release APK, streamed as `application/vnd.android.package-archive` with a fixed safe filename. Only the exact path from metadata works. |

`release` contains `schema_version:1`, `package_name:"com.aitainment.neighbor"`, positive integer
`version_code`, `version_name`, positive integer `min_sdk`, lowercase 64-character `apk_sha256` and
`certificate_sha256`, `apk_size` (1–250 MiB), `notes` (up to 2,000 Unicode code points), and a same-origin
`download_path`, for example `/v1/app-update/apk/101/201`. The client compares installed version code
and SDK, then verifies APK size, SHA-256, package identity, version, and installed signing certificate
before asking Android to install. The API never returns the GitHub token or temporary asset URL.

Set `ANDROID_RELEASE_REPO=owner/repository` together with server-only
`ANDROID_RELEASE_TOKEN` with read-only Contents access. The latest published stable GitHub release
must contain uploaded assets named exactly `neighbordoor.apk` and `android-update.json`. The latter
contains the nine manifest fields above (without `download_path`); no extra or duplicate fields.
Drafts, prereleases, mismatched sizes and malformed metadata fail closed. Authentication or upstream
errors return friendly `503 update_unavailable`. A latest-release `404` returns `available:false`
only after an authenticated releases-list probe confirms Contents access; hidden/inaccessible private
repositories return `503` instead of incorrectly claiming there is no update.

Successful metadata is cached for two minutes; disabled/no-release/error results for 30 seconds.
Concurrent checks share one refresh, and failed refreshes never use stale metadata. Download URLs
for an older release return `404 update_changed` after the next refresh. Downloads restart from the
beginning on retry (no range support), have a ten-minute deadline, and allow at most four concurrent
streams per server instance (`503 update_busy` with `Retry-After:30` when full). Per-IP budgets are
20 checks initially / 30 per minute and 3 downloads initially / 2 per minute, plus the normal API limit.
No provider credentials, GitHub account, app login or paid distribution service is needed on the phone.

## Login

| Method | Path | Body | Notes |
|---|---|---|---|
| POST | `/auth/otp` | `{phone}` | 10-digit Indian mobile. 30 s between codes, 5 per hour. In DEV_MODE the response has `devCode`. With `PHONE_SIGNUP=false`, only numbers of accounts that already have a PIN (and the owner/configured admins) get a code; any other number gets 403 `phone_signup_closed` "New accounts are made with Google. Tap Continue with Google to sign up." and no code is created. `/auth/verify` checks the same rule. |
| POST | `/auth/verify` | `{phone, code}` | 5 wrong tries lock the code. Returns `{token, newUser}` and sets the cookie. |
| GET | `/auth/config` | | `{googleClientId, phone, phoneSignup, shopHome, orderDeliveryFee}`: which logins the screen offers, whether the bazaar is the home page, and the flat delivery fee in rupees. `phoneSignup: false` = phone login is only for existing accounts; the login screens then say "Phone login is for existing accounts. New here? Sign up with Google above." |
| POST | `/auth/google` | `{credential, link}` | Google ID token from the Google button. Logs in or signs up; with `link: true` (logged in) adds Google to this account (409 `google_taken`; 409 `google_linked` when the account already uses a different Google account). Every login logs out the account's other devices (they get 401 `signed_out_elsewhere`). |
| POST | `/auth/pin` | `{ticket, pin}` | Step 2 of every login. `/auth/verify` and `/auth/google` return `{step: "pin" or "set_pin", ticket, canEmail, email}`; this creates or checks the PIN and returns `{token, newUser}`. Wrong: 400 `pin_wrong`; 5 wrong: 429 `pin_locked`. |
| POST | `/auth/pin/forgot` | `{ticket}` | Emails a 6-digit code to the account. |
| POST | `/auth/pin/forgot/verify` | `{ticket, code}` | Right code → `{step: "set_pin"}`; then `/auth/pin` with the new PIN. |
| PUT | `/me/pin` | `{current, pin}` | Change the PIN while logged in. Wrong `current`: 400 `pin_wrong`; 5 wrong: 429 `pin_locked` for 15 minutes (the same lock as login). |
| POST | `/auth/logout` | | Deletes the session. |

## Me

| Method | Path | Body |
|---|---|---|
| GET | `/me` | |
| PATCH | `/me` | `{nick, area, lat, lng, upi}`; location stored rounded to ~100 m |
| PUT | `/me/nearby` | Session-only nearby area; required `{context, revision, mode}` and optional coordinates as below |
| POST | `/me/dues` | `{amount}`: "I've paid my commission"; can't exceed what is owed. Marks the oldest unpaid order fees the amount fully covers as paid (`feePaid`) |
| GET | `/feed` | Everything the person may see: nearby open posts (3 km), their own posts and deals, people, config, earnings |
| GET | `/ws` | WebSocket. Server sends `{type:"changed", post}` and `{type:"message", post, hid, msg}` |

### Saved profile and current nearby area

`me.area/lat/lng` remain the saved profile location. Private `/me` and `/feed` responses also include
`me.nearby = {context, mode, revision, area, lat, lng, source, updatedAt}`. `source` is `gps`, `manual`,
or `saved`; `updatedAt` is epoch milliseconds or null. `context` is an opaque session marker, not an
authentication credential. Never publish nearby fields in people/profile/history responses.

`PUT /me/nearby` returns the complete updated `me`. Capture `context` and `revision` **before** GPS or
reverse geocoding starts; a response from an old login or earlier manual choice must not be retried with
new credentials/revision. A mismatch returns `409 location_changed`: reload state and collect a fresh
sample. Writes also require normal authentication and CSRF protection and are rate limited.

- `{context, revision, mode:"auto"}` or `mode:"manual"` clears the session point and uses the saved area.
- `{context, revision, mode:"manual", lat, lng, area}` selects a nearby point without editing the home profile.
- `{context, revision, mode:"auto", lat, lng, area, observedAt, accuracyMeters}` accepts a GPS sample only
  when the session is already automatic. Coordinates must be finite/in range; the sample must be at most
  120 seconds old, no more than 30 seconds in the future, newer than the previous sample, and have positive
  accuracy of at most 500 metres. Rejected samples cannot enable automatic mode or override manual mode.

Accepted changes increment the revision. Session points are rounded to three decimal places (about
100 metres). Automatic points expire after 30 minutes, falling back to the saved profile; manual points
persist for the login. New logins start in automatic mode with the saved fallback. Migration
`0015_session_nearby_location.sql` stores this state on sessions; it does not replace `users.loc`.

Nearby feed queries, new-post defaults, food/marketplace eligibility, ride start points and nearby
realtime fanout use the same effective point. Existing posts, orders, confirmed drop addresses and ride
bookings retain their snapshots. Food-order idempotent replay precedes new-location validation.
Changing an existing saved profile location also switches that login to manual saved-area mode; editing
only nick/UPI preserves the nearby mode. Initial profile setup leaves automatic mode available.

Web and Flutter watch location only while visible/foreground and permission is already granted.
Permission requests require an explicit user action. They coalesce updates, reject poor/stale samples,
refresh after meaningful movement and stop on pause/logout. Denied permission, disabled GPS or network
failure must be displayed honestly; do not imply that a local GPS fix has reached the server before its
acknowledgement. There is no background location service or new paid-provider requirement.

## Place search and map coordinates

These endpoints require login. Existing Photon-compatible provider configuration remains in `GEO_URL`; no paid provider is required by the automated tests.

| Method | Path | Response / behavior |
|---|---|---|
| GET | `/geo/search?q=...&lat=...&lng=...` | `{items: [{n, t, lat, lng, ...}]}`. Optional coordinates bias the search. Query length is 2–80 Unicode characters after trimming; outside that range returns an empty list. At most eight valid India point results; distinct same-name locations retain their different coordinates. |
| GET | `/geo/reverse?lat=...&lng=...` | `{n, t, label?, full?, city?, lat, lng}`. Coordinates are required and must be finite/in range. Returned coordinates match the requested pin rounded to five decimals, including on cache hits. An unmapped point may return empty name/address fields; clients must not retain a previous pin's label. |

Search/reverse upstream failures or malformed/oversized provider JSON return **`502 geo_down`** with a friendly message. They are not cached as empty results. Valid empty search results cache for 30 seconds; non-empty search results for six hours. Reverse name results cache for 24 hours while each response preserves the caller's pin coordinates; empty reverse results do not cache. Cache keys include the provider URL, upstream requests time out after six seconds, and uncached calls remain rate-limited per user.

**Google Maps (when `GOOGLE_MAPS_KEY` is set on the server).** The key stays on the server; browsers and the APK never see it.

| Method | Path | Response / behavior |
|---|---|---|
| GET | `/geo/search?q=...&lat=...&lng=...&v=2&session=...` | With `v=2` (web, app 1.9.0+): Google Places Autocomplete (New), India only, biased 30 km around the point. `{items: [{id, n, t, d?, src: "google"}], source: "google"}`: **no coordinates**; `id` is a Google place id, `d` the distance in km. `session` (8–64 of `A-Za-z0-9-`) groups one search; send the same value to `/geo/place`. Without `v=2` (older apps), or when Google fails, returns nothing or is over budget, the answer is the OpenStreetMap list above. |
| GET | `/geo/place?id=...&session=...` | Coordinates and address of the picked suggestion (Place Details Essentials, which also closes the free autocomplete session): `{n, t, label, full, city, lat, lng}`. Clients keep the name the person saw. 404 for an unknown id or when Google is off; `503 geo_busy` "Place search is busy right now. Choose the spot on the map instead." past the daily budget. |
| GET | `/geo/reverse` | Uses Google Geocoding first (same response shape, **not cached**, per Google's terms), then OpenStreetMap on any failure or past the budget. |

Budget: `GOOGLE_MAPS_DAILY_CAP` (default 2000) billable lookups (`/geo/place` + Google reverse) per India day per server, and 5× that for suggestions; past it, OpenStreetMap is used until midnight IST. India free tier (Nov 2026): Place Details Essentials and Geocoding 70,000 a month each; autocomplete in a session that ends with a Place Details call is free. Lists that show Google suggestions display "Google Maps" attribution.

**Ola Maps (when `OLA_MAPS_KEY` is set; tried before Google).** Provider order for `v=2` search and for reverse: **Ola → Google → OpenStreetMap**; each step is skipped when its key is unset, it errors, returns nothing, or its daily budget is used up. Ola calls (`OLA_MAPS_URL`, default `https://api.olamaps.io`) are `/places/v1/autocomplete`, `/places/v1/details` and `/places/v1/reverse-geocode` with `api_key` (server-side only) and an `X-Request-Id`; answers are not cached.

- Ola search items carry `src: "ola"` and, when Ola sends a point, `lat`/`lng` directly (no lookup needed); otherwise an `id` such as `ola-platform:…`. Response `source: "ola"`.
- `GET /geo/place?src=ola&id=...` resolves an Ola id (`src` defaults to `google`). Ids allow `A-Za-z0-9_:.-` (10–300) and never `..`; anything else is 404.
- Reverse answers that have only a formatted address are read as area, city and state (country and PIN code dropped).
- Budget: `OLA_MAPS_DAILY_CAP` (default 3000) per India day per server, counted separately for suggestions and for lookups (`/geo/place` + reverse). Ola bills autocomplete per request; its free tier (Nov 2026) is 100,000 requests a month per API (Autocomplete, Place Details, Reverse Geocoding), so 3000 a day stays under it. Lists show "Ola Maps" attribution for Ola suggestions.

Clients invalidate old search and reverse-lookup responses immediately after query/pin changes or closing the picker. The selected coordinates remain authoritative; a late label or GPS result must not move a newer selection. Map tile loading and the place-search provider are separate integrations; changing `GEO_URL` does not configure a tile provider.

## Posts

| Method | Path | Body | Who |
|---|---|---|---|
| POST | `/posts` | `{kind, title, details, price, ...}`: bike `{lat,lng,area,toName,toLat,toLng,when}`, food `{plates,until,drop}`, rent `{dur}`, sell `{cond}` | anyone (5 open per section, 1 per 8 s) |
| POST | `/posts/{id}/actions` | `{action: close\|done\|reopen\|choose\|rate\|drop, helper, stars, drop}` | poster only |
| PUT | `/posts/{id}/offer` | food `{price, eta, note}`; bike/rent `{note}` | anyone but the poster |
| DELETE | `/posts/{id}/offer` | | the offerer |
| POST | `/posts/{id}/track` | `{stage, note, eta, photo}` | the chosen cook; stages only move forward |
| POST | `/posts/{id}/pay` | payer `{role:"payer", method, ref}`; receiver `{role:"payee", state: confirmed\|notreceived}` | the two people in the deal; fee is set by the server |
| GET | `/posts/{id}/messages?with=` | | poster (with = helper id) or that helper |
| POST | `/posts/{id}/messages` | `{with, body}` | same |
| POST | `/uploads` | raw image body (JPG/PNG/WebP, max 6 MB) | logged in |
| GET | `/uploads/{id}` | Optional ordinary signed `k` link | uploader, eligible order/chat/marketplace participant or authenticated public-file viewer; unrelated private reads require an unlocked Owner and are audited |
| POST | `/uploads/{id}/link` | Empty | Ordinary file access only; returns a 10-minute link for an external viewer. Does not transfer privileged Owner access. |

Private file responses use `Cache-Control: private, no-store`; public listing photos retain immutable caching. MIME, PDF download disposition and audio byte-range support remain unchanged. Old signed links also use ordinary file permissions on each redemption.

## Sharing

| Method | Path | Body | Who |
|---|---|---|---|
| POST | `/share` | `{post}` or `{trip}` → `{url, title, text}`; `url` is relative (`/s/{id}`, or `/s/{id}?k=…` for requests and trips) | market items (`sell`) and home-food listings (`dish`): any signed-in user; open requests (`food`, `rent`, `bike`) and trips: the owner only (403 `owner_only`; someone else's trip is 404). Not shareable: dish orders and segmented ride legs. Closed/expired → 409 `closed`. 20 per 30 s per user. |

Public routes outside `/v1` (no login, `X-Robots-Tag: noindex`, rate-limited per IP):

- `GET /s/{id}` — server-rendered preview page with Open Graph tags (chat apps show it as a card). Shows the label, title, price, coarse area, the poster's **first name**, facts and details; never a phone number, full name, exact location or delivery details. Requests and trips need the owner's HMAC key `k`; without it the page is a 404. A closed item keeps a "no longer available" page; hidden items are 404. Buttons: **Open in NeighborDoor** (`/#p={id}`) and **Get the Android app** (`/download`).
- `GET /s/{id}/image` — the first public photo of a live `sell`/`dish` listing (the card image); 404 otherwise.
- `GET /download` — 302 to the latest published APK (`/v1/app-update/apk/...`), or to `/` when none is published.

## Customer support (Help → Chat with support)

A customer has at most one active ticket (`open` or `waiting`). Ticket ids look like `T-100001`.

| Method | Path | Body | Result |
|---|---|---|---|
| GET | `/support` | — | `{ticket, messages}` for the customer's latest ticket (`ticket` is `null` before the first message). `ticket = {id, topic, status: open\|waiting\|resolved, post, callRequested, createdAt, updatedAt}`. `messages[] = {id, fromAgent, body, at, name?}`; agent messages carry `name` = "Asha · NeighborDoor Care" (agent first name only). Internal agent notes are never returned. |
| POST | `/support/messages` | `{body (1–1000), topic?, post?}` | Same shape as GET. Continues the active ticket; else reopens a ticket resolved in the last 7 days; else starts a new one with `topic` ∈ `payment, order, ride, account, safety, other` (default `other`) and an optional `post` the customer owns or helped (400 otherwise). A `waiting` ticket goes back to `open`. 8 burst / 10 per min. |
| POST | `/support/call` | — | Same shape as GET. Asks for a phone call back on the active ticket (`callRequested: true`; idempotent). 409 `no_ticket` "Send us a message first, so we know what it's about."; 409 `no_phone` for accounts without a verified phone. 3 burst, then 1 per 5 min. |

Realtime: every support change sends `{type: "support"}` over `/v1/ws` to the customer, who refetches `GET /support`.
Push (`kind: deal`): agent reply "💬 NeighborDoor Care replied" and "✅ Ticket T-… resolved", data `{type: "support", ticket}`.

## Food desk (`/ops` page, staff)

The page `/ops` is served by the website with its own Content-Security-Policy (`default-src 'none'`; inline script and style of the page; `connect-src 'self'`).
It has no API of its own: it calls `/admin/access`, `/admin/pin/*`, `/admin/fresh`, `/admin/food/overview`, `/admin/food/orders…`, `/admin/food/refunds…`,
`/admin/food/riders`, `/admin/food/kitchens/health`, `/admin/approvals…` and `/admin/staff/invites…`, all described below, and shows a tab only when the
signed-in staff member has its permission. The server checks every call again.

## Customer care desk (`/crm` page, staff)

The page `/crm` is served by the website. Its API needs a signed-in staff account with the `support_desk` permission
(Owner, Operations, Support) and a recent admin PIN unlock. Owner and Operations also have `support_senior` (`POST /admin/pin/unlock`, the same as the admin panel;
`423 admin_locked` otherwise). Finance and customers get 403.

| Method | Path | Body | Result |
|---|---|---|---|
| GET | `/crm/me` | — | `{id, nick, role, permissions}` |
| GET | `/crm/tickets?view=&q=` | `view`: `open` (default; escalated first, then urgent, high, pending calls, longest waiting), `escalated` (escalated and not resolved, same order), `waiting`, `resolved`, `mine`, `calls`, `all`. `q`: ticket id (`T-100001` or `100001`), customer name or public id — never phone/email. | `{view, items[], counts:{open, escalated, waiting, calls, mine}}`; max 100 items. Item = agent ticket + `customer{id,nick,area}` + `last` (latest message, 140 chars). |
| GET | `/crm/tickets/{T-…}` | — | `{ticket, messages, events, customer, orders, money, otherTickets}`. Agent ticket adds `priority` (`normal|high|urgent`), `escalated`, `escalatedAt`, `escalatedBy` (name), `assignee{id,nick}|null, |null, callRequestedAt, callDoneAt, lastCustomerAt, lastAgentAt, resolvedAt`. Messages add `internal`, `by{id,nick}`. `customer = {id, nick, area, phone (masked), hasPhone, paused, google, joinedAt}`. `orders` = last 20 posts as owner/helper `{id, kind, title, status, price, role, with (first name), pay{method,state,amount}, at}`. `money` = last 20 `payment_ledger` rows `{entry, post, method, state, amount, fee, at}`. `events` = ticket history `{from, to, call, assignee, priority, escalated (true/false/null), by, at}`. Opening a ticket is audited as `crm.ticket.view` with the client IP, at most once per agent and ticket every 30 minutes. |
| POST | `/crm/tickets/{T-…}/messages` | `{body (1–1000), internal}` | Full ticket view. A reply (`internal: false`) sets `waiting`, assigns the ticket to the agent if unassigned and pushes the customer; 409 `resolved` on a resolved ticket. A note (`internal: true`) is staff-only. Audited as `crm.reply` / `crm.note` (without the text). |
| POST | `/crm/tickets/{T-…}` | `{action, to?}` | Full ticket view. `assign_me`, `assign` (`to` = a staff public id with `support_desk`), `unassign`, `resolve` (also closes a pending call; pushes the customer), `reopen` (409 `other_open` if the customer already has an active ticket; 409 `newer_ticket` unless it is the customer's latest ticket, because Help always shows the latest one), `call_done` (409 `no_call`), `set_priority` (`priority`: normal, high, urgent), `escalate` (`reason` 3–300 characters, kept as a staff-only note; normal priority becomes high; 409 `escalated`/`resolved`), `de_escalate` (seniors only, 403 `senior_only`; 409 `not_escalated`). Only a senior can `resolve` an escalated ticket (403 `senior_only`). Audited as `crm.<action>` with the client IP. |
| POST | `/crm/tickets/{T-…}/phone` | — | `{phone}`: the customer's full number, **only while a call is pending** (403 `call_not_requested` otherwise). Audited as `crm.phone.view`. |

Agent writes: 30 burst / 60 per min per agent. Every support change sends `{type: "support"}` over `/v1/ws` to the customer and to every staff member with `support_desk`; the desk refreshes on it. Safety tickets start with `priority: urgent`. The owner's `GET /admin/audit` now lists `crm.*` rows too, and every audit row carries `ip`. Ticket messages and `support_ticket_events` are append-only.

## Accounts and sides (account switching)

One login has a **customer side** and, once registered, **business sides**: a shop now; a kitchen (food seller) and a
captain (rider) later. Each session is on one side (`sessions.mode`, default `customer`); `GET /me` returns `mode`.
The clients show only that side's interface, and the server refuses the other side's actions:

- Customer-side only (403 `switch_to_customer` "Switch to your customer account to do this."): creating posts and
  everything on them (`/posts/{id}/actions`, offer, track, pay, fee, order, cancel-order, repost, respond, cancel-ride,
  `pay/online`), rides and trips, `/share`, and the bazaar (`/bazaar`, `/bazaar/search`, `/shops/{id}`, `/products/{id}`).
- Shop-side only (403 `switch_to_shop` "Switch to your shop account to do this."): `/me/shop/products` (list, add,
  edit, stock, remove).
- Both sides: `/me` and profile, `/me/shop` (GET, and PUT to open or edit), `/me/accounts`, `/me/mode`, chats
  (`/posts/{id}/messages`), support, uploads, push, geo, `/ws`, `/feed`, history.

| Method | Path | Body | Result |
|---|---|---|---|
| GET | `/me/accounts` | — | `{mode, accounts:[{mode:"customer", name, ready}, {mode:"shop", name, id, ready, status, logo}, {mode:"captain", name:"Captain CPT-1001", id:"CPT-1001", ready, status, online}], start:[{mode, available, soon?, pending?}]}`; `start` lists what the "Start a business" screen can offer (`shop` until one exists; `captain` until applied, `pending: true` while the application waits; `kitchen` is `soon`). The captain row appears once approved (`ready: true`) or suspended (`ready: false`). |
| PUT | `/me/mode` | `{mode}` | Moves this session to `customer`, `shop` or `captain` and returns `/me`. 409 `not_registered` "Open your shop first." / "Apply as a captain first." / "Your application is still being checked." (or "This is coming soon." for `kitchen`); 409 `suspended` for a suspended captain; 400 for anything else. Only this session changes; other devices stay on their side. 10 burst / 20 per min. |

## Captains (delivery partners, PR 1: onboarding and the captain side)

Design: `docs/designs/delivery-captains.md`. A captain is a user with an approved application; approved captains get a
number shown as `CPT-1001`. The captain side (`sessions.mode = captain`) answers 403 `switch_to_captain` "Switch to
your captain account to do this." from any other side. A captain's location is stored only while online, for job
offers near a shop (PR 2); it is never shown to other users and never prices anything. Captain json:
`{id (user public id), nick, area, number ("" until approved), status pending|approved|suspended, vehicle
bike|scooter|cycle|walk, note, online, strikes, appliedAt, approvedAt, lastSeen}`.

| Method | Path | Body | Result |
|---|---|---|---|
| POST | `/me/captain/apply` | `{vehicle, note?}` | Customer side. Creates a `pending` application → captain json. 400 for an unknown vehicle; 409 `already_applied`; 409 `suspended` "Your captain account is suspended. Message Support if you think that's wrong."; 403 `paused`. 3 per 3 min. |
| GET | `/me/captain` | — | Captain side. Captain json + `today:{drops, earned}` (0 until PR 2); a suspended captain still gets their profile (`status: suspended`) so the screen can show the pause banner. 409 `not_registered` while pending. |
| PUT | `/me/captain/online` | `{online, lat, lng}` | Captain side. Go online (location required: 400 "We need your location to offer deliveries near you.") or offline (location forgotten). Returns captain json; writes a `captain_events` row on each change. 409 `suspended`. 6 burst / 12 per min shared with `/loc`. |
| PUT | `/me/captain/loc` | `{lat, lng}` | Captain side. Refreshes the location while online (clients ping every 60 s in the foreground). |
| GET | `/admin/captains?view=` | — | `view`: `pending` (default), `approved` (online first), `suspended`, `all`. `{view, items:[captain json], counts:{pending, approved, online}}`. Permission `view_users`. |
| POST | `/admin/captains/{id}` | `{action, reason}` | `{id}` = the user's public id. `approve` (pending → approved, assigns the next `CPT-` number), `suspend` (approved → suspended, forced offline), `reinstate` (suspended → approved, strikes reset). Reason 3–300 chars; audited as `admin.captain.<action>` in the same transaction; the captain gets a push. 409 `wrong_step` otherwise. Permission `manage_users`. |

## Bazaar: shops and products (phase 1, no buying yet)

Any signed-in user can open **one shop** and list products. Customers see live shops (status `active`, owner not paused)
within **3 km** of their point (`?lat&lng` when sent, else their current nearby area); when nothing is that close the
answer widens to **5 km** with `wider: true`. `GET /auth/config` has `shopHome`: when `true` (env `SHOP_HOME=true`) the
clients show the bazaar as the home page; sellers can list before that. Categories (shops and products):
`grocery, fruits-veg, dairy-bakery, snacks-drinks, meat-fish, pharmacy, personal-care, home-kitchen, electronics, mobiles, fashion, stationery, pet, restaurant, other`.

| Method | Path | Body | Result |
|---|---|---|---|
| GET | `/me/shop` | — | `{shop}` (null before opening). Shop: `{id, name, about, category, type, number, code, area, address, hours, logo, isOpen, status, verification, createdAt, lat, lng, products, live}`. `type` is the shop-type code (G, F, V, D, B, SW, M, C, BT, AP, FW, H, HK, EL, MB, ST, GT, PT, R, O; list in `shop_types.go`), `number` is unique and given on the first save (from 1001, never changes), `code` = `type-number` (e.g. `C-1001`). `verification` is `unverified` for now. |
| PUT | `/me/shop` | `{name (2–60), about (≤300), type, address (1–200), area?, hours? (≤60), logo? (own upload id), lat, lng, isOpen?}` | Opens or edits the account's shop; same shape as GET. `type` sets the category too; unknown → 400 "Pick what kind of shop this is." Apps from before shop codes send `category` instead: a new shop gets the matching type, an existing shop keeps its type. Editing never changes the number. A shop in a NeighborDoor store can't change its type (409 `store_type`) or move more than 1 km from the store's centre (409 `store_far`); NeighborDoor removes it from the store first. Paused accounts 403. 10 burst / 10 per min. |
| GET | `/me/shop/products` | — | `{items}` own products (not removed), newest first. Seller item = product card + `details, switch (seller on/off), status, stock, catalog (true for a NeighborDoor catalogue product), shopPrice (the shop's share; catalogue products only, never sent to customers)`. |
| POST | `/me/shop/products` | `{name (2–80), brand? (≤40), details? (≤600), category, unit? (≤24), price (₹1–5,00,000), mrp? (≥ price), stock? (0–1,00,000 or null = not tracked), inStock?, photos (1–6 own upload ids)}` | Seller item. 409 `no_shop` before opening a shop; 409 `too_many` past 2,000 products. 30 burst / 30 per min. |
| PUT | `/me/shop/products/{id}` | same as POST | Replaces the product. Someone else's product is 404. A catalogue product is 409 `catalog_item` (only its stock switch is the seller's); DELETE too. |
| POST | `/me/shop/products/{id}/stock` | `{inStock, stock?}` | Quick in/out-of-stock switch. |
| DELETE | `/me/shop/products/{id}` | — | Removes it from the shop (`status = removed`; never hard-deleted). |
| GET | `/bazaar?lat&lng` | — | `{radiusKm, wider, area, categories:[{id, count}], shops:[shop card + products], fresh:[product cards, newest 20]}`. Shops with no in-stock product are left out. 409 `no_location` without a point. 60 burst / 120 per min. |
| GET | `/bazaar/search?q&cat&sort&page&lat&lng` | — | `{items:[product cards], shops:[shop cards whose name matches], more, page, radiusKm, wider}`. A shop code (`C-1001`, `c1001`, `C 1001`) finds that shop first and is not searched as a product (5 km only when no shop within 3 km has it); a bare number (`1001`) puts the shop with that number first and still searches products. 40 per page, pages 0–50. After a page-0 answer with `wider: true`, send `wide=1` with later pages so they use 5 km too. `sort`: `relevance` (default), `price_low`, `price_high`, `nearest`, `new`. In-stock and open shops first. `q` ≤ 80 characters, 30 burst / 120 per min. |
| GET | `/shops/{id}` | — | `{shop (+ distanceM), products, mine}`; a hidden/closed shop or a paused owner is 404 (except to the owner). |
| GET | `/products/{id}` | — | Product card + `details, mine` and `shop`. |

Product card: `{id, name, brand, category, unit, price, mrp (only when above price), inStock, photo, photos, updatedAt, shop}`.
Shop card: `{id, name, category, code, area, logo, isOpen, verified, distanceM}`. Photos are public uploads (`/v1/uploads/{id}`).
No phone numbers or exact addresses of customers appear anywhere in the bazaar.

**Search:** each query word must match as a prefix of the name, brand, category or details (`aash` → Aashirvaad), or
the name matches by trigram similarity (typos), or a Hinglish-normalised key matches (`aata`/`atta`, `doodh`/`dudh`,
`paneer`/`panir`, `phone`/`fone`: long vowels shortened, ph→f, w→v, doubled letters once). Only letters and digits
reach the query. Indexes: GIN full text, GIN trigram on name and the key, GiST on shop locations.

## Search (one engine for Home, Food, Rent and Market)

Every query is cleaned to letters and digits, normalised to a spelling-forgiving Hinglish form (`aata`/`atta`/`ata`,
`doodh`/`dudh`, `charjer`/`charger`), and expanded with **synonyms** from a Hindi↔English vocabulary
(`server/internal/app/synonyms.go`: `doodh` ↔ `milk`, `pyaaz` ↔ `onion`, `nal wala` ↔ `plumber`, …). A match is a
word-prefix hit on the name/title/details (full text), a close spelling of the title/name (trigram), or a hit on the
normalised key. Nearest first within 3 km, widened to 5 km when 3 km has nothing. Every search is logged
(`search_log`: scope, query, result count, the searcher's own coarse area name (never a point the client sends), user) for suggestions and the owner's report; the log never
stores coordinates, and a person's as-you-type prefixes of the last 15 seconds ("cha", "char") are replaced by the
query they ended with, so the report counts what people meant, not keystrokes. Bike has no search.

| Method | Path | Result |
|---|---|---|
| GET | `/bazaar/search?q=…` | As before (products in live shops), now with synonyms; when nothing matches on page 0 the answer adds `didYouMean` (a close product name or vocabulary word, or `""`). |
| GET | `/search?scope=food\|rent\|market&q=&page=&wide=1&lat&lng` | `{posts, people, order, more, page, radiusKm, wider, didYouMean?}`. `posts`/`people` have the same shape as `/feed` (so the existing cards render them); `posts` arrive best match first and `order` repeats that ranking as public post ids (`p…`). Scope `food` searches open food requests and ready home-food dishes, `rent` rent requests, `market` marketplace items/services. The viewer's own posts, paused owners, expired, hidden and segmented rides are excluded. 30 per page, pages 0–50; `wide=1` keeps 5 km on later pages. 409 `no_location` without a point; 400 for other scopes. 30 burst / 120 per min. |
| GET | `/search/suggest?scope=bazaar\|food\|rent\|market&q=` | `{items:[{text, kind}]}` (≤10). With `q`: names/titles near the customer that match (`kind` `product`, `shop` or `post`) plus synonym words (`word`). Without `q`: the person's own recent searches (`recent`, ≤5) then the popular searches of the last 30 days in the person's own area (`popular`): only what at least 3 different people there searched and found, so one person's searches never reach anyone else's list. 60 burst / 240 per min. |
| GET | `/admin/search-report?days=7` | Owner/Operations/Support (`view_orders`, admin unlocked). `{days, total, zeroResults, missing:[{query, scope, area, count}], top:[…]}`: what people searched and did not find (the "what to add next" list) and the top searches, grouped by normalised query and area. |

## Bazaar orders (buying from a shop)

One order = one shop. The cart lives on the client; the server re-prices and re-checks everything when the order is
placed. Order ids look like `ND-100001`. Statuses: `placed → accepted → ready → out → delivered` (delivery) or
`placed → accepted → ready → delivered` (pickup); `cancelled` (by the customer) or `rejected` (by the seller) end it.
Realtime: every change sends `{type: "order", post: "ND-…"}` over `/v1/ws` to the customer and the shop owner.
Push: the seller gets "🛒 New order ND-… · ₹…" (`data {type:"order", order, side:"shop"}`); the customer gets
accepted / packed / on the way / delivered / rejected / payment received (`side:"customer"`).

**Cart body** (quote and place): `{shop, items:[{product, qty 1–50}] (max 30 lines), fulfilment: delivery|pickup,
payment: cash|upi, address (delivery: 5–200 chars), landmark? (≤80), lat, lng (delivery), note? (≤200)}`.

Customer side (403 `switch_to_customer` on the shop side):

| Method | Path | Body | Result |
|---|---|---|---|
| POST | `/orders/quote` | cart body | `{shop:{id, name, isOpen, live}, items:[product card + qty, available, lineTotal, problem?], subtotal, deliveryFee, appFee, total, ok}`. `problem`: `out_of_stock`, `only_N_left`, `removed`. `ok` is false when any line can't be bought or the shop is closed. 30 burst / 60 per min. |
| POST | `/orders` | cart body | The order (customer view). Inside one transaction with the product rows locked: shop live and open, not the customer's own shop (409 `own_shop`), every line available (409 `cart_changed`), the server subtotal equal to `expectSubtotal` when the app sends it (the subtotal of the quote the customer saw; otherwise 409 `cart_changed` "Prices changed since you opened your cart…"; apps from before 1.15.0 leave it out), delivery point within 5 km of the shop (409 `too_far`), stock reserved. 409 `shop_closed` when the seller switched the shop off. 10 burst / 10 per min. |
| GET | `/orders` | — | `{items}`: the customer's orders, newest first (100). |
| GET | `/orders/{ND-…}` | — | Customer view. 404 for anyone else's order. |
| POST | `/orders/{ND-…}/cancel` | `{reason?}` | Allowed while `placed`, or within 2 minutes of `accepted` (`canCancel`); 409 `too_late` after that, 409 `closed` when finished. Stock is restored; the seller is notified. |

Customer view = order + `shop{id, name, code, logo, area, address}`, `address`, `landmark`, `otp` (4 digits, delivery orders
while open: "Share this code when your order arrives"), `payTo` (the shop's UPI id, for unpaid UPI orders), `canCancel`.

Shop side (403 `switch_to_shop` elsewhere):

| Method | Path | Body | Result |
|---|---|---|---|
| GET | `/me/shop/orders?view=` | `view`: `new` (default, `placed`), `preparing` (`accepted`), `ready` (`ready`+`out`), `done` (closed), `all` | `{view, items:[seller view], counts:{new, preparing, ready, pending, done}, today:{orders, sales, pending}}` (India day; `done` = finished today; sales exclude cancelled/rejected). 409 `no_shop` without a shop. |
| GET | `/me/shop/orders/{ND-…}` | — | Seller view. 404 for another shop's order. |
| POST | `/me/shop/orders/{ND-…}` | `{action, reason?, otp?}` | `accept`, `ready`, `out` (delivery only), `delivered` (delivery orders need the customer's `otp`: 409 `otp_wrong`; 5 tries per order, right or wrong, then one every 5 minutes: 429 `otp_locked`), `reject` (`reason` 3–200 chars; stock restored), `paid` (cash/UPI received). Only the actions in the order's `actions` list are allowed; a finished order answers 409 `closed` "This order is already finished." (except `paid`), anything else 409 `wrong_step`. 30 burst / 60 per min. |

Seller view = order + `customer{name (first name only), area}`, `address`, `landmark`, `dropLat`, `dropLng`, `distanceM`
(delivery), and `actions` (the buttons to show now). Never the customer's phone or OTP.

Order shape (both views): `{id, status, fulfilment, open, subtotal, deliveryFee, appFee, total, payment{method, state,
paidAt}, items:[{product, name, unit, photo, price, qty, lineTotal}], note, cancelReason, cancelledBy, createdAt,
acceptedAt, readyAt, outAt, deliveredAt, closedAt, shop{…}}`. Item prices are snapshots taken when the order was placed.
Delivery fee: `ORDER_DELIVERY_FEE` (default ₹20) for delivery, ₹0 for pickup; surge/distance pricing plugs in there later.
Tables: `orders`, `order_items` (append-only), `order_events` (append-only history by trigger).

## Ready-food orders

`POST /posts/{id}/order` accepts `{items: [{i, qty}], mode: "pickup"|"delivery", drop, note, requestId}`.
The server computes the total, reserves stock and returns `{ok: true, id, total}`.

New clients send a random `requestId` of 16–128 characters (`A–Z`, `a–z`, `0–9`, `_`, `-`).
Persist the exact request before sending. Retry the same buyer/listing/requestId and body after a
timeout or lost response: it returns the original order and total, without taking more stock.
This also works after the listing sells out or closes. Changing the body with that key returns
409 `request_conflict`. A separate intended purchase needs a new key. The key remains optional
for older clients, whose requests do not have this retry guarantee.

## NeighborDoor stores: store home, store orders, bags, captain jobs and the ledger (Phase 2)

Design: `docs/designs/store-orders.md` (migration `0028_store_orders`). A store (`SP1`, made by staff in
Admin → Stores) groups nearby shops; customers see one catalogue at one price and never see the shops. The store
home shows only when `SHOP_HOME=true` and an active store's range covers the customer's point; otherwise these
endpoints answer with no store and the bazaar home stays as before. Refs are `ND-…` (the same number sequence as
bazaar orders); a bag is `ND-100234 · G-1001`; a job id is `j_…`.

**Customer side**

| Method | Path | Body | Notes |
|---|---|---|---|
| GET | `/store?lat=&lng=&q=&cat=&offset=&limit=` | — | `{store:{code, name, area, serveKm}|null, items:[{id (c_…), name, brand, unit, category, photo, details, price, mrp, maxQty}], categories:[{id, count}], total, offset, limit (1–60, default 40), deliveryFee}`. Only items that an open shop of the store has in stock. `q` (≤80) matches names, brands and word starts with typo tolerance ("aata" finds Atta). 409 `no_location` without a point. |
| POST | `/store/quote` | `{items:[{item, qty}], lat, lng}` | Live prices: `{store, items:[{item, name, unit, photo, price, qty, lineTotal, available, problem?}], subtotal, deliveryFee, total, ok}`. `problem`: `removed`, `out_of_stock`, `only_N_left`. 409 `too_far` "NeighborDoor doesn't deliver to this spot yet." 30 burst / 60 per min. |
| POST | `/store/orders` | `{items:[{item, qty 1–50}] (≤30 lines), payment: cash\|upi, address (5–200), landmark?, note?, lat, lng, expectSubtotal?}` | Places the order in one transaction: each line goes to an open shop of the store that has it (fewest shops), stock is reserved, one bag per shop, every shop gets a push. Returns the order json, including the 4-digit delivery `otp`. 409 `cart_changed` (an item is gone, or `expectSubtotal` differs from the server price), 409 `too_far`. Prices always come from the server. 10 burst / 10 per min. |
| GET | `/store/orders` | — | `{items:[order]}`, newest first. |
| GET | `/store/orders/{ND-…}` | — | Order json: `{id, kind:"store", status: placed\|packing\|ready\|picked\|delivered\|cancelled, open, store{code, name}, items:[{item, name, unit, photo, price, qty, lineTotal, unavailable? (no shop could supply it; not charged)}], subtotal, deliveryFee, total, payment{method, state, paidAt}, address, landmark, note, otp, rider{number, name}\|null, canCancel, cancelReason, cancelledBy, createdAt, readyAt, pickedAt, deliveredAt, closedAt}`. Another customer's order is 404. |
| POST | `/store/orders/{ND-…}/cancel` | `{reason?}` | Only while no bag is packed; 409 `too_late` after that. Stock goes back; the shops are told. |

**Shop side** (`sessions.mode = shop`)

| Method | Path | Body | Notes |
|---|---|---|---|
| GET | `/me/shop/bags` | — | `{items:[bag], toPack}`. Bags to pack first (oldest first), then packed bags waiting for a captain, then the last finished ones; at most 60. `toPack` counts every bag still to pack. Bag: `{order, code, status: placed\|packed\|picked\|rejected\|cancelled, items:[{name, unit, photo, qty, share}], share, pickupCode (until picked), rejectReason, actions, rider, createdAt, packedAt, pickedAt, closedAt}`. No customer details and no other shops. |
| POST | `/me/shop/bags/{ND-…}` | `{action: packed\|cant_supply, reason?}` | `cant_supply` (reason 3–200) moves the lines to another shop of the store that has them; lines nobody has are dropped and not charged; if nothing is left the order is cancelled. When every bag is packed the order is `ready` and a job is offered to captains. 409 `wrong_step` "This bag is already done." 30 burst / 60 per min. A bag nobody packs within 20 minutes of its last item is treated as can't-supply by the sweep (reason "Not packed in time"; the shop's stock switches are left alone and the shop gets a push). |
| GET | `/me/shop/ledger` | — | `{balance, items:[{kind, amount, order, note, at}]}`. `+` NeighborDoor owes the shop, `−` the shop owes NeighborDoor. |

**Captain side** (`sessions.mode = captain`, approved)

| Method | Path | Body | Notes |
|---|---|---|---|
| GET | `/me/captain/jobs` | — | `{active: job\|null, offers:[job]}`. Offers (while online and without an active job): jobs offered within 3 km of the captain, oldest first, at most 20, never the captain's own order. Job: `{id, status: offered\|assigned\|picked\|delivered, order, pay, payment, collect? (cash to collect), store{code, name, area, lat, lng}, dropKm, bagCount, offeredAt}`; the active job adds `bags:[{code, shopCode, shop, address, lat, lng, status, items}]`, `drop{name, address, landmark, note, lat, lng}` only after every bag is picked, and `lockedUntil` after too many wrong codes. |
| POST | `/me/captain/jobs/{j_…}` | `{action: accept}` · `{action: pickup, shop, code}` · `{action: deliver, otp}` | `accept`: first captain wins (409 `taken`), 409 `busy` with an active job (two accepts by one captain run one after the other), 403 `paused` for a paused account (offers are hidden too), 409 `offline`, 409 `own_order`, 409 `too_far`. `pickup` with the shop's 4-digit code (404 `no_bag`, 409 `wrong_step`); when every bag is picked the customer is pushed. `deliver` with the customer's OTP writes the ledger rows in the same transaction. Wrong codes/OTPs: 5 tries, then a 10-minute lock. 20 burst / 60 per min. |
| GET | `/me/captain/ledger` | — | `{balance, items}`: earnings (`rider_fee`) minus cash held (`cash_collected`). |
| PUT | `/me/captain/online` | `{online:false}` | Now refused with 409 `has_job` "Finish delivery ND-… before you go offline." while a job is active. |

The sweep re-offers a job nobody took every 5 minutes, up to 12 offers (about an hour); after that it waits in the list without pushes. Suspending a captain gives an assigned (not yet picked)
job back to the others; with a picked job the suspend is refused with 409 `has_job`.

**Admin**

| Method | Path | Notes |
|---|---|---|
| GET | `/admin/store-orders?open=1` | `view_orders` or `view_finance`. Newest first, each with its bags and job. The money split (`shopsShare, margin, riderFee`) is included only for `view_finance`. |
| POST | `/admin/store-orders/{ND-…}` | `{action: cancel\|paid, reason}`. `cancel` (`manage_orders`) before the captain collects any bag, else 409 `too_late`; a paid order answers 409 `paid` (no refund flow yet). The customer sees "NeighborDoor cancelled this order. You won't be charged."; the staff reason stays in the audit log. `paid` (`manage_finance`) for an unpaid UPI order once every bag is packed (409 `bill_open` while a shop can still drop items), else 409 `wrong_step`. Audited in the same transaction. |
| GET | `/admin/ledger` | `view_finance`. Every shop and captain with a balance, largest first. |
| GET | `/admin/ledger/{G-1001\|CPT-1001}` | `view_finance`. `{party, code, name, balance, items}`; 404 `no_party`. |
| POST | `/admin/ledger/{code}` | `manage_finance`. `{direction: paid_to\|received_from, amount, note (the payment reference), reason}` adds a `settlement` row (append-only), audited in the same transaction. |

## Food v1 (server, and the Android customer app from plan 5a)

Design: [designs/food-delivery-v1.md](designs/food-delivery-v1.md). All food money is integer **paise**; rates are basis points (1700 = 17%). Every path below is under `/v1` and needs a login.

Customer paths answer 503 `service_off` while the `food` switch is off. `GET /auth/config` lists the switches as `services` (`{"food": false, "bike": true, …}`).

| Method | Path | Body / response |
|---|---|---|
| GET | `/food/home?lat=&lng=` | `{served, area, ordersPaused, restaurants: [{id, name, kind, address, isOpen, prepMinutes, minOrderPaise, rating, ratingCount, distanceM}]}`: live restaurants that can deliver to this point, open ones first, then nearest. `served: false` outside every delivery area |
| GET | `/food/banners?lat=&lng=` | `{items: [{id, title, subtitle, badge, imageId, actionType, actionTarget}]}`: up to 8 active global or nearby banners ordered by `priority DESC, id DESC`; strips sponsor billing and stats |
| POST | `/food/banners/seen` | `{ids: [...]}` → `{counted}`: batched first-party impressions (deduped, max 8 per call, rate limited) |
| POST | `/food/banners/{id}/click` | `{actionType, actionTarget}`: logs a click (throttled per user+banner) and returns the latest target |
| GET | `/food/restaurants/{id}` | `{restaurant, categories: [{id, name, items: [{id, name, description, pricePaise, isVeg, portion, photos, available, tags}]}]}`. 404 unless the restaurant is live |
| GET | `/food/items/{id}` | `{item, restaurant}` |
| POST | `/food/quote` | `{restaurantId, lat, lng, tipPaise, lines: [{itemId, qty}]}` → `{bill: {itemTotal, deliveryFee, foodTax, platformFee, platformGst, tip, toPay}, lines: [{itemId, name, portion, isVeg, unitPaise, qty, totalPaise}], distanceM, belowMinimumBy}`. Prices always come from the menu; a cart cannot carry its own. Up to 50 different dishes, quantity 1–50 each, tip ₹0–₹1,000. Errors: 409 `not_served`, `too_far`, `restaurant_closed`, `item_unavailable`; 503 `orders_paused`; 404 when the restaurant is not live |

Ordering (plan 2). Amounts are always the server's; there is no cash on delivery.

| Method | Path | Body / response |
|---|---|---|
| GET | `/food/addresses` | `{items: [{id, label, flat, landmark, area, lat, lng}]}` |
| POST | `/food/addresses` | `{label?: home/work/other, flat, landmark?, area, lat, lng}` → the address plus `served`. At most 10 (409 `too_many`) |
| DELETE | `/food/addresses/{id}` | hides the address; orders keep their own copy |
| POST | `/food/orders` | `{restaurantId, addressId, tipPaise?, note?, lines: [{itemId, qty}], idempotencyKey}` (key: 8–64 of `A-Za-z0-9_-`, one per checkout attempt) → `{order, checkout: {keyId, rzpOrderId, amountPaise, currency}}`. The order starts as `pending_payment`; the same key returns the same order. Errors: the quote's errors, 404 `address_gone`, 409 `below_minimum`, 409 `order_closed` (the key belongs to an order that has ended: start again with a new key), 503 `pay_off` (Razorpay keys or webhook secret missing) |
| POST | `/food/orders/{id}/pay` | `{paymentId, signature}` from the Razorpay checkout → `{order}` (`placed`). 409 `checkout_gone` when the order can no longer be made and nothing was charged; if money was already captured for such an order it is refunded in full and the order comes back `cancelled`. Works while `food` is off |
| GET | `/food/orders?after=` | `{items, next}`: the customer's orders, newest first, 20 a page |
| GET | `/food/orders/{id}` | `{order: {id, ref, status, restaurant, address, distanceM, note, bill, items (each with `removed`), refundedPaise, removedPaise, holdUntil, extendedMin, refundNote?, cancelBy, cancelReason, canCancel, cancelRefundPaise?, payBy?, createdAt, placedAt, acceptedAt, readyAt, pickedAt, arrivedAt, promisedAt, closedAt, delivery?, deliveryOtp?, sealPhoto?}}`, plus `checkout` while `pending_payment` (not while `food` is off). After the restaurant accepts: `delivery: {status, rider: null \| {name, phone?, lat?, lng?, locAt?}}` (phone and position only while the rider holds the order), `deliveryOtp` (the 4-digit code the customer tells the rider; gone once the order ends), `sealPhoto` (upload id of the sealed bag) and `promisedAt`. `cancelRefundPaise` is what cancelling right now would give back. An order for which no rider is found in three times `riderAlertMinutes` is cancelled by the server with a full refund (`cancelBy: system`). Works while `food` is off |
| POST | `/food/orders/{id}/cancel` | `{reason?}` → `{order}`. Allowed until pickup. Before the restaurant accepts: full refund. After: delivery fee and tip only, less the rider's cancel pay (₹20) when a rider is already assigned. Full refund again when no rider was found within `riderAlertMinutes` and the search is still on. 409 `wrong_step` otherwise. Works while `food` is off |
| POST | `/food/orders/{id}/choice` | `{choice: send_rest \| cancel}` → `{order}`. Only while the order has a `holdUntil`: the kitchen said a dish (`removed: true`) cannot be made. `send_rest` refunds that dish and its tax at once (`removedPaise`), makes `bill` the smaller bill and starts cooking (`accepted`). `cancel` refunds everything. No answer by `holdUntil` cancels with a full refund. 409 `wrong_step`, `choice_gone`. Works while `food` is off |

Order states: `pending_payment → placed → accepted → ready → picked_up → arrived`; final: `delivered`, `expired` (not paid in `payMinutes`), `rejected`, `missed` (no answer in `acceptMinutes`), `cancelled`, `not_found`, `refused`. Delivery task states: `searching → assigned → at_restaurant → picked_up → at_door`; final: `delivered`, `not_found`, `refused`, `cancelled`.

The restaurant's own team (works while `food` is off; 404 for anyone not on the team):
The team uses these from the partner website `/partner` (`web/partner.html`). Panel reads are limited to 60 burst / 120 per minute for each person.

| Method | Path | Body / response |
|---|---|---|
| GET | `/food/partner/restaurants` | `{items}`: the restaurants the caller is on the team of (at most 20), each as below. An empty list for anyone else |
| GET | `/food/partner/restaurants/{id}` | `{restaurant: {id, name, kind, status, address, lat, lng, fssaiNo, gstin, commissionBps, minOrderPaise, prepMinutes, isOpen, rating, ratingCount, phone, busyExtraMin, busyUntil, logo, role}}`. `logo` is an upload id or `""` |
| PUT | `/food/partner/restaurants/{id}/logo` | `{photoId}` → `{logo}`. The photo must be the caller's own upload (400 otherwise); it becomes public like a dish photo. `""` removes the logo. 403 `paused` for a paused account |
| GET | `/food/partner/restaurants/{id}/earnings?from=&to=` | Days are `YYYY-MM-DD` in India, both default to today, at most 92 days (400). `{from, to, totals: {orders, foodPaise, netPaise, deductedPaise}, days: [{date, orders, foodPaise, netPaise}]}`, newest day first. Read from the ledger by the day the order ended: `netPaise` is what the restaurant gets, `deductedPaise` is commission plus GST on it. Orders that paid the restaurant nothing are not counted |
| GET | `/food/partner/restaurants/{id}/history?from=&to=&after=` | Finished orders placed on those days, newest first, 30 a page: `{items, next}`. Each item is the order as in the list below plus `youGetPaise` and `closedAt`. `next` is the cursor for `after` (`""` on the last page) |
| GET | `/food/partner/restaurants/{id}/reels` | `{items: [{id, caption, dish, publishedAt}]}`: the live videos that show this restaurant's dishes (at most 50) |
| GET | `/food/partner/restaurants/{id}/menu` | `{restaurant, categories}` with `gstBps` and `commissionBps` on each dish, empty categories included |
| POST | `/food/partner/restaurants/{id}/categories` | `{name}`; at most 40 (409 `too_many`) |
| POST | `/food/partner/restaurants/{id}/items` | `{categoryId, name, pricePaise, isVeg, portion, description?, photos?, tags?}`. `portion` is required ("250 g · serves 1"); price ₹1–₹50,000; up to 6 photos (the caller's own uploads) and 12 tags; at most 500 dishes |
| PATCH | `/food/partner/restaurants/{id}/items/{itemId}` | any of the fields above; the rest stay |
| PUT | `/food/partner/restaurants/{id}/items/{itemId}/available` | `{available}` |
| DELETE | `/food/partner/restaurants/{id}/items/{itemId}` | archives the dish |
| PUT | `/food/partner/restaurants/{id}/open` | `{open}`; 409 `not_live` when opening a restaurant that is not live |
| PUT | `/food/partner/restaurants/{id}/busy` | `{extraMinutes: 0 \| 10 \| 20}` → `{busyExtraMin, busyUntil}`. Busy mode: for one hour customers see the longer cooking time (`prepMinutes`) and accepted orders are promised later. `0` switches it off |
| GET | `/food/partner/restaurants/{id}/orders?tab=new|active|done` | `{items: [{id, ref, status, customer (first name only), note, itemTotalPaise, items, placedAt, acceptBy, acceptedAt, readyAt, pickedAt, promisedAt, holdUntil, extendedMin, cancelBy, cancelReason, delivery: null \| {status, rider (first name)}}]}`. Unpaid orders are never listed. The kitchen is never sent either hand-over code |
| POST | `/food/partner/restaurants/{id}/orders/{orderId}` | `{action, reason?, photoId?, otp?, itemIds?, minutes?}`. `accept` (from `placed`) starts the rider search and sets the promised time; 409 `waiting_customer` while the customer is choosing. `unavailable` (from `placed`, once) needs `itemIds`, the dishes that cannot be made: at least one dish must remain (409 `all_gone`), the dishes are switched off on the menu, and the customer gets `itemChoiceMinutes` to choose. `extend` (from `accepted`, once: 409 `extended_once`) needs `minutes` 5 or 10 and moves the promised time. `reject` (from `placed`) and `cancel` (from `accepted`/`ready`) need a reason and refund the customer in full. `ready` needs `photoId`: a photo of the sealed bag uploaded by the same staff member after the order was accepted and not used for anything else (one photo, one order). A paused staff account gets 403 `paused` on every action except `pickup`. `pickup` (from `ready`) needs `otp`, the 4-digit code the rider reads out: 409 `no_rider`, `otp_wrong`, `otp_locked` (three wrong codes lock entry for 2 minutes). 409 `wrong_step` |

The rider app (an approved rider only: 403 `not_rider`, `rider_suspended`; works while `food` is off so a delivery in hand can be finished). A rider is a user whose captain application (`POST /me/captain/apply`) was approved by staff:

| Method | Path | What it does |
|---|---|---|
| GET | `/food/rider/` | `{rider: {number, vehicle, online, battery, breakUntil, offersPausedUntil}, task, offer, today: {deliveries, earnedPaise}}`. `offer` is the one delivery this rider is being asked about: `{id, expiresAt, payPaise, feePaise, tipPaise, restaurant: {name, address}, dropArea, toRestaurantM, distanceM}` (never the flat or the customer). `task` is the delivery in hand: `{id, status, ref, orderStatus, itemCount, distanceM, pay: {feePaise, tipPaise, waitBonusPaise}, restaurant: {name, address, phone, lat, lng}, drop: {flat, landmark, area, lat, lng}, customer: {name, phone}, note, sealPhoto?, pickupOtp?, callTries?, notFoundAt?, …times}`. `drop.flat`, `drop.landmark` and the customer's phone are sent only after pickup; before it the rider sees the area and the map point. `pickupOtp` is shown until pickup; the rider is never sent the customer's code |
| PUT | `/food/rider/online` | `{online, lat, lng, battery}`. Going online needs a position and a battery of 15% or more (409 `battery_low`); a rider whose battery is not known gets no offers. Going offline is refused with a delivery in hand (409 `has_task`) and forgets the position |
| PUT | `/food/rider/loc` | `{lat, lng, battery?}`: the position ping while online (409 `offline`); a rider holding picked-up food can always send it. A rider on the way to the restaurant who sends no position for 3 minutes loses the order (counted as a drop, no cancel pay), and it is offered to the next rider. During a delivery a point is kept about every 20 s and the customer is told at most every 5 s |
| PUT | `/food/rider/break` | `{minutes: 15 \| 30 \| 0}`: no offers until the break ends |
| POST | `/food/rider/offers/{id}` | `{action: accept \| decline}` → `{task}`. 409 `offer_gone` after its time, `has_task`, `offline`. Refused for a rider with a store job in hand. A declined order is not offered to this rider again; three offers in a row left unanswered take the rider offline |
| POST | `/food/rider/tasks/{id}` | `{action, otp?, photoId?, note?}` → `{task}`. `at_restaurant` and `arrived` are checked against the rider's position (409 `not_there`). `seal_problem` (photo + note, only at the restaurant) sends the order back to the kitchen for a new seal photo. `called` records a call from the door; a second call counts only 2 minutes after the first (409 `call_wait`). `deliver` needs the customer's 4-digit `otp` (409 `otp_wrong`, `otp_locked`). `not_found` needs two calls, the wait at the door and the rider still being at the address (409 `call_first`, `wait_more`, `not_there`); staff are alerted. Photos must be the rider's own, new and taken during this delivery. `refused` (photo + note) refunds the customer in full and alerts staff. `drop` (note) gives the order back before pickup (409 `cant_drop` after it); more than three drops in a day pause offers for an hour. 404 for a delivery that is not this rider's |
| GET | `/food/rider/earnings?after=` | `{items: [{id, kind (delivery_fee, tip, wait_bonus, cancel_pay), amountPaise, ref, at}], next}` from the ledger, newest first |

Realtime (`/ws`): `{"type":"food","food":"<order id>"}` tells everyone on an order (customer, kitchen team, rider, a rider being asked) to fetch it again; `{"type":"food_loc","food":"<order id>","loc":[lat,lng]}` goes only to that order's customer.

Staff (admin panel unlocked; every change needs a `reason` and is audited). Only the `food` switch can be changed for now (409 `not_ready` for the others, which the server does not enforce yet). A restaurant goes live only when its latest inspection passed. A dish's tax rate starts at `defaultFoodGstBps`; the restaurant cannot change it:

| Method | Path | Body / response |
|---|---|---|
| GET | `/admin/services` | `{services: {key: enabled}}` (`manage_settings`) |
| PUT | `/admin/services/{key}` | `{enabled, reason}` (`manage_settings`) |
| GET / PUT | `/admin/food/settings` | `{platformFeePaise, platformGstBps, baseDeliveryPaise, baseDistanceM, perKmPaise, maxDistanceM, commissionCapBps, commissionGstBps, reelShareNum, reelShareDen, defaultFoodGstBps, ordersPaused, payMinutes, acceptMinutes, riderCancelPaise, waitBonusPaise, waitBonusAfterMin, offerSeconds, riderAlertMinutes, notFoundMinutes, rideSpeedKmph, itemChoiceMinutes}`; PUT changes only the fields sent, plus `reason`. `commissionCapBps` can never exceed 1700 (`manage_settings`) |
| POST | `/admin/food/areas` | `{name, lat, lng, radiusM, reason}`: a circular delivery area, 200 m–20 km (`manage_settings`) |
| GET | `/admin/food/restaurants?status=&after=` | `{items, next}`, newest first, 50 a page; pass `next` as `after` (`manage_restaurants`) |
| POST | `/admin/food/restaurants` | `{name, address, lat, lng, commissionBps, ownerPhone or ownerEmail, phone?, fssaiNo?, gstin?, minOrderPaise?, prepMinutes?}`; the owner must already have an account; starts as `draft`. `ownerEmail` is the Google email of an owner whose account has no phone number (the phone number wins when both are sent). `phone` is the kitchen's number for the rider of an active order: the owner's number when not sent, required with `ownerEmail` |
| PATCH | `/admin/food/restaurants/{id}` | any of those fields except `ownerPhone`, plus `reason` |
| POST | `/admin/food/restaurants/{id}/inspection` | `{passed, checklist?, note?}`; a passed inspection moves `draft` → `inspected` |
| POST | `/admin/food/restaurants/{id}/status` | `{to, reason}`: inspected → live/closed; live → paused/suspended/closed; paused → live/suspended/closed; suspended → live/closed; draft → closed. 409 `not_inspected`, `wrong_step` |
| GET | `/admin/food/restaurants/{id}/team` | `{items: [{id, name, role: owner \| staff, contact}]}`: the people who may open the restaurant at `/partner`; `contact` is a masked phone or email (`manage_restaurants`) |
| POST | `/admin/food/restaurants/{id}/team` | `{action: add, phone or email, reason}` adds an existing account as `staff` (409 `on_team`, 409 `too_many` above 10 people); `{action: remove, userId, reason}` takes a member off (409 `is_owner`: the owner stays). Returns the team. Audited. A team member is part of the restaurant's orders and gets 403 `own_order` on staff actions for them |
| PATCH | `/admin/food/restaurants/{id}/items/{itemId}/commission` | `{commissionBps or null, reason}`: a dish's own rate; `null` goes back to the restaurant's rate |
| POST | `/admin/food/banners` | Create a banner (`manage_settings`). `{title, subtitle?, badge, imageId, actionType, actionTarget?, sponsorName?, feePaise?, lat?, lng?, radiusM?, priority?, startsAt?, endsAt?, enabled?, reason}`. `badge`: `none\|ad\|sponsored\|affiliate\|new\|featured` (`url` cannot use `none`). `actionType`: `none\|restaurant\|dish\|deals\|url` (`url` must be strict `https://`, no userinfo/whitespace). `imageId` must be the caller's uploaded photo (made public). Optional geo pin needs `lat`, `lng`, `radiusM` (500–100000) together. Audited `food.banner.create` |
| GET | `/admin/food/banners` | `{items, totals: {live, impressions, clicks, ctrPct, feePaise}}`: up to 100 non-archived banners with status `live\|scheduled\|ended\|off` (`manage_settings`) |
| PATCH | `/admin/food/banners/{id}` | Partial update of the fields above plus `clearArea: true` and `reason`. Audited `food.banner.update` |
| DELETE | `/admin/food/banners/{id}` | `{reason}`: soft-archives the banner (`enabled = false`, `archived_at = now()`) while keeping history and billing stats. Audited `food.banner.archive` |
| GET | `/admin/food/overview` | `{live, attention, refundsFailed, refundsPending, ridersOnline, ridersBusy, kitchensOpen, ordersPaused, today: {placed, delivered, endedOtherwise}}` (`view_orders`) |
| GET | `/admin/food/orders?view=attention\|live\|closed\|all&q=&after=` | `{view, items, next}`, newest first, 30 a page. `q`: an order number (`ND-100012`), an order id or part of a restaurant name. Each item has `flags`: `no_rider`, `late` (10 min past the promised time), `code_locked`, `review` (ended refused / not found / failed in the last 7 days and not yet reviewed), `refund_failed`. `attention` lists only flagged orders (`view_orders`) |
| GET | `/admin/food/orders/{id}` | `{order}`: the customer's view plus `customer`, `restaurant`, `payment` (gateway ids and status only), `refunds`, `ledger`, `delivery` (with `rider` and `offers`), `events`, `photos`, `notes`, `flags`, `actions` (what this staff member may do now), `refundablePaise`, `refundLimitPaise`. Never the hand-over codes. Phones are masked without `view_contacts`; an unmasked read is audited (`admin.food.order.contacts`) |
| POST | `/admin/food/orders/{id}` | `{action, reason, …}` → `{order}`; audited as `admin.food.order.<action>` with before/after. `note` (`view_orders`); `reviewed`, `cancel {fault?}`, `fail {fault}`, `reassign`, `unlock {which}` (`manage_orders`); `refund {amountPaise, bearer}` (`refund_orders`). `cancel`: before pickup; after Accept `fault` is `customer` (the app's own cancel terms), `restaurant` (it earns nothing) or `platform` (kitchen paid, assigned rider gets the cancel pay). `fail`: after pickup, `fault` `rider` (not paid) or `platform`; full refund, kitchen paid. `reassign`: before pickup, not counted as the rider's drop. `unlock`: `which` `pickup` or `delivery`; the code must still be entered. `refund`: closed orders only, `bearer` `platform` or `restaurant` (`manage_orders` too; never more than the kitchen earned). Per-order limit by role: support ₹500, support lead and operations ₹1,000, Owner none. Above the limit send the same refund with `requestApproval: true`: nothing moves, an approval request waits for a second person (see `/admin/approvals`; 409 `no_approval_needed`, `approval_waiting`; audited `admin.food.order.refund_request`). 403 `own_order` (staff who are the customer, the rider or the kitchen's staff), `over_limit`; 409 `wrong_step`, `use_fail`, `no_rider`, `over_paid`, `over_earned`, `nothing_left` |
| GET | `/admin/food/refunds?view=failed\|open\|all&after=` | `{view, items, next}` (`view_orders`) |
| POST | `/admin/food/refunds/{id}/retry` | `{reason}`: a `failed` refund is sent again; Razorpay is first asked whether an earlier try got through (`refund_orders`). 409 `wrong_step` |
| GET | `/admin/food/riders` | `{items}`: approved riders who are online or carrying an order, with position, battery, break, current order and today's deliveries and drops (`view_orders`) |
| GET | `/admin/food/kitchens/health?days=7` | `{days, items}` per kitchen: `orders, delivered, rejected, missed, cancelledByKitchen, unavailable, acceptSeconds`, worst first (`view_orders`) |

### Customer app (plan 5): gallery, payment page, feed switch

- `GET /v1/feed` → `config.food` (bool): the server's `food` switch. The Android app shows the food app to
  customers only when it is true; when false the app is unchanged.
- `GET /v1/food/gallery?lat=&lng=&q=&veg=1&open=1&maxPrice=&tag=&after=&limit=` (signed in, `food` switch on) → `{served, area,
  items: [{id, name, pricePaise, isVeg, portion, photo, available, orderable, restaurant: {id, name, isOpen}}],
  next, didYouMean}`. Dishes of live restaurants that deliver to the point; dishes that can be ordered now come first.
  `q` (up to 60 characters) uses ranked Hinglish-normalised, synonym-expanded and `pg_trgm` typo-tolerant search across
  dish name, tags, description and restaurant name (falling back to escaped literal `ILIKE` for symbol-only queries).
  Optional `open=1` (orderable only) and `maxPrice` (paise, 100–5000000). Zero-result searches return `didYouMean` and
  are logged without coordinates (`search_log`, `scope = 'food'`). Browse uses keyset cursor `<0|1>.<id>`; search uses
  offset cursor `o.<offset>` (max 500). `limit` 30 by default, 60 at most. Rate limited.
- `GET /v1/food/suggest?lat=&lng=&q=` (signed in, `food` switch on) → `{recent, popular, chips, items: [{kind, text, sub, id}]}`.
  Empty `q`: caller's last 5 food searches, popular area searches (≥ 3 distinct users), and curated chips.
  Typed `q`: up to 8 live dish/restaurant autocomplete matches (or `did_you_mean`). Rate limited.
- `POST /v1/food/orders` and `GET /v1/food/orders/{id}` → `checkout.payUrl`: `/pay/food/<order id>?k=<key>`,
  this server's payment page for the order. The key is signed for that order and that customer and works for
  30 minutes. The app opens it in the browser and accepts only a `payUrl` that starts with `/pay/food/`.
- `GET /pay/food/{id}?k=` (no login; the key is the permission) → the Razorpay page for the order's amount.
  403 for a bad or old key, 404 for an unknown order, "Payment done" when the order is already paid, 409 when
  the order is closed. `Referrer-Policy: no-referrer`.
- `POST /v1/food/pay/verify {orderId, paymentId, signature, k}` → `{status}`. Used by the payment page. Same
  checks as `POST /v1/food/orders/{id}/pay` (signature, then the payment is fetched again from Razorpay); the key
  replaces the login. 403 `link_expired` for a bad or old key.

The app never decides that a payment worked: after the browser it asks `GET /v1/food/orders/{id}` until the
status leaves `pending_payment`.

### Deals (food at a lower price)

Rules and reasons: `docs/designs/food-deals.md`. All three are behind the `food` switch and need a login.

| Call | What it does |
|---|---|
| `GET /v1/food/deals?lat=&lng=` | `{deals: [{id, restaurant: {id, name}, items: [{name, portion, isVeg, qty}], menuPaise, pricePaise, photo, distanceM}]}`. The server picks which deals this customer is offered; an empty list is normal. `menuPaise` is the real menu price, `pricePaise` the price right now. Nothing about time, the discount or why the food is a deal is ever sent. |
| `POST /v1/food/deals/{id}/quote` `{addressId, tipPaise}` | `{deal, bill, lines, distanceM}`: the normal bill with the food at the deal price, for one of the customer's own addresses. |
| `POST /v1/food/deals/{id}/order` `{addressId, tipPaise, note, idempotencyKey}` | Buys the deal: `{order, checkout}` exactly like `POST /v1/food/orders`. The price is fixed in the order; the time to pay is `deal_settings.pay_minutes` (5). One deal has one buyer; an unpaid order that expires frees it. |

Errors: `409 deal_gone` for a deal this customer may not have, whatever the reason (sold, too far, past its time,
not offered to them); `404 address_gone`; `409 not_served`, `409 too_far`, `503 orders_paused`, `503 pay_off` as for
any order. A deal's order is a normal food order afterwards (pay, track, cancel, refunds). For the kitchen
(`GET …/partner/restaurants/{id}/orders`): a cancelled order whose food is being offered has `keepPacked: true`,
and the order that bought it has `bagOf: "ND-100001"` (hand over that packed bag).

### Reels (short food videos)

The video is not on this server. It lives in a private S3-compatible bucket (Cloudflare R2); the phone uploads and
plays through presigned links that the server makes. All customer routes need a login and the `food` switch.

- `GET /v1/food/reels?after=&limit=` → `{enabled, items, next, limits: {maxBytes, minMs, maxMs, captionMax,
  contentType}}`. Live reels, newest first; 10 a page, 20 at most; pass `next` as `after`. `enabled` is false
  (and `items` empty) while no bucket is configured. A reel: `{id, caption, status, reason, durationMs,
  createdAt, publishedAt, videoUrl, author: {id, nick}, item}` where `item` is null or `{id, name, pricePaise,
  isVeg, photo, orderable, restaurant: {id, name}}` (null when the dish left the menu). `videoUrl` works for
  3 hours; ask the feed again for a fresh one.
- `GET /v1/food/reels/mine?after=&limit=` → `{enabled, items, next}`: the author's reels in every state except
  `removed`. `reason` says why staff rejected one.
- `POST /v1/food/reels {bytes, durationMs, contentType, caption?, itemId?}` → `{reel, upload: {method, url,
  headers, expiresInSec}}`. Limits: `video/mp4` only, up to 40 MB, 3 to 60 seconds, caption up to 300
  characters, at most 3 reels of one person uploading or in review (409 `too_many_waiting`). 503 `reels_off`
  without a bucket; 403 `paused` for a paused account. The app sends the file with `upload.method` to
  `upload.url` with exactly `upload.headers` (10 minutes; another size or type does not match the link).
- `POST /v1/food/reels/{id}/uploaded` → the reel, now `review`. The server asks the bucket what arrived. 409
  `not_uploaded` if nothing is there yet; 400 (and the reel is removed) if the file is not an MP4 of the
  promised size; 503 `storage_down` if the bucket did not answer (try again). Safe to repeat.
- `DELETE /v1/food/reels/{id}` → the author removes a reel in any state. The row stays (`removed`); the video
  is deleted from the bucket by the next sweep.

Staff (`manage_reels`: Owner and operations):

- `GET /v1/admin/food/reels?status=review|live|rejected|removed&after=&limit=` → `{enabled, items, next,
  waiting}`. The review queue is oldest first; the others newest first. `videoUrl` works for 15 minutes.
- `POST /v1/admin/food/reels/{id} {action, reason}` → the reel. `approve` (review → live; 409 `too_soon` in the
  first 11 minutes, while the author's upload link could still replace the file), `reject` (review → rejected)
  and `remove` (live → removed) need a reason, which the author sees. 409 `wrong_step` otherwise. Audited as
  `food.reel.<action>`; the author gets a notification. Videos of rejected and taken-down reels are kept
  30 days, then deleted from the bucket.

## Payment lifecycle

Cash, UPI and Razorpay payments on bike rides record payment but leave the ride `accepted`.
Its seat remains reserved and chat remains available until the passenger sends
`POST /posts/{id}/actions` with `{action: "done"}` after the trip. Other paid deals still complete
on receiver confirmation or a verified online capture.

`POST /posts/{id}/pay/online` returns `{orderId, amount, url}`. Checkout reuse requires the same
post, payer, receiver, price, accepted-deal timestamp and commission. The commission follows the
same rule as cash/UPI: 0 while the admin has no UPI ID saved. Changing/reopening a deal invalidates
its old checkout. A pending cash/UPI declaration returns 409 `payment_pending` until the receiver
confirms or marks it not received. `/pay/{order}?k=...` and `POST /rzp/verify` also check that the
checkout still belongs to the current deal before initiating capture (`checkout_changed` on conflict).

Captured payments for obsolete or already-paid deals are saved in `rzp_payment_reviews`, without
replacing the current payment ledger or completing the new deal. Verify returns 409 `payment_review`;
the signed webhook acknowledges after recording the review. Further payment and undo/cancel actions
are blocked while the review is unresolved. Support must reconcile these manually; see HANDOFF §8.
Migration 0013 expires legacy unpaid checkout links because their accepted-deal identity was not saved.

## Notifications

All three endpoints require the current authenticated session. A permission grant or local user preference alone is not successful registration.

| Method | Path | Body | Notes |
|---|---|---|---|
| GET | `/push/config` | | `{android, webKey}`. `android` means backend FCM credentials are configured, not that the provider/phone delivery has been verified. `webKey` is the VAPID public key used by browser subscription. |
| PUT | `/push/device` | `{kind: "fcm", token, replace?: true}` or `{kind: "web", token: endpoint, p256dh, auth}` | Returns `{on: true}` after registration commits for the still-active session. FCM tokens and Web Push endpoint/key shapes are validated. Web endpoints are restricted to supported push services. At most five devices per user; older registrations are removed. |
| DELETE | `/push/device` | `{token}` or `{all: true}` | Idempotent removal, returning `{on: false}`. Both forms affect **only the authenticated user's current session**. `all: true` removes all registrations for that login, not another session/account. A missing token without `all: true` is `400`. Logout also removes session devices. |

**FCM token refresh:** send `replace: true` when registering a refreshed FCM token. The server atomically registers it and retires other FCM registrations for the same session. Pending deliveries from those same-session tokens move to the new token while preserving attempt/backoff limits. Web registrations and other login sessions are not replaced. Omitting `replace` retains the existing additive registration behavior for older clients.

**FCM unavailable:** when the backend has no configured FCM account, FCM registration returns **`503`**, error code **`push_unavailable`**, with a friendly setup message. It does not return `{on: true}` or save a device as if delivery were available. The client should distinguish setup unavailable from denied notification permission and transient registration failure, and retry rather than claiming notifications are On. Valid credential configuration does not itself prove OAuth/API access or delivery.

Notifications cover chat messages (typed or automatic via the database trigger), new offers, being chosen, cooking steps and admin announcements. Non-chat deal events enqueue inside the business transaction. Migration `0014_push_delivery.sql` snapshots eligible device/session pairs when an outbox event is inserted, preventing a later login from inheriting earlier private queue entries.

Delivery payload data includes `recipient` (the intended user's public ID), alongside `{type: "chat", post, with}`, `{type: "post", post}` or `{type: "news"}`. Clients check the recipient and current session before navigating/displaying foreground notices. Session-bound API calls must not allow an old registration/revocation response to mutate a new login's state.

Delivery attempts are durable per device: two-minute leases, up to eight attempts, backoff/jitter and provider `Retry-After`, with a one-hour event-age limit. Successful devices are acknowledged independently, so one failing destination does not replay already-acknowledged destinations. FCM `UNREGISTERED` retires that token; configuration/authentication/transient errors retain it and retry within the limits. This is **at-least-once semantics with bounded retries**, not an exactly-once or guaranteed-delivery promise: provider acceptance followed by a lost acknowledgement can result in a duplicate retry, and already-accepted notifications cannot be recalled on logout. `{on: true}` is a registration acknowledgement, not a device-delivery receipt.

## Admin (authenticated staff; recent PIN unlock required)

Permission checks are server-side. Explicit `OWNER_EMAILS` / `OWNER_PHONES` identities receive Owner access; existing admins default to Operations. See [ADMIN_CONTROL_CENTRE.md](ADMIN_CONTROL_CENTRE.md) for permissions and [HANDOFF.md](HANDOFF.md) for current release status.

| Method | Path | Body / response |
|---|---|---|
| GET | `/admin/access` | role, permissions, current staff identity, ownerConfigured |
| GET | `/admin/pin` | pinSet, dedicatedPinSet, unlocked, `totp`: `off` (the server has no `ADMIN_SECRET_KEY`: PIN only), `on` (the unlock also needs a code) or `enroll` (set up the authenticator after the PIN) |
| POST | `/admin/pin/unlock` | `{pin}` or one-use `{recovery}`; separate panel PIN or account PIN fallback. With two-step login `on` also `{code}` (6 digits) or `{backupCode}` (one use): 400 `totp_required` when missing; a wrong code counts as a failed try (5 lock for 15 min). With `enroll` the answer is `{unlocked: false, totp: "enroll"}` and only the two setup calls below work, for 10 minutes. Logging in no longer opens the panel when two-step login is on |
| POST | `/admin/totp/setup` | → `{secret, uri}` (base32 key and `otpauth://` link for the authenticator app). Only in the setup window. 409 `totp_off`, `totp_set`; 423 `admin_locked` |
| POST | `/admin/totp/confirm` | `{code}` → `{unlocked: true, backupCodes: [8 codes]}`, shown once. Audited `admin.totp_enrolled`. 409 `totp_no_setup` |
| POST | `/admin/totp/reset` | `{code}` or `{backupCode}`; unlocked panel. Removes the staff member's own authenticator and locks their sessions. Audited `admin.totp_reset`. The Owner resets another staff member with `POST /admin/users/{id}` `{action: "reset_2fa", reason}` (`manage_staff`) |
| POST | `/admin/fresh` | `{code}` or `{backupCode}`; unlocked panel → `{freshUntil}`. Marks this session as having typed an authenticator code just now (5 minutes; unlocking with a code counts too). High-risk actions answer 403 `fresh_code_required` without it: `set_role`, `remove_admin`, `reset_pin`, `reset_2fa`, staff invites and approving a refund. Only while two-step login is on (409 `totp_off` otherwise). Five wrong codes: 429 `pin_locked`, panel locked for 15 minutes |
| GET | `/admin/staff/invites` | `manage_staff` (Owner). Newest 100: `{items: [{id, role, for, status: open / accepted / revoked / expired, invitedBy, acceptedBy?, expiresAt, createdAt}]}` |
| POST | `/admin/staff/invites` | `manage_staff`. `{role: support / support_lead / operations / finance, reason}` and exactly one of `phone`, `email` (Google) or `userId` (an existing account: its verified phone, else its Google email) → `{id, role, for, code, expiresAt}`. The 8-character `code` is shown once and stored as a hash; valid 72 hours; a new invite for the same person closes the older one. 409 `already_staff`, `no_identity`. Audited `admin.staff.invite` (never the code) |
| POST | `/admin/staff/invites/{id}/revoke` | `manage_staff`. `{reason}`. 409 `invite_closed`. Audited `admin.staff.invite_revoked` |
| POST | `/staff/invite/accept` | Any logged-in user: `{code}` → `{role}`. Works only when the account's verified phone (or Google email) is the invited one; the same 400 for a wrong code and for no invite; 5 wrong codes close the invite. 409 `already_staff`, `pin_needed`. Audited `admin.staff.invite_accepted`. **The only way to become staff from the app:** `make_admin`, and `set_role` on a customer, answer 409 `invite_only` |
| GET | `/admin/approvals` | `refund_orders`. `?status=pending` (default) or `done`. Approvers (`approve_refunds`: Owner, operations, support lead) see all, others their own: `{items: [{id, kind: food_refund, order: {id, ref}, amountPaise, bearer, reason, status: pending / approved / rejected / cancelled / expired, requestedBy, decidedBy, decisionNote, createdAt, expiresAt, decidedAt, mine, canDecide}]}` |
| POST | `/admin/approvals/{id}` | `{action: approve / reject / cancel, reason}` → `{id, status}`. `approve` and `reject` need `approve_refunds` and a different person than the requester (403 `own_request`); `approve` also needs a fresh code, runs the ordinary refund checks as the approver (403 `over_limit` above the approver's own limit, 403 `own_order`) and writes the refund; `cancel` is the requester's. 409 `approval_closed`, `approval_expired` (24 hours). Audited `admin.approval.<action>` |
| POST | `/admin/food/orders/{id}/reveal` | `reveal_contacts` (Owner, operations, support lead). `{who: customer / rider, reason}` → `{who, phone}`. Audited `admin.pii.reveal` with the reason, never the number; 20 in a burst, then one a minute; 403 `own_order`, 409 `no_rider`, `no_phone` |
| PUT / DELETE | `/admin/pin` | `{pin}` set separate panel PIN / remove it while retaining account PIN protection |
| POST | `/admin/pin/lock` | Locks this session |
| GET | `/admin/overview` | Global stats/byKind; financial totals only with view_finance; config/access |
| GET | `/admin/users` | `q,role=all\|admin\|user,status=all\|active\|paused,limit,offset`; items,total,limit,offset |
| GET | `/admin/users/{id}` | profile, paged posts/people, total,offers; earnings only for finance-capable owner |
| GET | `/admin/posts` | `q,kind,status,limit,offset`; posts,people,total,limit,offset |
| GET | `/admin/posts/{id}` | One order, people, paymentReview flag |
| POST | `/admin/posts/{id}` | `{action: hide\|unhide\|close\|cancel\|edit\|archive,reason,title?,details?}` |
| POST | `/admin/users/{id}` | `{action: pause\|unpause\|dues_confirm\|reset_pin\|set_role\|edit,reason,amount?,role?,nick?,area?}`; role=user\|support\|operations\|finance |
| GET | `/admin/finance` | Paged receiver ledger; global financial aggregates |
| GET | `/admin/payments` | `q,state,limit,offset`; payment/reference list |
| GET | `/admin/payment-reviews` | Unresolved online captures, paginated; read-only reconciliation queue |
| GET | `/admin/audit` | `q,limit,offset`; actor/action/target/reason/before-after/time |
| PUT | `/admin/config` | `{adminName,notice,fee,adminUpi,reason}`; Owner only |
| POST | `/admin/push` | `{title,body,reason}`; Owner only; returns `{people}`; existing broadcast limit |
| GET | `/admin/stores` | `view_orders`. `{items:[store], shopMaxKm: 1}`, newest first. Store: `{code (SP1), name, area, lat, lng, serveKm, status: active|paused, shops, openShops, createdAt}` |
| POST | `/admin/stores` | `manage_orders`. `{name (2–60, a letter or digit), area? (≤80), lat, lng, serveKm (1–5, rounded to 0.5), reason}` → `{store}` |
| GET | `/admin/stores/{SP1}` | `view_orders`. `{store, shops:[{id, code, name, type, area, status, isOpen, ownerPaused, distanceM, products}], nearby:[same, shops in no store within 1 km of the centre], shopMaxKm}`; unknown code 404 |
| POST | `/admin/stores/{SP1}` | `manage_orders`. `{action: edit|pause|activate|add-shop|remove-shop, reason, …}`. `edit` takes the create fields; 409 `too_far` if the new centre leaves a shop over 1 km away. `add-shop`/`remove-shop` take `shop` (a shop code in any spelling, e.g. `g 1001`): 404 `no_shop`, 409 `too_far` (over 1 km from the centre), `in_store`, `in_other_store`, `shop_closed`, `not_in_store`. Pause/activate twice 409 `same_status`. 30 burst / 60 per min per staff member |
| GET | `/admin/catalog?q&cat&status&limit&offset` | `view_orders`. The NeighborDoor catalogue, newest first; `q` matches name/brand and forgives Hinglish spellings (`aata` finds Atta); `cat` a shop category; `status` active|hidden. `{items:[item], total, limit, offset}`. Item: `{id (c_…), name, brand, details, category, unit, price, shopPrice, mrp|null, photos, photo, status, shops (shops that list it), createdAt, updatedAt}` |
| POST | `/admin/catalog` | `manage_orders`. `{name (2–80), brand? (≤40), details? (≤600), category, unit? (≤24), price (₹1–5,00,000, what customers pay), shopPrice (₹1–price, the shop's share), mrp? (0 or ≥ price), photos (1–6 own uploads), reason}` → `{item}`. 60 burst / 120 per min per staff member for every catalogue write |
| GET | `/admin/catalog/{id}` | `view_orders`. `{item, shops:[{code, name, area, store (SP1 or ""), inStock, status}]}` |
| POST | `/admin/catalog/{id}` | `manage_orders`. `{action: edit|hide|unhide, reason, …}`. `edit` takes the create fields plus `updatedAt` (the item's `updatedAt` when the screen loaded it; 409 `stale` if someone changed it since); every shop's copy changes in the same transaction. Photos already on the item may stay (whoever uploaded them); new photos must be the editor's own. `hide` hides every shop's copy; `unhide` shows them again (copies taken off a shop stay off). Twice 409 `same_status` |
| GET | `/admin/shops/{code}/catalog` | `view_orders`. `{shop, items:[{id (catalogue id), name, unit, price, inStock, status, photo}]}` — the catalogue products a shop lists; unknown code 404 |
| POST | `/admin/shops/{code}/catalog` | `manage_orders`. `{action: add|remove, items: [catalogue ids, 1–100], reason}` → `{shop, changed}`. `add` puts an in-stock copy in the shop's products at the catalogue price (giving it twice changes nothing; after a remove the same product comes back); `remove` takes it off (`status = removed`). 404 `no_shop`/`no_item` (also for ids that aren't catalogue ids); 409 `shop_closed`, `item_hidden`, `too_many` (over 2,000 products, counting only products the shop doesn't list yet). A revived copy comes back in stock with no stock count. Copies get product ids like sellers' own (`g_…`) |

Default page size 25; accepted range 1–100, non-negative offset; search up to 100 characters. Full contacts in customer profiles are returned only to Owner and access is audited. Other customer-capable staff receive masked profile contacts, cannot search the hidden phone/email values, and receive no raw UPI in admin order/history payloads. Ordinary payer-to-payee UPI access and the Finance ledger retain their separate authorized behavior. JSON responses use Cache-Control:no-store.

Payment ledger provider references are included only for a paid Razorpay checkout matching the recorded method, post, payer, payee and canonical payment reference. Cash/direct-UPI payments have empty online checkout references even if a checkout was previously attempted. Searches accept full matched provider order/payment IDs.

Mutation reasons must be 3–300 characters (control characters become spaces). Audits and mutations are atomic. `delete` returns 409 archive_required. Paid/claimed/unresolved-online orders cannot be cancelled/closed/edited; completed records remain history. Multi-leg admin cancellation returns 409 ride_plan instead of partially changing an itinerary. Changing roles and resetting PINs revoke sessions and pending authentication challenges. Customer contact/payout fields cannot be overwritten through admin edit.
