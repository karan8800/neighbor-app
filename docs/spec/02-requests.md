# 02 · Request / deal engine, feed and realtime

Scope: direct **bike** rides, **food** requests ("cook for me"), **rent** (borrow) requests, the deal flow they share
(offers → choose → track → pay → rate), chats, expiry sweeps, `GET /v1/feed` and the WebSocket hub.
Marketplace (`sell`, `market.go`), home-food listings/orders (`dish`, `dish.go`), segmented rides (`rides.go`,
`rideplan.go`) and Razorpay (`razorpay.go`) are covered in other spec files; they are mentioned here only where
they touch the shared code.

Server code: `server/internal/app/posts.go`, `feed.go`, `sweep.go`, `hub.go`, `limiter.go`, `validate.go`,
`push_events.go`, `market.go` (`sendAuto`, `rupees`), `httpx.go` (errors). Every error message below is shown to the
user verbatim (`errf` / `badRequest` = 400 `bad_request` / `conflict(code,…)` = 409).

---

## 1. Posts

### 1.1 Kinds and statuses

| Kind | Meaning | Default TTL (`validate.go: kinds`) | Expires by sweep? |
|---|---|---|---|
| `bike` | "Take me to X" (direct ride). Segmented-ride legs are also `bike` posts with `extra.seg` | `requestWindow` = 30 min | yes |
| `food` | "Cook X for me" request; also orders placed from a dish listing (`extra.fromDish`) | 30 min | yes (orders are created `accepted`, so never) |
| `rent` | "I need to borrow X" | `rentNeed[need]` (30 min/1/2/3 h) | yes |
| `sell` | Marketplace listing (`market.go: buildListing`) | 30 days (`marketTTL`) | no (hidden by `expires_at > now()` in feed) |
| `dish` | Home-food listing (`dish.go: buildDish`) | 4 h default (buildDish returns ttl) | no |

`isRequest(kind)` (`sweep.go`) = bike | food | rent.

Statuses (DB CHECK): `open` → `accepted` (a helper was chosen; `helper_id`, `deal_at` set) → `done` (`done_at` set) ;
`closed` = removed by owner, expired by sweep (`expired_at` set too), cancelled order/ride, or admin close.
Extra flags: `hidden` (admin hide, invisible to everyone but admin), `admin_edited`, `expires_at`, `expired_at`.
"Expired" in the UI = `status='open' && now > expiresAt` (clients use `serverTime` skew); after the sweep it becomes
`closed` + `expired_at`.

### 1.2 `postRow` (`feed.go`) and `postExtra`

`postRow`: ID, PublicID (`p_` + 16 base32 chars), UserID, OwnerPub, Kind, Status, Lat/Lng (from `loc` geography),
Area, Title, Details, Price, Extra (`postExtra`), HelperID/HelperPub, DealAt, Drop (raw JSON of `drop_info`),
Rating, Hidden, AdminEdited, ExpiresAt, CreatedAt, UpdatedAt. Helpers: `payerID()` (sell → helper, else owner),
`payeeID()` (sell → owner, else helper), `inDeal()` = status accepted|done AND helper set.
`loadPost(ctx, q, publicID, forUpdate)` validates `publicIDRe` (`^[a-z]_[a-z2-7]{10,32}$`), `FOR UPDATE OF p` in tx.

`postExtra` (JSONB `extra`, all `omitempty`): bike `toName, toLat, toLng, roadKm, rapido, when`; food `plates, until`;
rent `dur, need`; sell `cond, cat, age, neg, thumbs, bill, billPdf, was, renewedAt`; dish/order `items[{name,price,left,qty}],
photos, cookedAt, veg, pickup, delivery, avail, fromDish, mode`; segmented `seg{plan,i,n,trip,tripTo,driver,offeredBy,
pickAt,dropAt,door,vehicle,declined}, invite`. `postExtra` is embedded into the post JSON, so these appear top-level.

### 1.3 `POST /v1/posts` — `posts.go: createPost`

Body fields: `kind,title,details,price,lat,lng,area,toName,toLat,toLng,when,plates,until,dur,need,cond,drop` + dish
(`items,photos,cookedAt,avail,veg,pickup,delivery`) + sell (`cat,age,neg,thumbs,bill`). `readJSON` rejects unknown
fields and bodies > 64 KB.

Order of checks:
1. `u.Paused` → 403 `paused` "The admin has paused posting and messaging for your account."
2. unknown kind → "Pick a section."
3. no home location or empty name → "Set your name and area first."
4. `price` outside 0…100000 → "The price must be between ₹0 and ₹1,00,000."
5. Defaults: `lat/lng/area` = the user's **home** (coarse, 0.001°). `title` = `clean(title,80)`, `details` = `clean(details,300)`
   (`clean` = control chars→space, trim, rune cap).
6. Per kind:

