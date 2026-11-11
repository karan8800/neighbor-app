# 01 · Accounts, login and admin

Scope: phone OTP, Google sign-in, the two-step login with the account PIN, sessions (one device at a time),
profile (`/me`), history/earnings/dues, people profiles, and the admin panel. All facts below come from the
code (`server/internal/app/*.go`, migrations, `config.go`, `web/index.html`, `mobile/lib`).

## 1. Shared building blocks

| Item | Where | Value / behaviour |
|---|---|---|
| Error shape | `httpx.go: h, errf` | `{"error":{"code","message"}}`; message is shown to users as-is. Non-`apiError` → 500 `internal` "Something went wrong on our side. Please try again." |
| Common errors | `httpx.go` | `unauthorized` 401 "Please log in again." · `forbidden` 403 "You can't do that." · `not_found` 404 "This was removed or doesn't exist." · `rate_limited` 429 "Slow down a little and try again in a few seconds." · `paused` 403 "The admin has paused posting and messaging for your account." |
| JSON input | `httpx.go: readJSON` | Content-Type must start with `application/json` ("Send JSON."), body ≤ 64 KiB, **unknown fields rejected** ("The request body is not valid."). |
| CSRF | `app.go: csrf` | Every non-GET/HEAD/OPTIONS under `/v1` needs an allowed `Origin` (empty, same host, or `ALLOWED_ORIGINS`) **and** `X-Requested-With: neighbor`, else 403 `csrf` "Request blocked." |
| Rate limiter | `limiter.go: allow(key, burst, perMin)` | In-memory token bucket per instance; buckets idle > 30 min are dropped every 5 min. |
| Global limits | `app.go: ipLimit`, `auth.go: requireUser` | Per IP `ip:<ip>` burst 120, 600/min (all `/v1`). Per user `user:<id>` burst 60, 300/min (logged-in routes). |
| Client IP | `app.go: clientIP` | With `TRUST_PROXY=true`, the rightmost `X-Forwarded-For` address that is not a private network or Cloudflare (the leftmost entries are caller-controlled); else `RemoteAddr`. |
| Random tokens | `validate.go: randToken(n)` | `n` random bytes, base32 (no padding), lower-case. `randToken(32)` = 52 chars. |
| Public ids | `validate.go: newPublicID` | `u_` + `randToken(10)` (16 chars) for users, `p_…` for posts; regex `^[a-z]_[a-z2-7]{10,32}$`. |
| Text cleaning | `validate.go: clean(s,max)` | Control chars → space, trimmed, cut to `max` runes. |
| Phone | `validate.go: normPhone` | Keep digits; 10 digits → `91`+d; 11 digits starting `0` → `91`+rest; result `+`… must match `^\+91[6-9]\d{9}$`. |
| UPI | `validate.go: upiRe` | `^[A-Za-z0-9._-]{2,256}@[A-Za-z][A-Za-z0-9]{1,63}$` (same regex `UPI_RE` on web, `okUpi` on mobile). |
| Lat/lng | `validate.go: okLatLng` | Not NaN, in range, and not exactly (0,0). |
| `sha()` | `auth.go` | SHA-256 hex; used for session and ticket token storage. |
| Audit | `hub.go: audit` | `INSERT INTO audit_log(actor_id, action, target, detail)`; actor = current user or NULL; failures only logged. |

Per-IP login budgets are fields on `App` (`app.go: New`): `otpIPBurst = 10`, `verifyIPBurst = 20` (tests raise them).

### Config (env, `config.go`) relevant to accounts

`DEV_MODE` (default false), `DEV_SHOW_ADMIN_OTP` (false), `ADMIN_PHONES` (comma list, E.164, trimmed),
`ADMIN_EMAILS` (comma list, lower-cased), `OTP_PEPPER` (required, ≥ 16 chars), `SMS_PROVIDER` (`console`
default | `msg91`; `console` refused unless `DEV_MODE=true`), `MSG91_AUTH_KEY`, `MSG91_TEMPLATE_ID`,
`COOKIE_SECURE` (default true), `TRUST_PROXY` (false), `GOOGLE_CLIENT_ID` (empty = Google off),
`GOOGLE_CERTS_URL` (default `https://www.googleapis.com/oauth2/v3/certs`), `EMAIL_PROVIDER` (`""` off |
`console` needs DEV_MODE | `resend` | `brevo`; the last two need `EMAIL_API_KEY` and an `EMAIL_FROM` containing `@`),
`EMAIL_API_KEY`, `EMAIL_FROM`.

## 2. Phone OTP (step 1) — `auth.go`, `sms.go`

Constants (`auth.go`): `otpTTL = 5 min`, `otpMaxAttempts = 5`, `otpResendGap = 30 s`, `otpMaxPerHour = 5`.

### POST `/v1/auth/otp` `{phone}` — `sendOTP`
1. `normPhone`; invalid → 400 "Enter a valid 10-digit Indian mobile number."
2. IP limit `otp-ip:<ip>` burst 10, 10/min → 429 `rate_limited`.
3. Reads `otp_codes` row for the phone. If it exists:
   - sent < 30 s ago → 429 `otp_wait` "Please wait N seconds before asking for a new code." (N = remaining + 1);
   - window started < 1 h ago and `sent_count ≥ 5` → 429 `otp_limit` "Too many codes requested. Try again in an hour."
