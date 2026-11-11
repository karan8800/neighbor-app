# 05 · Online payments, push notifications and the platform

Scope: Razorpay Route (`server/internal/app/razorpay.go`), push notifications (`push*.go`, `0011_push.sql`,
`web/sw.js`, `mobile/lib/features/notify/push.dart`), config, middleware/routes (`app.go`), DB (`db.go`,
migrations), deployment, CI and tests. Everything below was read from the code; file/function names are given
so a developer can jump straight to them.

---

## 1. Online payments: Razorpay Route (`razorpay.go`)

### 1.1 Model

1. The **payee** (seller, cook, rider, lender) adds a payout account once → the server creates a Razorpay
   **linked account** (`POST /v2/accounts`).
2. The **payer** taps "Pay online" → the server creates a Razorpay **order** for the agreed price with one
   **transfer** of `price − commission` to the payee's linked account. The commission stays in the platform's
   Razorpay balance.
3. The payer pays on Razorpay Checkout on the server-rendered `/pay/{order}` page. Either the checkout's signed
   answer (`POST /v1/rzp/verify`, HMAC with key secret) or the webhook (`POST /hooks/razorpay`, HMAC with webhook
   secret) calls `finishOnline`, which confirms the payment and completes the order.
4. Prices/amounts always come from the DB, never from the client.

Feature switch: `rzpOn()` = `RAZORPAY_KEY_ID != "" && RAZORPAY_KEY_SECRET != ""`. When off, endpoints return
`503 rzp_off` ("Online payment isn't available yet. Pay by UPI or cash."). The feed exposes
`config.online = rzpOn()` and `people[id].payOnline = rzpOn() && rzpReady(rzp_account, rzp_status)`
(`feed.go`).

### 1.2 Razorpay HTTP client — `(*App).rzp(ctx, method, path, body, idem)`

- Base URL `cfg.RazorpayAPI` (default `https://api.razorpay.com`), HTTP Basic auth key id / key secret,
  JSON body, optional `Idempotency-Key` header, 20 s timeout, `http.DefaultClient`, response capped at 1 MiB.
- Transport error → `502 rzp_down`. Status 400/409/422 → `400 bad_request` with message
  `"Razorpay: " + error.description` (fallback "Razorpay didn't accept these details…"). Other ≥300 →
  `502 rzp_failed`. Every error is logged (`slog.Warn "razorpay error"`).
- Helpers `jstr`, `jobj`, `jnum` read untyped JSON. `rzpID` regex `^[A-Za-z0-9_]{6,40}$` validates every
  Razorpay id (account, order, payment) before use.

### 1.3 Payout account — `GET/PUT /v1/me/payout` (logged in)

**Storage** (users columns from 0010): `rzp_account` (`acc_…`), `rzp_status`, `rzp_dest` (masked), `rzp_name`,
`rzp_checked_at`.

**Response `payoutJSON`** (`payoutView`): `enabled` (rzpOn), `ready`, `status`, `dest`, `name`, `message`.

| Razorpay status (`rzp_status`) | `status` | `ready` | message |
|---|---|---|---|
| no account | `none` | false | — |
| `activated`, `created` | `ready` | true | "Buyers can pay you online… usually 1-2 working days." |
| `requested`, `under_review`, `""` | `review` | false | "Razorpay is checking your details…" |
| anything else | `problem` | false | "Razorpay couldn't verify these details (<status>). Write to support…" |

`rzpReady(account, status)` = account set and status ∈ {activated, created}.

**GET `getPayout`**: reads the columns; if rzpOn, an account exists, status ≠ `activated` and the last check is
older than 1 minute (or never), it calls `rzpAccountStatus` (`GET /v2/accounts/{id}`; uses
`product_config.activation_status` if present, else top-level `status`) and saves it with `rzp_checked_at=now()`.

**PUT `setPayout`** body `{name, pan, method: upi|bank, vpa, account, ifsc}` (unknown fields rejected):

| Check | Rule | Error text |
|---|---|---|
| feature | `rzpOn()` | 503 `rzp_off` |
| already set | `rzp_account != ''` | 409 `payout_set` "…already added. To change it, write to support." |
| name | `clean(name,120)`, ≥ 4 runes | "Enter your full name exactly as on your PAN card." |
| PAN | uppercased, spaces removed, `^[A-Z]{3}P[A-Z][0-9]{4}[A-Z]$` (individual: 4th letter P) | "Enter your personal PAN (like ABCPE1234F)." |
| UPI | lowercased/trimmed, `upiRe` = `^[A-Za-z0-9._-]{2,256}@[A-Za-z][A-Za-z0-9]{1,63}$` (`validate.go`) | "That UPI ID doesn't look right…" |
| bank account | spaces removed, `^[0-9]{5,20}$` | "Enter your bank account number (digits only)." |
| IFSC | uppercased, `^[A-Z]{4}0[A-Z0-9]{6}$` | "Enter the 11-character IFSC code…" |
| method | upi or bank | "Pick UPI or bank account." |
| rate limit | `payout:<uid>` burst 3, 0.2/min (after validation) | 429 |

Linked-account request `POST /v2/accounts` (Idempotency-Key = `randToken(16)`):
`type:"route"`, `tnc_accepted:true`, `reference_id:"nb_<publicId>_<unix>"`, `legal_business_name:name`,
`business_type:"individual"`, `legal_info:{pan}`, `settlement_accounts:[settle]`, `notes:{neighbor_user}`,
plus `email`/`phone` when the user has them. `settle` is either
`{method:"upi", upi:{vpa, beneficiary_name, currency:"INR", is_default:true}}` or
`{method:"bank_account", bank_account:{account_number, beneficiary_name, code_type:"ifsc", code, currency, is_default}}`.
The returned `id` must match `rzpID`; status = `product_config.activation_status` or `status`. Saved to users,
audited as `payout.added`.

**Masked destination**: UPI → `"UPI " + maskVPA(vpa)` (first 2 chars of the handle + up to 6 `*`, e.g.
`ra****@okaxis`); bank → `"Bank ••<last 2 digits> (<first 4 of IFSC>)"`. PAN and full numbers are never stored.

### 1.4 Starting a payment — `POST /v1/posts/{id}/pay/online` (`payOnline`)