| Kind | Rules |
|---|---|
| bike | Optional custom pickup `lat/lng`: must be valid and ≤ 10 km from home ("Pickup must be within 10 km of your area."); then `lat,lng` = round5, `area = clean(area,60)`. `toLat/toLng` required & valid ("Choose where you want to go."). Haversine pickup→dest 0.2…60 km ("The destination must be between 200 m and 60 km away."). Fare 10…5000 ("The fare must be between ₹10 and ₹5,000."). `when` ∈ {Now, In 15 min, In 30 min, In 1 hour} else silently "Now". Server computes `roadKm = round1(d*1.3)`, `rapido = round(max(30, 20 + 8.5*roadKm))`; `toName = clean(toName,60)` or "Destination". `details` capped 140. Title stays "" (clients send ""). |
| food | `title` required ("Tell neighbors what you want to eat."). `plates` 1…20 ("Plates must be between 1 and 20."). `until` ∈ {Within 1 hour, Within 2 hours, Tonight, Tomorrow morning} ("Pick when you need it."). Optional `drop` → `cleanDrop` (below). `price` = the poster's budget (0 allowed). |
| rent | `title` required ("Tell neighbors what you need."). `dur` ∈ {1 hour, 3 hours, Half a day, 1 day, 2 days} ("Pick for how long."). `need` default "30 min", must be a key of `rentNeed` ("Pick when you need it."); TTL = that duration. `details` capped 140. |
| dish / sell | delegated to `buildDish` / `buildListing` (other spec). sell details cap 600. |

7. Open-limit: `COUNT(*)` of the user's posts of this kind with `status='open' AND expires_at > now()`.
   sell ≥ `marketMaxOpen` (20) → 409 `limit` "You already have 20 items for sale. Mark one sold or remove it first.";
   other kinds ≥ `MaxOpenPerKind` (5) → 409 `limit` "You already have 5 open requests here. Remove one first."
8. Rate limit **after** validation: `post:<uid>` burst 1, 7.5/min (= one post per 8 s; the `PostGap` const in
   validate.go is unused; clients mirror it with `POST_GAP = 8000`). → 429 `rate_limited` "Slow down a little and try again in a few seconds."
9. INSERT with `expires_at = now() + ttl`, `markUsed` for upload ids, `a.changed(id, pub, near=true)`. Returns `{ok:true, id}`.

### 1.4 `cleanDrop` (private food delivery spot)

`dropIn{landmark, lat, lng}` → `{landmark: clean(…,140), lat, lng}`; if both lat/lng given they must be valid and
≤ 10 km (haversine) from the post's point (the poster's home for food) else "The delivery location must be within 10
km of your area."; coordinates round5. Empty landmark and no pin → `nil` (stored NULL). Stored in `posts.drop_info`.

---

## 2. Offers — `PUT /v1/posts/{id}/offer`, `DELETE /v1/posts/{id}/offer`

Table `offers` PK (post_id, user_id): one offer per person per post; PUT upserts.

`putOffer` body `{price, eta, note}`:
1. paused → `paused`; rate limit `offer:<uid>` burst 5, 20/min.
2. own post → "You can't offer on your own request."
3. `kind=='dish'`, `hidden`, or a segmented leg (`extra.seg`) → 404 `not_found`.
4. not open or `expires_at` passed → 409 `taken` ("This request is no longer open." / sell: "This item isn't for sale any more.").
5. Per kind: **bike/rent** — price is forced to `p.Price`, `eta=0`, only `note` matters. **food** — `price` 0…100000,
   `eta` ∈ `etaOpts` {20,30,45,60,90,120,180} ("Pick when it'll be ready."). **sell** — price 0…100000 and the
   offerer's home must be ≤ 3.5 km (RadiusMeters/1000 + 0.5) from the item ("This item is too far from your area.").
   No distance check exists for bike/food/rent offers.
6. Upsert (`ON CONFLICT DO UPDATE … created_at = now()`); `RETURNING (xmax = 0)` tells a fresh insert.
7. **Offer grace**: for requests, `expires_at = GREATEST(expires_at, now() + offerGrace)` (15 min) while open, so the
   poster has time to confirm. Runs on every upsert (also edits).
8. sell only: `sendAuto` chat "🙋 I'd like to buy this for ₹X." / "🙋 I've changed my offer to ₹X." + note.
9. `changed(near=false)`; on a fresh non-sell offer `enqueuePush(owner, offerPush)`: food "🍲 New offer: <title>" /
   "<name> can cook it for ₹X, ready in <eta>."; bike "🛵 <name> can give you a ride"; rent "🔧 <name> can lend it to you"
   (body "For “<title>”. Open it to chat or choose."), data `{type:chat, post, with}`.

`deleteOffer`: anyone may delete their own offer row, except the currently chosen helper of an accepted post
(409 `state` "You're already confirmed for this. Ask the poster to choose someone else."). No paused/status check.
`changed(near=false)`.

**Visibility of offers** (`buildPosts`): the owner (and admin) sees all offers; a viewer sees their own; the chosen
helper's offer is visible to the parties. Everyone gets `offerCount` (total, excluding paused users). Offers by paused
users are dropped from the feed.