4. Code = 6 random decimal digits (`randomDigits`, crypto/rand). Stored as `otpHash(phone, code)` =
   HMAC-SHA256(key `OTP_PEPPER`, msg `phone + ":" + code`) hex. Upsert sets `expires_at = now+5 min`,
   `attempts = 0`, `last_sent_at = now`; `sent_count`/`window_start` reset when the window is older than 1 h, else count+1.
5. Sends via SMS with a 10 s timeout; failure → 502 `sms_failed` "We couldn't send the SMS. Please try again."
   (the row is already written, so the resend gap still applies).
6. Response `{ok, phone}` (+ dev fields below).

**DEV_MODE:** if `DEV_SHOW_ADMIN_OTP=true` or the phone is not an admin → `devCode` is returned (web/mobile show
"Test mode code: …"). For admin phones → `devAdmin: true` and the code is only in the server log
(`consoleSMS` logs `DEV OTP (never in production)`). `isAdminPhone` = in `ADMIN_PHONES` or a `users` row with
`role='admin'`; **a DB error counts as admin** (code stays hidden).

**SMS providers (`sms.go: newSMS`):** `msg91` → `POST https://control.msg91.com/api/v5/otp?template_id=<T>&mobile=<phone without +>`,
header `authkey`, body `{"otp": code}`, client timeout 10 s, status ≥ 300 = failure (DLT template). Anything else → `consoleSMS`.

### POST `/v1/auth/verify` `{phone, code}` — `verifyOTP`
1. Code trimmed; invalid phone or `len(code) != 6` → 400 "Enter the 6-digit code." (digits not checked).
2. IP limit `verify-ip:<ip>` burst 20, 20/min.
3. Transaction, row `FOR UPDATE`. No row → "Ask for a code first."; expired → "This code has expired. Ask for a new one.";
   `attempts ≥ 5` → 429 `otp_locked` "Too many wrong tries. Ask for a new code."; mismatch (constant-time) →
   `attempts+1`, commit, 400 "That code is wrong."
4. Success: delete the `otp_codes` row; upsert `users` by phone (new: `public_id`, `phone`, role `admin` if in
   `ADMIN_PHONES` else `user`; existing: role is **promoted** to admin when in `ADMIN_PHONES`, never demoted).
   `isNew` = `xmax = 0`. Then `loginStep(…, "otp", isNew)` (section 4). No session yet.

## 3. Google sign-in (step 1) — `google.go`

`GET /v1/auth/config` → `{googleClientId, phone: true}` (empty id hides the Google button on web and mobile).

### Token verification (`verifyGoogle`)
1. Raw JWT must have 3 parts and be ≤ 4096 bytes; header `alg == "RS256"` and non-empty `kid`.
2. Key from `googleKey(kid)` (JWKS cache, below); RSA PKCS#1 v1.5 SHA-256 signature over `header.payload`.
3. Claims: `iss` ∈ {`accounts.google.com`, `https://accounts.google.com`}; `aud == GOOGLE_CLIENT_ID` (and id set);
   time: reject if `exp < now-30`, `iat > now+300`, or `nbf` set and `> now+300` → 401 `google_expired`
   "That Google sign-in expired. Tap the button again."; `sub` and `email` non-empty and `email_verified` true
   (bool `true` or string `"true"`) else 401 `google_unverified` "Use a Google account with a verified email."
4. Email lower-cased and trimmed. Any other failure → 401 `google_invalid` "Google sign-in didn't work. Please try again."

### JWKS cache (`googleKey`, global `googleKeys`, mutex)
- Hit if `kid` is known and cache not expired.
- If the last fetch was < 10 s ago and keys exist: return known key or `google_invalid` (no refetch storm).
- Fetch `GOOGLE_CERTS_URL` with 5 s timeout, body ≤ 64 KiB; non-200/bad JSON/network → 503 `google_down`
  "Couldn't reach Google. Try again, or log in with your phone." Only `kty=RSA` keys, exponent 1–4 bytes.
- TTL from `Cache-Control: max-age` if > 60 s, else 1 h.

### POST `/v1/auth/google` `{credential, link}` — `googleLogin`
- `GOOGLE_CLIENT_ID` empty → 503 `google_off` "Google sign-in isn't set up yet. Log in with your phone."
- IP limit `google:<ip>` burst 20, 30/min.
- **`link: true`** (must already be logged in, else 401 `unauthorized`): if another user has this `google_sub`
  or `lower(email)` → 409 `google_taken` "This Google account is already used by another NeighborDoor account."
  Otherwise sets `google_sub`, `email` on the current user (overwrites any previous Google link) → `{ok, email}`.
  No session change, no PIN asked.
