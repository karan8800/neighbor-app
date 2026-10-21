# 04 · Ready home food (dishes), Marketplace, Files

Scope: post kinds `dish` (a cook's listing), food orders made from a listing (`food` posts with `fromDish`),
`sell` (secondhand marketplace), and uploaded files (photos, PDFs, voice notes).
Sources: `server/internal/app/{dish,market,files,posts,feed,sweep,validate}.go`, migrations `0001`, `0004`, `0005`, `0011`,
`web/index.html`, `mobile/lib/core/media.dart`, `mobile/lib/features/{food,market}/*`, `mobile/lib/features/deals/offers.dart`.

Rate limits below use `a.rl.allow(key, burst, perMin)` (token bucket in `limiter.go`).

---

## 1. Ready home food (`dish.go`)

### 1.1 Concept
A neighbour lists what they cooked today (photos, up to 8 dishes, price per portion, portions left). People within
3 km see it in the feed and order. An order becomes a normal **confirmed food deal** (`kind='food'`,
`status='accepted'`, buyer = poster, cook = helper), so cooking steps, chat, payment, history and app fee all reuse
the food-request flow.

### 1.2 Constants
| Name | Value | Where |
|---|---|---|
| `dishMaxItems` | 8 dishes per listing (also max entries in one order) | dish.go |
| `dishMaxPhotos` | 4 (min 1) | dish.go |
| `dishMaxQty` | 50 portions per dish (listing, `stock`, and cap when portions return on cancel) | dish.go |
| item price | ₹1 … ₹5,000 | `buildDish` |
| item name | `clean(name, 40)`, non-empty, unique case-insensitively | `buildDish` |
| title | ≥ 3 runes (`clean(title, 80)` in `createPost`) | |
| details | `clean(details, 300)` (stored by createPost; `buildDish` ignores its `details` param) | |
| `dishCookedAt` | `cookedAgo` ∈ {0, 30, 60, 120, 180} minutes | |
| `dishAvail` | `"1 hour"`=1h, `"2 hours"`=2h, `"4 hours"`=4h, `"Until tonight"`=`untilTonight()` | |
| `dishVeg` | `veg`, `nonveg`, `egg` | |
| per-order qty | 1 … 20 per dish | `placeOrder` |
| order total | ≤ ₹1,00,000 | `placeOrder` |
| open listings | `MaxOpenPerKind` = 5 open, unexpired `dish` posts per person | `createPost` |
| default TTL in `kinds` | `dish: 4h` (always overridden by `buildDish` ttl) | validate.go |

`untilTonight(now)`: 23:00 IST (fixed zone +05:30) today; if that is ≤ 2 h away, returns 2 h.

### 1.3 Creating a listing — `POST /v1/posts` with `kind:"dish"`
Request fields (createPost `in`): `title, details, items:[{name,price,qty}], photos:[fileId], cookedAgo, avail, veg,
pickup, delivery`. `price` from the client is ignored and replaced by the **lowest item price** (`minPrice`).

`buildDish(ctx, u, title, details, items, photos, cookedAgo, avail, veg, pickup, delivery)` validates in order and returns
errors (all 400): "Tell neighbors what you cooked." · "Add 1 to 8 dishes with a price." · "Every dish needs a name." ·
"Each dish name should be listed once." · "Each price must be between ₹1 and ₹5,000." · "Portions must be between 1 and 50." ·
"Add 1 to 4 photos of the food." · bad id → "One of the photos didn't upload. Please add it again." · not own image
or duplicate ids → "Use photos you uploaded yourself." · "Pick when it was cooked." · "Pick how long it's available." ·
"Mark it veg, non-veg or egg." · "Choose pickup, delivery or both.". Photo check: `uploads.user_id = me AND mime LIKE 'image/%'`
(inline query, equivalent to `ownPhotos`).

`extra` stored: `items:[{name,price,left}]` (left = qty), `photos`, `cookedAt` (ms, now − cookedAgo),
`veg, pickup, delivery, avail`. `expires_at = now() + ttl`. After insert, `markUsed(photos, public=true)`.
General createPost rules also apply: not paused, name+area set, open-limit 409 `limit`, post rate limit
`post:<uid>` (burst 1, 7.5/min ≈ one post per 8 s; spent only after validation).

### 1.4 Availability / expiry
- Feed shows others' posts with `status='open' AND NOT hidden AND expires_at > now()` within 3000 m (`feed`).
- The sweeper (`expireRequests`) only closes `bike/food/rent`; **dish listings stay `status='open'` after expiry** and simply
  disappear from others' feeds. The owner keeps seeing them (own posts with `status <> 'closed'`).
- Listing ends when the cook runs `close` (web "Remove") or it expires. Clients mark a listing "Sold out" when the sum of `left` is 0.

### 1.5 `placeOrder` — `POST /v1/posts/{id}/order`
Body: `{items:[{i, qty}], mode:"pickup"|"delivery", drop:{landmark,lat,lng}|null, note}`.
1. Paused → `errPaused`; no name/area → 400; rate limit `order:<uid>` burst 4, 12/min → `errRate`.
2. Transaction; `loadPost(..., forUpdate=true)` → **`SELECT … FOR UPDATE OF p` row lock** on the listing, so two buyers can't take the last plate.
3. Not `dish` or hidden → 404. Own listing → 400 "You can't order your own food.". `status <> 'open'` or expired → 409 `soldout`
   "This food is no longer available.". Cook paused → 409 `soldout` "This cook isn't taking orders right now.".
4. Distance buyer→kitchen > `RadiusMeters/1000 + 0.5` = **3.5 km** → 400.
5. `mode` must be pickup/delivery and offered by the listing → else 400 "The cook doesn't offer <mode> for this.".
6. 1…8 entries; each `i` in range and not repeated; `qty` 1…20; insufficient stock → 409 `soldout` ("X is sold out." /
   "Only N portions of X are left."). Stock is decremented in memory, total and plate count summed.
7. total > 100000 → 400. Delivery requires `cleanDrop` result (landmark ≤140 chars and/or pin within 10 km of the
   buyer, rounded to 5 decimals); none → 400 "Add a landmark or your location for delivery.".
8. `UPDATE posts SET extra = <listing with new left counts>` on the listing.
9. Insert the order post: `kind='food', status='accepted'`, `loc` = buyer's location, `area` = buyer's area,
   `title` = "2× Rajma, 1× Roti" (`clean(…, 80)`), `details = clean(note, 300)`, `price = total`, `helper_id = cook`,
   `deal_at = now()`, `drop_info = drop`, **`from_dish = listing id`**, `expires_at = now()+24h`.
   `extra = {plates: min(total portions, 20), until:"Within 1 hour", fromDish: listing public id, mode, items:[{name,price,qty}], photos: listing photos, veg}`.
10. Auto chat message in the order thread (sender = buyer, helper = cook):
    `🍲 New order: <title> · ₹<total> · Pickup` or `· Delivery[ to <landmark>]`, plus ` · Note: <note ≤200>`; capped at `MsgMaxLen` 500.
    (The `messages_push` trigger pushes it to the cook.)
11. Commit; `changed(listing, near=true)`, `changed(order)`. Response `{ok, id: <order public id>, total}`.

### 1.6 After ordering — normal food deal
- Order is `accepted` with `helper = cook` → cook posts cooking steps (`POST /posts/{id}/track`, cook only, stages
  `accepted→shopping→cooking→packing→ready→onway→delivered`, no going back, optional photo via `ownFile(img)` + `markUsed(private)`).
- Payment (`POST /posts/{id}/pay`): payer = order owner (buyer), payee = cook. Payee confirming marks the order `done`,
  writes "✅ Payment of ₹X received. Order completed. Thank you!". App fee = `round(amount × feePctNow/100)` only for UPI
  (and only while admin UPI is set); fee paid with `POST /posts/{id}/fee`. Razorpay online pay also available (other doc).
- Buyer may `done`, `rate`, `drop` via `postAction`; `close`/`reopen`/`choose` on an order → 400 "Use Cancel order for orders from a listing.".
- Order shows in "Your orders" (buyer) and "Orders for your food" (cook) while `accepted` or recently done.

### 1.7 `cancelOrder` — `POST /v1/posts/{id}/cancel-order`
- Locks the order. Must have `extra.fromDish` and caller must be buyer (`user_id`) or cook (`helper_id`) → else 404.
- `status` must be `accepted` → else 409 `state`. A payment row whose state is not `notreceived` → 409 `paid`
  "A payment is recorded on this order. Sort it out in chat first." (no row, or `notreceived`, may cancel).
- Sets order `closed`. If `from_dish` still exists and that listing is `open`: for each ordered item, find listing item
  **by name** and add `qty` back to `left` (capped at 50). Expiry is not checked.
- Chat message "❌ Order cancelled by the buyer." / "…by the cook.". `changed()` for both posts.

### 1.8 `stock` action — `POST /v1/posts/{id}/actions {action:"stock", left:[int]}`
Owner only (403 otherwise). Listing must be `dish` + `open` (409 "This listing is closed."). `left` length must equal
`items` length ("Update every dish."), each 0…50. Replaces `left` values; `changed(near=true)`.
For `dish` posts `postAction` allows only `close` and `stock` ("That doesn't apply to a food listing."). Offers on a dish
→ 404 (`putOffer`).

---

## 2. Marketplace (`market.go`, `posts.go`)

### 2.1 Constants
| Name | Value |
|---|---|
| `marketMaxPhotos` | 6 (min 1) |
| `marketMaxOpen` | 20 live listings per person (`open` and unexpired) → 409 `limit` "You already have 20 items for sale. Mark one sold or remove it first." |
| `marketTTL` | 30 days (also `kinds["sell"]`) |
| `marketRenewIn` | 7 days — renew allowed only when ≤ 7 days left (or already expired) |
| `marketCats` | `mobile, electronics, vehicle, furniture, home, fashion, books, kids, other` |
| `condOpts` | `Like new`, `Good`, `Fair` |
| `marketAges` | `Under 6 months`, `6-12 months`, `1-2 years`, `2-5 years`, `Over 5 years` |
| price | ₹0 (free) … ₹1,00,000 |
| title / details | title ≥ 3 runes, `clean(…, 80)`; details `clean(…, 600)` |

Client category labels (web `MKT_CATS`, mobile `marketCats`): 📱 Mobiles · 💻 Electronics · 🏍️ Vehicles · 🛋️ Furniture ·
🍳 Home & kitchen · ⌚ Fashion & watches · 📚 Books & sports · 🧸 Kids · 📦 Other. Condition hints: Like new "Barely used, no marks",
Good "Normal signs of use", Fair "Visible wear, works fine".

### 2.2 Create — `POST /v1/posts` with `kind:"sell"`
Fields: `title, details, price, cat, cond, age, neg, photos[], thumbs[], bill`.
`buildListing(ctx, u, title, price, listingIn)` checks: title, price range, cat, cond, age, 1–6 photos; if `thumbs` empty → thumbs = photos;
`len(thumbs) != len(photos)` → "Add the photos again."; `ownPhotos(photos)` (own images, no duplicates) and `ownPhotos(uniq(thumbs))`.
Optional `bill` → `ownFile(bill, "img","pdf")` else "Add the bill again (a photo or a PDF).".
`extra = {cond, cat, age, neg: neg && price>0, photos, thumbs, [bill, billPdf]}`.
Returns public files (photos + thumbs) → `markUsed(public=true)`; private (bill) → `markUsed(public=false)`.
`expires_at = now()+30 days`. `status='open'` until a buyer is chosen.

### 2.3 Buy requests (price offers) — `PUT /v1/posts/{id}/offer {price, eta, note}`
- Rate limit `offer:<uid>` burst 5, 20/min. Own post → 400. Hidden/segmented → 404.
- Not open or expired → 409 `taken` "This item isn't for sale any more.".
- `price` 0…100000 (server does not compare with asking price or `neg`); buyer must be within 3.5 km.
- Upsert into `offers (post_id, user_id)` (`note` ≤ 140). `sell` posts don't get the request-grace extension.
- Auto chat message from the buyer into their own thread: `🙋 I'd like to buy this for ₹X.` or (repeat) `🙋 I've changed my offer to ₹X.` + note.
  Sent with `sendAuto` (realtime `message` event to buyer and seller). No separate offer push for `sell` (the message push covers it).
- Withdraw: `DELETE /v1/posts/{id}/offer` (blocked if you are the confirmed helper).

### 2.4 Seller actions — `POST /v1/posts/{id}/actions`
Owner only (403). `price`, `renew`, `decline` are routed to `marketAction` (inside the `postAction` tx; non-sell → 400).

| action | Rules / effect |
|---|---|
| `price` | Only `open` (409 `state`). `price` 0…100000. Same price → no-op. **Was price:** `was = extra.was` or current price if 0; if new < was keep `extra.was = was`, else `was = 0`. New price 0 → `neg=false`. If the new price is lower than the current price: auto messages to everyone who messaged or offered (`SELECT DISTINCT helper_id FROM messages … UNION SELECT user_id FROM offers … LIMIT 100`): `📉 Price dropped to ₹X for "<title>".` or `🎁 "<title>" is now free.` (sender = seller). `changed(near=true)`. |
| `renew` | Only `open`. If more than 7 days left → 409 `early` "Your listing is live for N more days. Renew it in the last week.". Sets `expires_at = now()+30d`, `extra.renewedAt = now ms`. Works for already-expired open listings (this is the "relist"). |
| `decline` | Only `open`. `helper` = buyer public id; `DELETE FROM offers … RETURNING` → none → 409 `nooffer` "This request was already withdrawn.". Auto message to that buyer: `Sorry, I can't accept ₹X for this. You can send a new offer.` |
| `choose` (accept) | Generic: `open` required (expiry ignored for `sell`), buyer exists and not paused. Price = buyer's offer price if an offer exists, else asking price (allowed only if they offered or messaged). Sets `accepted, helper_id, price, deal_at`. Server sends **no** chat message or push for `sell`; the client sends "🎉 Deal! It's yours for ₹X. Let's fix a time and place to meet. You can pay by UPI or cash from Marketplace → Buy → Your purchases." (free: "🎉 It's yours, free! Let's fix a time and place to hand it over."). Others' chats then return 409 `chat_closed`. |
| `close` | Web/mobile "Sold", "Mark sold" and "Remove" all send `close` → `status='closed'` (blocked if payment confirmed). |
| `reopen` | "Sale fell through": only `accepted`, not if payment confirmed; deletes payment, clears helper. |
| `done` | Only `accepted` → `done` (used for free items, which have no payment panel). |
| `rate` | Not allowed for `sell`. |

Payment for `sell` is reversed: **payer = buyer (helper), payee = seller (owner)** (`postRow.payerID/payeeID`). Payee
confirmation marks the sale `done`. Profile counts (`history.go`): `itemsSold` = own `sell` posts with `status='done'`,
`forSale` = open, unhidden, unexpired.

### 2.5 Bill access rules
- Feed (`buildPosts`): any post with a bill gets `hasBill=true`; `bill`/`billPdf` are blanked unless the viewer is a party
  (owner, chosen buyer, admin view), has an offer on it, or has a chat thread on it.
- File (`uploadAccess`): bill readable by the uploader, admins, and for a non-hidden `sell` post whose `extra.bill` = id:
  owner, helper, anyone with an offer, anyone with a message thread (`m2.helper_id = viewer`). Indexed by `posts_bill_idx`.

### 2.6 Automatic chat messages (summary)
| Trigger | Text | Thread / sender |
|---|---|---|
| dish order | `🍲 New order: … · ₹… · Pickup/Delivery[ to …][ · Note: …]` | order, buyer |
| cancel order | `❌ Order cancelled by the buyer/cook.` | order, canceller |
| buy request | `🙋 I'd like to buy this for ₹X.` / `🙋 I've changed my offer to ₹X.` + note | buyer's thread, buyer |
| price drop | `📉 Price dropped to ₹X for "T".` / `🎁 "T" is now free.` | each interested buyer, seller |
| decline | `Sorry, I can't accept ₹X for this. You can send a new offer.` | that buyer, seller |
| accept (client) | `🎉 Deal! …` / `🎉 It's yours, free! …` | chosen buyer, seller |
| payment confirmed | `✅ Payment of ₹X received. Order completed. Thank you!` | helper thread, payee |

`rupees(n)` formats Indian grouping (₹1,23,456).

### 2.7 Saved items (client-only)
Web: `localStorage["neighbor:savedItems"]` (JSON array, `savedSet()` keeps first 200 valid ids), `toggleSaved(id)`.
Mobile: `features/market/saved.dart` — `Prefs` key `savedItems`, `savedSet()` (≤200), `toggleSaved()` drops the oldest
beyond 200, `savedRev` ValueNotifier for redraws. Both stores show a toast `📉 Price drop: "T" is now ₹X.` when a
listing the user saved or offered on gets cheaper (web `notifyChanges` ~line 4651; mobile `store.dart` ~line 489).

---

## 3. Files (`files.go`)

### 3.1 Upload — `POST /v1/uploads?kind=photo|pdf|voice[&name=bill.pdf][&dur=12]`, body = raw bytes
| kind | max (`fileRules`) | sniff (`sniffFile`) → stored MIME | error |
|---|---|---|---|
| `photo` (default) | 4 MB (`4<<20`) | `http.DetectContentType` ∈ `image/jpeg`, `image/png`, `image/webp` | "Please choose a photo (JPG, PNG or WebP)." |
| `pdf` | 5 MB | starts with `%PDF-` → `application/pdf` | "That isn't a PDF file." |
| `voice` | 2 MB | EBML `1A45DFA3` → `audio/webm`; `ftyp` at byte 4 → `audio/mp4`; `OggS` → `audio/ogg` | "That voice note couldn't be read. Record it again." |

- Paused → `errPaused`; rate limit `upload:<uid>` burst 16, 30/min; body read via `LimitReader(max+1)`; empty → 400;
  too big → 413 `toolarge` with the label ("…under 4 MB." / "…under 5 MB." / "…under 2 minutes.").
- Daily quota `uploadDailyBytes` = 60 MB per user per rolling 24 h (sum of `size_bytes`) → 429 `quota`.
- PDF name: `cleanFileName(name)` — base name, `/ \ " < >` and control chars → `_`, extension stripped, ≤50 runes, default
  `document`, then `.pdf`. Voice: `dur = clamp(atoi(dur), 1, 120)` (`voiceMaxSec`, client-reported, not verified).
- **No server-side image processing or thumbnails.** Clients resize; marketplace thumbnails are a second, smaller upload.
- id = `randToken(20)` → 32 chars `[a-z2-7]` (`uploadIDRe`).
- Storage (`UPLOAD_STORE`, default `db`; config rejects other values): `db` → row in `upload_data(id, data BYTEA)`;
  `disk` → file `UPLOAD_DIR/<id>` (default `./uploads`, mode 0640; dir created 0750 in `New`). Both inside one tx with the `uploads` insert.
- Response `{ok, id, k: img|pdf|voice, n: name, s: size, d: dur}` (`fileKindOf(mime)`).

### 3.2 Serving — `GET /v1/uploads/{id}` (outside `requireUser`, session still loaded)
`getUpload`: invalid id → 404; no session → try `?k=` signed link; still none → 401. `uploadAccess` false → 404.
`uploadAccess(id, u)` allows when any of:
1. uploader (`up.user_id`) or admin;
2. `up.public` (listing photos/thumbs of dish & sell) — any logged-in user;
3. a `track_updates.photo` on a post where the viewer is owner or helper;
4. a message attachment (`messages.att`) on a post where viewer is the poster or that thread's helper;
5. the marketplace bill rule (§2.5).

`serveUpload`: reads `upload_data` first, falls back to disk (`UPLOAD_STORE=disk` or legacy files). Headers:
`Content-Type` = stored mime; `Cache-Control: private, max-age=604800, immutable`;
`Content-Security-Policy: default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'; sandbox`;
PDF → `Content-Disposition: attachment; filename="<ascii>"; filename*=UTF-8''<escaped>` (default `document.pdf`),
otherwise `inline`. Served with `http.ServeContent` (Range requests for audio on phones).

### 3.3 Signed file links — `POST /v1/uploads/{id}/link` (auth required)
For opening a PDF in another app. Requires `uploadAccess`. `fileLinkTTL` = 10 min. `k = "<uid>.<exp>.<sig>"`,
`sig = hex(HMAC-SHA256(OTP_PEPPER, "upl|<id>|<uid>|<exp>"))`. Returns `{url:"/v1/uploads/<id>?k=…", expiresIn:600}`.
`userFromFileLink` checks 3 parts, not expired, `exp` ≤ now+11 min, constant-time compare, then loads the user's role;
access is re-checked with `uploadAccess` on every request.

### 3.4 Helpers
- `ownFile(uid, id, kinds…)` → `attJSON{id,k,n,s,d}` of the user's own upload whose kind is in `kinds`; errors "That file isn't available. Attach it again." / "That type of file can't be used here.".
- `ownPhotos(uid, ids)` → all ids valid, unique, own, `image/*`.
- `markUsed(q, uid, ids, public)` → `UPDATE uploads SET used=TRUE, public = public OR $3` (own files only). Called by createPost (dish photos public; sell photos+thumbs public, bill private), sendMessage (private), addTrack (private).
- `attLabel(mime, dur, body)` → chat-list preview `📷 Photo` / `📄 PDF` / `🎤 Voice message (m:ss)` / `📎 File` (body replaces the word). Push trigger (0011) uses `📷 Photo · body`, `🎤 Voice message`, `📄 <name> · body`.
- `messages.att` (one file per message; body may then be empty; `messages_body_check`).

### 3.5 Janitor
`janitor` starts with `go a.janitor(ctx)`: first run after 1 min, then every hour. `cleanUploads` deletes up to 500
uploads per run where `NOT used AND created_at < now() - 1 day AND not referenced by messages.att`, then `os.Remove`s the
disk file; `upload_data` rows go via `ON DELETE CASCADE`. Files from before migration 0005 count as used.

---

## 4. UI

### 4.1 Web (`web/index.html`)
Food page `foodHTML()` (~l.1674): tabs `ready | sell | ask` (`pickFoodTab`, `setFoodTab`, `autoFoodTab` opens Sell if
the user has accepted orders as cook, else Ready if they have orders, else Ask if they have a live cook request).
- **Ready**: "Your orders" (`postCard` of own orders, accepted or recently done), grid `#dishList` of `dishCard(p)`
  (first photo, `+N`, veg dot, Sold out tag, name · distance, "Cooked … ago", first 3 items, "from ₹min", plates left,
  Pickup/Delivery pills), sorted available-first then newest `cookedAt`. Tab counter = listings with plates left.
- **Order sheet** `dishSheet(pid)`: photo strip, cooked/available-till pills, items with steppers (max `min(left, 20)`),
  mode radios, delivery landmark (≤140) + GPS/map pin (`readDrop`), note (≤200), button "Place order · N plates · ₹T",
  chat button. Own listing → switches to Sell with a toast.
- **Sell your food** form `bindDishForm()`: 1–4 photos (`shrinkImage` 1280 px / q 0.82, uploaded immediately via
  `ASSETS_API.upload` = `kind=photo`), title ≤80, description ≤300, item rows (name ≤40, price 1–5000, plates 1–50,
  default 5, max 8 rows), type chips (Veg default), Cooked (0/30/60/120/180), Available for (default "2 hours"),
  pickup (checked) / delivery. Below: "Orders for your food", "Your food listings" (`myDishCard`: Live/Sold out/Expired,
  order count, Update plates → `stockSheet`, Remove → `close`; buttons only while live).
- Order cards (`postCard`) show "Cancel order" when `fromDish`, accepted, and no payment or `notreceived`.

Marketplace (`marketHTML`, ~l.2496): tabs Buy / Sell (auto Sell if there are buyer requests).
- **Buy**: "Your purchases" (deals where I'm the buyer), search (debounced 150 ms, `normQ` over title, details, category, condition),
  sort Newest / Nearest / Price low→high / high→low (fresh = `renewedAt || at`), category chips with counts
  (+ ❤️ Saved when any), grid `mkCard` (thumb, photo count, "Price drop"/"Free" tag, price with struck `was`,
  condition · distance, age, "You offered ₹X", heart).
- **Item sheet** `mkSheet`: swipe gallery + dots, lightbox, price, `% off`, Negotiable/Fixed, condition, age, posted,
  bill tile (PDF `<a download>`; photo opens viewer) or "Bill available" note, seller card, safe-deal tips, actions by state
  (mine → manage; buyer of an accepted/done deal → Pay/details; not live → "Listing expired"/"Sold"; has offer →
  Change offer / Withdraw; else Make an offer / Ask for it).
- **Offer sheet** `mkOfferSheet`: price 1…100000 with suggestions (full, −5/−10/−15 % rounded to ₹50), fixed-price warning, note ≤140; free → price 0.
- **Sell**: "Sell something" → `mkFormSheet` (1–6 photos; each decoded once by `shrinkImages(file, [[1280,0.82],[480,0.72]])`,
  big and thumb uploaded in parallel; tap = make cover; title, category chips, price 1…100000 or "Give it away for free",
  negotiable (default on), age select, condition (default Good), description ≤600 with counter, bill photo
  (`shrinkImage` 1800 / 0.85) or PDF ≤5 MB). "Requests from buyers" (`reqRow`: Accept → `mkAcceptSheet`, Chat, Decline),
  "Deals in progress", "Your items" (`myItemCard`: Live/Expired, requests, chats, days left, View, Edit price
  (`mkPriceSheet`), Renew 30 days (shown when expired or ≤7 days), Chats, Sold, Remove).
- `checkPostAllowed(kind)`: area set, 8 s `POST_GAP`, open limit 20 for sell / `MAX_OPEN` (5) otherwise.

Files on web: `shrinkImages` (rejects non-image or >25 MB input; fixes EXIF orientation via `createImageBitmap`; white
background JPEG; each output must be ≤4 MB); `uploadFile(blob, kind, q)`. Chat composer: photo or PDF (≤5 MB) uploaded on
pick, then sent as `att`; voice via `MediaRecorder` (prefers `audio/mp4` → webm/opus → ogg, 32 kbps, auto-stop at 120 s,
min 1 s, blob ≤2 MB, needs https); `attHTML` renders image button, PDF link with `download`, voice player
(`voiceToggle`, one at a time).

### 4.2 Mobile (`mobile/lib`)
- `features/food/food_screen.dart`: `FoodScreen` with `SegmentedButton` ready/sell/ask, `autoFoodTab` (same rule as web),
  sub-tab via `AppNav.sub('food')`.
- `food_ready.dart`: `nearbyDishes`, `myDishOrders`, `FoodReadyPane` (Wrap grid 2 cols, 3 at ≥560 dp), `VegMark`,
  `DishCard`, `showDishSheet`/`_DishSheet` (steppers capped at min(left,20), ChoiceChips for mode, `DropPinField`,
  note ≤200, posts `/posts/{id}/order`).
- `food_sell.dart`: `sellerOrders`, `myDishes`, `FoodSellPane` (form first when nothing else), `_MyDishCard`
  (Update plates → `_StockSheet`, Remove with confirm), `DishForm` (≤4 photos via `Media.pickPhoto`/`pickPhotos`,
  item rows ≤8, price field max 4 digits, plates max 2 digits, same validations and body as web).
- `food_card.dart`: `foodStatusPill`, `FoodExtras` (tracker, delivery box, rating), `FoodPostCard` (Mark done, Remove,
  Make/Edit offer, Withdraw, Chat, Cancel order with confirm dialog).
- `food_common.dart`: `markPosted`, `openAreaSetup`, `closeSheet`, `checkPostAllowed` (food version, limit 5),
  `readIntField`, `FoodHeading`, `FoodCard`, `PinValue`, `readDrop` (pin within 10 km), `DropPinField`, `ActRow`, `smallButton`.
- `features/market/market_screen.dart`: `myRequests`, `MarketScreen` (Buy/Sell segments with counts, search ≤60,
  sort popup, category FilterChips incl. Saved, 2-column rows of `MarketCard`; Sell pane: "Sell something" card,
  `BuyerRequestCard`s, `DealCard`s, `MyItemCard`s).
- `market_cards.dart`: `freshAt`, `ItemThumb`, `MarketCard`, `BuyerRequestCard` (Accept → `marketAcceptSheet`, Chat,
  Decline), `MyItemCard` (View, Edit price, Renew, Chats, Sold/Remove = `close`).
- `item_sheet.dart`: `SaveHeart`, `showItemSheet`/`_ItemSheet` (same states as web), `_Gallery` (PageView + dots),
  `_BillTile` (PDF via `Media.openPdf`, photo via `openPhoto`), `showPriceSheet`. `showPurchases` notifier.
- `sell_form.dart`: `showSellForm` (uses `rent/post_rules.dart` `checkPostAllowed`, sell limit `marketMaxOpen`), ≤6 photos,
  cover reorder, bill photo/PDF picker, price ≤6 digits, sends **`thumbs: []`** (server falls back to full photos).
- `features/deals/offers.dart`: `marketOfferSheet`, `marketAcceptSheet` (choose + client auto message via `sendAutoMessage`).
- `core/media.dart`: `Uploaded.parse` (`id,k,n,s,d`); `Media.pickPhoto` (camera/gallery sheet) and `pickPhotos` — resized by
  `image_picker` to max 1600×1600, quality 80; `pickPdf` (file_selector, ≤5 MB check); `uploadPhoto` (content type guessed
  from magic bytes), `uploadPdf` (name ≤60), `uploadVoice` (`audio/mp4`); `openPdf` → `POST /uploads/{id}/link` then
  `launchUrl(externalApplication)`. `VoiceRecorder`: AAC-LC `.m4a`, 48 kbps, 22.05 kHz, mono, `maxSeconds` 120, <1 s → null.
  `VoicePlayer.instance`: one note at a time, downloads via `Api.download(maxBytes 4 MB)` to a temp file, `VoiceState` notifier.
  Images are shown with `AuthImage(fileId)` (token header).

---

## 5. Database

### 5.1 `uploads` (0001, 0004, 0005)
| column | type / default | notes |
|---|---|---|
| `id` | TEXT PK | 32-char base32 token |
| `user_id` | BIGINT → users ON DELETE CASCADE | uploader |
| `mime` | TEXT | sniffed |
| `size_bytes` | INTEGER | |
| `created_at` | TIMESTAMPTZ now() | |
| `public` | BOOLEAN FALSE (0004) | listing photos readable by any logged-in user |
| `name` | TEXT '' (0005) | PDF display name |
| `dur_s` | INTEGER 0, CHECK 0–600 (0005) | voice seconds |
| `used` | BOOLEAN, added DEFAULT TRUE then default FALSE (0005) | janitor key |

Indexes: `uploads_unused_idx (created_at) WHERE NOT used`, `uploads_user_idx (user_id, created_at DESC)`.

### 5.2 `upload_data` (0005)
`id TEXT PK REFERENCES uploads(id) ON DELETE CASCADE`, `data BYTEA NOT NULL`.

### 5.3 Related columns
- `messages.att TEXT REFERENCES uploads(id)` (no ON DELETE), index `messages_att_idx (att) WHERE att IS NOT NULL`;
  `messages_body_check`: body ≤ 500 and (body ≥ 1 or att not null).
- `track_updates.photo TEXT ''` (no FK).
- `posts.kind` CHECK widened to include `dish` (0004). `posts.from_dish BIGINT REFERENCES posts(id) ON DELETE SET NULL`
  + `posts_from_dish_idx (from_dish) WHERE from_dish IS NOT NULL` (0004).
- `posts_bill_idx ((extra->>'bill')) WHERE kind='sell' AND extra ? 'bill'` (0005).
- `posts.price` CHECK 0–100000; `posts.extra` JSONB holds all per-kind fields.

### 5.4 `posts.extra` keys (`postExtra` in feed.go)
| Kind | Keys |
|---|---|
| dish listing | `items[{name,price,left}]`, `photos[]`, `cookedAt` (ms), `veg`, `pickup`, `delivery`, `avail` |
| order (`food`) | `plates`, `until`, `fromDish` (public id), `mode`, `items[{name,price,qty,left:0}]`, `photos[]`, `veg` |
| sell | `cat`, `cond`, `age`, `neg`, `photos[]`, `thumbs[]`, `bill`, `billPdf`, `was`, `renewedAt` (ms) |

Feed adds `hasBill` (bool) and blanks `bill/billPdf` for viewers without access.
