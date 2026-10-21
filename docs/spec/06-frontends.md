# 06 · Front-end architecture (website + Android app)

Scope: how the two clients are built, how they talk to the server, and where things live. Business rules
(prices, deal states, fees, expiry) are documented elsewhere; they are only mentioned here where the
architecture depends on them. Everything below was read from the code (`web/index.html`, `web/sw.js`,
`web/*.html`, `mobile/**`), not guessed.

---

## Part A · Website (`web/index.html`)

### A.1 File layout

One file of 4,913 lines: `<head>` → a tiny critical `<style>` (line 7) → Google Fonts link → the main
`<style>` (lines 12–815) → a static body skeleton (lines 820–830) → the QR library
(`qrcodejs 1.0.0` from cdnjs, `defer`) → one `<script>` (lines 833–4910) wrapped in an IIFE with
`"use strict"`. No build step, no framework, no modules. All rendering is template strings assigned to
`innerHTML`, with `esc()` on every interpolated value.

Body skeleton (the only static DOM):

| Element | Purpose |
|---|---|
| `header.top` | sticky top bar: brand button (`data-go="home"`), `#admBtn` (admin only), `#locBtn` (area, opens profile), `#meBtn` (avatar letter, opens account menu; red dot when a fee is due) |
| `#banner` | connection-lost / paused / view-only banner |
| `main#view` | the current view, fully re-rendered by `renderView()` |
| `nav.nav > #nav` | bottom tab bar (6 tabs) |
| `#sheetRoot` | the single bottom sheet / modal (only one at a time) |
| `#toastRoot` | the single toast |

External resources (all others are inline): Google Fonts (`Baloo 2` display, `Mukta` body, `Anton` and
`Inter Tight` for Careers), cdnjs `qrcodejs/1.0.0`, cdnjs `leaflet/1.9.4` (lazy), `accounts.google.com/gsi/client`
(lazy, login only), `tile.openstreetmap.org` tiles. The CSP that allows these lives in the Go server
(`server/internal/app/app.go`).

### A.2 CSS design tokens and theme

Tokens on `:root` (light):

| Token | Light | Dark |
|---|---|---|
| `--bg` | `#F1F5F2` | `#0E1613` |
| `--surface` | `#FFFFFF` | `#17211D` |
| `--sunk` | `#E6EDE8` | `#1F2B26` |
| `--ink` | `#13211B` | `#E5EEE9` |
| `--muted` | `#5A6A61` | `#97A69E` |
| `--line` | `#D6E0D9` | `#2A3832` |
| `--accent` / `--accent-ink` | `#1D7A4B` / `#FFF` | `#4DBA84` / `#0B1A12` |
| `--warn` | `#9A5B00` | `#E3A44A` |
| `--bike` `--food` `--rent` `--sell` | `#0A7387` `#C2452A` `#5650C4` `#946507` | `#4BC0D4` `#F07B5E` `#9C98F2` `#E0B04A` |