- **Login:** transaction; `SELECT … WHERE google_sub = $sub OR lower(email) = $email ORDER BY (google_sub=$sub) DESC LIMIT 1 FOR UPDATE`.
  - none → INSERT user (`email`, `google_sub`, `name` = `clean(given_name or first word of name, 30)`, no phone), `isNew = true`;
  - found → update `google_sub`, `email`; role promoted to admin if email ∈ `ADMIN_EMAILS` (never demoted).
  - Then `loginStep(…, "google", isNew)`.
- Uniqueness is enforced by partial unique indexes `users_email_uq (lower(email))` and `users_google_uq (google_sub)` and
  CHECK `users_has_login (phone IS NOT NULL OR google_sub IS NOT NULL)` (migration 0008). There is no endpoint to add a phone to a Google-only account.

Mobile (`core/google_auth.dart`): `GoogleSignIn.instance.initialize(serverClientId)` once, `authenticate(scopeHint: ['email'])`,
sends `idToken`; cancel/interrupt → null (toast "Google sign-in didn't finish…"); always `signOut()` afterwards so the next login can pick another account.

## 4. Step 2: account PIN — `loginpin.go`

Constants: `ticketTTL = 10 min`, `pinMaxFails = 5`, `pinLockFor = 15 min`, `mailCodeTTL = 10 min`,
`mailCodeGap = 45 s`, `mailCodeSends = 4`, `mailCodeTries = 5`, `pinTicketTries = 5`.
`errTicket` = 401 `login_expired` "Your login timed out. Please log in again."

### Login ticket (`loginStep`)
- Deletes this user's tickets and all expired tickets, creates `login_tickets` row: `token_hash = sha(randToken(32))`,
  `user_id`, `method` (`otp`|`google`), `new_user`, `expires_at = now+10 min`; counters default 0, `reset_ok=false`.
- Response: `{ok, step, ticket, newUser, canEmail, email}`; `step = "pin"` if `users.pin_hash` set else `"set_pin"`;
  `canEmail = email != "" && mailer configured`; `email` masked (`maskEmail`: first char + `*`×min(len-2, 8) + last char + `@domain`; names ≤ 2 chars → `x*@domain`);
  `lockedFor` (seconds+1) when `pin_locked_until` is in the future.
- `loadTicket`: token ≤ 100 chars, joins `users`, `FOR UPDATE OF t, u`; missing/expired → `login_expired`.

### PIN rules (`auth.go: validPin`, `hashSecret`, `checkSecret`)
- 4–8 ASCII digits; refused if all digits equal (1111) or the PIN is a substring of `0123456789` or `9876543210`
  (any ascending/descending run: 1234, 0123, 3456789, 9876…). Messages: login/change → "Use 4 to 8 digits that aren't easy to guess (not 1234 or 1111)."; admin `PUT /admin/pin` → "Use 4 to 8 digits that aren't easy to guess."
- Hash: PBKDF2-HMAC-SHA256, **210 000 iterations** (`pinIterations`), 16-byte random salt, 32-byte key, stored as
  `pbkdf2$<iter>$<b64 salt>$<b64 key>` (raw std base64). Check accepts any iteration count ≥ 10 000, constant-time compare.

### POST `/v1/auth/pin` `{ticket, pin}` — `loginPin`
- IP limit `pin-ip:<ip>` burst 20, 20/min (shared with forgot/verify).
- **Create** (no PIN yet, or `reset_ok` after email code): `validPin`; set `pin_hash`, clear `recovery_hash`, `pin_fails=0`, `pin_locked_until=NULL`. No lock check.
- **Check:** if `pin_locked_until > now` → 429 `pin_locked` "Too many wrong PINs. Try again in N minute(s)" + `, or tap "Forgot PIN".` when email possible, else `.`.
  Wrong PIN → `pin_fails+1` (account-wide) and ticket `pin_tries+1`; at 5 fails: lock 15 min and reset `pin_fails` to 0 → `pin_locked`;
  ticket deleted when its `pin_tries ≥ 5`; otherwise 400 `pin_wrong` "Wrong PIN. N try/tries left." (N = 5 − account fails). Correct → fails/lock cleared.
- Success: delete ticket, `startSession` (section 5); if role admin, session gets `admin_unlocked_until = now+15 min`; commit;
  `afterLogin` kick; cookie set; audit `login.otp|login.google` (target = **internal numeric user id**, detail `{newPin}`).
  Response `{ok, token, newUser}` (token returned for the mobile app).

### Forgot PIN (email code)
- **POST `/v1/auth/pin/forgot` `{ticket}`** — `forgotPin`: no mailer or no email → 400 `no_email` "This account has no email for resetting the PIN. Ask support to reset it.";
  sent < 45 s ago → 429 `code_wait` "Please wait N seconds…"; `code_sends ≥ 4` on this ticket or per-user limit `pinmail:<uid>` (burst 6, 0.1/min ≈ 6/h) → 429 `code_limit` "Too many codes asked for. Try again in an hour."
  New 6-digit code hashed as `otpHash("mail:<userID>", code)`; `code_expires_at = now+10 min`, `code_sends+1`, `code_tries=0`,
  ticket `expires_at = GREATEST(expires_at, code expiry)`. Commit, then send (10 s timeout); failure → 502 `email_failed`. Response `{ok, email(masked)}`. No IP limit here.