Order of checks: rzpOn → rate limit `payonline:<uid>` (burst 5, 6/min) → `loadPost` → `p.inDeal()`
(status accepted/done with a helper; else 409 `nodeal`) → caller is `p.payerID()` (for `sell` the payer is the
helper/buyer, else the poster; else 403 `notpayer`) → `p.Price ≥ 1` → `payments.state != 'confirmed'` (else 409
`paydone`) → payee (`p.payeeID()`) has `rzpReady` (else 409 `payee_offline` "This neighbor hasn't set up online
payments yet. Pay by UPI or cash.").

**Order reuse**: `SELECT order_id FROM rzp_orders WHERE post_id, payer_id, amount = p.Price, status='created',
created_at > now() - 6 hours ORDER BY created_at DESC LIMIT 1`. If none:

- `commission = round(price × app_config.fee_pct / 100)` (`configFresh`, i.e. **`fee_pct` regardless of admin
  UPI**, unlike `feePctNow`), clamped to `[0, price−1]`; `transfer = price − commission`.
- `POST /v1/orders` `{amount: price×100 (paise), currency:"INR", receipt:"nb_<postPublicId>", notes:{post, kind},
  transfers:[{account, amount: transfer×100, currency, notes:{post, item: clean(title,120)},
  linked_account_notes:["post","item"], on_hold:false}]}` (no idempotency key).
- Insert `rzp_orders (order_id, post_id, payer_id, payee_id, amount, commission, transfer)` (rupees).

Response `{orderId, amount (rupees), url: "/pay/<order>?k=<key>"}`. Key = `"<uid>.<exp>.<hex sig>"`,
`exp = now + 30 min` (`payLinkTTL`), `sig = HMAC-SHA256(OTP_PEPPER, "pay|<order>|<uid>|<exp>")` (`paySig`);
`payKeyUser` checks expiry and compares in constant time. Web: `location.href = r.url`. Android
(`features/deals/pay_panel.dart` `payOnline`): opens `AppConfig.apiBase.resolve(url)` in the external browser
and toasts "Finish the payment in the browser, then come back to NeighborDoor."

### 1.5 Checkout page — `GET /pay/{order}?k=` (`payPage`, outside `/v1`, no cookie needed)

Headers: `Cache-Control: no-store` and its own CSP (replaces the site CSP; other security headers remain):

```
default-src 'self'; script-src 'self' 'unsafe-inline' https://checkout.razorpay.com;
frame-src https://api.razorpay.com https://checkout.razorpay.com; connect-src 'self' https://*.razorpay.com;
img-src 'self' data: https:; style-src 'self' 'unsafe-inline'
```

- Bad order id, bad/expired key, or Razorpay off → 403 "This payment link has expired".
- Loads order + post title + payer name/email/phone + payee name; missing or `payer_id ≠ key uid` → 404.
- `status='paid'` → "✅ Already paid" with "Open NeighborDoor" link.
- Otherwise renders `payHTML` (inline CSS, light/dark tokens, accent `#1d7a4b`) with a "Pay ₹X" button and
  `checkout.js`. Options: `key` (key id), `order_id`, `amount` (paise), `currency:"INR"`, `name:"NeighborDoor"`,
  `description: clean(title,60) + " · to " + clean(payeeName,30)`, `prefill:{name,email,contact}`,
  `theme:{color:"#1D7A4B"}`. `handler` POSTs `/v1/rzp/verify` with header `X-Requested-With: neighbor` and
  `{orderId, paymentId, signature, k}`; `modal.ondismiss` and `payment.failed` show status text. Checkout opens
  automatically on load.

### 1.6 Verify — `POST /v1/rzp/verify` (`verifyOnline`, no login; CSRF/IP limits apply)

1. rzpOn; ids match `rzpID`.
2. `HMAC-SHA256(key_secret, orderId + "|" + paymentId)` hex == lowercased signature (constant time), else 400.
3. Re-fetch `GET /v1/payments/{id}`: `order_id` must equal; `amount` must equal `rzp_orders.amount × 100`.
4. Status `captured` → ok; `authorized` → `POST /v1/payments/{id}/capture {amount, currency}`; else 400
   "The payment didn't go through. Nothing was charged."
5. `finishOnline(context.WithoutCancel(ctx), order, payment)` → `{ok:true}`. (`k` is accepted but not checked.)

### 1.7 Webhook — `POST /hooks/razorpay` (`rzpWebhook`, outside `/v1`: no CORS/CSRF/IP limit)

- 404 unless rzpOn **and** `RAZORPAY_WEBHOOK_SECRET` set. Body ≤ 1 MiB.
- `X-Razorpay-Signature` must equal hex `HMAC-SHA256(webhook_secret, rawBody)` → else 401 `bad_signature`.
- Acts only when `event ∈ {payment.captured, order.paid}`, `payload.payment.entity.status == "captured"`, ids valid
  and `entity.amount == rzp_orders.amount × 100`; then `finishOnline`. Always answers `200 {ok:true}` otherwise.
- Razorpay dashboard setup (docs/deploy.md): URL `https://neighbor-app.onrender.com/hooks/razorpay`, events
  `payment.captured`, `order.paid`.

### 1.8 `finishOnline(ctx, orderID, paymentID)` — idempotent recording

In one transaction: `SELECT … FROM rzp_orders WHERE order_id FOR UPDATE` (missing → 404); if already `paid` →
commit and return (verify + webhook can both arrive). Otherwise:

1. `rzp_orders SET status='paid', payment_id, paid_at=now()`.
2. Upsert `payments` (PK post_id): `method='razorpay', state='confirmed', amount, ref = paymentId without "pay_"
   (≤30 chars), fee=0, paid_at=confirmed_at=fee_paid_at=now(), fee_ref='route'` (commission was taken by Route,
   so no app fee is owed).
3. If post `status='accepted'` → `status='done', done_at=now()`.
4. If the post has a helper → chat message from the payer: "✅ Paid ₹X online with Razorpay. Order completed.
   Thank you!" (this also fires the `messages_push` trigger).
5. Commit, `slog.Info "online payment"`, `a.changed(...)` realtime update.

Earnings count `method IN ('upi','razorpay')` as "online" (`feed.go`, `admin.go`).

### 1.9 Table `rzp_orders` (migration 0010)

| column | type | meaning |
|---|---|---|
| order_id | TEXT PK | `order_…` from Razorpay |
| post_id | BIGINT → posts ON DELETE CASCADE | indexed `rzp_orders_post_idx` |
| payer_id / payee_id | BIGINT → users | |
| amount / commission / transfer | INTEGER | rupees |
| status | TEXT default `created` | `created` \| `paid` |
| payment_id | TEXT default '' | |
| created_at / paid_at | TIMESTAMPTZ | |

0010 also widens `payments_method_check` to `('cash','upi','razorpay')`.

### 1.10 Test fake (`razorpay_test.go`)

`fakeRazorpay` (httptest server, Basic auth must be `rzp_test_key:rzp_test_secret`) implements:
`POST /v2/accounts` (PAN `AAAPZ9999Z` → 400 "PAN is already linked"; else `acc_TestA…`, status `created`,
`product_config.activation_status: activated`), `GET /v2/accounts/{id}` (activated), `POST /v1/orders`
(`order_TestB…`, echoes body), `GET /v1/payments/{id}` (from a map; missing → 400), `POST …/capture`
(marks captured, records id). `TestRazorpayRoute` flips `testApp.cfg` keys at runtime and covers: off → 503;
payee_offline; payout validation (company PAN, bad UPI, short account, Razorpay rejection); masked dest
`UPI ra****@okaxis`; second PUT → 409; feed flags; payee can't start (403); 100 → 10000 paise with 9500 transfer
(5 %); order reuse; signed page + CSP; forged key → 403; forged signature → 400; capture of `authorized`;
post done, pay method razorpay, fee 0; earnings online 100; `paydone`; webhook bad sig 401 / good 200, and exactly
one chat payment message.

---

## 2. Push notifications

### 2.1 Data model (migration `0011_push.sql`)

- **`push_devices`**: `id`, `user_id` (→users, cascade), `session_hash` (the login session's token hash),
  `kind` ∈ {`fcm`,`web`}, `token` UNIQUE (FCM registration token or Web Push endpoint URL), `p256dh`, `auth`
  (web only), `created_at`, `seen_at`. Indexes on `user_id`, `session_hash`.
- **`push_outbox`**: `id`, `user_id`, `kind` (`chat|deal|news`), `title`, `body`, `tag` (same tag replaces older
  notification), `data` JSONB (tap target: `{type:chat, post, with}` | `{type:post, post}` | `{type:news}`),
  `created_at`.
- `app_config.vapid_private`, `app_config.vapid_public` (server-generated VAPID keys).
- **Trigger `messages_push`** (AFTER INSERT ON messages → `push_on_message()`): recipient = helper if the sender is
  the post owner, else the owner; skips self/NULL and recipients without any device row. Title = sender name
  (`'A neighbor'` fallback, ≤60). Body = message text, or for attachments `📷 Photo[ · text]`, `🎤 Voice message`,
  `📄 <file name or PDF>[ · text]` (≤300). Tag `chat-<postPub>-<helperPub>`, data
  `{type:'chat', post, with: helperPub}`. Then `pg_notify('neighbor_push','')`. Covers every message writer
  (typed, automatic, payment).

### 2.2 Devices are per session

`PUT /v1/push/device` stores `session_hash = currentSession.TokenHash`. Only devices whose session is live
(`sessions.revoked_at IS NULL AND expires_at > now()`) receive anything (`liveDevices`). Logout deletes the session
and calls `forgetSessionDevices` (deletes by session_hash). A login on another device revokes old sessions
(0008), which silences their devices immediately; `purgePushDevices` (hourly in `sweeper`, `sweep.go`) deletes
devices without a live session and outbox rows older than 1 day.

### 2.3 Enqueue, worker and claim (`push.go`)

Constants: channel `neighbor_push`; max 5 devices/person (oldest by `seen_at` dropped on each PUT); max age 1 h;
batch 100; 8 parallel sends; title ≤60, body ≤300; broadcast body ≤200; 6 broadcasts/hour.

- `enqueuePush(ctx, users, pushNote)` inserts one outbox row per user **that has a device**
  (`SELECT DISTINCT … FROM push_devices WHERE user_id = ANY($1)`), cleaned lengths, tag ≤120. On rows > 0:
  `kickPush()` (non-blocking send on a 1-buffer channel) + `pg_notify` for other instances. Errors only logged.
- `pusher(ctx)` (started in `App.Start`): calls `sendPushes`, then waits for a kick, ctx done, or 1-minute ticker.
  `Hub.listen` (`hub.go`) LISTENs on `neighbor_events` and `neighbor_push`; a `neighbor_push` notification or a
  listener reconnect calls `kickPush()`.
- `sendPushes`: `TryLock` (one run at a time per instance); loop: `claimPushes` →
  `DELETE FROM push_outbox WHERE id IN (SELECT id … ORDER BY id LIMIT 100 FOR UPDATE SKIP LOCKED) RETURNING …`
  (rows older than 1 h are dropped), `liveDevices`, then fan out jobs with an 8-slot semaphore. `deliverPush`
  dispatches on kind (`fcm` needs `cfg.FCM`, else skipped; unknown kind → deleted). `gone=true` deletes the device.
  Stops when a batch had < 100 rows. Delivery is at-most-once (rows deleted on claim, no retry).

### 2.4 Which events notify whom

| Event (code) | Recipient | Title | Body | Tag / data |
|---|---|---|---|---|
| Chat message (DB trigger) | other person in the thread | sender name | text / attachment label | `chat-<post>-<helper>` / chat |
| New offer on bike/food/rent (`putOffer`, only when `fresh` and kind ≠ sell) — `offerPush` | poster | food: `🍲 New offer: <title>`; bike: `🛵 <name> can give you a ride`; rent/other: `🔧 <name> can lend it to you` | food: `<name> can cook it for ₹X, ready in <etaText>.`; others: `For “<title>”. Open it to chat or choose.` | `offer-<post>` / `{type:chat, post, with: offerer}` |
| Chosen (`postAction` choose, kind ≠ sell) | chosen helper | `✅ You've been chosen!` | `<poster> picked you for “<title>”. Open the chat to sort out the details.` | `deal-<post>` / `{type:chat, post, with: helper}` |
| Cooking step (`addTrack`) | poster | `🍲 ` + stageLabels[stage] (Order confirmed, Getting ingredients, Cooking, Packing, Ready for pickup, On the way, Delivered) | the note, or `<cook> updated your order “<title>”.` | `track-<post>` / `{type:post, post}` |
| Admin broadcast (`adminPush`) | every user with a device on a live session | admin title | admin body | `news` / `{type:news}` |

`pushName(u)` = trimmed name or "A neighbor". `etaText`: `20 min`, `1 hour`, `2 hours`, `1 h 30 min`. Market
offers/acceptance and online payments notify via their automatic chat messages.

### 2.5 FCM HTTP v1 (`push_fcm.go`)

- Config `FCM *FCMAccount` (project id, client email, token URI, RSA key) from `FCM_SERVICE_ACCOUNT[_FILE]`.
- `fcmAccessToken`: RS256 JWT `{iss: client_email, scope: https://www.googleapis.com/auth/firebase.messaging,
  aud: token_uri, iat, exp: +1h}` → POST form `grant_type=urn:ietf:params:oauth:grant-type:jwt-bearer&assertion=…`;
  token cached until `expires_in − 5 min` (default 3600 s); mutex-protected.
- `sendFCM`: `POST {FCM_API}/v1/projects/{project}/messages:send` with `message{token, notification{title, body},
  data{kind + n.Data}, android{priority:HIGH, ttl:"3600s", notification{channel_id:"neighbor_alerts",
  icon:"ic_stat_neighbor", color:"#1F8A5B", sound:"default", default_vibrate_timings:true, tag}}}`.
  200 → sent; 401 on first attempt → refresh token and retry once; 404 or body containing `UNREGISTERED` → gone;
  400 with "registration token" → gone; else error (logged).

### 2.6 Web Push (`push_web.go`)

- **VAPID keys** (`vapidKeys`): loaded from `app_config`; on first use generates P-256, stores DER (std base64)
  private + base64url uncompressed public with `UPDATE … WHERE vapid_private = ''` (first writer wins), then
  re-reads. Cached in memory. `GET /v1/push/config` returns `{android: cfg.FCM != nil, webKey: publicB64}` (87 chars).
- **VAPID JWT** (`vapidJWT`): ES256, `{aud: scheme://host of endpoint, exp: +12h, sub: PUSH_CONTACT}`, raw r‖s sig.
  Header `Authorization: vapid t=<jwt>, k=<publicB64>`.
- **Encryption** (`encryptWebPush`, RFC 8291 `aes128gcm`): ephemeral P-256 sender key, random 16-byte salt;
  `PRK_key = HKDF-Extract(auth, ECDH)`, `IKM = HKDF-Expand(PRK_key, "WebPush: info\0"‖ua_pub‖as_pub, 32)`,
  `PRK = HKDF-Extract(salt, IKM)`, CEK = Expand(`"Content-Encoding: aes128gcm\0"`,16), nonce =
  Expand(`"Content-Encoding: nonce\0"`,12); plaintext + `0x02` delimiter; header `salt(16)|rs=4096(4)|idlen=65|as_pub`.
- Payload (`webPushPayload`): `{title, body, tag, kind, data}`. Request headers: `Content-Type:
  application/octet-stream`, `Content-Encoding: aes128gcm`, `TTL: 3600`, `Urgency: high`, `Topic:
  base64url(sha256(tag))[:32]` when tagged. 2xx ok; 404/410 → gone; bad endpoint/keys → gone.
- **Allowed push hosts** (`knownPushService`): exact `fcm.googleapis.com`, `updates.push.services.mozilla.com`,
  `web.push.apple.com`; suffixes `.push.services.mozilla.com`, `.notify.windows.com`, `.push.apple.com`. Checked
  on register and again on send. HTTP client: 10 s timeout, redirects never followed.

### 2.7 Device endpoints

- `PUT /v1/push/device` (rate `pushdev:<uid>` burst 6, 12/min): `fcm` token 20–4096 chars matching
  `^[A-Za-z0-9_:.\-]+$`; `web` endpoint https, no userinfo, ≤1000 chars, allowed host, `p256dh` decodes to 65 bytes
  starting 0x04, `auth` to 16 bytes. Upsert on `token` (reassigns user/session, `seen_at=now()`), then trim to 5
  newest. Returns `{on:true}`. Errors: "This phone couldn't be registered…", "This browser's notification service
  isn't supported.", "…keys aren't valid.", "Unknown device type."
- `DELETE /v1/push/device {token}` deletes that token for the user → `{on:false}`.
- `POST /v1/admin/push {title, body}` (admin + unlocked): both required ("Write a title and a message."), rate
  `adminpush:<uid>` burst 6, 0.1/min (429 "That's a lot of announcements…"); inserts news rows for distinct users
  with live-session devices; audited `push_broadcast {title, people}`; returns `{people}`.

### 2.8 Website UI (`web/index.html` "notifications (Web Push)", `web/sw.js`)

- `PUSH.ok` requires serviceWorker, PushManager, Notification and a secure context. State `pushState()`:
  `unsupported | blocked (permission denied) | on (granted && localStorage push=on) | off`.
- Account menu row "🔔 Notifications" → `pushSheet()` (texts for on/off/blocked/unsupported, Turn on / Turn off,
  "They stop when you log out, or when your account is opened on another device.").
- Home prompt `pushPromptHTML()` in `#pushSlot` ("Don't miss a message" + Turn on / Not now) shown only when live,
  state off, permission `default`, and not snoozed (`pushLater` = now + 7 days).
- `pushTurnOn`: request permission → `LS push=on` → `pushSubscribe()` (register `/sw.js` scope `/`, fetch
  `webKey`, unsubscribe if the existing subscription used another server key, subscribe `userVisibleOnly`,
  `PUT /push/device`). `pushTurnOff`: `LS push=off`, `DELETE /push/device`, unsubscribe. `pushSync()` re-registers
  after every login (called when the app goes live).
- `sw.js`: `install` → skipWaiting, `activate` → clients.claim. `push`: if a focused visible window exists and
  kind ≠ news → `postMessage {type:"neighbor-push"}` (no pop-up); else `showNotification(title ≤80, body ≤300,
  tag, renotify, icon /icon-192.png, badge /badge-96.png)`. `notificationclick`: focus an existing window and
  post `{type:"neighbor-open", data}`, else `openWindow("/?open=" + JSON)`. Page: `boot()` reads `?open=` into
  `PUSH.pending`; `pushOpen(d)`: news → home; chat with `with` → `openChat(post, with)`; else open the section
  (food → ready/sell/ask tab by `fromDish` and ownership). News pushes received in the foreground show a toast.
- Admin panel "Send a notification" form (`#admPush`, title ≤60, message ≤200) → toast "Sent to N people" or
  "Nobody has notifications on yet". The Android app has no admin panel.

### 2.9 Android UI (`mobile/lib/features/notify/push.dart`, `account_sheet.dart` `_NotifyRow`)

- `PushService.instance.start()` runs after `AppStore.start()` (`main.dart`). `Firebase.initializeApp()` failing
  → `PushStatus.unavailable` (APK built without `google-services.json`). Statuses: `starting, unavailable,
  blocked, off, on`.
- Registers on each store change when live, Firebase ready, wanted (`Prefs` key `push_off` not true), and not yet
  registered for this session token; failures back off 2 minutes. `requestPermission()` denied → `blocked`;
  else `getToken()` → `PUT /push/device {kind:fcm, token}` → `on`. Token refresh re-registers.
- Switch row "Notifications": subtitles "Not available in this version of the app", "Blocked. Allow them in
  Settings → Apps → NeighborDoor → Notifications", "Pop-ups for messages, offers and updates", "Off. Turn on…".
  Off → `DELETE /push/device`.
- Foreground messages: only `kind == news` shown, as `AppStore.notice('📣 title: body')`. Background/closed: the
  system shows the FCM notification on channel `neighbor_alerts`.
- Tap (`onMessageOpenedApp`, `getInitialMessage`): queued until logged in and loaded; news → pop to first route,
  `AppNav.go('home')`; chat + `with` → `openChat(postId, helperId)`; else section by kind (food → `ready`/`sell`/
  `ask`, dish → food/sell, sell → sell, else kind).
- Native side (`patch_android.py`, §7): `POST_NOTIFICATIONS` permission, default icon/colour/channel meta-data,
  `MainActivity` creates channel `neighbor_alerts` "Messages and deals" with `IMPORTANCE_HIGH`.

---

## 3. Environment variables (`internal/config/config.go` and others)

`env(k, d)` returns `d` when the variable is unset **or empty**. `envInt` falls back on parse error or ≤0.

| Variable | Default | Meaning | Validation / notes |
|---|---|---|---|
| `ADDR` | `:<PORT>` or `:8080` | listen address | — |
| `PORT` | — | used by `portAddr()` when ADDR unset (Render) | — |
| `DATABASE_URL` | — | Postgres URL | **required**; `normalizeDBURL` (§5) |
| `DB_MAX_CONNS` | 20 | pool size per instance | >0 int |
| `DEV_MODE` | false | shows OTPs; allows console SMS/email | `"true"` only |
| `WEB_DIR` | `../web` (Docker: `/app/web`) | static site folder | — |
| `UPLOAD_DIR` | `./uploads` (Docker: `/app/uploads`) | disk upload folder (created 0750) | — |
| `UPLOAD_STORE` | `db` | `db` (BYTEA in Postgres) or `disk` | must be db/disk |
| `OTP_PEPPER` | — | HMAC secret for OTPs; also signs `/pay` links | **required, ≥16 chars** |
| `SMS_PROVIDER` | `console` | `console` \| `msg91` | console only with DEV_MODE |
| `MSG91_AUTH_KEY`, `MSG91_TEMPLATE_ID` | '' | MSG91 OTP | — |
| `COOKIE_SECURE` | true | Secure flag on `nb_session` | `"true"` |
| `TRUST_PROXY` | false | client IP from the rightmost non-proxy `X-Forwarded-For` address | `"true"` |
| `DEV_SHOW_ADMIN_OTP` | false | also show admin codes in DEV_MODE | — |
| `GEO_URL` | `https://photon.komoot.io` | Photon geocoder (trailing `/` trimmed) | — |
| `GOOGLE_CLIENT_ID` | '' | Google sign-in web client id (public) | trimmed; empty hides button |
| `GOOGLE_CERTS_URL` | `https://www.googleapis.com/oauth2/v3/certs` | Google JWKS | — |
| `ADMIN_EMAILS` | '' | comma list, lowercased | — |
| `ADMIN_PHONES` | '' | comma list (E.164) | — |
| `ALLOWED_ORIGINS` | '' | extra CORS/CSRF origins | comma list, exact match (case-insens.) |
| `EMAIL_PROVIDER` | '' (off) | `resend` \| `brevo` \| `console` | lowercased; console needs DEV_MODE; resend/brevo need `EMAIL_API_KEY` and `EMAIL_FROM` containing `@`; anything else → error |
| `EMAIL_API_KEY`, `EMAIL_FROM` | '' | email API key / sender | trimmed |
| `RAZORPAY_KEY_ID`, `RAZORPAY_KEY_SECRET` | '' | Razorpay API keys | both or neither |
| `RAZORPAY_WEBHOOK_SECRET` | '' | webhook HMAC secret | empty → webhook 404 |
| `RAZORPAY_API` | `https://api.razorpay.com` | API base (tests: fake) | trailing `/` trimmed |
| `FCM_SERVICE_ACCOUNT` | '' | whole service-account JSON | `ParseFCMAccount`: `type=service_account`, project_id, client_email, PEM PKCS#8 RSA key; token_uri default `https://oauth2.googleapis.com/token`, must be https (or host 127.0.0.1) |
| `FCM_SERVICE_ACCOUNT_FILE` | '' | path to that JSON (used only when the above is empty) | unreadable → startup error |
| `FCM_API` | `https://fcm.googleapis.com` | FCM base | trailing `/` trimmed |
| `PUSH_CONTACT` | `mailto:karanshrivastav359@gmail.com` | VAPID `sub` | must start `mailto:` or `https://` |
| `PPROF_ADDR` | — | `cmd/api/main.go`: serves `net/http/pprof` on this address | not validated; bind to localhost |
| `TEST_DATABASE_URL` | — | Go integration tests; unset → tests skip | — |
| `POSTGRES_PASSWORD` | — | docker-compose DB password | required by compose |
| `NEIGHBOR_UPLOAD_KEYSTORE`, `_STORE_PASSWORD`, `_KEY_ALIAS`, `_KEY_PASSWORD` | — | Gradle signing (§7) | used only if the keystore file exists |
| `API_BASE` (dart-define) | `https://neighbor-app.onrender.com` | app's server | `mobile/lib/core/config.dart` |

`Load()` order of errors: FCM file/parse → PUSH_CONTACT → UPLOAD_STORE → EMAIL_PROVIDER → Razorpay pair →
DATABASE_URL → OTP_PEPPER length → console SMS without DEV_MODE. `App.New` defaults `UploadStore` to `db`.

---

## 4. HTTP layer (`app.go`, `httpx.go`, `limiter.go`, `cmd/api/main.go`)

### 4.1 Server

`main.go`: JSON slog to stdout → `config.Load` → `db.Open` → `db.Migrate` → optional pprof → `app.New` →
`Start` (hub listener, upload janitor, sweeper, pusher) → `http.Server{ReadHeaderTimeout 5s, ReadTimeout 30s,
WriteTimeout 0 (WebSockets), IdleTimeout 120s, MaxHeaderBytes 16 KiB}`; SIGINT/SIGTERM → 20 s graceful shutdown.

### 4.2 Middleware

Global (all routes): `requestID` → `recoverer` → `logRequests` → `securityHeaders`.

- **requestID**: `randToken(8)` in `X-Request-Id` and context.
- **recoverer**: logs panic with path/rid, answers 500 `{"error":{"code":"internal","message":"Something went wrong on our side."}}`.
- **logRequests**: `slog.Info "req"` (method, path, status, ms, rid) for `/v1/` only; `statusWriter.Unwrap` keeps
  WebSocket hijack working.
- **securityHeaders**: `X-Content-Type-Options: nosniff`, `Referrer-Policy: strict-origin-when-cross-origin`,
  `X-Frame-Options: DENY`, `Permissions-Policy: geolocation=(self), camera=(self), microphone=(self)` and CSP:

```
default-src 'self'; script-src 'self' 'unsafe-inline' https://cdnjs.cloudflare.com https://accounts.google.com/gsi/client;
style-src 'self' 'unsafe-inline' https://fonts.googleapis.com https://cdnjs.cloudflare.com https://accounts.google.com/gsi/style; font-src https://fonts.gstatic.com;
img-src 'self' data: blob: https://tile.openstreetmap.org https://*.tile.openstreetmap.org https://*.googleusercontent.com;
frame-src https://accounts.google.com/gsi/; media-src 'self' blob:; connect-src 'self' https://accounts.google.com/gsi/;
worker-src 'self'; manifest-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'
```

`/v1` only: `cors` → `csrf` → `ipLimit` → `loadSession`.

- **originAllowed**: empty Origin → allowed; Origin with `http(s)://` stripped equal to `r.Host` → allowed; or an
  exact (case-insensitive) entry of `ALLOWED_ORIGINS`.
- **cors**: allowed non-empty Origin gets `Access-Control-Allow-Origin: <origin>`, `-Credentials: true`,
  `Vary: Origin`; OPTIONS preflight → `Allow-Methods: GET, POST, PUT, PATCH, DELETE`, `Allow-Headers: Content-Type,
  Authorization, X-Requested-With`, `Max-Age: 600`, 204.
- **csrf**: any method other than GET/HEAD/OPTIONS needs an allowed Origin **and** `X-Requested-With: neighbor`,
  else 403 `csrf` "Request blocked." Session cookie is SameSite=Lax, HttpOnly.
- **clientIP**: with `TRUST_PROXY=true` the rightmost `X-Forwarded-For` address that is not private, loopback, CGNAT or a Cloudflare edge range (Render appends "<client>, <Cloudflare>" after whatever the caller sent), else RemoteAddr host.
- **ipLimit**: `ip:<ip>` burst 120, 600/min → 429 `rate_limited`.
- **loadSession**: token from `nb_session` cookie or `Authorization: Bearer` (≤100 chars), looked up by SHA-256
  hash in `sessions` (prepared statement); DB error → 503 `unavailable`. Revoked sessions mark `keyRevoked`.
- **requireUser**: 401 `unauthorized` (or "signed out elsewhere" when revoked); per-user `user:<id>` burst 60,
  300/min. **requireAdmin**: 403. **requireAdminUnlocked**: if the admin has a PIN, needs a live unlock (423
  `admin_locked`); each request slides the 15-minute window.
- **Limiter**: in-memory token bucket per key (`allow(key, burst, perMin)`), idle buckets swept after 30 min;
  per instance only.
- **Errors** (`httpx.go`): handlers return `apiError` → `{"error":{"code","message"}}`; others → logged + 500.
  `writeJSON` sets `Cache-Control: no-store`. `readJSON` requires `application/json`, 64 KiB cap,
  `DisallowUnknownFields`.

### 4.3 Static site (`static()`)

GET/HEAD only (else 405). `/privacy`, `/terms`, `/refund`, `/shipping`, `/contact` → `<name>.html` with
`Cache-Control: public, max-age=3600`. Any path that isn't an existing file → `/` (SPA fallback). `/` and
`/sw.js` → `Cache-Control: no-cache`. Root = `filepath.Abs(WEB_DIR)`, path cleaned.

`GET /healthz`: DB ping with 2 s timeout → `{"status":"ok"}` or 503 `{"status":"db_down"}`.

### 4.4 Route table

Auth levels: **P** public (/v1 middleware still applies), **U** requireUser, **A** requireAdmin, **AU** admin +
unlocked. "—" = outside /v1 (only global middleware).

| Method | Path | Handler (file) | Auth |
|---|---|---|---|
| GET | `/healthz` | inline (app.go) | — |
| POST | `/v1/auth/otp` | sendOTP (auth.go) | P |
| POST | `/v1/auth/verify` | verifyOTP (auth.go) | P |
| POST | `/v1/auth/logout` | logout (auth.go) | P |
| GET | `/v1/auth/config` | authConfig (google.go) | P |
| POST | `/v1/auth/google` | googleLogin (google.go) | P |
| POST | `/v1/auth/pin` | loginPin (loginpin.go) | P |
| POST | `/v1/rzp/verify` | verifyOnline (razorpay.go) | P |
| POST | `/v1/auth/pin/forgot` | forgotPin (loginpin.go) | P |
| POST | `/v1/auth/pin/forgot/verify` | forgotPinVerify (loginpin.go) | P |
| GET | `/v1/uploads/{id}` | getUpload (files.go) | P (handler checks access / signed link) |
| GET / PATCH | `/v1/me` | getMe / updateMe (auth.go) | U |
| PUT | `/v1/me/pin` | changePin (loginpin.go) | U |
| GET / PUT | `/v1/me/payout` | getPayout / setPayout (razorpay.go) | U |
| POST | `/v1/posts/{id}/pay/online` | payOnline (razorpay.go) | U |
| POST | `/v1/me/dues` | claimDues (auth.go) | U |
| GET | `/v1/me/history` | history (history.go) | U |
| GET / PUT | `/v1/me/careers` | careers (sweep.go) | U |
| GET | `/v1/geo/reverse`, `/v1/geo/search` | geoReverse, geoSearch (geo.go) | U |
| GET | `/v1/people/{id}` | person (history.go) | U |
| GET | `/v1/feed` | feed (feed.go) | U |
| GET | `/v1/ws` | serveWS (hub.go) | U |
| POST | `/v1/posts` | createPost (posts.go) | U |
| POST | `/v1/posts/{id}/actions` | postAction (posts.go) | U |
| PUT / DELETE | `/v1/posts/{id}/offer` | putOffer / deleteOffer (posts.go) | U |
| POST | `/v1/posts/{id}/track` | addTrack (posts.go) | U |
| POST | `/v1/posts/{id}/pay` | pay (posts.go) | U |
| POST | `/v1/posts/{id}/fee` | payFee (posts.go) | U |
| POST | `/v1/posts/{id}/order` | placeOrder (dish.go) | U |
| POST | `/v1/posts/{id}/cancel-order` | cancelOrder (dish.go) | U |
| POST | `/v1/posts/{id}/repost` | repost (sweep.go) | U |
| POST | `/v1/posts/{id}/respond` | respondLeg (rides.go) | U |
| POST | `/v1/posts/{id}/cancel-ride` | cancelRide (rides.go) | U |
| GET | `/v1/rides` | myRides (rides.go) | U |
| POST | `/v1/rides/plan`, `/v1/rides/book` | planRide, bookRide (rides.go) | U |
| DELETE | `/v1/rides/want` | deleteWant (rides.go) | U |
| POST | `/v1/trips` | createTrip (rides.go) | U |
| DELETE | `/v1/trips/{id}` | deleteTrip (rides.go) | U |
| POST | `/v1/trips/{id}/offer` | offerTrip (rides.go) | U |
| GET / POST | `/v1/posts/{id}/messages` | listMessages / sendMessage (posts.go) | U |
| POST | `/v1/uploads` | upload (files.go) | U |
| POST | `/v1/uploads/{id}/link` | fileLink (files.go) | U |
| GET | `/v1/push/config` | pushConfig (push.go) | U |
| PUT / DELETE | `/v1/push/device` | putPushDevice / deletePushDevice (push.go) | U |
| GET | `/v1/admin/pin` | pinStatus (auth.go) | A |
| POST | `/v1/admin/pin/unlock` | pinUnlock (auth.go) | A |
| PUT / DELETE | `/v1/admin/pin` | pinSet / pinClear (auth.go) | AU |
| POST | `/v1/admin/pin/lock` | pinLock (auth.go) | AU |
| GET | `/v1/admin/overview` | adminOverview (admin.go) | AU |
| GET | `/v1/admin/users/{id}` | adminUser (admin.go) | AU |
| POST | `/v1/admin/posts/{id}` | adminPostAction (admin.go) | AU |
| POST | `/v1/admin/users/{id}` | adminUserAction (admin.go) | AU |
| PUT | `/v1/admin/config` | adminConfig (admin.go) | AU |
| POST | `/v1/admin/push` | adminPush (push.go) | AU |
| GET | `/pay/{order}` | payPage (razorpay.go) | — (signed `k`) |
| POST | `/hooks/razorpay` | rzpWebhook (razorpay.go) | — (HMAC) |
| GET/HEAD | `/*` | static() | — |

---

## 5. Database (`internal/db/db.go`)

- **Open(ctx, url, maxConns)**: `lib/pq`; `MaxOpenConns = maxConns`, `MaxIdleConns = maxConns/2`,
  `ConnMaxLifetime 30m`, `ConnMaxIdleTime 5m`; pings up to 30 times (3 s timeout, 1 s apart) before failing.
- **Neon normalisation** (`config.normalizeDBURL`, only for `postgres://`/`postgresql://` URLs): removes the
  `channel_binding` query param (lib/pq doesn't support it) and rewrites a `-pooler.` host to the direct host
  (keeps port), because LISTEN/NOTIFY doesn't work through the pooler. DSN-style strings pass through.
- **Migrate**: `CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PK, applied_at)`;
  `SELECT pg_advisory_lock(727274)` (deferred unlock); embedded `migrations/*.sql` sorted by name; version =
  filename without `.sql`; each unapplied file runs in its own transaction together with the
  `schema_migrations` insert. Forward-only.
- Hot queries use cached prepared statements (`App.stmt/query/queryRow`, keyed by SQL text).

| # | File | Adds |
|---|---|---|
| 0001 | `init` | PostGIS; `users` (geography loc, GIST), `otp_codes`, `sessions`, `posts` (+GIST, open/user/helper idx), `offers`, `track_updates`, `payments` (PK post_id, method cash/upi, state paid/confirmed/notreceived, amount 0–100000, fee), `messages` (thread idx), `uploads`, `app_config` (single row id=1: admin_name 'Karan', notice, fee_pct 5 (0–20), admin_upi), `audit_log` |
| 0002 | `app_fee` | `payments.fee_paid_at`, `fee_ref` |
| 0003 | `done_at` | `posts.done_at` (backfilled from updated_at) |
| 0004 | `home_food` | kind `dish`; `uploads.public`; `posts.from_dish` + index |
| 0005 | `files_market` | `uploads.name`, `dur_s`, `used` (+ indexes); `upload_data` BYTEA table; `messages.att` + body check (text optional with attachment); bill index on sell posts |
| 0006 | `request_expiry` | `posts.expired_at` + index; requests shortened to 30 min; `users.career_notify_at` |
| 0007 | `segmented_rides` | `trips`, `ride_wants` (one open per user), invite/trip JSON indexes on posts |
| 0008 | `google_single_session` | phone nullable, `users.email`, `google_sub` (unique), `users_has_login` check; `sessions.revoked_at` + live index |
| 0009 | `login_pin` | `users.pin_fails`, `pin_locked_until`; `login_tickets` table |
| 0010 | `razorpay` | method `razorpay`; users `rzp_*` columns; `rzp_orders` |
| 0011 | `push` | `push_devices`, `push_outbox`, VAPID columns, `push_on_message()` + `messages_push` trigger |

---

## 6. Deployment and operations

- **`server/Dockerfile`** (build from repo root): stage 1 `golang:1.24-alpine`, `go mod download`,
  `CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" ./cmd/api`; stage 2 `alpine:3.20` + ca-certificates, tzdata,
  user `app` (uid 10001), copies binary and `web/`, creates `/app/uploads`, `ENV WEB_DIR=/app/web
  UPLOAD_DIR=/app/uploads`, `EXPOSE 8080`, `HEALTHCHECK` every 15 s via `wget http://127.0.0.1:${PORT:-8080}/healthz`.
  `.dockerignore` excludes `mobile/`, `.git/`, `docs/`, `tools/`, `*.zip`. go.mod: `go 1.24.7`, deps chi v5.1.0,
  coder/websocket v1.8.12, lib/pq v1.10.9.
- **`docker-compose.yml`**: `db` = `postgis/postgis:16-3.4` (user/db `neighbor`, `POSTGRES_PASSWORD` required,
  volume `pgdata`, `pg_isready` healthcheck); `api` builds the Dockerfile, `env_file: .env`, overrides
  `DATABASE_URL=postgres://neighbor:…@db:5432/neighbor?sslmode=disable`, port 8080, volume `uploads`, waits for
  db healthy.
- **Makefile**: `run` (DEV_MODE, DEV_SHOW_ADMIN_OTP, COOKIE_SECURE=false, WEB_DIR=../web, default pepper,
  `go run ./cmd/api`), `test` (`go vet` + `go test ./... -count=1`), `e2e` (`python3 tools/e2e.py`), `build`
  (docker build), `load` (loadtest 3000 users, 2000 posts, c=50, 30 s against :8080). `web` is in `.PHONY` but has
  no target.
- **docs/deploy.md options**: 0 = Cloudflare Quick Tunnel from a home PC; **current production = Render (Docker,
  free, Dockerfile `./server/Dockerfile`, context `.`, health `/healthz`) + Neon Postgres** with env
  `DATABASE_URL, OTP_PEPPER, ADMIN_PHONES, DEV_MODE, SMS_PROVIDER, COOKIE_SECURE=true, TRUST_PROXY=true,
  DB_MAX_CONNS=5` (+ Google, email, Razorpay, FCM); free always-on (Oracle Cloud, AWS free plan, sslip.io);
  A = one VPS with Compose + Caddy HTTPS + pg_dump backups; B = AWS ECS Fargate + RDS + EFS + ALB (idle timeout
  120 s) with autoscaling 2–10. Also sections for Google sign-in, PIN emails (Resend/Brevo), Razorpay Route and
  FCM setup (enable "Firebase Cloud Messaging API" if `403 SERVICE_DISABLED`).
- **`cmd/loadtest`**: flags `-db -url -users -posts -c -d -writes(0.1)`; deletes users with phone `+9170%`,
  seeds users over ~25 km of Bengaluru with sessions (bearer tokens) and open posts of all four kinds, `ANALYZE`;
  clients send 90 % `GET /v1/feed`, 10 % `PUT /v1/posts/{id}/offer` with `X-Forwarded-For` per user (run API with
  TRUST_PROXY=true); 400/404/409 count as OK; prints req/s and p50/p95/p99/max.
- **docs/performance.md** (2 vCPU / 7 GB, API + DB + generator on one box): 10 clients 263 req/s p50 36 ms p95
  67 ms p99 83 ms; 50 clients 249 req/s 194/309/395 ms; 150 clients 284 req/s 508/879 ms/1.07 s; 0 errors.
  ≈ 8,000–10,000 concurrent app users. Gains from PostGIS sphere distance (15× vs spheroid) and prepared
  statements. Scaling stages and future work: read replica, Redis limits, pgx, archiving.

---

## 7. CI and the Android build

**`.github/workflows/android.yml`** ("NeighborDoor Android app"): on push to `main`/`master` touching
`mobile/**` or the workflow, plus manual dispatch; concurrency `android-<ref>` cancels in progress; ubuntu,
40 min timeout, working dir `mobile`. Steps: checkout v4 → setup-java v4 (temurin 17) → subosito/flutter-action v2
(stable, cache) → `flutter --version` → `bash tool/prepare_android.sh` → `flutter pub get` →
`flutter analyze --no-fatal-infos --no-fatal-warnings` → `flutter test` →
`flutter build apk --release --dart-define=API_BASE=https://neighbor-app.onrender.com` → copy to
`neighbordoor-<version>-build<run_number>.apk` → upload-artifact v4 `neighbordoor-android-apk`, 30 days. There
is no Go/server CI.

**`prepare_android.sh`**: if `android/app/build.gradle.kts` is missing runs
`flutter create --platforms=android --org com.aitainment --project-name neighbor --android-language kotlin .`,
then `python3 tool/patch_android.py`. Idempotent.

**`patch_android.py`** (fails loudly via `need()` if the template changed):
1. `build.gradle.kts`: `minSdk = maxOf(24, flutter.minSdkVersion)`; signing config `neighbor` — if
   `NEIGHBOR_UPLOAD_KEYSTORE` points to an existing file use it with `NEIGHBOR_UPLOAD_STORE_PASSWORD`,
   `NEIGHBOR_UPLOAD_KEY_ALIAS`, `NEIGHBOR_UPLOAD_KEY_PASSWORD`; else test key
   `../../android-keys/neighbor-test.p12` (alias `neighbor`, password `neighbor-test-key`, pkcs12). Debug and
   release both use it; release adds `proguardFiles(proguard-android-optimize.txt, proguard-rules.pro)`.
2. Manifest: permissions INTERNET, ACCESS_NETWORK_STATE, ACCESS_FINE/COARSE_LOCATION, RECORD_AUDIO; label
   `NeighborDoor`; `roundIcon`, `allowBackup="false"`, `fullBackupContent="false"`; `<queries>` for VIEW https,
   VIEW upi, SENDTO mailto, DIAL tel.
3. Notifications: `POST_NOTIFICATIONS` permission; meta-data `default_notification_icon=@drawable/ic_stat_neighbor`,
   `default_notification_color=@color/neighbor_notification` (#1F8A5B), `default_notification_channel_id=neighbor_alerts`;
   rewrites `MainActivity.kt` to create channel `neighbor_alerts` ("Messages and deals", high importance,
   description "New messages, offers and updates on your requests") on Android 8+.
4. Firebase: if `mobile/firebase/google-services.json` exists → copied to `android/app/`, adds plugin
   `com.google.gms.google-services` 4.4.4 to `settings.gradle.kts` and the app plugin block; otherwise builds without
   notifications (prints a note). The file is public config (ships in APK); the **service-account key** is a secret
   (`.gitignore` blocks `*firebase-adminsdk*.json`, `*service-account*.json`). Currently only `README.md` is in
   `mobile/firebase/`.
5. Copies `tool/android_proguard.pro` (dontwarn errorprone, javax.annotation, checkerframework, j2objc, play.core)
   to `proguard-rules.pro`; copies `tool/android_res/*` (launcher icons, adaptive icons, `ic_stat_neighbor`
   drawables, `ic_launcher_background` #1D7A4B, `neighbor_colors.xml`) into `res/`.

Test key SHA-1 (for the Google Android OAuth client): `10:DF:29:5E:D5:01:F9:07:96:1C:F7:72:B9:A4:FD:BA:49:2F:10:40`
(`mobile/android-keys/README.md`). App id `com.aitainment.neighbor`; pubspec version `1.2.1+4`.

---

## 8. Tests

Go integration tests need `TEST_DATABASE_URL` (PostGIS); `setup(t)` drops/recreates `public`, migrates, builds
an `App` with DEV_MODE, admin phone `+919999900001`, raised OTP IP budgets, and returns cookie-jar clients
(`do/must` always send `X-Requested-With` and `Origin`; `login` = OTP → PIN `4826` → PATCH /me).

| Test (file) | Covers |
|---|---|
| `TestFoodDealEndToEnd` (app_test.go) | 3 km visibility, private landmark, hidden competing offers, attack attempts, choose sets price, chat privacy, fee off until admin UPI, rating |
| `TestAdminAndAuthGuards` (app_test.go) | reserved names, bad UPI, admin endpoints blocked for non-admins, CSRF header required, admin PIN lock/unlock, pause, admin hide |
| `TestOTPLimitsAndConcurrentOffers` (app_test.go) | OTP rate limits; many concurrent offers on one ride, then choose |
| `TestDevModeHidesAdminOTP` (app_test.go) | DEV_MODE doesn't reveal admin codes unless DEV_SHOW_ADMIN_OTP |
| `TestReceiverConfirmCompletesOrder` (app_test.go) | payee-only confirm completes order; chat closes; app fee once; history; profile visibility |
| `TestChatClosedForOthersAfterChoose` (app_test.go) | other offerers can't keep chatting after choose |
| `TestHomeFoodListingAndOrders` (dish_test.go) | dish listings, orders, last-plate race, cancel returns stock, paid can't cancel, sold out |
| `TestGeoReverseAndSearch` (geo_test.go) | Photon proxy with fake, caching, logged-out blocked |
| `TestGoogleLoginAndOneDevice` (google_test.go) | Google login (fake JWKS), one device at a time, linking rules |
| `TestLoginPin` (loginpin_test.go) | PIN creation, weak PINs, ticket reuse, lockout, Forgot-PIN email, change PIN, expired ticket, admin reset |
| `TestMarketplaceListingRequestsAndBill` (market_test.go) | listing photos/bill privacy, buy requests in chat, price drop, decline/accept, limits |
| `TestChatAttachments` (market_test.go) | attachment ownership, previews, file access, signed PDF links, voice byte ranges |
| `TestPushNotifications` (push_test.go) | fake FCM + fake TLS browser: config, device validation, offer/choose/chat/cooking/broadcast pushes, encryption + VAPID check, silence after other-device login and logout, dead token removal |
| `TestWebPushRFC8291Vector` (push_test.go) | `encryptWebPush` matches RFC 8291 Appendix A |
| `TestEtaText` (push_test.go) | ETA wording |
| `TestRazorpayRoute` (razorpay_test.go) | full Route flow (§1.10) |
| `TestPlanRidesSegments` (rideplan_test.go) | segment planner: windows, partial rides, timing limits |
| `TestLegNeighborhood` (rideplan_test.go) | leg endpoints stay within neighbourhood distance |
| `TestPlanRidesFastWithManyTrips` (rideplan_test.go) | planner speed with 800 trips |
| `TestSegmentedRides` (rides_test.go) | trips, wants, booking legs, yes/no, seats, saved search offers, cancel/delete, auto-close |
| `TestRequestsExpireAndRepost` (sweep_test.go) | request expiry, 15-min grace, history, repost, market exempt, careers notify |
| `TestNormalizeDBURL` (config_test.go) | Neon pooler/channel_binding rewrite |
| `TestPortAddr` (config_test.go) | PORT → ADDR |
| `TestFCMServiceAccount` (config_test.go) | bad service-account JSON rejected, Load reports FCM error |

**`tools/e2e.py`** (Playwright, server on :8080 in DEV_MODE): three Chromium contexts with geolocation. Asha and
Ravi log in (phone → on-screen "Test mode code" → PIN 4826 → profile with GPS); Asha posts a food request with a
private landmark; Ravi sees it live without the landmark and offers ₹130 / 45 min; Asha accepts; Ravi sees the
landmark and posts a "cooking" step; both chat; Asha marks cash paid, Ravi confirms → "Order completed"; admin
(`9999900001`) opens the admin panel and sees stats and the post. Optional screenshots; collects console errors;
prints "E2E PASSED".