Also `--display` (Baloo 2 stack), `--body` (Mukta stack), `--r:16px`. Dark mode = `@media (prefers-color-scheme: dark)`
guarded by `:root:not([data-theme="light"])`, plus an explicit `:root[data-theme="dark"]` block. **Nothing in the
JS sets `data-theme`**, so the site always follows the OS setting (same as the app's `ThemeMode.system`).

`--k` is the "current section colour": `renderShell()` sets it on `<html>` (`var(--bike)` etc., or accent),
and cards/tiles/buttons override it inline (`style="--k:var(--food)"`). `.btn.k` uses `--k`.

Layout: one phone-width column (`.app{max-width:560px}`), body side padding `max(16px, safe-area)`,
safe-area insets everywhere, bottom padding 110 px for the fixed nav. Bottom sheets: `.scrim` (z 20) +
`.sheet` (max-height 88 %, rounded top). Toast z 30, lightbox `.lbox` z 100, combo lists z 15, nav z 6,
header z 5. `prefers-reduced-motion` disables the animations (`.pulse`, About/Careers art). Main CSS
groups (comments): header, home, section head, forms, post cards, bazaar, chats list, nav, sheet, login,
segmented rides, home offering/needs, about & careers, careers editorial, chat files, marketplace.
Some CSS is left over from older designs (`.radar`, `.tiles` are never rendered).

### A.3 Script sections in order

| Line | Section comment | What it holds |
|---|---|---|
| 834 | (top) | `$`, `esc`, `sleep`, `newId`, `LS`, constants, `ICON` SVG paths + `ic()`, `KINDS`, geo search (`geoReverse`, `geoSearch`, cache `GEO_REV`), recent places, `attachCombo()` type-ahead, option lists, formatters `inr`, `priceText`, `fmtSize`, `fmtDur` |
| 994 | validation | `str`, `numIn`, `okLat/okLng/okId`, `pick`, `tsOk`, `cleanPost`, `cleanDrop`, `cleanStage`, `cleanMsg`, `cleanAtt`, `okUpi`, `cleanPerson`, `cleanPay`, `cleanCfg`, `pctAt`, `feeNow`, `composePay` |
| 1151 | current location (GPS) | `getGPS()` (secure-context check, friendly errors), `accText`, `pinStatus`, `gpsPinHTML` |
| 1179 | geo + money | `km()` haversine, `fare()`, `rideMin`, `fmtKm`, `ago`, `clock` |
| 1200 | state | `S`, `VIEWS`, `nameOf`, `reservedName`, `isAdminId`, `isBlocked`, `applyBlock`, avatars, `haveLoc`, `distTo`, `nowS`, `expired`, `timeLeft`, `isRideParty`, `recentDone`, `visibleOthers`, `myPosts` |
| 1253 | errors | `fail()`, `MESSAGES`, `safe()`, `busy()` |
| 1313 | server API | `API`, `http()`, `changed()`, `loadFeed`, `scheduleFeed`, `applyFeed`, WebSocket, `createBody`, `api` object, uploads |
| 1465 | shell | `renderShell`, `go`, `renderView` |
| 1511/1512 | home | Offering/Needs tabs, `offerRow`, `needRow`, `activityHTML`, `refreshHome` |
| 1599 | "What people posted today" | `todayPosts`, `earnRow`, `confirmBoxHTML` (used), `todayHTML` (**unused**) |
| 1663 | Food page | tabs ready/sell/ask, `autoFoodTab`, dish cards, `dishSheet` (order), `bindDishForm`, `stockSheet` |
| 1875 | ask forms | `askHTML(k)` for bike/food/rent, `checkPostAllowed`, `intField`, `parsePin` |
| 1932 | real map | `loadLeaflet()` (lazy cdnjs load, 12 s timeout), `osmTiles`, `dotIcon` |
| 1953 | map pin picker | `pinPicker()` (fixed centre pin, search, "my location", paste coordinates), `readDrop` |
| 2043 | Bike page | Direct / Segmented tabs, `segHTML`, `bindPlace`, `bindSeg`, `loadRides`, `drawPlans/Want/Trips`, `refreshSeg`, `bindAskForm` |
| 2355 | About & Careers | inline SVG art, `aboutHTML`, `careersHTML`, `loadCareers` |
| 2474 | Marketplace | Buy/Sell tabs, saved items, `mkCard`, `reqRow`, `myItemCard`, `refreshMarket`, `mkSheet`, `mkOfferSheet`, `mkAcceptSheet`, `mkPriceSheet`, `mkFormSheet` |
| 2777 | food friend | stages, reputation, `helpersHTML`, `offersHTML`, tracker, drop/delivery, rating, `offerSheet`, `trackSheet`, `shrinkImage(s)`, image error fallback |
| 3099 | payments | payer/payee, `upiLink`, `payHTML`, `renderQR`, `upiSheet`, `feeSheet(For)` |
| 3233 | account | `accountSheet`, `historySheet`, `billSheet`, `personSheet`, `helpSheet`, earnings |
| 3401 | cards | `statusPill`, `postBody`, `postCard`, `itemCard` |
| 3462 | refresh | `refresh()` — re-renders the dynamic parts of the current view |
| 3492 | chats | `conversations`, `seen`/`markSeen`, unread, `refreshConvs`, `openChat` (text, photo, PDF, voice), voice player `VA`, `lightbox`, `refreshChatHead` |
| 3773 | route map | `routeSheet` (Leaflet + Google/OSM links), `routeSVG` fallback |
| 3856–4140 | admin | panel, filters, `loadAdmin`, `refreshAdmin`, `adminAction`, post/edit/user sheets, admin PIN lock |
| 4212 | sheets | `showSheet`, `closeSheet`, `canDismiss`, `openLocSheet` (profile), `fixAreaName`, `saveMe`, `logout` |
| 4293 | notifications | `PUSH`, Web Push subscribe/unsubscribe, `pushSheet`, `pushPromptHTML`, `pushOpen` |
| 4396 | (toast) | `toast()`, `selectNear` |
| 4407 | actions | the one delegated `click` listener (every `data-go` / `data-act`), Esc key, 60 s re-render, global error logging |
| 4635 | (changes) | `notifyChanges(prev, next)` |
| 4664/4666 | login | `AUTH`, `authConfig`, `loadGsi`, `googleButton`, `showLogin`, `pinStep`, `payoutSheet`, `changePinSheet`, `linkGoogleSheet` |
| 4897 | boot | `boot()` |

### A.4 Constants and option lists

| Name | Value |
|---|---|
| `RADIUS` | `3` km |
| `MAX_OPEN` | `5` open requests per section per person (marketplace: 20, hard-coded in `checkPostAllowed` and `MESSAGES.mklimit`) |
| `POST_GAP` | `8000` ms between new posts (client-side) |
| `MSG_GAP` | `600` ms between messages |
| `KINDS` | `bike` (Bike Friend, ttl 0.5 h), `food` (Food Friend, 0.5 h), `rent` (Rent Friend, 0.5 h), `sell` (Marketplace, 720 h), `dish` (Home food, 24 h); each has `label, short, blurb, verb, ttl, auto` (auto first chat message) |
| `TILE_KINDS` | `["bike","food","rent","sell"]` (unused now) |
| `VEG` | `{veg:"Veg", egg:"Egg", nonveg:"Non-veg"}` |
| `WHEN` | Now, In 15 min, In 30 min, In 1 hour |
| `WHEN_SEG` | `[0,Now] [15] [30] [60] [120] [-1,"Pick a time…"]` (segmented rides / trips) |
| `UNTIL` | Within 1 hour, Within 2 hours, Tonight, Tomorrow morning |
| `DURS` | 1 hour, 3 hours, Half a day, 1 day, 2 days |
| `RENT_NEED` | 30 min, 1 hour, 2 hours, 3 hours |
| `REQ_KINDS` / `EARN_KINDS` | `bike, food, rent` |
| `CONDS` / `COND_HINT` | Like new / Good / Fair (+ hints) |
| `AGES` | Under 6 months, 6-12 months, 1-2 years, 2-5 years, Over 5 years |
| `STAGES` | accepted (Order confirmed) → shopping → cooking → packing → ready (Ready for pickup) → onway → delivered |
| `ETAS` | 20, 30, 45, 60, 90, 120, 180 min (cook offers); track sheet uses 10–90 |
| `MKT_CATS` | mobile 📱, electronics 💻, vehicle 🏍️, furniture 🛋️, home 🍳, fashion ⌚, books 📚, kids 🧸, other 📦 |
| `OFFER_CATS` / `NEED_CATS` | Home chips: all/dish/sell and all/bike/food/rent |
| `ASSET_ID` / `FILE_ID` | `/^[A-Za-z0-9_-]{16,64}$/` / `/^[a-z2-7]{32}$/` (server upload ids) |
| `SEG` (id regex) | `/^[A-Za-z0-9_\-.~:@+]{1,200}$/` |
| `UPI_RE` | `/^[A-Za-z0-9._-]{2,256}@[A-Za-z][A-Za-z0-9]{1,63}$/` |
| `PAY_METHODS` / `PAY_STATES` | cash, upi, razorpay / paid, confirmed, notreceived |
| `ADMIN_DEFAULT` | `"Karan"` |
| `HELP_EMAIL` | `karanshrivastav359@gmail.com` |
| `PIN_IDLE_MIN` | 15 (text only; the server enforces the admin lock) |
| `PALETTE` | 8 avatar colours, picked by a hash of the user id |

### A.5 State object `S`

| Field | Meaning |
|---|---|
| `me` | `{id, nick, area, lat, lng, upi, duesPaid}` seeded from `LS "me"`; `applyFeed` adds `phone, email, google, pinSet` |
| `posts` | `Map id → cleaned post` (rebuilt on every feed) |
| `people` | `Map id → cleanPerson + rep` |
| `view` | current view; initial value from `location.hash` (`home|bike|food|rent|sell|chats|about|careers`) |
| `mode` | `"loading"` → `"live"`; `"auth"` while the login sheet is shown |
| `canWrite` / `baseCanWrite` | write permission; `applyBlock()` → `baseCanWrite && (isAdmin || !paused)` |
| `paused` | from `feed.me.paused` |
| `chat` | `{pid, hid}` of the open chat, else null |
| `conn` | `"ok"` / `"lost"` (feed failed) |
| `isAdmin` | `feed.me.isAdmin` |
| `cfg` | `cleanCfg(...)` + `feeNowServer` + `online` (Razorpay switched on) |
| `drops` | `Map postId → my private drop` (from `myDrop` in the feed) |
| `skew` | server clock − local clock (±1 day), used by `nowS()` |
| `earn` | `{online, cash, fees, count, claimed, verified}` from `feed.earnings` |
| `expiredRecent` | `Set` of my request ids that just expired (for the "nobody took it" toast) |
| `admin` | admin overview data (`posts, stats, users, ledger, fees, careerInterest`) |
| `boards` | declared, never used |

Other module-level state: `lastPostAt`, `lastMsgAt`, `homeTab/homeCat`, `foodTab/foodTabPicked`,
`bikeTab/bikeTabPicked`, `mktTab/mktPicked/mkCat/mkQ/mkSort`, `RIDES {trips, want, loaded, plans, q, busy}`,
`ride {from,to}` + `bikePrice`, `HIST` (last loaded history), `PIN {set, unlocked, loaded}`, `AUTH {cfg, gsi}`,
`adminUI`, `VA` (voice player), `PUSH`.

**localStorage** (`LS.get/set`, prefix `neighbor:`, JSON, every access in try/catch):

| Key | Content |
|---|---|
| `neighbor:me` | `{nick, area, lat, lng, upi}` cache (removed on logout) |
| `neighbor:recentPlaces` | last 5 picked places |
| `neighbor:savedItems` | saved marketplace ids (≤200) |
| `neighbor:seen` | `"postId|helperId" → last-read ms` (pruned to 300 when >400) |
| `neighbor:push` | `"on"` / `"off"` |
| `neighbor:pushLater` | ms until the Home push prompt may show again (7 days) |

**`PUSH` object**: `{ok, reg, key, pending}` — `ok` = serviceWorker + PushManager + Notification + secure
context; `reg` = SW registration of `/sw.js`; `key` = VAPID public key from `GET /push/config` (`webKey`);
`pending` = a notification tap waiting for the feed (also set from `?open=` on boot).

### A.6 Networking

- **Base**: `API = "/v1"` (same origin). `http(method, path, body, raw)` uses `fetch` with
  `credentials:"same-origin"` (cookie `nb_session`) and header `X-Requested-With: neighbor`; JSON body or a raw
  `Blob` (uploads). Network failure → error code `unavailable`. On non-2xx: code = `data.error.code`, else
  401→`unauthorized`, 423→`admin_locked`, ≥500→`unavailable`, otherwise `unknown`; `e.serverMessage` =
  `data.error.message` (≤200 chars, shown to users as-is).
- **`safe(fn, ctx)`** wraps every user action: retries once after 400–1000 ms on `unavailable`/`store_unavailable`;
  `signed_out_elsewhere` → login sheet with `SIGNED_OUT_MSG`; `unauthorized` → login; `admin_locked` → PIN sheet;
  `revoked` → view-only; then toasts `serverMessage`, or `MESSAGES[code]`, or a generic text. Returns `undefined`
  on failure (callers test `=== undefined`).
- **`busy(btn, fn)`** disables a button while the promise runs and ignores double taps (`data-busy`).
- **`changed(promise)`** = after success `scheduleFeed()` (and `scheduleAdmin()` on the admin view). All
  `api.*` mutators go through it.
- **Feed**: `loadFeed()` → `GET /feed` → `applyFeed()`. Coalesced (`feedBusy` + `feedAgain`).
  `scheduleFeed()` debounces 250 ms. Polling: every **45 s** while the tab is visible; also on
  `visibilitychange` → visible (plus `connectWS()`). `refresh()` re-renders every **60 s** when no sheet/chat is open
  and no input is focused (keeps "x min left" current).
- **`applyFeed(f)`** sets `conn`, `skew`, `me` (+ writes `LS me`), `isAdmin`, `paused`, `cfg`, `people`, `earn`,
  `posts` (+ `pay`, `offerCount`, `myDrop`→`drops`), `expiredRecent`; then `notifyChanges(prev, next)`; first time:
  `mode="live"`, close login, `renderView`, `connectWS`, `loadPin` (admins), `pushSync`, `pushOpenPending`;
  later: `refresh()`. Reloads rides on Bike→Segmented. Opens the profile sheet (not dismissible) while
  `!canDismiss()` (no location or no nick), else `fixAreaName()`.
- **WebSocket** `ws(s)://host/v1/ws` (cookie auth), only when logged in. `onopen` → reset tries + feed.
  Events: `signed_out` → stop reconnecting + login sheet; `message` → `msgListeners` (open chat appends it);
  `ride` → toast + reload rides; every event → `scheduleFeed()` (+ admin). Reconnect with backoff
  `min(30 s, 1 s·2^tries)`; if stopped, falls back to a feed load.
- **Chat messages**: `api.subMsgs` pulls `GET /posts/{id}/messages[?with=hid]` immediately and every **20 s**, and
  merges WebSocket/local events by `id`. `api.sendMsg` posts `{with, body, att}` and pushes the returned message
  to listeners locally.
- Uploads: `uploadFile(blob, kind, q)` → `POST /uploads?kind=photo|pdf|voice[&name=|&dur=]`; `ASSETS_API.upload`
  is the same for photos. Files are shown via `/v1/uploads/{id}` (cookie).
- `api` object: `addPost`, `ownerUpdate` (done/close/reopen/drop → `/actions`), `claim` (choose), `offer`
  (PUT/DELETE `/offer`), `cookUpdate` (`/track`), `payUpdate` (`/pay`), `rate`, `sendMsg`, `subMsgs`,
  `savePerson` (PATCH `/me`), `saveDrop`, `getDrop` (from `S.drops`), `loadDrops` (no-op), `adminPost`,
  `adminUser`, `adminDelete`, `setCfg`. Many flows call `http()` directly (order, repost, rides, trips, fee, dues…).

### A.7 Data cleaning ("never trust server data blindly")

The comment at line 994 says everything from the store is untrusted; the server is authoritative (line
1314: "the checks in this page only make the screens friendlier"). Every feed object is re-validated so a bad
or hostile field can't break rendering or inject markup:

- `str(v, n)` strips control chars, trims, cuts to n; `numIn(v, lo, hi, d)` clamps or defaults; `okLat/okLng`;
  `okId` (SEG regex); `pick(v, list, d)` whitelists; `tsOk` = timestamp in `[0, now+1 day]`.
- `cleanPost(id, d)` returns null for unknown kind, bad coords/ids, bike without destination, non-bike without
  title, dish without items; normalises status (accepted without helper → open; helper === poster → cleared);
  per-kind fields (bike: `toName/toLat/toLng/roadKm/rapido/when`; food: `plates/until/drop/track`; rent:
  `dur/need`; sell: `cond/cat/age/neg/photos/thumbs/bill/billPdf/was/renewedAt/hasBill`; dish & orders:
  `items/photos/veg`, dish `cookedAt/pickup/delivery/avail`; `fromDish/mode`; `seg` + `invite`), offers (≤60),
  threads (≤100), rating. `cleanDrop`, `cleanStage`, `cleanAtt` (img|pdf|voice + FILE_ID),
  `cleanMsg` (only the poster or that helper may author a message in a thread, blocked users dropped),
  `cleanPerson`, `cleanPay`, `cleanCfg` (admins ≤10, blocked ≤500, fee 0–20, duesOk, feeLog, hidden).
- `nameOf(id)` adds " (member)" to anyone whose nick equals the admin name; `reservedName()` blocks such
  nicknames client-side.

`notifyChanges(prev, next)` diffs two feeds and shows **one** toast (first match wins): new order for my dish,
order cancelled, segmented-ride invite/confirmation/failure, my request expired, new marketplace offer, price
drop on an item I offered on or saved, my marketplace offer accepted, new offer/acceptance on my request,
cooking stage changed, payment confirmed, I was chosen.

**Connection states**: `S.conn="lost"` → banner "Connection lost…" with a Reconnect button
(`data-act="reconnect"` → `loadFeed()` + `connectWS()`); `S.paused` → "Your account is paused" banner;
`!canWrite` → "View only" banner. Buttons with `data-needs-write="1"` stay disabled while `!canWrite`.

### A.8 Views and routing

`VIEWS = home, bike, food, rent, sell, chats, admin, about, careers`.
`go(v)`: unknown → home; admin requires `S.isAdmin` and `adminOk()` (else PIN sheet); sets `S.view`,
`history.replaceState` to `#v` (home = no hash), `renderView()`, scroll top. There is **no `hashchange`
listener** and no history entries (replaceState), so the browser Back button leaves the site; the hash only
matters on first load. `#admin` on first load is ignored (regex excludes it).

`renderShell()` → section colour, area chip, account letter + due dot, admin button, 6 tabs
(Home, Bike, Food, Rent, Market=`sell`, Chats with unread badge "9+"), banner.
`renderView()` → writes `#view` for the view, binds forms (`bindAskForm`, `bindSeg`, `bindDishForm`,
`bindMarket`, `bindAdmin`/`loadAdmin`, `loadCareers`), then `refresh()`. `refresh()` redraws only the
dynamic containers of the current view and the open chat header (closes the chat if its post vanished).

| View | Contents |
|---|---|
| home | title, Offering/Needs segmented tabs with counts, admin notice, push prompt, fee-due banner, confirm box (people who accepted my requests), category chips, list (≤40) of `offerRow` (dishes, items) or `needRow` (ride/cook/borrow requests with Accept), "Your activity" (≤5) |
| bike | header; tabs **Direct ride** (`askHTML("bike")`: pickup/destination combos, fare box with ±₹5, when, note; My requests; Requests from neighbors) and **Segmented ride** (invites, my journeys, search form → plans, saved search, "Riding somewhere today?" share-a-trip form, my trips with matches) |
| food | tabs **Ready nearby** (my orders, dish grid), **Sell your food** (dish form, orders for my food, my listings), **Ask someone to cook** (`askHTML("food")` with private drop pin) |
| rent | `askHTML("rent")` form, My requests, Requests from neighbors |
| sell (Market) | tabs **Buy** (my purchases, search, sort, category chips incl. Saved, grid) and **Sell** ("Sell something" card, buyers' requests, deals in progress, my items) |
| chats | list of conversations (`conversations()`), unread dot |
| about | static marketing page with SVG art, fee split, links to policy pages |
| careers | not hiring, notify-me toggle (`/me/careers`), roles, resume email |
| admin | stats, bars by section, filterable request table, neighbors, payments ledger, per-order fees, settings (name, commission %, admin UPI, notice), send notification, admin accounts, admin PIN |

**Sheets** (`showSheet(html, onClose)` replaces `#sheetRoot`; only one sheet exists; `closeSheet()` runs the
close callback). Dismiss by ×, scrim click or Esc only when `canDismiss()` (`mode live && haveLoc() && nick`),
so the first-run profile and login can't be skipped.

| Sheet | Function |
|---|---|
| Login (Google + phone OTP) | `showLogin(msg)` → `pinStep()` (enter / set / forgot code / reset) |
| Profile / location | `openLocSheet(first)` — name, GPS or area search (rounded to ~100 m), UPI ID, logout |
| Account menu | `accountSheet()` — history, earnings, help, about, careers, edit profile, add Google, get paid online, notifications, PIN, logout |
| Order history / bill | `historySheet()` (+ "Requests nobody took" → Post again) / `billSheet(i)` |
| Earnings / fee | `earningsSheet()`, `feeSheet(pid)`, `feeSheetFor({…})` |
| Help | `helpSheet()` (email, FAQ) |
| Person | `personSheet(uid)` (`GET /people/{id}`) |
| Payout | `payoutSheet()` (Razorpay: name, PAN, UPI or bank) |
| Change PIN / Link Google | `changePinSheet()`, `linkGoogleSheet()` |
| Notifications | `pushSheet()` |
| Chat | `openChat(pid, hid)` (+ "Who do you want to talk to?" picker) |
| Pay by UPI | `upiSheet(pid)` (QR + upi:// link + optional ref) |
| Food | `offerSheet`, `trackSheet`, `deliverySheet`, `dropEditSheet`, `dishSheet` (order), `stockSheet` |
| Market | `mkSheet`, `mkOfferSheet`, `mkAcceptSheet`, `mkPriceSheet`, `mkFormSheet` |
| Maps | `pinPicker(opt, done, cancel)`, `routeSheet(pid)` |
| Admin | `pinLockSheet`, `pinSetSheet(mode)`, recovery-code sheet, `adminPostSheet`, `adminEditSheet`, `adminUserSheet` |
| Photo | `lightbox(ids, start)` is a separate overlay above sheets (`photoSheet` exists but is unused) |

`toast(t)`: one at a time, 3.2 s, `role=status`. Actions: a single delegated `click` handler on `document`;
`data-go` navigates (`data-tab` pre-selects the Food tab), `data-act` dispatches (≈90 actions); after the
"generic" actions it requires the post to exist and `S.canWrite`, then runs the rest inside `busy()`.

### A.9 Helpers

- **UPI**: `upiLink(vpa, name, amount, note)` → `upi://pay?pa=&pn=(≤40)&am=(2 decimals)&cu=INR&tn=(≤50)`.
  `renderQR(el, text)` uses `window.QRCode` (200×200, level M); if the library is missing the QR box is removed.
  After the person returns from the UPI app (`visibilitychange`), the "I've paid" button scrolls into view and pulses.
- **Maps**: real maps use **Leaflet 1.9.4** loaded on demand from cdnjs with OSM tiles
  (`tile.openstreetmap.org`, maxZoom 19, attribution). Used by `pinPicker` (fixed centre pin, 3 km circle,
  reverse lookup on `moveend`, max distance `maxKm`), `routeSheet`, `deliverySheet`. If Leaflet can't load,
  `routeSVG()` draws a hand-made SVG preview (grid, stops, north arrow, scale bar). Directions open Google Maps
  (`/maps/dir/?api=1…&travelmode=two-wheeler`) or OSM. Place names/search come from the server
  (`/geo/reverse`, `/geo/search`), never from a third party in the browser. `attachCombo()` is an accessible
  combobox (ARIA, arrows/Enter/Esc, 300 ms debounce, stale-result guard).
- **Google sign-in**: `loadGsi()` loads `accounts.google.com/gsi/client` only when needed; `googleButton()` renders
  the official button (pill, `filled_black` in dark mode, `outline` in light; FedCM on). Client id from
  `GET /auth/config`. CSS keeps the iframe transparent in dark mode.
- **Images**: `shrinkImages(file, specs)` decodes once (`createImageBitmap` with EXIF orientation, FileReader
  fallback) and makes JPEGs per spec (default 1280 px q0.82; market photos 1280 + 480 thumb; bill 1800).
  Rejects non-images and files >25 MB; output >4 MB → `toolarge`. Broken `<img>`s are hidden or replaced with
  "Photo can't be shown here".
- **Voice**: `MediaRecorder` (mp4/AAC preferred, then webm/ogg opus, 32 kbps), max 2:00, min 1 s, ≤2 MB;
  uploaded as `kind=voice&dur=`. Playback: one `Audio` at a time (`VA`), progress bar via `voiceUI()`.
- **PDF**: chat attachments and bills, ≤5 MB, downloaded via `<a download>`.
- **Formatting**: `inr()` (`₹` + `en-IN` grouping), `priceText` (0 → Free), `fmtKm` (m in 50 m steps below 1 km),
  `ago`, `clock` (en-IN time), `fmtDT`, `fmtDur`, `fmtSize`, `etaLabel`, `timeLeft`, `orderNo` (last 6 chars).

### A.10 Web Push and `sw.js`

Turn on (account menu or Home card) → `Notification.requestPermission()` → register `/sw.js` (scope `/`) →
`GET /push/config` → `pushManager.subscribe` (re-subscribes if the VAPID key changed) → `PUT /push/device
{kind:"web", token: endpoint, p256dh, auth}`. Turn off → `DELETE /push/device {token}` + unsubscribe.
`pushSync()` re-registers after every login when the person had it on.

`web/sw.js` (46 lines, **no caching**, not a PWA/offline worker): `skipWaiting` + `clients.claim`.
`push`: parses `{title, body, data, kind, tag}`; if a visible, focused NeighborDoor window exists **and**
`kind !== "news"`, it only posts `{type:"neighbor-push"}` to the page (no pop-up); otherwise
`showNotification` with `/icon-192.png` and `/badge-96.png`, `tag`/`renotify`. `notificationclick`: focuses an
open window and posts `{type:"neighbor-open", data}`, else opens `/?open=<json>`. The page routes it with
`pushOpen(d)`: `news` → Home; `chat` + `with` → that chat; otherwise the post's section (Food tab chosen
by role).

### A.11 Policy pages

Static, self-contained HTML with their own small light/dark token set (`--brand:#1d7a4c`), served at
`/privacy`, `/terms`, `/refund`, `/shipping`, `/contact`, all "Last updated: 21 October 2026":

| Page | Sections |
|---|---|
| `privacy.html` | 1 What we collect · 2 Why · 3 Who can see what · 4 Service providers · 5 Retention · 6 Rights · 7 Security · 8 Children · 9 Contact and grievances |
| `terms.html` | 1 What NeighborDoor is · 2 Account · 3 Rules · 4 Payments · 5 Liability · 6 Changes and contact |
| `refund.html` | 1 Cancelling before you pay · 2 after you pay online (Razorpay, minus service fee) · 3 How refunds are paid (5–7 working days) · 4 Contact |
| `shipping.html` | no courier; rides / home food / items are handed over locally |
| `contact.html` | email, address (Khora Colony, Ghaziabad, UP 201309), grievance officer |

---

## Part B · Android app (`mobile/`, Flutter)

### B.1 `pubspec.yaml`

`name: neighbor`, `version: 1.2.1+4`, Dart `^3.9.0`, Flutter `>=3.35.0`, Material 3.

| Package | Why |
|---|---|
| `google_sign_in ^7.2.0` | Google account picker → ID token for `POST /auth/google` (`core/google_auth.dart`) |
| `flutter_secure_storage ^11.1.0` | the session token (`session_token`) |
| `geolocator ^14.0.2` | GPS (`currentLocation()`) |
| `image_picker ^1.2.0` | camera/gallery photos (resized to 1600 px, q80) |
| `file_selector ^1.0.3` | picking PDF bills/attachments |
| `record ^7.1.0` | voice notes (AAC-LC .m4a, 48 kbps, mono) |
| `audioplayers ^6.5.0` | playing voice notes |
| `path_provider ^2.1.5` | prefs file, temp files for voice |
| `url_launcher ^6.3.2` | UPI apps, maps, mailto, Razorpay checkout, PDFs, website admin panel |
| `firebase_core ^4.15.0`, `firebase_messaging ^16.7.0` | FCM push notifications (optional; needs `google-services.json`) |
| `flutter_map ^8.2.2`, `latlong2 ^0.9.1` | OpenStreetMap maps (picker, route maps) |
| dev: `flutter_test`, `flutter_lints ^6.0.0` | tests, lints |

`analysis_options.yaml`: `flutter_lints` + strict-casts, strict-raw-types, and lints `prefer_const_constructors`,
`prefer_final_locals`, `avoid_print`, `cancel_subscriptions`, `close_sinks`, `unawaited_futures`,
`use_build_context_synchronously`. `android/` and `ios/` are not committed: `tool/prepare_android.sh` runs
`flutter create --org com.aitainment --project-name neighbor` and `tool/patch_android.py` (minSdk ≥24,
fixed signing key `android-keys/neighbor-test.p12` or CI upload key from `NEIGHBOR_UPLOAD_*` env vars, label
"NeighborDoor", permissions INTERNET/NETWORK_STATE/FINE+COARSE_LOCATION/RECORD_AUDIO/POST_NOTIFICATIONS,
`allowBackup=false`, `<queries>` for https/upi/mailto/tel, FCM default icon/colour/channel `neighbor_alerts`,
MainActivity creates the high-importance channel, copies `firebase/google-services.json` and adds the
google-services Gradle plugin if present, R8 rules, launcher icons from `tool/android_res`).

### B.2 Folder structure

```
lib/main.dart, lib/app.dart
lib/core/   api, config, format, geo, google_auth, json, media, models, prefs, store
lib/ui/     theme, nav, shell, widgets
lib/features/ account, auth, bike, chats, deals, food, home, maps, market, notify, rent
test/       core_test.dart, widget_test.dart
tool/       prepare_android.sh, patch_android.py, android_proguard.pro, android_res/
android-keys/ (test keystore + README), firebase/ (README; google-services.json goes here)
```

### B.3 Startup

`main.dart`: `runZonedGuarded` → `ensureInitialized`, `FlutterError.onError` / `PlatformDispatcher.onError`
(log, keep running), portrait only, `runApp(NeighborApp)`, then `AppStore.instance.start()` and after it
`PushService.instance.start()`.

`app.dart`: `NeighborApp` = `AppScope(store)` around `MaterialApp` (title NeighborDoor, `navigatorKey`,
`scaffoldMessengerKey`, light/dark `buildTheme`, `ThemeMode.system`, home `_Root`). `_Root` picks by
`store.phase`: `starting` → `_Splash` (ring icon, wordmark, spinner); `loggedOut` → `LoginScreen`;
`live` → `ProfileScreen(first: true)` when loaded and the person has no location, else `Shell`. When the
phase changes it pops every route back to the root (and goes to the Home tab on logout).

### B.4 `core/`

| File | Contents |
|---|---|
| `config.dart` | `AppConfig.apiBase` (`--dart-define=API_BASE`, default `https://neighbor-app.onrender.com`), `radiusKm=3`, `maxOpen=5`, `helpEmail`, `appName`, `userAgent "NeighborAndroid/1.0"`, `api(path, query)` → `/v1…`, `web(path)`, `ws()` → `wss://…/v1/ws`, `upload(id)` |
| `api.dart` | `ApiException(code, message, status)` (`isAuthLost`, `isNetwork`), `errorWords` (friendly texts per code), `Api.instance` on `dart:io HttpClient` (15 s connect, 30 s request, 90 s upload). Headers `Authorization: Bearer <token>` + `X-Requested-With: neighbor`. GETs retry once after 600 ms on network errors. Status mapping like the web plus 429→`rate_limited`. Auth loss (except `/auth/*`) calls `onAuthLost`. `upload(bytes, kind, query, contentType)`, `download(fileId, maxBytes)` |
| `json.dart` | `asMap`, `asList`, `asStr` (control chars, trim, max), `asInt(v, def, lo, hi)`, `asDouble`, `asBool`, `asLat/asLng`, `idRe` / `fileIdRe` / `upiRe` (same regexes as the web), `okId`, `okFileId`, `okUpi`, `asId`, `fileIds`, `pickOf` |
| `format.dart` | `inr` / `groupIndian` (Indian grouping), `priceText`, `plural`, `ago`, `clock` (h:mm am/pm), `dateTime`, `dateOnly`, `fmtKm`, `fmtSize`, `fmtDur`, `etaLabel`, `timeLeftText` |
| `geo.dart` | `kmBetween`, `roadKmFor` (×1.3), `fareFor` (same formula as web `fare()`), `rideMinutes`, `GpsFix`, `GpsException(openSettings)`, `currentLocation()` (permission flow, 20 s, last-known fallback), `Geo.reverse` (cached) / `Geo.search` |
| `google_auth.dart` | `GoogleAuth.idToken(serverClientId)` — one `initialize`, `authenticate(scopeHint:['email'])`, cancel → null, always `signOut()` afterwards so the next login can pick another account |
| `prefs.dart` | `Prefs.instance`: one JSON file `prefs.json` in app support dir, writes debounced 400 ms via tmp+rename; `get/set/clear`, `stringSet/setStringSet`, `intMap`. Keys used: `seenThreads`, `savedItems`, `recentPlaces`, `push_off` |
| `media.dart` | `Uploaded`, `Media.pickPhoto` (camera/gallery chooser), `pickPhotos`, `pickPdf` (≤5 MB), `uploadPhoto/Pdf/Voice`, `openPdf` (gets a 10-min link via `POST /uploads/{id}/link` and opens it externally), `VoiceRecorder` (max 120 s), `VoicePlayer.instance` (downloads to temp, one at a time, `ValueNotifier<VoiceState>`) |
| `models.dart` | option lists identical to the web (`whenOptions`, `untilOptions`, `durOptions`, `condOptions`, `rentNeedOptions`, `ageOptions`, `condHint`, `vegLabels`, `etaOptions`, `stages`, `marketCats`, `kindInfo`) and the classes below |
| `store.dart` | `AppStore` (below) |

**Model classes** (all built with `parse()` that mirrors `cleanPost` & co.):

| Class | Key fields |
|---|---|
| `Post` | `id, kind, by, lat, lng, raw`; `at, dealAt, expiresAt, price, offerCount, status, area, title, details, helper, adminEdited, hasBill, offers, threads, track, pay, rating (int stars), drop, myDrop`; bike `toName, when, toLat, toLng, roadKm, rapido`; food `plates, until`; rent `dur, need`; sell `cond, cat, age, bill, neg, billPdf, photos, thumbs, was, renewedAt`; dish/order `items, veg, avail, fromDish, mode, cookedAt, pickup, delivery`; `seg, invite`. Getters `isRequest, isOrder, inDeal, dishLeft, dishFrom, payer, payee, currentStage, headline` |
| `Offer` | `price, eta, note, at` |
| `ThreadSummary` | `text, at, by` |
| `TrackStep` | `stage, at, note, eta, img` |
| `Pay` | `method (cash|upi|razorpay), state, amount, fee, ref, at, feePaid` |
| `Drop` | `landmark, lat?, lng?`, `exact`, `toJson()` |
| `DishItem` | `name, price, left, qty` |
| `SegInfo` | `plan, i, n, trip, tripTo, driver, offeredBy, pickAt, dropAt, door, vehicle` |
| `Person` / `Rep` | `nick, area, lat, lng, upi, rep{kind→(n, avg)}, payOnline` |
| `Me` | `id, nick, area, lat, lng, upi, phone, email, google, pinSet, isAdmin, paused`; `hasLocation`, `login` |
| `SiteConfig` | `adminName ('Karan' default), notice, feeNow, fee, adminUpi, online` |
| `Earnings` | `online, cash, fees, count, claimed, verified`, `due` |
| `Attachment` / `ChatMessage` | `id, kind, name, size, dur` / `id (int), by, text, at, att` |
| `Place` | `name, sub, label, full, lat, lng`, `areaLabel` |

**`AppStore`** (`ChangeNotifier` + `WidgetsBindingObserver`, singleton):

- Fields: `phase` (`starting|loggedOut|live`), `logoutReason`, `me`, `config`, `earnings`, `admins`, `posts`,
  `people`, `expiredRecent`, `_skew`, `online`, `loaded`, `lastPostAt` (shared 8 s gap), `_session` (incremented
  on login/logout so late responses are ignored).
- Streams: `notices` (`Notice(text, go:'tab[:sub]')`, shown by the Shell as toasts with an "Open" action),
  `messages` (live chat events), `ridesChanged`. `addLocalMessage()` echoes my own sent message.
- Session: `start()` (observer, load prefs, read token; no token → loggedOut; else `refresh()`; offline →
  live with empty data and keep retrying), `signedIn(token)` (store token, reset, load), `logout({reason,
  tellServer})` (POST `/auth/logout`, clear token/timers/socket/data), `_authLost` → logout with reason.
- Feed: `refresh()` (coalesced like the web, session-guarded, sets `online`), `scheduleRefresh(250 ms)`,
  `_apply()` (parse everything, then `_notifyChanges` from the second load on). Timers: poll every **45 s**
  while in the foreground.
- Realtime: `WebSocket.connect(AppConfig.ws(), headers: bearer)`, ping 25 s, backoff `2^tries` capped at 30 s,
  events `signed_out` → logout with reason, `message` → `messages` stream, `ride` → notice + `ridesChanged`;
  every event → `scheduleRefresh()`. Lifecycle: `paused/hidden` → close the socket (battery), `resumed` →
  refresh + reconnect.
- Helpers (port of the web's): `nowMs`, `canWrite`, `isAdminId`, `nameOf`, `reservedName`, `distTo`,
  `distToPoint`, `expired`, `timeLeft`, `doneAt`, `recentDone`, `visibleOthers`, `myPosts`, `post`, `feeDue`,
  `threadKey`, `markSeen`, `conversations()`, `unreadCount`, `_notifyChanges` (same toasts and order as the web).

### B.5 `ui/`

- `theme.dart`: `NColors` `ThemeExtension` with the web's tokens (`bg, surface, sunk, ink, muted, line, accent,
  onAccent, warn, bike, food, rent, sell`) plus `ok` and `danger`; `light`/`dark` constants (same hex values as
  the CSS); `kind(k)` (dish → food colour), `onKind`. `buildTheme(brightness)` → Material 3 theme (radius 14,
  filled inputs, 48 dp buttons, chips, NavigationBar 66 dp, sheet with drag handle, floating snackbars,
  segmented buttons). Access via `context.c` / `context.tt`. System fonts (the web fonts are not bundled).
- `nav.dart`: `AppNav.instance` (`ChangeNotifier`), `tabs = home, bike, food, rent, sell, chats`; `go(tab, sub:)`,
  `sub(tab)`, `setSub`, `index`. Inner tabs: food `ready|ask|sell`, bike `direct|seg`, sell `buy|sell`,
  home `offer|need`.
- `shell.dart`: `Shell` — AppBar (ring icon in section colour, "NeighborDoor" scaled to fit, area `ActionChip` →
  `ProfileScreen`, avatar with a red badge when a fee is due → `showAccountSheet`), a warning strip
  (connection lost + Retry, or paused), `IndexedStack` of the six screens (all stay alive), `NavigationBar` with
  section-coloured icons and an unread badge on Chats. Back on a non-Home tab goes to Home. Listens to
  `store.notices` and shows toasts with an "Open" action.
- `widgets.dart`: `navigatorKey`, `messengerKey`, `AppScope` (`InheritedNotifier`), `context.store`;
  `showToast` / `toast` (drawn in the navigator overlay so it shows above sheets; SnackBar fallback; 3–7 s by
  length); `runAction(context, fn, success:)` (toasts errors, schedules a refresh); `confirm()`; `showAppSheet`
  (scroll-controlled, safe area, keyboard inset, max 92 % height) + `SheetBody`; `AsyncButton` (spinner, no
  double tap); `kindIcon`, `KindBadge`, `avatarColor`/`Avatar` (same palette & hash as the web), `Pill`,
  `StatusPill` (unused, wording differs from the web), `EmptyState`, `SectionHeader`, `CopyRow`, `AuthImage`
  (`Image.network` with bearer headers), `openPhoto` (pinch zoom), `openLink`, `googleMapsDirections`,
  `ChoiceChips`, `FieldLabel`, `gap8/12/16/24`, `Hint`, `Banner2`, `Ticker` (rebuild every 30 s).

### B.6 `features/` — every file

| File | One line |
|---|---|
| `auth/login_screen.dart` | `LoginScreen` (Google button when `/auth/config` has a client id, phone → OTP code, dev code shown), back button steps back; `PinStep` (set/enter/forgot-by-email/reset; `POST /auth/pin` returns the bearer `token` → `store.signedIn`) |
| `auth/profile_screen.dart` | name, GPS or area search (rounded to 3 decimals ≈100 m), UPI ID → `PATCH /me`; `first:true` is the unskippable welcome step with a Log out button |
| `home/home_screen.dart` | Offering/Needs segmented tabs, admin notice, fee-due banner, confirm box, chips, offer/need rows (quick Accept), "Your activity" |
| `bike/bike_screen.dart` | Bike tab with Direct/Segmented inner tabs (auto-picks Segmented when a ride is in progress) |
| `bike/direct_ride.dart` | direct ride form (pickup/destination search + map, fare box ±₹5), my requests, neighbors' requests |
| `bike/seg_ride.dart` | segmented rides: invites, my journeys, plan search, plans, saved search, share-a-trip, my trips & matches |
| `bike/rides_api.dart` | typed shapes for `/rides` and `/rides/plan` (`GeoPoint, RideMatch, RideTrip, RideWant, PlanLeg, RidePlan, PlanResult`) and the `Rides` notifier |
| `bike/bike_card.dart` | ride card (web `postCard` for bike incl. segmented legs) and its status pill |
| `bike/bike_bits.dart` | shared bike helpers: `RidePoint`, `checkPostAllowed`, `isRideParty`, `postAction`, `WhenChoice/WhenField`, `GeoName` |
| `food/food_screen.dart` | Food tab, inner tabs ready/sell/ask with `autoFoodTab` |
| `food/food_ready.dart` | nearby dishes grid, my orders, `showDishSheet` (pick plates, pickup/delivery, drop, note → `/order`) |
| `food/food_sell.dart` | orders for my food, my listings, plates-left sheet, `DishForm` (photos, dishes, veg, timing, pickup/delivery) |
| `food/food_ask.dart` | "Ask someone to cook" form with private drop pin, my and neighbors' food requests |
| `food/food_card.dart` | food request/order card, `FoodExtras` (tracker, delivery, rating, my drop, offers) |
| `food/food_track.dart` | cooking tracker + ETA, cook's update sheet (stage/eta/note/photo), drop boxes, delivery map sheet, drop edit sheet |
| `food/food_common.dart` | `checkPostAllowed`, `markPosted`, `closeSheet`, `readIntField`, `DropPinField` (GPS / map pin), small cards |
| `rent/rent_screen.dart` | Rent tab: ask-to-borrow form (chips, duration, rent, need-within), my and neighbors' requests |
| `rent/deal_card.dart` | rent request / marketplace deal card + `WebStatusPill` (web `statusPill` wording) |
| `rent/post_rules.dart` | `checkPostAllowed` (with the 20-item marketplace limit), `intField`, `cut` |
| `market/market_screen.dart` | Buy (purchases, search, sort, category/Saved chips, grid) and Sell (new item, buyers' requests, deals, my items) |
| `market/market_cards.dart` | `ItemThumb`, `MarketCard`, `BuyerRequestCard`, `MyItemCard` |
| `market/item_sheet.dart` | item detail sheet (gallery, price, bill tile, seller, safety tips, actions), `SaveHeart`, price edit sheet |
| `market/sell_form.dart` | sell form (≤6 photos with cover, title, category, price/free, negotiable, condition, age, description, bill) |
| `market/saved.dart` | saved items in `Prefs 'savedItems'` + `savedRev` notifier |
| `chats/chats_screen.dart` | conversation list (unread dot, ticks every 60 s) |
| `chats/chat_screen.dart` | `openChat` (+ who-to-talk-to picker), chat page: messages (pull every 20 s + live), text/photo/PDF/voice, closed-chat bar, header actions, `showRideRoute` |
| `chats/chat_api.dart` | `sendChatMessage`, `sendAutoMessage`, `dealAction`, `aboutPost`, `eventFor`, 600 ms gap |
| `deals/offers.dart` | `acceptRequest` (incl. quick), `withdrawOffer`, `chooseHelper`, food offer sheet, `OffersList`, marketplace offer/accept sheets |
| `deals/pay_panel.dart` | `PayPanel` (cash/UPI/Razorpay, confirm/not received, app fee), `upiPaySheet`, `payOnline`, `showFeeSheet`, `RatePanel` |
| `deals/deal_bits.dart` | `forWhat`, `repText`, `distBetween`, `upiLink`, `UpiPayBody` (opens a UPI app; no QR on the phone) |
| `account/account_sheet.dart` | account menu (history, earnings, help, about, careers, profile, add Google, get paid online, notifications switch, PIN, admin panel link, log out) + PIN sheet |
| `account/history_screen.dart` | Order history page (`/me/history`), bill sheet, fee box, "Requests nobody took" → repost |
| `account/earnings_sheet.dart` | `EarningsCard`, earnings sheet with fee due (UPI link) |
| `account/payout_screen.dart` | Razorpay payout setup (`/me/payout`) |
| `account/person_sheet.dart` | public profile (`/people/{id}`) |
| `account/help_sheet.dart` | email, FAQ, Terms/Privacy links |
| `account/about_screen.dart` | About page with `CustomPainter` versions of the web's SVG art |
| `account/careers_screen.dart` | Careers page with notify toggle (`/me/careers`) |
| `account/account_bits.dart` | `pctText`, `mailtoUri`, `adminPanelUri`, `orderNo`, `openHistory`, `MenuRow` |
| `maps/place_search.dart` | `PlaceSearchField` type-ahead (recent places, debounced `Geo.search`, `PlaceAction` rows), `myPlace()` |
| `maps/place_picker.dart` | `pickPlace()` full-screen `flutter_map` picker (centre pin, 3 km circle, GPS, search, name) |
| `maps/map_bits.dart` | `osmTiles()`, attribution, `MapStop`, `RouteMap`, `AppLinks` |
| `notify/push.dart` | `PushService`: Firebase init (unavailable without `google-services.json`), permission, `PUT /push/device {kind:'fcm', token}`, retry after 2 min, on/off switch (`push_off`), foreground only shows `news`, taps open the chat or section (`_go`) |

### B.7 Admin on the phone

The app has **no admin panel**. `account_sheet.dart` shows an "Admin panel" row for admins that opens the
website (`adminPanelUri()` = `https://…/#admin`) in the browser.

---

## Part C · Keeping web and app in sync

- Same server, same `/v1` JSON API. Web authenticates with the `nb_session` cookie; the app with
  `Authorization: Bearer <token>` (token from `POST /auth/pin`, kept in secure storage). Both send
  `X-Requested-With: neighbor`. The app additionally uses `POST /uploads/{id}/link` (PDFs in an external viewer);
  the web additionally uses all `/admin/*` routes and `GET /push/config`.
- Same validation (regexes, clamps, option lists), same formulas (`fare`, `km`, road ×1.3), same colours, same
  texts (toasts from `notifyChanges`, `MESSAGES` ≈ `errorWords`, button labels), same polling (feed 45 s, chat
  20 s, debounce 250 ms) and the same "one toast per feed change" logic. Many app files name the web function
  they port (`statusPill`, `postCard`, `autoFoodTab`, `mkSheet`…).
- CLAUDE.md rule 3: every user-visible change goes into `web/index.html` **and** `mobile/lib/...` with the same
  wording and rules.

**`mobile/AGENTS.md` porting rules** (summary): edit only your feature folder (never `core/`, `ui/`, `pubspec.yaml`);
no new packages; analyzer clean (offline `/tmp/claude-0/tool/bin/fanalyze`, no device available); keep shared
stub signatures; plain English, `inr()`; no `print`, no needless `dynamic`, `const`, check `context.mounted`
after `await`; every mutating call via `AsyncButton` with errors as toasts (`runAction`); respect
`store.canWrite`. Section screens are bodies without their own AppBar (`RefreshIndicator` + list); web sheets →
`showAppSheet`, `.seg` → `SegmentedButton`, chips → `ChoiceChip`, toasts → `showToast`.

**Review checklist** (things the analyzer can't catch): layout (nested scrollables need shrinkWrap/Expanded;
no `Expanded`/`Spacer` in unbounded axes; `TextField`/`ListTile`/`DropdownButtonFormField` in a `Row` need
`Expanded`; long text in rows; 360 dp overflow; sized images); sheets must scroll, no `Expanded` inside, pop only
while open; unique `heroTag` on every FAB (IndexedStack keeps all tabs alive); `DropdownButton` value in items,
non-empty `SegmentedButton` selection, chip/slider values in range; state hygiene (`mounted` after awaits,
dispose controllers/timers/subscriptions/listeners, no work or `setState`/network in `build`); data shapes match
the Go handlers (null/empty, `asInt`/`asDouble`); behaviour and texts match the website.

---

## Part D · Testing

- `test/core_test.dart`: Indian rupee grouping; `fmtKm`, `fmtDur`, `etaLabel`; `fareFor(5)` = 63/55 (matches web);
  JSON readers on bad input; `okUpi`; `Post.parse` rejects unknown kind and a bike without destination, clears
  helper === poster, parses offers.
- `test/widget_test.dart`: `Pill`, `EmptyState`, `Hint` render in light and dark themes.
- CI (`.github/workflows/android.yml`, "NeighborDoor Android app"): prepare_android → `pub get` →
  `flutter analyze --no-fatal-infos --no-fatal-warnings` → `flutter test` → `flutter build apk --release
  --dart-define=API_BASE=https://neighbor-app.onrender.com` → artifact `neighbordoor-android-apk`
  (`neighbordoor-<version>-build<run>.apk`).
- Offline analysis: there is no Flutter/emulator in the agent VM. `fanalyze` writes
  `mobile/.dart_tool/package_config.json` from a local package registry (`/tmp/claude-0/tool/registry.json`, built
  by `regscan`) and runs `dart analyze`; this checks types/lints only — runtime behaviour must be verified by
  reading (the checklist above).
- Web has no unit tests in `web/`; the end-to-end check is `tools/e2e.py` (Playwright, server on :8080 in DEV_MODE).

---

## Part E · Inconsistencies and dead code found while reading (not fixed)

> All issues are also collected and ranked in [07-known-issues.md](07-known-issues.md).

1. App "Admin panel" opens `https://…/#admin`, but the website never routes `#admin` (initial-hash regex excludes
   it and there is no `hashchange` listener), so it lands on Home; logging in on the browser also logs the phone
   out ("one device at a time").
2. Web dead code: `composePay`, `pctAt` (and `cfg.feeLog`, never filled by `applyFeed`), `todayHTML`/`earnRow`,
   `earningsCard`, `claimPatch`, `photoSheet`, `TILE_KINDS`, `S.boards`, `api.loadDrops`; `itemCard` is only reached
   in a branch that `sell` never takes; `cfg.blocked`/`cfg.duesOk`/`cfg.hidden` are never filled from the feed, so
   `isBlocked()` is always false. CSS `.radar`/`.tiles` unused.
3. Web: `sw.js` posts `neighbor-push` only for non-news pushes, but the page only toasts `neighbor-push` when
   `kind === "news"` — that branch can never run (news always becomes a system notification).
4. Web `MESSAGES.toolarge` says "under 20 MB" while `shrinkImages` allows 25 MB.
5. App `StatusPill` in `ui/widgets.dart` is unused and its words ("Waiting", "In progress", "Done") differ from the
   web; features use `WebStatusPill`/`foodStatusPill` instead (AGENTS.md still advertises `StatusPill`).
6. Area fallback differs: web saves "My location" (and later auto-renames it via `fixAreaName`), the app saves
   "My area" and its `_needsAreaName` only checks empty / "Pin …", so neither client renames the other's fallback.
7. First-run gate differs: web forces the profile sheet until **nick and location** exist (`canDismiss`); the
   app's `_Root` checks only `me.hasLocation`.
8. Chat text limit: app `ChatMessage.parse` keeps up to 2000 chars, web `cleanMsg` 500 (both send ≤500).
9. App keeps `drop` on posts in any status; web keeps it only for accepted/done.
10. `checkPostAllowed` is copied three times in the app (`bike_bits`, `food_common`, `post_rules`) with slightly
    different behaviour (only the rent/market copy checks `canWrite` and the 20-item market limit).
11. `core/media.dart` imports `ui/widgets.dart` (core depending on ui).
12. App `AppConfig.userAgent` is "NeighborAndroid/1.0" while the app is 1.2.1.
13. Web has a Home "turn on notifications" card; the app asks for notification permission automatically right
    after login (no card).
15. Minor web texts: `dueBanner` reads "Your commission on completed online orders" when no admin UPI is set;
    `payoutSheet` shows `cfg.fee` while other places show `feeNow()`; the "pay-confirm" toast asks for an app
    fee whenever the method is UPI even if the fee is 0.