- **POST `/v1/auth/pin/forgot/verify` `{ticket, code}`** — IP limit `pin-ip`. No/expired code → "This code has expired. Ask for a new one."; `code_tries ≥ 5` → 429 `code_locked`;
  mismatch → `code_tries+1`, "That code is wrong."; match → `reset_ok = TRUE`, `code_hash=''`, ticket `expires_at = now+10 min` → `{ok, step:"set_pin"}`. The next `/auth/pin` then creates a new PIN (and clears the lock).

### Mail providers (`mail.go`)
`console` (logs `DEV EMAIL CODE`), `resend` (`POST https://api.resend.com/emails`, `Authorization: Bearer`, `{from,to[],subject,text,html}`),
`brevo` (`POST https://api.brevo.com/v3/smtp/email`, header `api-key`, sender name parsed from `EMAIL_FROM`, default name "NeighborDoor").
10 s client timeout; status ≥ 300 logs the first 300 bytes. Subject "Your NeighborDoor code: <code>"; text says it works 10 minutes, "Use it only on the NeighborDoor website to set a new PIN."
Empty provider → `a.mail == nil` (Forgot PIN unavailable).

### PUT `/v1/me/pin` `{current, pin}` — `changePin` (logged in)
Limit `pin:<uid>` burst 5, 1/min → 429 `pin_locked` "Too many tries. Wait a few minutes and try again." If a PIN exists, `current` must match → 400 `pin_wrong` "Your current PIN is wrong."
`validPin`; same as current → "The new PIN is the same as the old one." Saves hash, clears `recovery_hash`, fails and lock. Audit `pin.changed`. (With no PIN, `current` is ignored.)

## 5. Sessions — `auth.go`, `google.go: startSession`, `hub.go`

| Aspect | Rule |
|---|---|
| Token | `randToken(32)` (52 chars). DB stores only `sha256` hex in `sessions.token_hash`. |
| Lifetime | `sessionTTL = 30 days`, fixed (no sliding). |
| Transport | Cookie `nb_session` (Path `/`, HttpOnly, `Secure` = `COOKIE_SECURE`, SameSite=Lax, MaxAge 30 d) **or** `Authorization: Bearer <token>`; Bearer wins if both. Tokens > 100 chars are ignored. |
| Loading | `loadSession` joins `sessions`/`users` where `expires_at > now()`. DB error (not "no rows") → 503 `unavailable` "Please try again in a moment." for every `/v1` request. |
| One device | `startSession` sets `revoked_at = now()` on every live session of the user, then inserts the new one. `afterLogin` publishes `{type:"kick", hid: sha(newToken), users:[uid]}` via `pg_notify`. |
| Kick delivery | `Hub.deliver`: for `kick`, every WebSocket of that user whose session hash ≠ `hid` gets `{"type":"signed_out"}` then close code 1008 "logged in on another device". |
| Revoked requests | A revoked session yields no user; `requireUser` returns 401 `signed_out_elsewhere` "You were logged out because your account was opened on another device." |
| Purge | `sweep.go` hourly: delete sessions expired or revoked > 7 days ago, and expired login tickets (afterwards revoked devices just get `unauthorized`). Push devices of dead sessions are purged too. |
| Logout | `POST /v1/auth/logout` (no login needed): deletes the session row, `forgetSessionDevices` (push), clears the cookie (MaxAge −1) → `{ok:true}`. |

Clients: web `http()` maps 401 → `unauthorized`, 423 → `admin_locked`; `signed_out_elsewhere` → `showLogin(SIGNED_OUT_MSG)`; WS `signed_out` → same.
Web `logout()` posts `/auth/logout`, removes `localStorage neighbor:me`, reloads. Mobile stores the token in `flutter_secure_storage` key `session_token`;
`Api.onAuthLost` (any `unauthorized`/`signed_out_elsewhere` outside `/auth/…`) logs out locally with `logoutReason` shown on the login screen; WS `signed_out` does the same.

## 6. Profile — `/me`

`meJSON` fields: `id` (public), `phone` ("" if none), `email`, `google` (has `google_sub`), `nick`, `area`, `upi`, `isAdmin`, `paused`,
`pinSet` (`pin_hash <> ''`), `lat`, `lng` (null when unset). Returned by `GET /v1/me`, `PATCH /v1/me` and as `feed.me`.

### PATCH `/v1/me` `{nick, area, lat, lng, upi}` — `updateMe`
- `nick = clean(nick, 30)`, empty → "Enter your name."; `area = clean(area, 60)`; `upi` trimmed.
- Reads config fresh. Non-admins: nick equal (case-insensitive) to `adminName` **or containing "admin" anywhere** → "That name is reserved for the admin. Please use your own name."
- UPI non-empty and not `upiRe` → "That UPI ID doesn't look right. It should look like name@bank."
- `lat`/`lng` required and `okLatLng` → else "Pick your area." (a name-only save is impossible).
- Location rounded to 3 decimals (~100 m) before storing in `users.loc` (geography). Admin's nick is forced to `adminName`.
- Response = updated `meJSON`. Other people see lat/lng also rounded to 3 decimals (`feed.go buildPosts`).

