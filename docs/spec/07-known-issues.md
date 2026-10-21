# 07 · Known issues and backlog (found while documenting, v29)

These came out of a full read of the code on 21 Oct 2026. **None of them is fixed yet.** Each one should be confirmed
in the code, fixed with a test, and then deleted from this list. They are ordered by how much they matter.

## A. Money and security (fix first)

| # | Issue | Where |
|---|---|---|
| A1 | **The online commission ignores the "no admin UPI = no fee" rule.** `payOnline` uses `cfg.FeePct`; every other place uses `feePctNow()` (0 while the admin UPI is empty). | `razorpay.go: payOnline` |
| A2 | **Double payment is possible.** `finishOnline` doesn't check that the deal is still with the same payee, or that a cash/UPI payment wasn't confirmed meanwhile (unpaid orders are reused for 6 h, pay links last 30 min). The `payments` row is overwritten. | `razorpay.go: finishOnline` |
| A3 | **App fees can be paid twice.** `POST /me/dues` raises `dues_claimed` without marking orders `fee_paid_at`, so the order history still says "Pay now" and `payFee` adds the same fee again. | `auth.go: claimDues`, `posts.go: payFee` |
| A4 | **Duplicate Razorpay linked accounts.** The "already has an account" check in `setPayout` isn't inside a transaction or lock, so two quick PUTs can create two. | `razorpay.go: setPayout` |
| A5 | **The Razorpay v2 account calls may not match Razorpay's real Route onboarding** (stakeholder/product-configuration steps; `created` treated as ready). They are tested only against the fake. Test in Razorpay **test mode** before going live. | `razorpay.go: setPayout, rzpReady` |
| A6 | **The client IP can be spoofed.** With `TRUST_PROXY=true`, `clientIP` takes the *leftmost* `X-Forwarded-For` value, which the client controls, so per-IP limits can be dodged. Use the rightmost address that isn't a proxy. | `app.go: clientIP` |
| A7 | **The admin PIN and the login PIN are the same column (`users.pin_hash`).** Admin "Turn off PIN" or a recovery code wipes the login PIN; `PUT /admin/pin` replaces it. Use separate columns (or drop the admin PIN, since every login already needs a PIN). | `admin.go`, `loginpin.go` |
| A8 | **The migration lock can stay held.** The advisory lock and unlock run on the pool rather than one connection, so the unlock may hit another connection and leave the lock held for minutes, blocking a second server from starting. | `db.go: Migrate` |
| A9 | **Requests can be kept alive forever.** Every offer, including edits, adds 15 minutes to the expiry. | `posts.go: putOffer` |
| A10 | **No 3 km check on actions.** Offers on bike/food/rent requests, sending messages and choosing a helper don't check distance (only marketplace offers do). The feed is the only guard. | `posts.go` |
| A11 | **Market offer prices aren't checked against the item.** A ₹0 offer works on a paid item, and a paid offer on a free one. | `posts.go: putOffer` (sell) |
| A12 | **Listing photos stay public forever**, even after the listing is closed or hidden by the admin. | `files.go: uploadAccess` |
| A13 | **Voice uploads accept any MP4** (a video too), and the clip length comes from the client unchecked. | `files.go: upload` |

## B. Wrong behaviour