The **client** sends the first chat message after an offer (not the server): web/mobile "accept" (bike/rent) sends
`KINDS[kind].auto` ("Hi! I can give you a ride. Where should we meet?" / "Hi! I can make this for you. What time do you
need it?" / "Hi! I have one you can use. Where should I hand it over?") and opens the chat; Home "Accept" (quick) sends
"Hi! I can give you the ride to <to> for ₹X. Please confirm." / "Hi! I can cook "<t>" for ₹X, ready in about 1 hour.
Please confirm and I'll start." (food quick offer = budget price, eta 60) / "Hi! I can lend you <t> for ₹X. Please
confirm."; a new food offer from the sheet sends "Hi! I can make this for ₹X, ready in <eta>.[ note]".

---

## 3. Owner actions — `POST /v1/posts/{id}/actions` (`posts.go: postAction`)

Body `{action, helper, stars, drop, left, price}`. Runs in a tx with the post row locked. Common guards:
only the **owner** (`p.UserID == u.ID`, else 403 `forbidden` "You can't do that."); dish posts allow only
`close`/`stock` ("That doesn't apply to a food listing."); dish orders (`fromDish`) refuse reopen/choose/close ("Use
Cancel order for orders from a listing."); segmented legs refuse reopen/choose and close-when-not-open ("Use Cancel
ride for a segmented ride."). After commit: `sendAuto(autos)`, `changed(near)`.

| Action | Allowed state | Effect | near |
|---|---|---|---|
| `close` | open or accepted; `blockIfPaid` | status → closed | no |
| `done` | accepted ("Only a confirmed deal can be marked done.") | status → done, `done_at` | no |
| `reopen` | accepted ("Only a confirmed deal can be reopened."); `blockIfPaid` | DELETE payments row; status → open, helper/deal_at NULL, `expires_at = GREATEST(expires_at, now()+30 min)` | yes |
| `choose` | open (409 `taken` "This request is no longer open."); non-sell must not be past `expires_at` (409 `expired` "This request has expired.") | see below | no |
| `rate` | done, helper set, not sell ("You can rate once the deal is done."); not yet rated (409 `rated` "You've already rated this."); stars 1…5 ("Pick 1 to 5 stars.") | `posts.rating` | no |
| `drop` | kind food, open or accepted ("Delivery details can't be changed now.") | `drop_info = cleanDrop(drop)` (nil clears) | no |
| `stock` | dish, open ("This listing is closed."); `left` length = items ("Update every dish."), each 0…`dishMaxQty` | items[i].left | yes |
| `price`, `renew`, `decline` | sell only → `market.go: marketAction` (decline sends auto "Sorry, I can't accept ₹X for this. You can send a new offer.") | | price/renew yes |
| other | | "Unknown action." | |

**`choose`** (`helper` = public id): helper must exist, not be the owner, not paused ("That person isn't available.").
Price: sell with an offer → the offer price; **food** → must have an offer (409 `nooffer` "This cook has withdrawn the
offer.") and the deal price becomes the cook's offer price; otherwise the person must have an offer **or** have
messaged in this post ("Pick someone who offered or messaged you."), price stays `p.Price`. Drop: keeps the stored
`drop_info` unless a new `drop` came with the request (re-validated by `cleanDrop`). UPDATE status accepted, helper,
price, `deal_at = now()`. Other offers are **not** deleted. After commit (non-sell): push to the helper "✅ You've
been chosen!" / "<owner> picked you for “<title>”. Open the chat to sort out the details." data `{type:chat, post, with:helper}`.
The client then sends the chat line: food "I've accepted your offer of ₹X. Thank you! Please share updates as you
cook." / bike "Let's go together! The route map is on the request card." / rent "Great, I'll borrow it from you.
Thank you!" (from the chat head "Go with them": "Great, let's go with you! Open the route map from here." (bike) /
"Great, let's go with you! Thanks, neighbor.").

**`blockIfPaid`**: if a `payments` row with `state='confirmed'` exists → 409 `paid` "The payment is already
confirmed, so this can't be undone." (only `confirmed`; a `paid` claim is deleted by reopen).

`sendAuto(ctx, p, []autoMsg{hid, from, body})` (`market.go`): inserts a message (body `clean(…,500)`) in thread
(post, hid) from `from`, publishes a `message` event to `from` and the other party. Only marketplace actions and
`putOffer` (sell) use it; request flows rely on client-sent chat lines.

---

## 4. Food cooking tracking — `POST /v1/posts/{id}/track` (`addTrack`)

Body `{stage, note, eta, photo}`. Only the chosen cook of an **accepted food** post (403 `notcook` "Only the cook for
this order can update it."); paused → `paused`.
- `stageOrder` = accepted → shopping → cooking → packing → ready → onway → delivered (labels `push_events.go:
  stageLabels`: Order confirmed, Getting ingredients, Cooking, Packing, Ready for pickup, On the way, Delivered).
  Unknown → "Pick a step."
- **Forward-only**: compared with the latest `track_updates` row; a lower index → 409 `stageback` "That step is already
  done. Pick the current step or a later one." Same stage again is allowed (re-post with new note/photo/eta).
- `eta` 0…600 minutes ("Pick a valid time."), 0 = keep estimate. `note` clean 140.
- `photo`: must be the cook's own uploaded image (`ownFile(…,"img")`, else "That photo isn't valid."); marked used,
  private (served only to parties).
- Insert, `changed(near=false)`, push to the poster: title "🍲 <stage label>", body = note or "<cook> updated your order
  “<title>”.", tag `track-<post>`.
No stage is required to finish; payment confirmation or "Mark done" completes the order. The tracker UI counts the
implicit current stage as `accepted` when there are no rows. ETA display: latest row with eta > 0 → "Ready in about X" /
"Should be ready any minute" / "Running about X late" until stage ≥ ready.

**Drop visibility** (`buildPosts`): `party` = owner/helper/admin. Before a deal (open) only the owner gets `myDrop`
(and `drop` = null); once `inDeal()` both owner and helper get `drop`. Nobody else ever receives it. Web/mobile copy:
"Your landmark and exact location stay private. They're shared only with the cook you choose…".

---

## 5. Cash / UPI payments — `POST /v1/posts/{id}/pay`, `POST /v1/posts/{id}/fee`

Roles: **payer** = `payerID()` (bike/food/rent: the poster pays the helper; sell: the buyer=helper pays the seller);
**payee** = the other. Table `payments` has one row per post (PK post_id). Methods `cash | upi | razorpay` (razorpay
rows only from `razorpay.go: finishOnline`). States `paid` (payer says paid) | `confirmed` | `notreceived`.

`pay` body `{role, method, ref, state}` (tx, post locked):
- not `inDeal()` → 409 `nodeal` "Payment opens once the deal is confirmed."; existing `confirmed` → 409 `paydone`.
- **payer**: must be payer (403 `notpayer`); method cash|upi ("Pick cash or UPI."); `ref` spaces removed, must match
  `refRe` `^[A-Za-z0-9]{0,30}$` ("The reference should be letters and numbers only."). Upsert state `paid`,
  `amount = p.Price`, `paid_at`. Re-marking after `notreceived` overwrites.
- **payee**: must be payee (403 `notpayee`). `confirmed` with no row → insert `confirmed` (method upi if sent, else
  cash); `confirmed` with a row → method overridden by the payee's `method` if cash|upi; `notreceived` only when the row
  is `paid`; else "Nothing to confirm yet."
- **Fee** (`feeFor`): only for method `upi`: `round(amount * feePctNow / 100)` read with `configFresh` (never cached,
  never from the client). `feePctNow()` = `app_config.fee_pct` (0…20, default 5) **only if `admin_upi` is set**, else 0.
  Cash → fee 0.
- On payee confirm while `accepted` → post `done`, `done_at`, and a chat line from the payee in the helper's thread:
  "✅ Payment of ₹X received. Order completed. Thank you!" (inserted directly; push via DB trigger).
- `changed(near=false)`.

`payFee` body `{ref}` (refRe): row must exist, caller = payee (403 `notpayee` "Only the person who earned this order
pays its app fee."), state confirmed and fee > 0 (409 `nofee` "There's no app fee on this order."), not yet paid (409
`feepaid`). Sets `fee_paid_at`, `fee_ref`, `users.dues_claimed += fee`, audit `fee.paid`. The admin verifies in the
admin panel (`dues_verified`). Online (Razorpay) payments store fee 0 and `fee_paid_at=now(), fee_ref='route'`.

Earnings in feed (`feed.go: earnings`): over the user's confirmed payments as payee: `online` (upi+razorpay),
`cash`, `fees` (sum fee), `count`, `claimed` (= dues_claimed), `verified` (= dues_verified). Clients show "due" =
max(0, fees − claimed).

---

## 6. Ratings

One-way: only the poster rates the helper once (`posts.rating` 1…5) after `done`; never for sell. Reputation per
person per kind = `COUNT(*), AVG(rating)` over `posts WHERE status='done' AND helper_id = X GROUP BY kind`, returned as
`people[id].rep[kind] = {n, avg(1 dp)}`. Clients: "New cook / N meals cooked / ★4.5 · N rides given" (`REP_WORDS`).

---

## 7. Chats — `GET|POST /v1/posts/{id}/messages`

Thread = (`post_id`, `helper_id`), where helper_id is always the **non-owner** participant. `threadFor(r, p, with)`:
- **owner**: must pass `with` = the neighbor's public id, and that person must be the chosen helper, have an offer, or
  already have messages in this post; else "Pick who to talk to." (So an owner can never start a thread.)
- **anyone else**: thread = their own (`helper_id = me`); refused with 404 if the post is hidden or `closed`.

`listMessages`: last 200 messages (by id), oldest first, skipping senders who are paused; each `{id, by, t, at, a?}`
where `a = {id, k: img|pdf|voice, n: name, s: bytes, d: seconds}`.

`sendMessage` body `{with, body, att}`: paused → `paused`; rate limit `msg:<uid>` burst 8, 60/min; `body =
clean(body, MsgMaxLen=500)`; empty body and no att → "Type a message.". Chat closed: status done/closed → 409
`chat_closed` "This order is completed, so the chat is closed."; accepted and thread ≠ chosen helper → 409
`chat_closed` "This request went to someone else, so this chat is closed." `att` must be the sender's own upload of
kind img/pdf/voice (`ownFile`), marked used. Insert, publish `message` event `{post, hid, msg}` to sender + other.
Push for chats comes from the DB trigger `messages_push` (`0011_push.sql`, tag `chat-<post>-<hid>`).
DB check: `char_length(body) <= 500 AND (>= 1 OR att IS NOT NULL)`.

Feed summaries: `threads[hidPub] = {t (last message, 140 runes, attachment label like "📷 Photo"), at, by}`, only for
threads the viewer is in (owner sees all threads of their post).

Clients: web `MSG_GAP` 600 ms / mobile `msgGapMs` 600; 20 s polling of the open thread plus live `message` events;
attachments: photo (shrunk), PDF ≤ 5 MB, voice note ≤ 2:00 and ≤ 2 MB. Closed banner texts: "✅ Order completed · Chat
is closed for this order." / "This request was removed · Chat is closed." / "This went to someone else · Chat is closed."
Chat head buttons: owner+food open → "Accept ₹X" (choose); owner+bike/rent open → "Go with them"; confirmed bike →
"Route". Intro line: "<name> lives within 3 km of you. Say hi first, then make a plan. Meet in a public spot the first time."

---

## 8. Expiry and sweeps (`sweep.go`)

Constants: `requestWindow` 30 min, `offerGrace` 15 min, `expiredKeepDays` 90, `rentNeed` {30 min, 1 hour, 2 hours, 3 hours}.

`sweeper` (started in `App.Start`) ticks every **30 s**: `expireRequests`, `closeOldRides` (segmented); once per hour:
purge sessions/login tickets, push devices, and `DELETE FROM posts WHERE expired_at < now() - 90 days` (2000 per pass;
cascades offers/messages/track/payments).

`expireRequests`: in one tx, `UPDATE posts SET status='closed', expired_at=now()` for up to 500 `open` bike/food/rent
posts with `expires_at <= now()` (`FOR UPDATE SKIP LOCKED`, safe with many instances); `DELETE` their offers; publish
`changed` to owner + former offerers (not nearby users). Accepted deals never expire.

Feed `expiredRecent` = the viewer's posts with `expired_at` in the last 10 min → clients toast "⏱ Nobody took your
<kind> request "<title>" in time. It's saved in Order history, where you can post it again."

`POST /v1/posts/{id}/repost` (`repost`): owner only (else 404), not paused, not a segmented leg ("Search again in
Segmented ride to book this journey."), must be a request with `expired_at` ("Only a request that nobody took can be
posted again."), same open-limit and `post:` rate limit as create. Copies user/kind/loc/area/title/details/price/
extra/drop_info into a **new** post with a fresh TTL (`requestTTL(kind, extra.need)`); returns `{ok, id, kind}`.
"Post again" buttons live in Order history (`GET /me/history` → `expired[]`, 50 newest, non-seg).

---

## 9. Feed — `GET /v1/feed` (`feed.go: feed`)

Post ids = UNION of:
1. Others' open posts: `status='open' AND NOT hidden AND expires_at > now() AND user_id <> me AND NOT owner.paused AND
   NOT (extra ? 'seg') AND ST_DWithin(p.loc, me.home, 3000, false)` (sphere distance, viewer's **home** point), newest
   300. Skipped entirely if the viewer has no location.
2. My posts: `status <> 'closed' AND (status <> 'done' OR updated_at > now() - 7 days)`, newest 100 (expired ones are closed, so absent).
3. Deals where I'm helper: accepted/done, `updated_at` within 7 days (100).
4. Open posts I offered on (100; any distance).
5. Posts where I have a thread as helper, messages in last 30 days (100; any status, incl. closed).
6. Open segmented legs inviting me (`extra->>'invite' = my public id`, 50).

`buildPosts(viewer, ids, adminView)` then loads posts (dropping hidden unless admin), offers (non-paused), track rows,
payments, thread summaries, people, reputation, and filters per viewer:

| Field | Who gets it |
|---|---|
| `offers` | see §2; `offerCount` for all |
| `threads` | owner: all; others: their own |
| `track` | parties (owner, helper, admin) |
| `drop` / `myDrop` | §4 |
| `pay` | payer, payee, admin (only `inDeal`) |
| `bill`, `billPdf` (sell) | parties, offerers, people with a thread; others get `hasBill:true` only |
| `people[id].upi` | only people the viewer must pay (payee of a deal where viewer is payer) — and admin |
| phone / email | never in posts/people; only `me.phone`/`me.email` of the viewer |

Post JSON (`postJSON`): `id, kind, by, lat, lng (round5), at (created ms), status, area, title, details, price,
adminEdited, dealAt, helper|null, offers{pub:{price,eta,note,at}}, offerCount, threads{pub:{t,at,by}}, track[{s,note,eta,img,at}],
pay|null {method,state,amount,ref,fee,at,feePaid}, rating|null {stars}, drop (null unless allowed), myDrop?, expiresAt,
hidden? (admin), hasBill?` + all `postExtra` fields flattened.

`people[pub] = {nick, area, lat, lng (rounded 0.001), upi, rep{kind:{n,avg}}, paused? (admin), payOnline}`.

Top level: `posts, people, expiredRecent[], me (meJSON: id, phone, email, google, nick, area, upi, isAdmin, paused,
pinSet, lat, lng), earnings, admins[] (public ids), config {adminName, notice, feeNow, fee, adminUpi, online}, serverTime`.
`config()` is cached 5 s; fees use `configFresh`. Every authed request also costs `user:<uid>` (burst 60, 300/min).

---

## 10. Realtime (`hub.go`)

- Writers call `a.changed(ctx, postID, pub, near)` → `publish(event{Type:"changed", Post, Users: interested(…)})`.
  `publish` does `SELECT pg_notify('neighbor_events', json)`; users capped at 2000; if JSON > 7000 bytes the `msg` is dropped.
- `interested(postID, includeNear)` = owner ∪ helper ∪ offerers ∪ message helpers ∪ invited user ∪ (if near) up to 1500
  users whose home `loc` is within 3000 m of the post. Near=true on create, repost, reopen, stock, sell price/renew,
  and the dish listing after an order cancel; false on choose/close/done/rate/drop/offers/track/pay.
- Event types: `changed`, `message` (`{post, hid, msg}`), `ride` (rides.go: a trip going your way), `kick` (internal:
  close the user's other sockets except session `Hid`); clients also receive `{"type":"signed_out"}` before a kick closes the socket (status 1008).
- `Hub.listen`: `pq.NewListener` on `neighbor_events` and `neighbor_push` (push outbox), pings every 90 s, reconnects;
  `deliver` writes to each of the user's connections (buffer 32; full → dropped, client refetches later).
- `GET /v1/ws` sits behind `loadSession` + `requireUser` (cookie `nb_session` or `Authorization: Bearer`), origin must
  be allowed; read limit 1024 B; server pings every 25 s; only pings/close are read.
- Clients treat any event as "refetch the feed" (debounced 250 ms); `message` events are also pushed into open chats.
  Web `connectWS` reconnects with 1 s·2^n backoff (max 30 s) and polls `loadFeed` every 45 s + on tab visible; mobile
  `AppStore` reconnects (1…30 s), polls every 45 s in foreground, closes the socket in background.
- Change toasts: web `notifyChanges(prev,next)` and mobile `AppStore._notifyChanges` (same texts, first match wins):
  new dish order, order cancelled, segmented invites/confirm/decline, expired request, sell offers/price drop/accepted,
  "<name> offered to cook "<t>" for ₹X. Confirm it at the top of Home." / "<name> accepted your <kind> request. Confirm it
  at the top of Home.", "Your food: <stage>", "✅ Order completed. <payee> confirmed your payment of ₹X.", "<name>
  accepted your offer! Tap Update progress as you cook." / "<name> chose you!".

---

## 11. Rate limiter (`limiter.go`)

In-memory token bucket per key per instance: `allow(key, burst, perMin)` starts full, refills `perMin` tokens/min, spends 1.
Idle buckets (30 min) are dropped every 5 min. Not shared across instances.

| Key | Burst | Per min | Where |
|---|---|---|---|
| `ip:<ip>` | 120 | 600 | `app.go: ipLimit` (all /v1) |
| `user:<uid>` | 60 | 300 | `auth.go: requireUser` |
| `otp-ip:<ip>` | otpIPBurst (10) | 10 | auth.go sendOTP |
| `verify-ip:<ip>` | verifyIPBurst (20) | 20 | auth.go verifyOTP |
| `google:<ip>` | 20 | 30 | google.go |
| `pin-ip:<ip>` | 20 | 20 | loginpin.go (login, forgot verify) |
| `pinmail:<uid>` | 6 | 0.1 | loginpin.go (also max 4 code sends) |
| `pin:<uid>` | 5 | 1 | auth.go pinUnlock (admin PIN), loginpin.go changePin |
| `post:<uid>` | 1 | 7.5 | createPost, repost |
| `offer:<uid>` | 5 | 20 | putOffer |
| `msg:<uid>` | 8 | 60 | sendMessage |
| `order:<uid>` | 4 | 12 | dish.go placeOrder |
| `upload:<uid>` | 16 | 30 | files.go |
| `geo:global` | 40 | 240 | geo.go |
| `geo:<uid>` | 20 | 40 | geo.go search/reverse |
| `pushdev:<uid>` | 6 | 12 | push.go |
| `adminpush:<uid>` | 6 | 0.1 | push.go (pushBroadcastHour=6) |
| `payout:<uid>` | 3 | 0.2 | razorpay.go setPayout |
| `payonline:<uid>` | 5 | 6 | razorpay.go payOnline |
| `trip:<uid>` | 3 | 6 | rides.go createTrip |
| `plan:<uid>` | 10 | 30 | rides.go planRide |
| `book:<uid>` | 3 | 6 | rides.go bookRide |
| `tripoffer:<uid>` | 5 | 10 | rides.go offerTrip |

---

## 12. UI

### 12.1 Web (`web/index.html`)

- Constants: `RADIUS 3`, `MAX_OPEN 5`, `POST_GAP 8000`, `MSG_GAP 600`, option lists `WHEN/UNTIL/DURS/RENT_NEED/ETAS/STAGES`
  mirror the server. All feed data passes `cleanPost/cleanPay/cleanDrop/cleanPerson` before use. `api.*` wraps every
  endpoint (`createBody`, `action()`, `offer`, `cookUpdate`, `payUpdate`, `rate`, `sendMsg`, `subMsgs`, `saveDrop`).
  `safe()` shows `serverMessage` or `MESSAGES[code]`.
- **Home** (`homeHTML/refreshHome`): tabs "🎁 Offering" (open dishes with plates left + sell items) and "🙋 Needs"
  (`homeNeeds`: open bike/food/rent within 3 km, plus accepted ones where I'm helper first) with category chips (Rides,
  Cooking, Borrow). `needRow`: "Ride to X / Cook: X / Borrow: X", km/when or plates/until or "For dur", ⏱ time left,
  "Earn ₹X", button Accept (quick-accept) / "Waiting" pill / Open. Above: admin notice, push prompt, fee-due banner,
  **confirm box** (`confirmBoxHTML`: offers on my open requests, up to 4 rows "<name> will … for ₹X" + Chat + Confirm),
  and **Your activity** (`activityHTML`: up to 5 of my open requests and accepted deals with "Waiting for neighbors · N
  min left" / "<name> is helping you" / "You're helping <name>").
- **Bike** (`bikeHTML`): tabs Direct ride / Segmented ride. Direct form (`askHTML('bike')` + `bindAskForm`): PICKUP
  combo (GPS, My area, map, ≤10 km), WHERE TO combo (search, map ≤60 km, paste coordinates), fare box ("Approx. ride
  X km · Y min", struck-through Rapido estimate, friend price `max(20, round(rapido*0.85/5)*5)` with ∓₹5 steps clamped
  10…5000), WHEN select, note (140); "Request a ride". Cards (`postCard/postBody`): "<area> → <to>", ₹, km, when;
  owner sees `helpersHTML` ("N neighbors can give you a ride · closest first", Chat + "Go with <name>"); confirmed
  parties get "Route map" (`routeSheet`, Leaflet + Google Maps link).
- **Food → Ask** (`askHTML('food')`): title + chips, "How you like it" (300), plates, "You'll pay (₹)" default 150,
  NEEDED BY, delivery landmark + GPS/map pin (≤10 km), privacy note. Card extras (`foodExtras`): owner open →
  `myDropHTML` + `offersHTML` (lowest price first, "Best price"/"Fastest", under/over budget, "Accept ₹X"); others →
  "Make an offer/Edit offer" (`offerSheet`: price, READY IN, note, withdraw); accepted/done → `trackerHTML` (bar of 7
  steps, log with photos, cook's "Update progress" → `trackSheet`: only current/later steps, eta 10–90 min, note, photo),
  `deliveryHTML` (cook "Directions" → `deliverySheet`; owner "Edit" → `dropEditSheet`), `rateHTML`.
- **Rent** (`askHTML('rent')`): title + chips, FOR HOW LONG (default 3 hours), RENT ₹ default 50, I NEED IT WITHIN, note.
- **Card actions** (owner): "N neighbors messaged", Mark done, "Choose someone else" (reopen; hidden after confirmed pay,
  for orders and legs), Remove (close, open only). Others: verb button (I'll take you / I have it) or Withdraw, Chat.
  `statusPill`: "You said yes" / "<name> said yes" / "Order completed" / "Time's up" / "Waiting for neighbors · X left" / "⏱ X left".
- **Pay panel** (`payHTML`, shown when in deal and price > 0): payer → optional "💳 Pay online" (Razorpay), "Pay online
  (UPI)" (`upiSheet`: QR + `upi://pay` link with pa/pn/am/cu/tn, optional ref 6–30 chars, "✓ I've paid ₹X" + auto chat
  "I've paid ₹X by UPI (ref …). Please confirm when you get it."), "I paid in cash"; then "Waiting for <payee> to
  confirm". Payee → "✓ Payment received · Complete order" / "I didn't get it" when paid, else "✓ Got ₹X on UPI ·
  Complete order" / "✓ Got ₹X in cash · Complete order" (+ Add UPI ID / payout set-up hints). Confirmed → "Order
  completed" and, for the payee with a fee, "Pay app fee ₹F" (`feeSheet` → admin UPI QR → `POST /fee`).
- **Chat sheet** (`openChat`, `refreshChatHead`): thread picker when several, messages, attach (photo/PDF), voice notes,
  closed bar; Chats tab lists `conversations()` with unread dots (`seen` in localStorage).

### 12.2 Mobile (`mobile/lib`)

Same rules and texts; data from `core/store.dart` (`AppStore`, feed + WS + 45 s poll, `_notifyChanges` toasts).
- `features/home/home_screen.dart`: Offering/Needs segmented tabs and chips, `_NoticeBox`, `_DueBanner` ("App fee
  pending"), `_ConfirmBox` → `chooseHelper`, `_NeedRow` Accept → `acceptRequest(quick:true)`, `_Activity`.
- `features/bike/bike_screen.dart` (Direct / Segmented tabs, invite badge), `direct_ride.dart` (`_AskRideForm`:
  `PlaceSearchField` pickup/destination, map picker, GPS, `_FareBox` ∓5 clamp 10…5000, When chips, note 140; "My
  requests" / "Requests from neighbors"), `bike_card.dart` (`BikeCard`: OffersList, PayPanel, RatePanel, Route map, Cancel ride for legs).
- `features/food/food_ask.dart` (ask form, drop via landmark + pin), `food_card.dart` (`FoodPostCard`, `FoodExtras`,
  `foodStatusPill`; shows "Edit offer" **and** "Withdraw"; Remove asks to confirm), `food_track.dart` (`FoodTracker`,
  `_TrackSheet` with etas 10–90, `MyDropBox`, `DeliveryBox`, delivery sheet with `RouteMap`, `_DropEditSheet` sends one `drop` action).
- `features/rent/rent_screen.dart` (form: title chips, For how long chips default 3 hours, Rent ₹, I need it within
  chips), `deal_card.dart` (`DealCard` for rent and generic), `post_rules.dart` (`checkPostAllowed`: canWrite, area,
  8 s gap, open limit 5/20; `intField`, `cut`).
- `features/deals/offers.dart` (`acceptRequest`, `withdrawOffer`, `chooseHelper` (sends `myDrop` with food),
  `_OfferSheet`, `OffersList` with Best price/Fastest/Closest), `pay_panel.dart` (`PayPanel`, `upiPaySheet`,
  `showFeeSheet`, `RatePanel`), `deal_bits.dart` (`UpiPayBody` QR/UPI link/ref).
- `features/chats/chat_api.dart` (`sendChatMessage`, `sendAutoMessage`, `dealAction`, gap 600 ms), `chat_screen.dart`
  (20 s poll + live events, head actions incl. "Go with them" `_goWith`, `_closedWhy`, attachments, voice), `chats_screen.dart`.

---

## 13. Tables (columns relevant here)

- **posts**: id BIGSERIAL, public_id UNIQUE, user_id→users, kind CHECK (bike,food,rent,sell,dish), status CHECK
  (open,accepted,done,closed) default open, loc GEOGRAPHY(POINT,4326), area, title, details, price INT 0…100000,
  extra JSONB, helper_id, deal_at, drop_info JSONB, rating SMALLINT 1…5, hidden, admin_edited, expires_at NOT NULL,
  created_at, updated_at, done_at (0003), from_dish→posts (0004), expired_at (0006). Indexes: GIST loc, open by
  expires_at, (user_id, created_at), helper, expired, invite/trip/bill expression indexes.
- **offers**: (post_id, user_id) PK, price 0…100000, eta_min 0…600, note, created_at.
- **track_updates**: id, post_id, stage CHECK (7 stages), note, eta_min 0…600, photo, created_at; index (post_id, created_at).
- **payments**: post_id PK, payer_id, payee_id, method CHECK (cash,upi,razorpay), state CHECK (paid,confirmed,notreceived),
  amount, ref, fee ≥ 0, paid_at, confirmed_at, updated_at, fee_paid_at, fee_ref (0002).
- **messages**: id, post_id, helper_id, sender_id, body ≤ 500, att→uploads (0005), created_at; indexes (post_id,
  helper_id, id), (helper_id, created_at); trigger `messages_push` → `push_outbox`.
- Related: `app_config` (fee_pct NUMERIC(4,1) 0…20 default 5, admin_upi, admin_name, notice), `users.dues_claimed/dues_verified`.

---

## 14. Known inconsistencies (found while documenting; not fixed)

> All issues are also collected and ranked in [07-known-issues.md](07-known-issues.md).

1. `reopen` deletes payments but **not `track_updates`**: a reopened food request keeps the old cook's steps/photos, and
   the forward-only rule then blocks the newly chosen cook from posting earlier steps.
2. `threadFor` returns 404 for non-owners on `closed` posts, so the helper/cook **cannot read** the history of a
   cancelled order or removed request (the poster can), although the comment says history stays readable.
3. Offer grace runs on every offer upsert (edits too), so a helper can keep re-offering to keep a request alive past its window.
4. No 3 km check for bike/food/rent offers, chat messages or `choose` (only for sell offers); the 3 km rule is enforced only by feed selection.
5. Web `foodExtras` shows "N cooks have offered" from `Object.keys(p.offers)`, but the server strips other people's
   offers, so the pill never appears on web; mobile correctly uses `offerCount`.
6. Web `dropEditSheet` for an accepted order sends the `drop` action twice (`saveDrop` then `ownerUpdate`); mobile sends once.
7. Dead web code: `todayHTML`, `earnRow`, `composePay`, `pctAt`, `claimPatch`, `checkPay`, `itemCard` (sell view uses market screen).
8. `PostGap` (validate.go) is unused; the 8 s gap comes from the `post:` bucket (burst 1, 7.5/min).
9. `blockIfPaid` only blocks on `confirmed`; a payer's `paid` claim is silently deleted by `reopen`, and `close` of an accepted deal leaves a `paid` row behind.
10. App fee applies only when the payee confirms the method as `upi`; confirming as cash always gives fee 0.
11. Choosing a helper (`near=false`) and `close` don't notify nearby viewers; they see the request until their next 45 s poll.
12. Web upiSheet requires a ref of 6–30 chars when given; the server accepts 0–30.
13. Mobile food card shows Edit offer **and** Withdraw and asks to confirm Remove; web shows only Edit offer (withdraw inside the sheet) and removes without confirm.