### Paused accounts
`users.paused`. Set by admin (`pause`). Session stays. Server refuses with `errPaused`: `createPost`, `putOffer`, `addTrack`,
`sendMessage`, `repost`, `placeOrder` (and a dish order to a paused seller is refused), `upload`, `createTrip`, `planRide` with `save`, `bookRide`, `offerTrip`, `respondLeg`.
Paying, confirming payments, `payFee`, `claimDues`, post actions are not blocked. Paused users' open posts are hidden from others' feeds (`NOT o.paused`).
Clients: web `applyBlock: S.canWrite = baseCanWrite && (isAdmin || !paused)`, banner "Your account is paused. … You can still browse."; mobile `canWrite => me.isAdmin || !me.paused`.

### Careers notify — GET/PUT `/v1/me/careers` (`sweep.go: careers`)
PUT `{notify}` sets `users.career_notify_at = COALESCE(existing, now())` when true, NULL when false. Both return `{notify, since(ms|0)}`. Admin overview counts these users as `careerInterest`.

## 7. History, earnings and app-fee dues

### GET `/v1/me/history` (`history.go: history`)
- `items`: posts with a helper, status `accepted|done`, where the viewer is owner or helper; newest by `COALESCE(done_at, deal_at, created_at)`; max 300.
  Fields: `id, kind, title, toName, area, price, status, createdAt, dealAt, deliveredAt` (first `track_updates` stage `delivered`), `doneAt` (`done_at` or `updated_at` if done),
  `by{id,name}`, `helper{id,name}` (admins shown as `adminName`), `rating`, `pay{method,state,amount,ref,paidAt,confirmedAt}`; `fee`, `feePaid`, `feePaidAt` only when the viewer is the payee.
- `expired`: the viewer's own requests with `expired_at` set, excluding segmented rides, max 50 (purged after `expiredKeepDays`).

### Earnings (`feed.go: earnings`) — in `feed.earnings` and admin views
Over `payments` where `payee_id = uid AND state = 'confirmed'`: `online` = Σamount for `upi|razorpay`, `cash` = Σamount cash, `fees` = Σfee, `count`,
plus `users.dues_claimed` (`claimed`) and `users.dues_verified` (`verified`). Clients: `due = max(0, fees − claimed)`, "waiting for admin" = `claimed − verified`.

### How the fee is computed
- `app_config.fee_pct` (NUMERIC(4,1), 0–20, default 5). `feePctNow()` = `fee_pct` **only while `admin_upi` is non-empty**, else 0.
- At payee confirmation (`posts.go: pay`, role `payee`): fee = `round(amount × feePctNow / 100)` for method `upi`, 0 for cash (config read fresh). Stored in `payments.fee`.
- Razorpay: commission `round(price × fee_pct / 100)` clamped to `[0, price−1]` is kept by Razorpay Route; the payment row is stored with `fee = 0`, `fee_paid_at = now`, `fee_ref = 'route'`.

### Paying the fee
- Per order: `POST /v1/posts/{id}/fee {ref}` (`payFee`): ref spaces removed, `^[A-Za-z0-9]{0,30}$`; only the payee; payment must be confirmed with fee > 0 and not yet paid;
  sets `fee_paid_at`, `fee_ref`, **and adds the fee to `users.dues_claimed`**; audit `fee.paid`.
- Lump sum: `POST /v1/me/dues {amount}` (`claimDues`): `0 < amount ≤ fees − claimed` else "That amount doesn't match what you owe."; `dues_claimed += amount`; audit `dues.claimed`. Does not mark individual orders.
- Admin confirms with `dues_confirm` (section 9): sets `dues_verified` to an absolute amount `0…fees`.

## 8. People — GET `/v1/people/{id}` (`history.go: person`)
- Id must match `publicIDRe`, else 404. Visible if it's you, you're admin, or you are linked: a deal between you (either side), a chat thread between you (either side),
  or they have an open, unhidden, unexpired `sell`/`dish` listing within **3 500 m** of your home. Otherwise 404.
- Response `{id, name (adminName for admins), area, isAdmin, joinedAt, helped:{<kind>:{n, avg}}, ordersDone, itemsSold, forSale}`:
  `helped` = done posts where they were helper, by kind, with average rating; `ordersDone` = their own done posts; `itemsSold` = their done `sell` posts; `forSale` = their open live `sell` posts.
- Feed reputation: `personJSON.rep` per kind `{n, avg}` (same query for everyone in the feed); `paused` only in admin view; `payOnline` when Razorpay is on and their payout account is ready.

## 9. Admin — `admin.go`, `auth.go`, `push.go`

Route guards (`app.go`): `/v1/admin/*` → `requireUser` + `requireAdmin` (role `admin`, else 403). `GET /admin/pin` and `POST /admin/pin/unlock` need only that;
everything else also needs `requireAdminUnlocked`: if the user has a PIN (`pin_hash`), the session's `admin_unlocked_until` must be in the future, else **423** `admin_locked`
"Unlock the admin panel with your PIN."; each allowed request slides the window to now + 15 min (`adminUnlockIdle`).