| # | Issue | Where |
|---|---|---|
| B1 | **Reopen keeps the old cook's steps.** "reopen" deletes the payment but not `track_updates`, so a new cook sees old steps and can't post earlier ones. It also silently deletes a payment marked "paid" but not yet confirmed. | `posts.go: postAction` |
| B2 | **Helpers can't read closed chats.** `threadFor` returns 404 for non-owners on closed posts, so a cook can't see "Order cancelled". | `posts.go: threadFor` |
| B3 | **Expired food listings and market items are never closed by the sweeper**, and the owner has no Remove button for them. The 90-day purge skips them too. | `sweep.go: expireRequests` |
| B4 | **Renew skips the 20-live-listings limit.** | `market.go` / `posts.go` renew |
| B5 | **"Sold" does the same as "Remove" (`close`)**, so items sold outside the app never count in `itemsSold`. | web + mobile market |
| B6 | **Accepting a buyer sends no server chat message.** The comment says the market sends one, but `marketAction` has no `choose` case; the "Deal!" message comes from the client. | `market.go` |
| B7 | **Order `plates` is capped at 20** although one order can hold 160 portions; every order gets `until: "Within 1 hour"`. | `dish.go: placeOrder` |
| B8 | **Ride bookings:** the same trip can be booked twice (no duplicate check in `bookRide`); the open-legs limit is checked outside the transaction; relative times ("In 15 min") shift at booking; a leg can be accepted after its pick-up time. | `rides.go` |
| B9 | **Ride legs use up the 5 direct-ride request limit.** | `posts.go: createPost` |
| B10 | **Trips:** the open-trip limit counts only trips that left within 1 h, but trips stay open 3 h, so a rider can have more than 3. Trips always start at the home area (the clients never send `from`). | `rides.go: createTrip` |
| B11 | **Saved ride searches never send a push**, only a realtime event, so a closed app misses it. | `rides.go` |
| B12 | **Push is send-at-most-once.** Claimed outbox rows are deleted before sending, so a failed send is lost; an FCM-registered phone looks "on" even when `FCM_SERVICE_ACCOUNT` is missing. | `push.go` |
| B13 | **Wrong or misleading texts:** "between 1 and 200 km" (real minimum 0.8 km for journeys, 1 km for trips); "between now and tomorrow" (real limit 20 h); "under 20 MB" (code allows 25 MB); About says every account is a verified phone (Google-only accounts aren't); fee-due banner wording when no admin UPI. | `rides.go`, web |
| B14 | **Reverse-geocode misses are cached for 7 days**, so that spot stays "Pinned spot"; the geo cache is cleared all at once at 20,000 entries. | `geo.go` |
| B15 | **The reserved-name check differs.** The server refuses any nick containing "admin" (for example "Badminton Raj"); the clients check only the whole word. | `auth.go` |
| B16 | **Paused users can't settle fees in the clients**, though the server allows it (`canWrite` disables the buttons). | web + mobile |
| B17 | **The mobile "Admin panel" button logs the phone out** (one device at a time), and the website ignores `#admin`. | mobile account sheet, web routing |
| B18 | **Other server leftovers:** `history.go` hard-codes 3500 m instead of `RadiusMeters`; `forgotPin` has no per-IP limit; linking Google silently replaces an existing `google_sub`. | various |

## C. Web and app differ (make them the same)

| # | Difference |
|---|---|
| C1 | Web never shows "N cooks have offered" (it counts hidden offers); mobile uses `offerCount`. |
| C2 | Mobile market listings send no thumbnails (full 1600 px photos in the grid); web makes 480 px thumbs and 1280 px photos. |
| C3 | First-run gate: web needs a name and location; mobile only a location. The area fallback is "My location" on web and "My area" on mobile. |
| C4 | The trip form has a Note on mobile but not on the web; the web fare preview uses unrounded km. |
| C5 | Chat text: 2000 characters kept on mobile vs 500 on the web. The delivery spot is kept in any status on mobile vs only accepted/done on the web. |
| C6 | Notifications: web has a Home "turn on" card; mobile asks right after login. The `sw.js` foreground toast never fires (non-news is forwarded but only news is shown). |
| C7 | Food card buttons differ (Edit + Withdraw on mobile; Remove asks first on mobile only). Saved items: past 200, web drops the newest, mobile the oldest. Mobile `myRequests` doesn't skip hidden posts or blocked users. |
| C8 | Web accepts a UPI/fee reference only if it is 6–30 characters; the server allows 0–30. |

## D. Clean-up (no user impact)

- **Dead web code:** `todayHTML`, `earnRow`, `composePay`, `pctAt`, `claimPatch`, `checkPay`, `earningsCard`, `photoSheet`, `TILE_KINDS`, `S.boards`, `api.loadDrops`, the unreachable `itemCard` branch, and the `.radar`/`.tiles` CSS. `cfg.feeLog`, `blocked`, `duesOk` and `hidden` are never filled, so `isBlocked()` is always false.
- **Dead server code:** `PostGap` in `validate.go`; `verifyOnline` reads `k` but never checks it; `buildDish` takes an unused `details` argument.
- **Mobile:**
  - `StatusPill` is unused, and its wording differs.
  - `checkPostAllowed` is copied three times.
  - `core/media.dart` imports `ui/widgets.dart`.
  - The user agent says `NeighborAndroid/1.0`.
- **Docs and CI:**
  - The Makefile `.PHONY` lists a missing `web` target, and `make run` doesn't set `ADMIN_PHONES` (the e2e admin step needs it).
  - There is no CI for the Go server; adding a workflow with a PostGIS service would be easy.
  - CI never sets the `NEIGHBOR_UPLOAD_*` variables, so every APK uses the test key (fine until the Play Store).
- **Audit logs:** login rows store the numeric user id; action names mix styles (`payout.added` vs `push_broadcast`).