**Important:** the "admin PIN" uses the **same `users.pin_hash` column as the account login PIN** (migration 0001 called it "admin PIN"; 0009 made it the login PIN).

### Admin PIN endpoints
| Endpoint | Behaviour |
|---|---|
| `GET /admin/pin` | `{pinSet, unlocked}` (`unlocked` true when no PIN). |
| `POST /admin/pin/unlock {pin}` or `{recovery}` | Limit `pin:<uid>` burst 5, 1/min → 429 `pin_locked`. No PIN → unlocked. Correct PIN → unlock 15 min. Correct recovery code (normalised: upper-case, only A–Z0–9) → **clears `pin_hash` and `recovery_hash`**, audit `admin.pin_recovered`, unlocked. Else 400 "That PIN or code is wrong." |
| `PUT /admin/pin {pin}` | `validPin`; new 12-char recovery code from `ABCDEFGHJKLMNPQRSTUVWXYZ23456789`, both hashed with PBKDF2; session unlocked 15 min; audit `admin.pin_set`; returns `recoveryCode` as `XXXX-XXXX-XXXX` (shown once). |
| `DELETE /admin/pin {pin}` | If a PIN exists it must match ("Current PIN is wrong."); clears PIN + recovery; audit `admin.pin_cleared`. Next login asks `set_pin`. |
| `POST /admin/pin/lock` | `admin_unlocked_until = NULL` for this session. |

Note: `changePin`/`loginPin` clear `recovery_hash`, so a recovery code dies whenever the PIN is changed outside `PUT /admin/pin`.

### GET `/admin/overview`
`buildPosts(adminView=true)` for the newest 500 posts (includes hidden; gives `posts`, `people`), plus:
- `stats`: `users` (all), `open` (open, unexpired, not sell, not hidden), `confirmed` (accepted), `done`, `forSale` (open sell, not hidden), `conversations` (distinct post+helper in messages).
- `users`: newest 1000 — `id, nick, area, upi, isAdmin, paused, phone` (masked by `maskPhone`: first 3 + `•`×(len−7) + last 4; email accounts use `'✉ ' || email`), `posts` count.
- `ledger`: per payee over confirmed payments (max 500, by fees desc): `id, nick, upi, claimed, verified, online, cash, fees`.
- `fees`: confirmed payments with fee > 0 (max 300): `post, kind, title` ("Ride to …" for bikes), `by, amount, fee, ref, paid, at`.
- `careerInterest`, `admins` (public ids), `config {adminName, notice, fee, adminUpi, feeNow}`.

`GET /admin/users/{id}`: their last 50 own posts ∪ last 50 helped posts (admin view), `user`, `offers` count, `earnings`.

### POST `/admin/posts/{id}` `{action, title, details}` (transaction, post locked)
| action | Rule |
|---|---|
| `hide` / `unhide` | Sets `posts.hidden`. |
| `close` | Only `open`/`accepted`, else 409 `state` "This request is already finished."; status → `closed`. |
| `cancel` | Only `accepted` ("There's no deal to cancel."); blocked if payment confirmed (409 `paid` "The payment is already confirmed, so this can't be undone."); deletes the payment row; status `open`, `helper_id`/`deal_at` NULL. |
| `edit` | `title = clean(80)`, `details = clean(300)`; non-bike empty title → "Title can't be empty."; bike title kept; sets `admin_edited = TRUE`. |
| `delete` | `DELETE FROM posts` (cascades). |
| other | "Unknown action." |
Afterwards: audit `admin.post.<action>` (target post id) and a `changed` event to interested users (incl. neighbours within 3 km).

### POST `/admin/users/{id}` `{action, amount}`
| action | Rule |
|---|---|
| `pause` / `unpause` | Not for admins ("Admins can't be paused."); session kept. |
| `dues_confirm` | `0 ≤ amount ≤ earnings.fees` else "That amount is more than this person owes."; sets `dues_verified = amount` (absolute). |
| `reset_pin` | Clears `pin_hash`, `recovery_hash`, fails, lock → person creates a new PIN at next login. Allowed on anyone (incl. admins, self). |
| `make_admin` | `role='admin'`, `paused=FALSE`. |
| `remove_admin` | Not yourself ("You can't remove yourself as admin."); `role='user'`. `ADMIN_PHONES`/`ADMIN_EMAILS` users get re-promoted at their next login. |
`*_admin` invalidates the config/admin cache. Audit `admin.user.<action>` with `{amount}`. No realtime event.

### PUT `/admin/config` `{adminName, notice, fee, adminUpi}`
`adminName = clean(30)` non-empty; `notice = clean(200)`; `fee` 0–20 and not NaN ("Commission must be between 0 and 20%."), stored rounded to 0.1; `adminUpi` empty or `upiRe`.
Transaction: update `app_config` row id 1 **and set `users.name = adminName` for every admin**. Cache invalidated; audit `admin.config {fee, upiSet}`.
Config cache (`feed.go: config`) lives 5 s; payment fees and `updateMe` use `configFresh`.

### POST `/admin/push` `{title, body}`
Title `clean(60)`, body `clean(200)`, both required ("Write a title and a message."). Limit `adminpush:<uid>` burst 6, 0.1/min (6/h) → "That's a lot of announcements. Try again in a while."
Inserts one `push_outbox` row (kind/tag `news`, data `{type:"news"}`) per distinct user with a push device on a live, unrevoked session; wakes the pusher; audit `push_broadcast {title, people}`; returns `{people}`.

### Audit actions written
`login.otp`, `login.google`, `pin.changed`, `admin.pin_set`, `admin.pin_cleared`, `admin.pin_recovered`, `dues.claimed`, `fee.paid`, `payout.added`,
`admin.post.<hide|unhide|close|cancel|edit|delete>`, `admin.user.<pause|unpause|dues_confirm|reset_pin|make_admin|remove_admin>`, `admin.config`, `push_broadcast`. There is no endpoint to read the audit log.

## 10. Web screens (`web/index.html`)

| Screen / function | What it shows and does |
|---|---|
| `showLogin(msg)` "Log in" sheet | Sets mode `auth`, stops WS, hero "Welcome to NeighborDoor". Optional 🔒 message (e.g. signed out elsewhere). Google button (`googleButton`: GSI script loaded on demand, popup mode, FedCM, theme by dark mode) when `googleClientId`; "or use your phone number"; MOBILE NUMBER (maxlength 14, needs ≥ 10 digits) → "Send code" → hint "Code sent to …" plus test-mode code or the admin "find the code in the server log (docker compose logs api)" note; 6-DIGIT CODE → "Log in"; "Change number". Footer: "Logging in here logs your account out of any other device." + Terms/Privacy links. Not dismissible. |
| `pinStep(r, done)` | Modes `set` ("Create your PIN" / "One more step keeps your account safe"), `enter` ("Enter your PIN" / "Only you know it"), `code` ("Forgot PIN" / "Code sent to <masked>"), `reset` ("Set a new PIN" / "Your email is confirmed"). Two PIN fields + rule "4 to 8 digits. Not easy ones like 1234 or 1111." for set/reset. "Forgot PIN?" (emails code, or shows "write to <HELP_EMAIL> from your registered number"), "Send the code again", "Use another account". `login_expired` → back to login with the message; `pin_locked` shown inline; initial `lockedFor` note. Success → toast "PIN saved…" (new PIN) and `loadFeed`. |
| `openLocSheet(first)` profile/location | First run: "Hello, Neighbor!" (cannot be dismissed until live + location + nick, `canDismiss`). Else "Your profile · Logged in as <phone or email>". Name (read-only for admin showing adminName), "Use my current location" (GPS high accuracy, 15 s, reverse geocode), area search combo, rounding note (~100 m), optional UPI with safety note, Save / Get started, "Log out (switch account)". Client checks `reservedName` (whole word `admin` or equal to adminName) and `okUpi`. `fixAreaName` once names old "Pin …"/"My location" areas. |
| `accountSheet()` | Title nick (or adminName), "<phone/email> · <area>". Menu: Order history (with "₹X due"), Your earnings, Help & contact, About, Careers, Edit profile, Add Google login (if no Google and enabled), Get paid online (if Razorpay on), Notifications, Change/Create PIN, Log out. |
| `changePinSheet()` | Current PIN (if set), new PIN ×2, rule text; `PUT /me/pin`; toast "PIN changed". |
| `linkGoogleSheet()` | "Add Google login"; Google button → `POST /auth/google {link:true}`; toast "Google account added: <email>". |
| `historySheet()` / `billSheet(i)` | Orders list (role words, other party, date, "In progress", "App fee ₹X · Pay now"), unpaid-fee summary, "Requests nobody took" with "Post again". Bill: order number (last 6 chars of id), parties (profile links), times, payment row, rating, total, app fee block (paid ✓ or "Pay now ₹X" → `feeSheetFor`), "Report a problem" mailto. |
| `feeSheetFor` | Admin UPI QR + `upi://` link + optional UTR (client requires 6–30 alphanumerics if given) → `POST /posts/{id}/fee`. Without admin UPI: "The admin hasn't added a UPI ID for app fees yet." |
| `earningsSheet()` / `earningsCard()` | Online/cash/count, fee (now X%), paid, waiting for admin, due; with admin UPI: QR, copy, "I've paid ₹X" → `POST /me/dues` (disabled while paused). |
| `personSheet(uid)` | Name + Admin tag, area, stats (rides given, meals cooked, things lent, things bought [= sell helper], things sold, for sale now, orders completed, member since); 404 → "This profile isn't available." |
| `helpSheet()` | Help email + copy + mailto (prefilled "My number: …"), five FAQs (pay, app fee, chat closed, location, problems). |
| `aboutHTML()` (`#about`) | Hero, four sections, four steps, ₹100 split using `feeNow`, vision, "Built for trust" list, footer with legal links and Careers. |
| `careersHTML()` (`#careers`) | "WORK WITH US", "Not hiring right now", notify toggle (`/me/careers`, disabled while paused), 8 roles all "Not open", resume email. |
| Admin lock: `pinLockSheet`, `pinSetSheet(set|change|off)` | "Admin panel locked": PIN or recovery code (toggle "Forgot PIN? Use recovery code"); recovery success toast "PIN removed. Set a new one in Admin settings." Set/change shows "Save your recovery code — Shown only once" with copy. Off asks current PIN. `PIN_IDLE_MIN = 15`. `go("admin")` and every admin action check `adminOk()`; 423 → re-lock. |
| `adminHTML()` / `refreshAdmin()` (`#admin`) | Stats tiles (+ "Want job updates"), bars by section, all requests table (filters: section, status incl. expired, search) with Manage → `adminPostSheet` (Edit text, Close, Cancel deal, Hide/Unhide, Delete… with confirm), Neighbors table (masked phone, Pause/Unpause), Payments stats + ledger ("Confirm ₹X received" sends `min(claimed, fees)`), per-order app fees table, Settings form (name, commission step 0.5, admin UPI, notice), Send a notification (title 60, message 200), Admin accounts (Remove), Admin PIN card (Change/Turn off/Lock now or Set). `adminUserSheet`: stats, by-section counts, offers, UPI, received, fee owed, their requests/helped deals, Pause/Unpause + Make admin (non-admin, not self), Reset login PIN (not self). |

## 11. Mobile screens (`mobile/lib`)

| File | Screen |
|---|---|
| `app.dart: _Root` | Splash → `LoginScreen` (logged out) → `ProfileScreen(first: true)` when loaded and **no location** → `Shell`. Phase change pops to root. |
| `features/auth/login_screen.dart: LoginScreen` | Logo, "Welcome to NeighborDoor", logout reason banner, "Continue with Google" (if enabled), phone field (prefix `+91`, allows `0-9 + space`, max 14) → "Send code"; code field auto-submits on the 6th digit, "Continue", "Change number"; same footer text. Back button steps back. |
| `…/login_screen.dart: PinStep` | Same four modes and texts as web `pinStep`; success → `AppStore.signedIn(token)` (writes secure storage, reloads feed). |
| `features/auth/profile_screen.dart` | "Hello, Neighbor!" (with Log out action) or "Your profile · Logged in as …"; name (read-only for admin: "change it on the website admin panel"), GPS button, place search, chosen-area banner, rounding hint, UPI; `PATCH /me` then refresh. |
| `features/account/account_sheet.dart` | Account menu: earnings card, Order history (due), Your earnings, Help & contact, About, Careers, Edit profile, Add Google login, Get paid online, Notifications switch, Change/Create PIN (`_PinSheet`, `PUT /me/pin`), **Admin panel** (admins only; opens the website `/#admin` in the browser — no admin UI in the app), Log out (confirm dialog). |
| `earnings_sheet.dart`, `history_screen.dart`, `person_sheet.dart`, `help_sheet.dart`, `about_screen.dart`, `careers_screen.dart`, `payout_screen.dart` | Ports of the web earnings sheet ("I've paid" → `/me/dues`), order history + bill (adds "Copy bill"; Pay now → `showFeeSheet` in `deals/pay_panel.dart`; Post again), person profile, help (adds Terms/Privacy links), about, careers (same 8 roles, notify toggle), Razorpay payout. All write buttons respect `store.canWrite`. |

## 12. Database (accounts-related)

| Table | Columns (migration) |
|---|---|
| `users` | `id` BIGSERIAL, `public_id` UNIQUE, `phone` UNIQUE (nullable since 0008), `name`, `area`, `loc` geography(Point) + GIST index, `upi`, `role` (`user`|`admin`), `paused`, `dues_claimed`, `dues_verified` (≥ 0), `pin_hash`, `recovery_hash`, `created_at`, `updated_at` (0001); `career_notify_at` (0006); `email`, `google_sub` + partial unique indexes, CHECK `users_has_login` (0008); `pin_fails`, `pin_locked_until` (0009); `rzp_account`, `rzp_status`, `rzp_dest`, `rzp_name`, `rzp_checked_at` (0010). |
| `sessions` | `token_hash` PK, `user_id` (cascade), `created_at`, `expires_at`, `admin_unlocked_until` (0001); `revoked_at` + index `sessions_live_idx` (0008). |
| `otp_codes` | `phone` PK, `code_hash`, `expires_at`, `attempts`, `sent_count`, `window_start`, `last_sent_at` (0001). |
| `login_tickets` | `token_hash` PK, `user_id`, `method`, `new_user`, `expires_at`, `pin_tries`, `reset_ok`, `code_hash`, `code_expires_at`, `code_sent_at`, `code_sends`, `code_tries`, `created_at`; indexes on `expires_at`, `user_id` (0009). |
| `app_config` | single row `id = 1`: `admin_name` (default 'Karan'), `notice`, `fee_pct` NUMERIC(4,1) 0–20 default 5, `admin_upi`, `updated_at`. |
| `audit_log` | `id`, `actor_id` (SET NULL), `action`, `target`, `detail` JSONB, `created_at`. |
| `payments` (fee part) | `fee`, `fee_paid_at`, `fee_ref` (0002); `method` now also `razorpay` (0010). |
