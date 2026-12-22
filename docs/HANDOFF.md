# NeighborDoor: complete project handoff

**Local admin work — 25 October 2026:** Admin control centre changes are on `feat/admin-control-centre`, based on merged main `a5f3c47`. They are not pushed or deployed. Following the user's approval, all three findings from the earlier [ADMIN_VALIDATION.md](ADMIN_VALIDATION.md) checkpoint are now fixed locally: scoped admin order/history responses omit raw UPI, unrelated private attachments require a current unlocked Owner session and a successful audit record, and payment history joins only the checkout matching the recorded online settlement. Ordinary participant file access, external-viewer links and payer UPI remain available; privileged Owner access cannot be carried by a signed file link. Private file responses are not cached. The follow-up passed Go vet, the complete race suite (110 tests and 138 subtests, none skipped), focused compatibility/security tests, 55 Node checks and 63 Python tests. Independent source review found no concrete surviving bypass. This follow-up changes backend rules only; earlier browser/Flutter/Android checks were not rerun. Explicit owner configuration and release validation are still required before deployment. See [ADMIN_CONTROL_CENTRE.md](ADMIN_CONTROL_CENTRE.md) for panel behavior and release steps. The older status paragraph below is the retained pre-activation checkpoint; final Android 1.5.0+1001 was subsequently published.

**Status:** 25 October 2026. Earlier fixes and the Android updater were merged in PR #1 at main **38aed4a049eb0e55f004893e9c83e35b6850d13a**; GitHub checks passed and Render identifies that commit as live. The owner reports users installed **1.4.0+8 TEST-ONLY**. The local private-signed **1.5.0+1000**, Android 9+, passed the old-app migration, synthetic-data preservation, old-key rejection and next-private-version installation checks. Firebase and Google Android certificate registrations are complete with owner approval. GitHub signing secrets, Render distribution and automatic release publication are not activated at this checkpoint. See [PRODUCTION_RELEASE_VALIDATION.md](PRODUCTION_RELEASE_VALIDATION.md) for evidence and limits, and [APP_UPDATES.md](APP_UPDATES.md) for setup and migration. [APP_UPDATE_VALIDATION.md](APP_UPDATE_VALIDATION.md), [AUTO_LOCATION_VALIDATION.md](AUTO_LOCATION_VALIDATION.md) and [RELIABILITY_VALIDATION.md](RELIABILITY_VALIDATION.md) record the earlier fixes. The app is called **NeighborDoor** (it was "Neighbor" until v27).
**Owner:** Karan Kumar · GitHub `karan8800` · repo `karan8800/neighbor-app` (private) · live at <https://neighbor-app.onrender.com>.

> **Detailed reference:** every feature, rule, limit, algorithm, API field and screen is in [`docs/SPEC.md`](SPEC.md)
> (parts in `docs/spec/01…07`). Known bugs found on 21 Oct 2026 are listed in `docs/spec/07-known-issues.md`.
> These references describe the 21 October snapshot. The validation reports linked above record subsequent fixes.

This document is the project's memory. It explains what NeighborDoor is, why it is built this way, how every piece works,
where everything is hosted, what is finished and what is left. Hand it (or the GitHub repo, which contains it at
`docs/HANDOFF.md` and a short version at `CLAUDE.md`) to any developer or to Claude, and they can continue the work.

---

## Part A: For Karan (simple steps, Hinglish)

### A1. Kya ye project kisi doosre Claude account mein aage chal sakta hai?

**Haan.** Poora code, website, Android app aur ye documentation aapke **GitHub repo** (`karan8800/neighbor-app`) mein hai.
Purani Claude chat ki zarurat nahi hai. Naya Claude repo khol ke `CLAUDE.md` aur `docs/HANDOFF.md` padhega aur wahi se kaam aage
badhayega.

Ye cheezein **Claude account se alag hain**. Claude account delete karne se ye **delete nahi hongi**:

| Cheez | Kahan hai | Login |
|---|---|---|
| Code + website + app + docs | GitHub `karan8800/neighbor-app` | aapka GitHub |
| Live website/API | Render (`neighbor-app`) | Render (GitHub se login) |
| Database | Neon | Neon (GitHub se login) |
| Google login setup | Google Cloud project "Neighbor" (`neighbor-512300`) | aapka Google account |
| App notifications | Firebase project `neighbor-59693` (separate from Google login) | aapka Google account |
| Online payments | Razorpay Dashboard | aapka Razorpay account |
| Android APK | Customer builds: private GitHub Releases, delivered through the backend; Actions artifacts are for validation | aapka GitHub |

**Purana account delete karne se pehle sirf ek baat pakki karo:** ye v26 GitHub pe push ho chuka ho. GitHub pe repo kholo, upar file list mein
`CLAUDE.md` dikh rahi ho, to sab safe hai.

### A2. Naye (personal) Claude account mein kaam kaise chalu karein

1. Naye account se **claude.ai** pe login karo. Plan aisa lo jisme **Claude Code** ho (Pro ya Max). Abhi ke plans
   aur kya-kya milta hai, ye claude.ai ke pricing page pe dekh lena.
2. Browser mein **claude.ai/code** kholo.
3. Wahan **Connect GitHub** / **Sign in with GitHub** aayega. Dabao, GitHub pe **Authorize** dabao.
4. Aapka repo private hai, isliye **Claude GitHub App** install karna padega:
   - Ye link kholo: **github.com/apps/claude/installations/new**
   - Apna account **karan8800** chuno.
   - **Only select repositories** chuno, phir **neighbor-app** chuno, phir **Install** dabao.
5. Wapas **claude.ai/code** pe aao. Neeche input box ke paas **repository selector** mein `karan8800/neighbor-app` chuno.
   Branch **main** rehne do.
6. Pehla message ye bhejo (copy-paste):
   ```
   Read CLAUDE.md, docs/HANDOFF.md and docs/SPEC.md (with the parts in docs/spec/) fully.
   Then give me, in simple Hinglish, a short summary of the project and the pending tasks.
   Don't change any code yet.
   ```
7. Uske baad jo bhi feature chahiye, Hinglish mein likh do (neeche A4 mein examples hain).
8. Claude kaam karke ek **branch** banayega. Phir **Create PR** dabao, GitHub pe **Pull requests**, phir woh PR kholo,
   phir **Merge pull request**, phir **Confirm merge** dabao. 3–5 minute mein Render website ko apne aap update kar dega.
   App ka naya APK GitHub **Actions** mein ~13 minute mein ban jayega.

> Is tarike mein zip download karne, `robocopy` chalane ya `git push` karne ki zarurat nahi hai. Claude seedha GitHub pe kaam karta hai.
> Agar purana tarika (zip + robocopy + git push) chahiye, wo bhi chalega. Neeche **A5** dekho.

**Dusra tarika: sirf baat-cheet ke liye, code change nahi.** claude.ai pe ek **Project** banao, phir Project knowledge mein **+**,
phir **GitHub** chuno, aur repo chuno (`CLAUDE.md`, `docs/`, aur jo folder chahiye). Is tarike se Claude code padh sakta hai, lekin
GitHub pe badlaav khud push nahi karta. Feature banwane ke liye upar wala **claude.ai/code** tarika best hai.

### A3. Kabhi bhi kisi ko mat dena (Claude ko bhi nahi)

- Neon ka `DATABASE_URL`, `OTP_PEPPER`
- Razorpay **Key Secret** aur **Webhook Secret**
- Email/SMS provider API keys, GitHub password/token
- PAN, Aadhaar, bank account number. Screenshot bhejo to inko blur kar dena.

Ye sab sirf **Render → neighbor-app → Environment** mein jaate hain. Inhe Claude ko nahi bhejna hai.
Google Client ID aur Razorpay **Key ID** public hain, inhe share karne mein koi problem nahi.

### A4. Claude ko kaam kaise bolein (examples)

- `Home food mein "Aaj ka special" badge add karo. Web aur Android dono mein. Tests chala ke PR bana do.`
- `Razorpay Route enable ho gaya hai. Ab mujhe step-by-step batao Render mein kya daalna hai aur ₹1 ka test kaise karun.`
- `Android app mein push notifications (FCM) lagao. Jo setup mujhe Firebase pe karna hai, wo simple steps mein batao.`
- `Website pe ye error aa raha hai: <screenshot>. Fix karo.`

Hamesha ye bolo: **"web aur Android dono mein"**, **"tests chala ke"**, aur **"mujhe simple steps mein batao"**.

### A5. Purana tarika (zip se update)

Agar Claude aapko `neighbor-vNN.zip` de:

1. Zip ko `C:\Me\NeighborDoor\` mein extract karo. Folder banega `C:\Me\NeighborDoor\neighbor-vNN`. Ye project folder ke **andar nahi** banana.
2. VS Code mein project folder kholo (`C:\Me\NeighborDoor\neighbor-fullstack\neighbor-fullstack`), phir Terminal kholo aur ye chalao:
   ```
   robocopy "C:\Me\NeighborDoor\neighbor-vNN" . /E
   git add .
   git commit -m "vNN: short description"
   git push
   ```
3. Agar push pe *"refusing to allow a Personal Access Token … workflow"* error aaye, to ye chalao
   `cmdkey /delete:git:https://github.com`, phir `git push`, aur browser mein GitHub login dobara karo.

---

## Part B: Technical documentation

### 1. Product: what and why

**NeighborDoor** connects people who live within **3 km** of each other so they can help each other for a fair price. It is built for
Indian neighbourhoods (Hindi/English users, UPI and cash, cheap phones, patchy internet). It has five sections, a chat, and payments:

| Section | What people do | Server code |
|---|---|---|
| **Bike Friend: direct** | Ask for a ride now: pickup (GPS or type-ahead search), destination, when. Neighbors offer; the asker chooses one. Fare estimate (auto vs friend price), route map, Google Maps directions. | `posts.go` (kind `bike`) |
| **Bike Friend: segmented** | Riders publish trips (A→B, departure time, seats, max detour). A passenger gives destination and time; the planner joins 1–3 trips into a journey with transfers. Riders can also offer a trip to a waiting passenger. | `rideplan.go`, `rides.go`, tables `trips`, `ride_wants` |
| **Food Friend: ask** | Ask for food (plates, until when). Cooks send offers (price, ready time, note); asker picks one; the cook posts live cooking stages with photos; the private delivery landmark is shared only with the chosen cook. | `posts.go` (kind `food`), `track_updates` |
| **Food Friend: ready home food** | A cook lists today's dishes (photos, items, price per portion, portions left, veg/non-veg, pickup/delivery). Neighbors order; each order becomes a normal food deal. | `dish.go` (kind `dish`, orders are `food` posts with `from_dish`) |
| **Rent Friend** | Borrow a helmet, charger or ladder for a few hours. The "need it within" time sets the expiry. | `posts.go` (kind `rent`) |
| **Secondhand Friend** | A marketplace: 1–6 photos, category, condition, age, price (0 = free), optional private bill (photo/PDF). Buyers send a price request, the seller accepts one, and the deal follows the normal payment flow. Saved items. | `market.go` (kind `sell`) |
| **Chats** | One thread per (post, helper): text, photos, PDF, voice notes. Automatic messages for deal events. | `posts.go` messages, `files.go` |
| **Payments** | Cash, UPI (to the receiver's UPI ID) or **online via Razorpay Route** (card, UPI, netbanking; the money is split automatically). The receiver confirms; ratings follow. | `posts.go` `pay`, `razorpay.go` |
| **Notifications** | Android FCM and Web Push for chats, offers, chosen helpers, cooking steps and announcements. Registration is acknowledged for the current login; durable per-device retries and recipient checks reduce lost/stale alerts. Provider/device delivery still depends on setup and connectivity. | `push.go`, `push_fcm.go`, `push_web.go`, `push_events.go`, migrations `0011_push.sql` and `0014_push_delivery.sql` |
| **Account** | Profile (nick, area, home location rounded to ~100 m, UPI ID), history of every deal, earnings, "Get paid online" (Razorpay payout), login PIN, help, About, Careers. | `auth.go`, `history.go`, `sweep.go` (careers) |
| **Nearby area** | Foreground GPS can update the private current nearby area after permission is granted. The header opens a separate automatic/manual area selector. Saved home/profile and existing order/ride/post locations stay fixed. | `nearby.go`, migration `0015_session_nearby_location.sql`, Flutter `features/maps/nearby_*`, web nearby controller |
| **Admin** | Server-checked admin PIN lock; stats; manage any post (hide/close/cancel/edit/delete); users (pause, confirm dues, reset login PIN, make/remove admin); notice banner; commission %; admin UPI; payments ledger. Every action audit-logged. | `admin.go` |

**Why it's built this way:**

- **One Go binary** serves the API, realtime and the website. That makes it cheap to host (free tier now), fast, and easy to scale
  out later, because no state is kept in memory.
- **PostgreSQL + PostGIS** handles "who is within 3 km" with a GiST index on the server. Nobody downloads other people's data.
- **The server decides everything** (permissions, prices, fees, states). The web and the app are only screens, so they can't be tricked.
- **Single-file website.** There is no build step, so it loads fast on cheap phones and is easy to change.
- **Flutter Android app** with the same features, using the same API.

**Business rules worth knowing:**

- A bike, food or rent request stays up for **30 minutes** (rent: 30 min / 1 / 2 / 3 hours, as chosen). After a neighbor accepts, it stays at
  least **15 minutes** more. Unclaimed requests expire for everyone and stay in the poster's history with "Post again" for 90 days.
- At most **5 open requests per section** per person, **1 post per ~8 seconds**, and **20 live market listings**.
- **Commission (app fee):** set by the admin (default 5%, max 20%). It is charged only while the admin has set an admin UPI ID.
  - For cash/UPI deals, the receiver owes it as **dues**. They pay it to the admin's UPI and the admin confirms.
  - For Razorpay deals, it is deducted automatically.
- **One device at a time:** a new login logs out every other device of that account instantly.
- **Every login needs the account PIN** after Google or the phone code.

### 2. Live setup: where everything runs

| Piece | Service | Notes |
|---|---|---|
| Code | GitHub `karan8800/neighbor-app` (private), branch `main` | Source of truth. |
| API + website | **Render** web service `neighbor-app`, Docker (`./server/Dockerfile`, context `.`), health check `/healthz`, free instance | Free tier sleeps after 15 min idle (first visit then takes about a minute). Deploys from `main`. |
| Database | **Neon** Postgres (PostGIS extension), free | `DATABASE_URL` in Render env. A `-pooler` host is switched to direct automatically (realtime needs LISTEN/NOTIFY). |
| Files (photos/PDF/voice) | Inside PostgreSQL (`UPLOAD_STORE=db`, table `upload_data`) | Survives Render redeploys. Move to S3/R2 at scale. |
| Google login | Google Cloud project **Neighbor** → Google Auth Platform | **Web client** (its ID is `GOOGLE_CLIENT_ID`) with JS origin `https://neighbor-app.onrender.com`. **Android client**: package `com.aitainment.neighbor`, SHA-1 `10:DF:29:5E:D5:01:F9:07:96:1C:F7:72:B9:A4:FD:BA:49:2F:10:40`. Branding with privacy/terms links; app published. |
| Notifications | Website: Web Push, keys made by the server (nothing to set). Android: **Firebase** project (add it to the Google Cloud project "Neighbor"), `mobile/firebase/google-services.json` in the repo, service-account key in Render as `FCM_SERVICE_ACCOUNT` | Steps: `docs/deploy.md` → Push notifications. **Not set up yet** (as of v27). |
| Online payments | **Razorpay** account "Neighbor App" (activated, live mode, category ecommerce marketplace) | **Route not yet enabled.** A support ticket was raised on 21 Oct 2026 via Help & Support → Others → Integrations Assistance → Products → Route. |
| Maps / place search | OpenStreetMap tiles. Search + addresses: **Ola Maps** (`OLA_MAPS_KEY`, daily budget `OLA_MAPS_DAILY_CAP`), then **Google Maps Platform** (Places API (New) autocomplete + Place Details Essentials, Geocoding) when `GOOGLE_MAPS_KEY` is set, server-side only, daily budget `GOOGLE_MAPS_DAILY_CAP`; otherwise and on any Google failure Photon (`GEO_URL`, default photon.komoot.io), proxied and cached by the server | Next: Google map tiles on Android (Maps SDK, free in India) and the website (Dynamic Maps). |
| Android builds/checks | `.github/workflows/checks.yml` calls `.github/workflows/android.yml` on every PR/push | Ordinary artifacts are `neighbordoor-android-TEST-ONLY-<run>`, kept 14 days. Private production candidates require an explicit manual build and signing preflight; no publication/deployment step. See `RELEASE_CHECKS.md`. |
| Policy pages | `/privacy`, `/terms`, `/refund`, `/shipping`, `/contact` | Needed by Google and Razorpay. Contact: karanshrivastav359@gmail.com, Khora Colony, Ghaziabad, UP 201309; grievance officer Karan Kumar. |

**Render environment variables.** Only the names are listed here; the values are in Render. Check them in Render → Environment.

| Name | Purpose |
|---|---|
| `DATABASE_URL` | Neon connection string (**secret**). |
| `OTP_PEPPER` | 40+ random chars mixed into code hashes and file-link signatures (**secret**). |
| `ADMIN_SECRET_KEY` | 32+ random chars (**secret**). Unset = staff two-step login is off (PIN only). Set = every staff member must connect an authenticator app after their PIN; the key encrypts their secrets. Changing it makes everyone set up again (the break-glass when the Owner loses phone and backup codes). |
| `ADMIN_PHONES`, `ADMIN_EMAILS` | Who becomes admin at login. |
| `GOOGLE_CLIENT_ID` | Public web client ID. |
| `DEV_MODE`, `SMS_PROVIDER` | `true` + `console` = the phone code is shown on screen (testing). For real launch: `false` + `msg91`. |
| `PHONE_SIGNUP` | `false` while there is no SMS provider: phone login only for accounts that already have a PIN (and the owner); new accounts sign up with Google. Set on production 2026-11-04. Remove once MSG91 is live. |
| `SHOP_HOME` | `true` makes the bazaar the home page (off until buying is live). |
| `ORDER_DELIVERY_FEE` | Flat delivery charge on bazaar orders in rupees (default 20); surge/distance pricing replaces it later. |
| `DEV_SHOW_ADMIN_OTP` | Must stay `false` (admin codes never on screen). |
| `COOKIE_SECURE=true`, `TRUST_PROXY=true`, `DB_MAX_CONNS=5` | Hosting settings for Render. |
| `EMAIL_PROVIDER`, `EMAIL_API_KEY`, `EMAIL_FROM` | "Forgot PIN" emails (resend/brevo). Not set yet, so forgotten PINs are reset by the admin. |
| `RAZORPAY_KEY_ID`, `RAZORPAY_KEY_SECRET`, `RAZORPAY_WEBHOOK_SECRET` | Online payments. **Add only after Route is enabled.** The two secrets are **secret**. |
| `FCM_SERVICE_ACCOUNT` (or `FCM_SERVICE_ACCOUNT_FILE`) | Android notifications: the Firebase service-account JSON (**secret**). Empty = no Android pop-ups (website pop-ups still work). |
| Optional | `OLA_MAPS_KEY` (secret, from the Ola Maps dashboard), `OLA_MAPS_DAILY_CAP` (default 3000; Ola free tier 100,000 requests a month per API), `GOOGLE_MAPS_KEY` (secret; restrict to Places API (New) + Geocoding API), `GOOGLE_MAPS_DAILY_CAP` (default 2000), `GEO_URL`, `UPLOAD_STORE`, `ALLOWED_ORIGINS`, `MSG91_AUTH_KEY`, `MSG91_TEMPLATE_ID`, `PUSH_CONTACT`, `RAZORPAY_API` / `FCM_API` (tests only). |

Every variable, with its default and validation, is in `server/internal/config/config.go` and documented in `.env.example`.

### 3. Architecture

```
 Phone browser ──HTTPS──┐                          ┌── Google JWKS (verify ID tokens)
 Android app ───HTTPS───┤                          ├── Photon / OSM (place search, cached)
                        ▼                          ├── Razorpay API (accounts, orders, payments)
             Render: Go binary (server/cmd/api) ───┼── Resend/Brevo (Forgot PIN email, optional)
             • /v1 JSON API (chi router)           └── MSG91 (SMS, not set up yet)
             • /v1/ws WebSocket hub
             • /pay/{order} checkout page, /hooks/razorpay
             • push worker → FCM (Android) / Web Push services (browsers)
             • static web/ (index.html + policy pages)
                        │  database/sql + lib/pq (prepared statements)
                        ▼
             Neon PostgreSQL 16 + PostGIS  (data, files, LISTEN/NOTIFY for realtime fan-out)
```

- **Auth.** The website uses an HttpOnly cookie `nb_session`. The app sends `Authorization: Bearer <token>`. Every non-GET request needs
  `X-Requested-With: neighbor` and an allowed Origin (CSRF protection).
- **Realtime.** Each write calls `a.changed(...)`, which does a Postgres `NOTIFY`. Every API instance `LISTEN`s and pushes small events over
  WebSocket to the people involved or nearby (`{type:"changed",post}`, `{type:"message",post,hid,msg}`, `{type:"signed_out"}`).
  Clients then re-fetch `/v1/feed`.
- **Notifications** use an outbox. A change writes `push_outbox` rows; chat messages do it through the
  `messages_push` database trigger; offer/chosen/cooking events use `a.enqueuePushTx` in the same
  transaction as the business change. Migration 0014 snapshots eligible device/session pairs into
  `push_deliveries`. Workers claim due deliveries with `FOR UPDATE SKIP LOCKED`, a two-minute lease
  and bounded parallelism; successful devices are acknowledged separately from failed devices.
  Retries use backoff/jitter and provider `Retry-After`, up to eight attempts while the event is less
  than one hour old. A crash can leave a lease to be reclaimed instead of deleting the event first.
  This is **at-least-once delivery semantics within retry/age limits**, not exactly once or guaranteed
  phone receipt: a provider may accept a request whose acknowledgement is lost, so a retry can repeat
  it. Session/recipient checks prevent old queue entries from moving to a later login; notifications
  already accepted by a provider cannot be recalled on logout.
- **Background jobs** run in-process:
  - The sweeper, every 30 s, expires requests and closes old ride legs.
  - Hourly, it purges expired sessions and login tickets and deletes expired posts older than 90 days.
  - The upload janitor deletes files that were never attached after a day.
- **Rate limits.** An in-memory token bucket per IP and per user, plus tighter per-action limits (post, offer, message, upload, OTP,
  PIN, Razorpay). With several instances, move it to Redis.

### 4. Repository map

```
CLAUDE.md                 short guide for AI/devs (read first)
README.md                 overview + how to run
Makefile                  run / test-server / test-web / test-mobile / check / e2e / build / load
docker-compose.yml        local PostGIS + API
.env.example              every env var, documented
.github/workflows/checks.yml   Quality gate on every PR/push/manual run
.github/workflows/android.yml  strict Flutter + test APK; manual production-candidate mode
server/
  Dockerfile              multi-stage → alpine, runs as non-root, serves web/
  cmd/api/main.go         config → db.Open → db.Migrate → app.New → HTTP server, graceful shutdown
  cmd/loadtest            seeds users/posts and measures throughput (docs/performance.md)
  internal/config         env vars + validation (config_test.go)
  internal/db             pool + embedded migrations 0001…0015
  internal/app            handlers and rules (table below)
web/index.html            entire website (HTML + CSS + JS)
web/{privacy,terms,refund,shipping,contact}.html
mobile/                   Flutter app (section 9)
tools/e2e.py              original full-deal browser test (Playwright)
tools/e2e_payment_order.py, tools/e2e_reliability.py   local/CI browser regressions
tools/check_release.py    static checks, no-skipped-Go-tests gate, Android preflight
tools/build_web.py        historical one-time converter (not used any more)
docs/                     HANDOFF.md (this), api.md, deploy.md, security.md, performance.md, RELEASE_CHECKS.md
```

`server/internal/app` files:

| File | Responsibility |
|---|---|
| `app.go` | `App` struct, router (all routes), middleware (security headers + CSP, CORS/CSRF, rate limit, client IP), static files |
| `httpx.go` | JSON helpers, `apiError`, `errf`, `badRequest`, `conflict`, `ok` |
| `validate.go` | `clean` (trim, strip control chars, cap length), validators |
| `auth.go` | phone OTP send/verify, sessions (`startSession` revokes other devices), `/me`, profile, dues |
| `google.go` | Google ID-token verification (RS256/JWKS, iss/aud/exp/email_verified), login/link |
| `loginpin.go` | two-step login: tickets, PIN create/check (PBKDF2), lockout, Forgot-PIN email codes, change PIN |
| `mail.go`, `sms.go` | email (console/resend/brevo) and SMS (console/msg91) senders |
| `posts.go` | create post, actions (choose/close/done/reopen/rate/drop/price/decline/renew), offers, cooking track, pay, fee, messages |
| `feed.go` | `loadPost`, `/feed` (nearby open posts, own deals, people, config, earnings), JSON shapes |
| `dish.go` | ready home food listings and orders |
| `market.go` | secondhand listings, price requests, private bills, automatic chat messages |
| `rideplan.go`, `rides.go` | segmented rides: matching algorithm; trips, wants, plans, bookings, leg responses |
| `files.go` | uploads (type sniffed from bytes), access control, serving, signed file links, janitor |
| `geo.go` | validated Photon search/reverse responses, bounded cache + budgets, coordinate-safe reverse-cache reuse, short negative-cache TTL |
| `history.go` | a person's full deal history |
| `hub.go` | WebSocket hub, NOTIFY/LISTEN, kick on new login, `audit` |
| `limiter.go` | token-bucket limiter |
| `sweep.go` | request expiry, purges, "Post again" (`repost`), careers notify-me |
| `razorpay.go` | Route linked accounts (payout), online pay orders, checkout page, verify, webhook, `finishOnline` |
| `push.go` | durable per-device notification leases/retries/acknowledgements, atomic queueing, session-scoped registration/removal, announcements and cleanup |
| `push_fcm.go`, `push_web.go` | senders: FCM HTTP v1 (service-account JWT → OAuth token), Web Push (VAPID + RFC 8291 encryption) |
| `push_events.go` | texts for offer / chosen / cooking-step notifications |
| `admin.go` | admin PIN, overview, user/post actions, config |

### 5. Data model (PostgreSQL)

Migrations live in `server/internal/db/migrations` and run automatically at startup, in order. They are append-only.

| Migration | Adds |
|---|---|
| 0001_init | `users` (phone, nick, area, `loc` geography, upi, role, admin PIN…), `otp_codes`, `sessions` (token hash), `posts` (kind bike/food/rent/sell, status open/accepted/done/closed, `loc`, price, `extra` JSONB per kind, helper, `drop_info` private, rating, hidden, expires_at), `offers`, `track_updates`, `payments`, `messages`, `uploads`, `app_config` (admin_name, notice, fee_pct, admin_upi), `audit_log` |
| 0002_app_fee | payments `fee_paid_at`, `fee_ref` |
| 0003_done_at | posts `done_at` |
| 0004_home_food | kind `dish`, uploads `public`, posts `from_dish` |
| 0005_files_market | uploads name/duration/used, `upload_data` (file bytes), message attachments `att`, bill index |
| 0006_request_expiry | posts `expired_at`, users `career_notify_at` |
| 0007_segmented_rides | `trips`, `ride_wants`, indexes on `extra->invite`, `extra->seg->trip` |
| 0008_google_single_session | users `email`, `google_sub` (phone now optional), sessions `revoked_at` |
| 0009_login_pin | users `pin_fails`, `pin_locked_until`; `login_tickets` |
| 0010_razorpay | payment method `razorpay`; users `rzp_account/status/dest/name/checked_at`; `rzp_orders` |
| 0011_push | `push_devices` (per session), `push_outbox`, app_config VAPID keys, `messages_push` trigger |
| 0012_food_order_requests | Atomic food-order retry receipts, scoped to buyer/listing/request ID |
| 0013_payment_deal_binding | Razorpay accepted-deal snapshots and durable captured-payment review records |
| 0014_push_delivery | `push_deliveries`: per-device/session snapshot, attempt count, due time and lease; transactional snapshot trigger; best-effort conversion of recent legacy outbox rows only to eligible pre-existing devices |
| 0015_session_nearby_location | Private session nearby mode/point/label/revision/timestamps and a partial spatial index; saved `users.loc` remains intact |
| 0016_admin_security | users `admin_scope`, `admin_access_revoked`, separate admin panel PIN/recovery hashes and lockout; audit log indexes |
| 0017_deal_events_ledger | Append-only `deal_events` (every post status/helper change) and `payment_ledger` (every payment change, removal, fee settlement and dues total change), written by triggers on `posts`, `payments` and `users` in the same transaction; actor/source come from `a.begin(ctx, source)`; UPDATE/DELETE/TRUNCATE refused; opening rows for existing data (`source = migration`) |
| 0018_support_tickets | Customer care: `support_tickets` (number shown as T-100001, topic, optional order, status open/waiting/resolved, assignee, call requested/done; one active ticket per customer by a partial unique index), `support_messages` (customer + agent replies and internal notes, append-only) and `support_ticket_events` (append-only history of status, assignee and call changes, written by a trigger with actor/source) |
| 0019_support_priority_audit_ip | `audit_log.ip` (client IP on every audit row) + index for de-duplicated ticket-view audits; `support_tickets.priority` (normal/high/urgent; safety starts urgent, existing safety tickets back-filled), `escalated_at`, `escalated_by`; `support_ticket_events.priority`/`escalated`; trigger also records priority and escalation changes |
| 0020_shops_products | `pg_trgm`; `shops` (one per owner: name, category, address, `loc`, hours, logo, `is_open`, `status` active/closed/hidden, `verification` unverified/pending/verified/rejected) and `products` (name, brand, details, category, unit, `price`, `mrp`, `stock` or untracked, `in_stock`, photos, `status` active/removed/hidden, generated full-text `search`, server-written Hinglish `search_key` + generated `skey`); GiST on live shop locations, GIN full-text and trigram indexes for search |
| 0021_session_mode | `sessions.mode` (customer / shop / kitchen / captain, default customer): which side of the app a session is on, for account switching |
| 0022_orders | `orders` (number shown as ND-100001, one shop per order, status placed/accepted/ready/out/delivered/cancelled/rejected, fulfilment delivery/pickup, money breakdown subtotal/delivery_fee/app_fee/total, cash/upi + paid state, drop address + point, delivery OTP, rider_id reserved for the delivery phase, timeline columns), `order_items` (price snapshots, append-only) and `order_events` (append-only history by trigger with actor/source) |
| 0027_captains | `captains` (one per user: number shown as CPT-1001 given on approval, status pending/approved/suspended, vehicle, note, `online`, last `loc`/`loc_at` while online, strikes, applied/approved by) with a partial GiST index on online approved captains; `captain_events` (append-only history: applied, approved, suspended, reinstated, online, offline, strike; actor) |
| 0028_store_orders | `store_orders` (number from `order_no` so refs stay ND-…, store, customer, status placed/packing/ready/picked/delivered/cancelled, money breakdown subtotal/delivery_fee/total/shops_share/margin/rider_fee, cash/upi + paid state, drop address + point, delivery OTP, rider, cancel reason/by, timeline), `store_bags` (one per shop in an order: status placed/packed/picked/rejected/cancelled, 4-digit pickup code, the shop's share), `store_order_items` (price + shop-share snapshots, append-only), `delivery_jobs` (one per order: offered/assigned/picked/delivered/cancelled, captain, fee, payout, code/OTP tries + lock, re-offer count; one active job per captain by a partial unique index), `store_ledger` (append-only, refuses UPDATE/DELETE: party shop/captain, kind shop_share/rider_fee/cash_collected/settlement, amount + = NeighborDoor owes the party; one row per party/order/kind) and `store_order_events` (append-only history by trigger with actor/source) |
| 0029_food_foundation | New tables only (Food v1, plan 1). `services` (one on/off switch per section; existing sections seeded on, `food` seeded off), `food_settings` (one row: platform fee + GST, base delivery fee/distance, per-km fee, longest delivery, commission cap ≤ 1700 bps, GST on commission, reel share fraction, default food GST, orders paused), `service_areas` (delivery polygons), `restaurants` (status draft/inspected/live/paused/suspended/closed, point, FSSAI/GSTIN, `commission_bps` ≤ 1700, minimum order, cooking time, open flag, rating sums), `restaurant_staff`, `restaurant_hours`, `restaurant_holidays`, `restaurant_inspections` (append-only), `menu_categories`, `menu_items` (price in paise, required portion text, veg flag, photos, optional `commission_bps`, `gst_bps`, tags; archived, never deleted). All food money is BIGINT **paise** and rates are basis points |
| 0030_food_orders | Food v1, plan 2. `food_settings` gains `pay_minutes` (15) and `accept_minutes` (5). `addresses` (label, flat, landmark, area, point; archived, never deleted). `food_orders` (number from `order_no` so refs stay ND-…, customer, restaurant, status pending_payment/placed/accepted/ready/picked_up/arrived/delivered/expired/rejected/missed/cancelled/not_found/refused/failed, `idempotency_key` unique per customer, address snapshot + drop point, distance, note, the bill as separate paise columns with a CHECK that they add up, `refunded_paise` ≤ paid, the settings snapshot, cancel by/reason, `pay_by`/`accept_by` deadlines, timeline, `settled_at`). `food_order_items` (append-only price, GST and commission snapshot per line). `food_order_events` (append-only, by trigger with actor/source). `food_payments` (one per order: Razorpay order/payment ids, amount, gateway fee, method label; never card/UPI/bank details). `food_refunds` (amount, reason code, who decided, status pending/started/processed/failed, Razorpay refund id, tries, next try). `food_ledger` (append-only; party customer/restaurant/rider/creator/platform/tax/gateway, kind, signed paise, unique per order/party/kind/ref; positive = NeighborDoor owes the party, the customer's payment is negative, an order's rows sum to zero) |
| 0031_food_dispatch | Food v1, plan 3. `food_settings` gains `offer_seconds` (30), `rider_alert_minutes` (10), `wait_bonus_after_min` (10), `wait_bonus_paise` (1000), `rider_cancel_paise` (2000), `not_found_minutes` (10), `ride_speed_kmph` (20). `restaurants.phone`. `captains` gains `battery_pct`, `break_until`, `offers_paused_until` (riders are captains; one row per rider holds the current position). `food_orders` gains `promised_at`, `ready_by`, `picked_at`, `arrived_at`. `delivery_tasks` (one per order: status searching/assigned/at_restaurant/picked_up/at_door/delivered/not_found/refused/cancelled/failed, rider, fee, tip, wait bonus, distance, the two 4-digit hand-over codes with wrong-try counters and locks, call tries, `last_call_at`, offer round, `next_offer_at`, search start, staff alert, timeline; unique partial index: one active task per rider; CHECK ties rider to status). `delivery_offers` (task, rider, round, result open/accepted/declined/timeout/withdrawn/dropped, expiry; unique partial indexes: one open offer per task and per rider). `rider_track` (sampled points during a delivery, purged after 90 days). `order_photos` (append-only: seal, seal_problem, refused; one upload can be used once) |
| 0026_catalog | `catalog_items` (the NeighborDoor catalogue: public id `c_…`, name, brand, details, category, unit, `price` for customers, `shop_price` = the shop's share ≤ price, mrp, photos, status active/hidden, Hinglish `search_key`, created_by; trigram indexes) and `products.catalog_id` + `products.shop_price` (a shop's copy; one per shop and item, unique partial index); `order_items.shop_price` (the shop's share of a catalogue line at order time; NULL for a shop's own product) and `orders.catalog_margin` (NeighborDoor's part of the order's catalogue lines) |
| 0025_store_groups | `stores` (NeighborDoor stores "SP1": number from `store_no`, name, area, centre point, `serve_m` 1–5 km, status active/paused, created_by) and `shops.store_id` (one store per shop; a shop stands within 1 km of the store's centre, checked by the server) |
| 0024_shop_codes | `shops.shop_type` (1–2 capital letters, existing shops mapped from their category) and `shops.shop_no` (unique, from `shop_no_seq` starting at 1001; existing shops numbered in opening order). The code shown everywhere is `shop_type-shop_no`, e.g. `C-1001` |
| 0023_search | `posts.search_key` (server-written Hinglish key, backfilled) + generated `search`/`skey` tsvectors and GIN/trigram indexes on open posts; `search_log` (scope, query, normalised, results, coarse area, user) for suggestions and the owner's zero-result report |

### 6. API

All endpoints are under `/v1`, use JSON, and return errors as `{"error":{"code","message"}}`. The `message` is safe to show to users.
Full details are in `docs/api.md`; the route list is in `server/internal/app/app.go`.

- **Public:**
  - `POST /auth/otp`, `POST /auth/verify`, `GET /auth/config`, `POST /auth/google`.
  - `POST /auth/pin`, `POST /auth/pin/forgot`, `POST /auth/pin/forgot/verify`, `POST /auth/logout`.
  - `POST /rzp/verify`, and `GET /uploads/{id}` (checks access itself).
- **Logged in:**
  - Account: `GET/PATCH /me`, `PUT /me/pin`, `GET/PUT /me/payout`, `POST /me/dues`, `GET /me/history`, `GET/PUT /me/careers`.
  - Lookups and feed: `GET /geo/reverse`, `GET /geo/search`, `GET /people/{id}`, `GET /feed`, `GET /ws`.
  - Posts: `POST /posts`, `POST /posts/{id}/actions`, `PUT/DELETE /posts/{id}/offer`, `POST /posts/{id}/track`, `/pay`, `/pay/online`, `/fee`.
  - Food orders and repost: `/order`, `/cancel-order`, `/repost`.
  - Rides: `/respond`, `/cancel-ride`, `GET /rides`, `POST /rides/plan`, `POST /rides/book`, `DELETE /rides/want`.
  - Trips: `POST /trips`, `DELETE /trips/{id}`, `POST /trips/{id}/offer`.
  - Chat: `GET/POST /posts/{id}/messages`.
  - Files: `POST /uploads?kind=photo|pdf|voice`, `POST /uploads/{id}/link`.
  - Notifications: `GET /push/config`, `PUT /push/device`, `DELETE /push/device`.
  - NeighborDoor stores: `GET /store`, `POST /store/quote`, `GET/POST /store/orders`, `GET /store/orders/{ref}`, `POST /store/orders/{ref}/cancel`; shop side `GET /me/shop/bags`, `POST /me/shop/bags/{ref}`, `GET /me/shop/ledger`; captain side `GET /me/captain/jobs`, `POST /me/captain/jobs/{id}`, `GET /me/captain/ledger`; admin `GET/POST /admin/store-orders[/{ref}]`, `GET /admin/ledger`, `GET/POST /admin/ledger/{code}`.
- **Admin** (role admin; PIN-unlocked):
  - `GET /admin/pin`, `POST /admin/pin/unlock`, `PUT/DELETE /admin/pin`, `POST /admin/pin/lock`.
  - `GET /admin/overview`, `GET /admin/users/{id}`, `POST /admin/posts/{id}`, `POST /admin/users/{id}`, `PUT /admin/config`.
  - `POST /admin/push` (announcement to everyone with notifications on).
- **Outside `/v1`:** `GET /healthz`, `GET /pay/{order}?k=` (Razorpay checkout page), `POST /hooks/razorpay` (webhook), and the static site.

### 7. Login and security flows

1. **Step 1:** phone OTP (6 digits, HMAC-hashed with `OTP_PEPPER`, 5 min, 5 tries, 30 s between codes, 5 per hour) **or** Google
   (the ID token is verified by the server; no Google secret is stored).
2. Step 1 returns a **login ticket** (10 min): `{step: "pin" | "set_pin", ticket, canEmail, email, lockedFor}`.
3. **Step 2:** `POST /auth/pin`. The PIN is 4–8 digits (easy ones refused) and stored as PBKDF2-SHA256. 5 wrong PINs lock PIN entry for 15 minutes.
   Success starts the session (a 256-bit token; only its SHA-256 is stored; valid 30 days) and **revokes every other session** of the user.
   Their sockets get a `kick` and show "logged out because your account was opened on another device".
4. **Forgot PIN:** a 6-digit email code, then `reset_ok`, then a new PIN. Without an email provider, the admin uses "Reset login PIN".
5. **Admin:** the role comes from `ADMIN_PHONES`/`ADMIN_EMAILS` or promotion. The admin PIN (PBKDF2, 210k iterations) has a one-time
   recovery code. An unlock lasts 15 minutes of activity.
6. **Other protections:**
   - Headers: CSP, `X-Frame-Options DENY`, nosniff, strict referrer.
   - Every field is length-limited and cleaned.
   - Uploads are sniffed for their real type.
   - Files are served only to people allowed to see them.
   - Home locations are rounded to about 100 m.
   - Delivery landmarks are visible only to the chosen cook.
   - Phone numbers are masked for admins.

See `docs/security.md` for the full list and the known gaps.

### 8. Payments

**Cash / UPI (works today).** The payer marks "paid" with a method and reference, and the receiver confirms or says "not received". The
server computes the commission at confirmation. For cash/UPI it becomes the receiver's **dues**. They pay those to the admin's UPI
(`POST /posts/{id}/fee` or `/me/dues`), and the admin confirms (`dues_confirm`). `/me/dues` marks the orders it
covers as fee-paid; `/posts/{id}/fee` refuses (409 `feepaid`) a fee that an earlier dues payment already covers.

**Online: Razorpay Route.** The code is finished and tested, but it is **waiting for Razorpay to enable Route**.

1. **Receiver setup:** the receiver opens **Get paid online** and enters their name (as on PAN), PAN, and a UPI ID or bank account.
   The server calls `POST /v2/accounts` (type route, individual) and sets the settlement account. NeighborDoor stores only a masked
   destination (for example "UPI ra****@okaxis") and the status.
2. **Buyer pays:** the buyer taps **Pay ₹X online**. `POST /v1/posts/{id}/pay/online` creates (or reuses) a Razorpay order with
   `transfers: [{account: payee, amount: price − commission}]`, in paise. The commission is `round(price × fee% / 100)`,
   and 0 while the admin has no UPI ID saved (the same rule as cash/UPI).
3. The app or website opens `/pay/{order}?k=…`, a 30-minute signed link to a server page that runs Razorpay checkout.js.
4. **Confirmation:** after payment, `POST /v1/rzp/verify` checks HMAC(order|payment, key secret), re-fetches the payment, checks the
   order id and amount, and captures it. The webhook `/hooks/razorpay` (HMAC of the body with the webhook secret; events
   `payment.captured`, `order.paid`) is the backup path.
5. **Recording:** `finishOnline` is idempotent. It records the payment (method `razorpay`, fee already settled), completes non-bike
   deals and posts a chat message. Bike rides stay accepted, with seats reserved and chat open, until the passenger taps **Mark done**.

**Local fixes after v29 (not deployed):** Online checkouts now belong to an exact accepted deal
(`deal_at`, payer, receiver and amount). Reopening and choosing even the same helper requires a new
checkout. Post-row locks serialize checkout creation, capture and cash/UPI confirmation. Pending
cash/UPI declarations prevent starting another online payment. Migration 0013 leaves old unpaid
checkout snapshots empty, so users must obtain a fresh link; already-paid receipts still replay.

If an obsolete or already-paid checkout has nevertheless been captured (for example an older checkout
was already open), the app records it in `rzp_payment_reviews` and returns `payment_review`. It never
attributes that money to a replacement helper or overwrites the current payment. New payments and
undo/cancel actions on that post are blocked until resolution. No automatic refund is attempted.

Support can list outstanding records with:

```sql
SELECT payment_id, order_id, post_public_id, payer_id, payee_id, amount, reason, created_at
FROM rzp_payment_reviews WHERE resolved_at IS NULL ORDER BY created_at;
```

Confirm the payment and Route transfer in Razorpay, contact the affected parties, and reconcile/refund
using the existing manual process. Only after that is verified should an authorized operator set
`resolved_at` and a meaningful `resolution_note` for that exact payment ID. The review record is
retained even if an old post is deleted. Logs include `online payment needs reconciliation` with IDs
and reason, without credentials. This release adds no automatic support dashboard or refund API.

**Ready-food retries:** Web and Android persist the exact order request and a random `requestId`
before sending it. Network failures show **Retry order confirmation**; retries return the original
order, including after sold-out stock. They cannot edit an uncertain request into a fresh purchase.
The server commits its retry receipt, stock deduction, order and chat message in one transaction.
Older installed clients can still order without the key; they need the app update for safe retry recovery.
The website uses browser Web Locks to coordinate saved requests across tabs. If browser storage
or Web Locks is unavailable, it stops before ordering and asks the user to allow storage/update
their browser. Pending requests can be recovered even when their listing is absent from the feed.

Refunds are done manually in the Razorpay Dashboard for now. Razorpay's own fee (about 2% + GST) comes out of NeighborDoor's share, so
keep the commission at **3% or more**.

**To switch it on once Razorpay confirms Route:**

1. Razorpay → Account & Settings → **API Keys** → generate **Live** keys. In Render → Environment, set `RAZORPAY_KEY_ID` and
   `RAZORPAY_KEY_SECRET`.
2. Razorpay → **Webhooks** → Add:
   - URL `https://neighbor-app.onrender.com/hooks/razorpay`
   - events `payment.captured` and `order.paid`
   - a secret of your choice; put the same value in Render as `RAZORPAY_WEBHOOK_SECRET`.
3. Admin panel → commission **≥ 3%**, and set the admin UPI.
4. Test with a second account: **Get paid online**, then a ₹1–2 deal, then **Pay online**. Check that it shows "online (Razorpay)"
   and that the transfer appears in Razorpay → Route.

### 9. Android app (Flutter)

- **Location/version:** `mobile/`, package `com.aitainment.neighbor`, app name NeighborDoor; current local `pubspec.yaml` is **1.4.0+8**.
- **Updates outside Play Store:** startup/resume checks, Update Now/Later, download progress/cancel/retry and Android's install confirmation. Private GitHub release access stays on the backend. See `APP_UPDATES.md`; first manual installation and a safe migration from the old public test signer are prerequisites for customer rollout.
- **Runtime:** Material 3; `dart:io` HTTP/WebSocket clients; bearer token in secure storage; `AppStore`/`AppScope`/`AppNav` and an `IndexedStack` shell. `API_BASE` is set at build time; its default remains the Render origin.
- **Notifications:** `lib/features/notify/push_registration.dart` serializes session registration/revocation, retries failures on a real timer, and reports On only after the server acknowledges the current session. Token refresh and app resume force a recheck. Opt-out/account changes clean the old session/token; stale responses cannot mark a different login On. Taps/foreground announcements verify the notification recipient.
- **Firebase:** the APK's `mobile/firebase/google-services.json` and the backend's secret service account are separate requirements. Missing client configuration is unavailable; missing backend FCM setup is reported as server unavailable. `tool/patch_android.py` prepares Android permission/icon/channel and removes stale generated Firebase files/plugins when the source file is removed. Actual phone delivery remains a separate test.
- **Maps:** `map_selection.dart` keeps the selected coordinates separate from reverse-geocode labels and ignores late responses/GPS results after a newer choice or close. Search clears stale suggestions as soon as the query changes. Blank coordinates and the initial overview cannot silently become a destination. Users can retry address lookup or supply a name when the provider has no address. Web follows the same selection rules and recovers from a failed map-library load.
- **Structure:** core API/models/store/media/geo are in `lib/core`; shared UI/navigation in `lib/ui`; feature code in `lib/features`; regression tests in `test`. Read `mobile/AGENTS.md` for runtime/layout review rules.
- **CI:** pinned Flutter **3.44.0** and Java **17**; Android generation uses `--no-pub`; `flutter pub get --enforce-lockfile` uses the committed lockfile; analyzer warnings and infos are fatal; tests run before the APK build. All PRs/pushes call this through **Quality checks**.
- **Signing/download:** ordinary artifacts are **neighbordoor-android-TEST-ONLY-...**, signed with the existing public test key for development installs. A release-mode build is not a production-signed release. Explicit manual production candidates require a private upload key, HTTPS configuration and preflight; a missing configured key cannot fall back to the test key. For Play, plan Play App Signing, certificate registrations and an AAB separately.
- **Instructions:** GitHub → Actions → **Quality checks** → completed green run → Artifacts → **neighbordoor-android-TEST-ONLY-...**. See `mobile/README.md` and `RELEASE_CHECKS.md`; local code changes are not yet available in GitHub artifacts until intentionally pushed.

### 10. Testing and release gates

| What | How |
|---|---|
| Go | `make test-server` with `TEST_DATABASE_URL` pointing to a **disposable** PostGIS database. Tests drop/recreate the public schema. Runs vet and race tests and rejects missing-DB skips or incomplete JSON results. Fake Google, Razorpay, FCM and geo providers keep tests independent of live accounts. |
| Web/tools | `make test-web`: Python/web syntax, all `tools/test_*.cjs` regressions and release-preflight safeguard tests. |
| Flutter | `make test-mobile`: enforced lockfile, analyzer with fatal warnings/infos and all tests. Android APK building is a separate CI step. |
| Browser | Disposable DEV_MODE server on `127.0.0.1:8089`, then `python3 tools/e2e_payment_order.py <output-dir>` and `python3 tools/e2e_reliability.py <output-dir>`. Tests cover actual phone-width screens and mocked provider/network failures. CI runs both in a separate PostGIS job and retains evidence. |
| Quality gate | `.github/workflows/checks.yml` requires server, web/tools, Android and browser jobs. The owner must later make **Quality gate** a required GitHub branch status check; no branch rule or Render deployment setting was changed here. |
| Release/device | `RELEASE_CHECKS.md` distinguishes test signing, production-candidate preflight, staging migrations, phone install/update, real provider delivery and rollout sign-off. A passing unit suite is not proof of these checks. |
| Load | `make load` and `docs/performance.md`. Existing measurements are historical; this reliability work does not establish production capacity. |

**Geo backend behavior:** search accepts 2–80 Unicode characters and keeps valid India point results, including separate same-name locations. Responses must be valid bounded JSON; malformed/oversized provider output returns `502 geo_down`, rather than being cached as no results. Empty searches cache for 30 seconds; valid results for six hours. Reverse lookups cache a readable name while returning the caller's own coordinates rounded to five decimals; an empty reverse result is not cached. Cache keys include `GEO_URL`. The upstream timeout is six seconds. `GEO_URL` still expects Photon-compatible endpoints/data; a different paid provider may need an adapter and separate tile configuration.

**Notification migration/operations:** 0014 is forward-only. It snapshots eligible current sessions at enqueue time and converts recent legacy rows only for devices that predate the event; it cannot recover events already removed by an old worker. Coordinate old-worker shutdown/migration/new-worker startup in staging before rollout; do not assume mixed old/new queue workers are compatible. FCM configuration failures and transient provider errors keep registrations/queued attempts for retry; only an explicit FCM `UNREGISTERED` response retires that token. Retry exhaustion or event expiry can still prevent delivery. Inspect `push_deliveries` attempt/lease/due times and server `push claim failed`, `push failed`, `push acknowledgement failed` logs when diagnosing delivery. Provider acceptance is not a phone-delivery receipt.

### 11. Working on this project (rules for any developer or AI)

The same rules as `CLAUDE.md`, in short:

- Keep secrets out of code and chat.
- Keep the web and Android in sync.
- The server decides; migrations only go forward.
- Tests stay green, and new rules get tests.
- Errors are friendly; expensive actions are rate-limited.
- Admin actions are audited.
- Payment amounts come from the server only.
- Update this file's **status** and **history** sections with every release.

### 12. Status

**Changes awaiting release:** Earlier payment/deal binding, active paid rides, food-order retry,
map/notification reliability, release checks and automatic nearby area changes are retained in the owner's
pushed branch `fix/verified-app-fixes` at `d7f68970`. They are not merged into main; the live web still
matches old main. Exact backend deployment SHA is not exposed, so health alone cannot confirm it.
Migration **0015_session_nearby_location** is forward-only and needs no new environment variable or paid provider.
The new local Android **1.4.0+8** updater adds private GitHub release distribution and verified installation;
it has no database migration. It has not been pushed or deployed. No remote settings were changed.
`FIX_VALIDATION.md`, `RELIABILITY_VALIDATION.md`, `AUTO_LOCATION_VALIDATION.md` and `APP_UPDATE_VALIDATION.md`
record each phase. See `APP_UPDATES.md` and `RELEASE_CHECKS.md` for signing, backend setup,
first manual installation, physical-phone/provider and production sign-offs.

**Location policy:** Save home/profile separately from current nearby area. Automatic location runs only
while the app is in use, and only after permission was granted; explicit **Use my current location** can
request permission. A manual nearby selection takes precedence over late GPS callbacks. Server-side
session context/revision checks reject stale login/mode writes. GPS points older than 30 minutes fall
back to home. New posts/orders use a snapshot of the effective area, while existing transactions keep
their original locations. Clients update after movement rather than sending every GPS event; poor GPS,
network failures and unavailable permissions retain a usable saved/manual area and truthful status.
Public profiles continue to expose only the saved coarse area. See `api.md` for freshness and accuracy rules.

**Historical feature baseline (live/provider status must be checked separately):**

- Everything in section 1: all five sections, chats with attachments, ratings, history, earnings, admin, About, Careers (8 roles,
  shown as "Not open", with a notify-me option).
- Google + phone login, the one-device rule, the login PIN with lockout, Forgot PIN (needs an email provider), and admin PIN reset.
- Android app 1.1.0, built by CI and installed on Karan's phone; Google login on Android works.
- Policy pages (privacy, terms, refund, shipping/delivery, contact).
- Push notification implementation began in v27; current local retry/registration fixes are not deployed. Real web/Android delivery requires permission, provider configuration and a device test.
- Razorpay account activated (live).

**Pending: next steps, in order:**

0. **Finish the rename to NeighborDoor outside the code** (Karan, in the browser):
   - Google Cloud → Google Auth Platform → **Branding** → App name `NeighborDoor` → Save (the Google login screen shows this name).
   - Razorpay: the account's billing/business name is still "Neighbor App". Ask Razorpay support to update the
     display name to NeighborDoor (the website must match).
   - Firebase project display name (optional).

1. **Razorpay Route.** Wait for the support reply. Then add the keys and webhook and run the ₹1 test (section 8).
2. **Android notifications (Firebase).** Follow `docs/deploy.md` → Push notifications:
   - create the Firebase project;
   - commit `mobile/firebase/google-services.json`;
   - set `FCM_SERVICE_ACCOUNT` in Render;
   - build the current candidate with `require_push`, install it on a test phone, and record foreground/background/closed-app delivery and account-switch results (see `RELEASE_CHECKS.md`).
3. **Phone login for real users.** If Render still has `DEV_MODE=true` / `SMS_PROVIDER=console`, the phone code is shown on screen.
   The PIN protects existing accounts, but anyone can create new accounts with any number. Before the public launch, choose one:
   - MSG91 with a DLT-approved template, then set `DEV_MODE=false` and `SMS_PROVIDER=msg91`; or
   - hide phone login and use Google only (a small change in `authConfig` and both clients).
4. **Forgot-PIN email.** This needs a domain. Use Resend: verify the domain, then set `EMAIL_PROVIDER=resend`, `EMAIL_API_KEY`
   and `EMAIL_FROM` in Render.
5. **Refunds from the app** through the Razorpay refunds API; today they are manual.
6. **Change payout account** flow; today that is done by email to support.
7. **Play Store release** (once the $25 fee is paid):
   - a new upload key as a GitHub secret, and Play App Signing;
   - add Play's app-signing SHA-1 to the Android OAuth client;
   - build an AAB, then closed testing with 12+ testers for 14 days.
8. **Scale-ups when traffic grows:**
   - paid Render instance (no sleep);
   - files to S3/R2;
   - Redis for rate limits;
   - paid map tiles/search;
   - read replica for `/feed`.
9. **Optional ideas:**
   - mark Careers roles open;
   - in-app help bot;
   - parcel/delivery section;
   - logo/brand font;
   - account deletion (needed for DPDP/Play policy);
   - iOS build.

### 13. Version history

Early versions (v1–v17) built the core. Their database steps match migrations 0001–0007:

- the Go API and website;
- the bike/food/rent/market sections;
- cooking stages and the app fee;
- ready home food;
- photos, PDF bills and voice notes stored in the database;
- request expiry with "Post again";
- Careers;
- segmented shared rides;
- the admin panel;
- Render + Neon hosting.

| Version | Change |
|---|---|
| v18 | Google sign-in; one account = one device (new login logs others out) |
| v19 | Privacy + Terms pages (for Google publishing); Google setup docs |
| v20 | Google button dark-mode fix |
| v21 | Login PIN on every login, Forgot PIN by email code, admin "Reset login PIN", change PIN |
| v22 | Careers: Creative marketing manager, Social media manager |
| v23 | Flutter Android app (all features), GitHub Actions APK build, test signing key, signed file links for PDFs |
| v24 | Razorpay Route: payout accounts, online pay, checkout page, verify, webhook (web + app + server) |
| v25 | Refund, Shipping/Delivery and Contact pages (Razorpay requirement); footer links |
| v26 | This handoff: `CLAUDE.md`, `docs/HANDOFF.md`, README refresh. No app behaviour change. |
| v27 | Push notifications: Android (FCM) + website (Web Push) for chats, offers, being chosen, cooking steps, admin announcements; account-menu switch; admin "Send a notification"; app 1.2.0 |
| v28 | Renamed to **NeighborDoor** everywhere users see it (website, app, emails, notifications, policy pages, docs). Technical names unchanged (see CLAUDE.md → Name). App 1.2.1 |
| v29 | APK file and GitHub artifact named `neighbordoor-…` too |
| v30 | Full feature & algorithm reference: `docs/SPEC.md` + `docs/spec/01…07` (incl. known-issues backlog); doc fixes |
| Local after v29 | Exact-deal payment checks and captured-payment review records; payment no longer ends rides; durable food-order retry receipts and web/Android recovery. App 1.2.2+5. Not deployed. |
| Local reliability phase | App 1.2.3+6: safe map/search/GPS async state, validated geo responses/cache, 0014 per-device/session notification leases/retries, atomic deal-event queueing, acknowledged registration/cleanup, strict PR/push/browser/APK gates and production signing preflight. Not pushed/deployed; final build/device/provider validation is recorded separately. |
| Automatic-location phase | App 1.3.0+7: private session nearby location, foreground-only GPS, saved-home separation, manual override and stale-request fencing across web/Flutter/server; consistent nearby discovery and booking checks; migration0015 and location regression checks. Included with earlier fixes in pushed branch d7f68970, not merged/deployed; see AUTO_LOCATION_VALIDATION.md. |
| Local updater phase | App 1.4.0+8: Update Now/Later, private GitHub release metadata/download proxy, streamed APK download, native package/version/hash/signer validation, explicit Android install permission and confirmation, and a gated production publication workflow. Not pushed/published/deployed; old public test signer migration and real-device sign-off remain. See APP_UPDATE_VALIDATION.md and APP_UPDATES.md. |
| Payment fee fixes | Backlog A1: the online (Razorpay Route) commission is 0 while the admin has no UPI ID, like cash/UPI; an unpaid checkout is reused only with the same commission. A3: "I've paid my dues" marks the covered orders fee-paid and can't be claimed twice by quick taps; an order fee already covered by dues isn't charged again. A2 checked: already fixed by the exact-deal payment checks. Server only; no migration, env var or app change. |
| Deal events + payment ledger | Migration 0017: append-only `deal_events` and `payment_ledger`, written by database triggers so every status and money change is kept with who made it (user, admin, Razorpay, sweeper). Base for growth numbers (request → accepted → done, cancel rates) and the planned CRM. Database principles added to `CLAUDE.md`. Server only; no env var or app change. |
| Claude setup + safety-net tests | `.claude/` for every Claude session: `settings.json` (blocks reading `.env` and signing keys), `README.md` (owner decisions, roadmap), project skills `neighbordoor-change`, `run-server-tests`, `add-migration`. `docs/architecture.html`: system, login, deal, payment and realtime diagrams, Go class diagram and database model. New tests for realtime WebSocket delivery and sign-out, withdrawing offers and saved ride searches, website routing, the finance review queue and `untilTonight`. No app behaviour change. |
| Share cards (app 1.7.0) | **Share** on market items and home-food listings (anyone), and on your own open food/rent/ride requests and trips (owner only; never dish orders or ride legs). `POST /v1/share` returns the link; `/s/{id}` is a public, noindex preview page with Open Graph tags (photo, title, price, area, first name only; requests/trips need the owner's HMAC key), `/s/{id}/image` the card photo, `/download` the latest APK. Web and Android share sheet: Share on WhatsApp, Copy link (web also "More apps"); web opens `/#p={id}` links. No migration or env var. |
| Customer care desk, phase 1 (app 1.8.0) | Migration 0018. Customers: Help → **Chat with support** (topic, chat, **Request a call**; one active ticket T-…; resolved tickets reopen if the customer writes within 7 days). Staff: new `/crm` page (Owner, Operations, Support; same login + admin PIN unlock; Finance and customers 403): queue (Open, Calls, Mine, Waiting, Resolved, All), search by ticket or name, reply or internal note, assign, resolve/reopen, call done, customer timeline (orders, money ledger, earlier tickets). The customer phone is shown only while a call is pending and every view is audited (`crm.phone.view`); agent actions audited as `crm.*`. Push to the customer on reply/resolve. Refund requests are phase 2. No env var. |
| Care desk phase A | Migration 0019. Desk updates live over the WebSocket (`support` events go to the customer and every staff member with `support_desk`; 30 s poll as fallback). Ticket priority (Normal/High/Urgent; Safety starts Urgent) and **Escalate to senior** with a staff-only reason; new `support_senior` permission (Owner, Operations) to clear an escalation or close an escalated ticket. Queue order: escalated, urgent, high, pending calls, longest waiting; new Escalated tab. Opening a ticket is audited (`crm.ticket.view`, at most once per agent and ticket per 30 min); every audit row now stores the client IP; the owner's Activity tab shows `crm.*` rows with IP. "No access" on `/crm` shows which account is signed in, with "Sign in with another account". Server + desk page only; no app change or env var. |
| 0034_admin_totp | Staff two-step login. `admin_totp` (one row per staff member: the authenticator secret encrypted with AES-256-GCM, `confirmed_at`, `last_step` so a code is never accepted twice), `admin_backup_codes` (keyed hashes, one use), `sessions.admin_setup_until` (the PIN was right: only the authenticator setup is allowed) |
| 0036_reels | Reels. `reels` (public id, author, optional dish + its restaurant, caption, `object_key` in the video bucket, bytes, duration, status `uploading` / `review` / `live` / `rejected` / `removed`, reason, reviewer, `published_at`, `removed_at`, `purge_after` = when the video may leave the bucket, `object_deleted_at` = it has). The video itself is in Cloudflare R2, never in PostgreSQL. Rows are never deleted. Partial indexes for the feed, "my reels", the review queue and the sweep. |
| 0037_deals | Deals (`docs/designs/food-deals.md`). `deal_settings` (one row: on/off, `away_m` 1000, `area_pct` 50, `show_pct` 34, `handover_min` 8, `spare_min` 5, `pay_minutes` 5, `weekly_limit` 3). `menu_items.keeps_minutes` (NULL = the server guesses from the dish name, 0 = never resell). `deals` (kind `cancelled` or `closing`, restaurant, `source_order_id`, hidden `origin_user_id` + `origin_loc`, secret `seed`, `menu_total_paise`, `qty_total`, `ready_at`, `fresh_until`, a copy of the three visibility numbers, `ended_at`). `food_orders.deal_id`: the order that bought a deal. The price is never stored on a deal; a deal is "taken" while an order on it is unpaid-but-waiting or was paid. |
| 0038_partner_panel | The partner website. `restaurants.logo_file` (an upload id, `''` = no logo) and the index `food_orders_restaurant_placed_idx` (restaurant, order number) for order history. |
| 0039_food_banners | Auto-sliding promo, sponsor and affiliate banners on Food Home. `food_banners` (public id `b_…`, title, subtitle, disclosure `badge`, `image_id`, `action_type` none/restaurant/dish/deals/url, `action_target`, internal `sponsor_name` and `fee_paise`, optional PostGIS `loc` + `radius_m`, `priority`, `starts_at`/`ends_at`, `enabled`, first-party `impressions`/`clicks`, `archived_at`) with partial active + GiST indexes; `food_banner_daily_stats` (per-banner IST daily impressions and clicks). |
| 0040_food_search | Spelling-forgiving Hinglish search for Food Gallery and autocomplete. Adds `search_key` + generated `tsvector` (`search`, `skey`) + partial GIN full-text & `pg_trgm` trigram indexes on `menu_items` and `restaurants` with SQL backfill. |
| 0035_staff_accounts | Staff accounts. `users.admin_scope` also allows `support_lead`. `admin_invites` (one phone or email, role, code hash, wrong tries, expiry, accepted/revoked; one open invite per person). `approval_requests` (kind `food_refund`, order, amount, bearer, reason, requester, status, decider, 24-hour expiry; one pending request per order). `sessions.admin_fresh_until` (an authenticator code was typed just now). |
| 0033_food_staff_tools | Food v1, plan 4a. `food_order_notes` (append-only: a staff note, or `reviewed`). Partial indexes for the staff lists: `food_orders_live_idx`, `food_orders_review_idx`, `food_orders_placed_idx`, `food_refunds_failed_idx` |
| 0032_food_kitchen_controls | Food v1, plan 3b. `food_settings.item_choice_minutes` (3). `food_orders` gains `hold_until` (waiting for the customer's choice about a missing dish), `removed_paise` (dishes taken off the bill with their tax, refunded at once) and `extended_min` (0/5/10). The refund ceiling changes from `to_pay_paise` to `to_pay_paise + removed_paise`, because the bill columns shrink when a dish is removed. `food_order_item_removals` (append-only: order line, who reported it) |
| Google place search (app 1.9.0) | Search and addresses use Google Maps when `GOOGLE_MAPS_KEY` is set in Render (key stays on the server). Typing shows Google suggestions (no coordinates); only the picked place is looked up, so autocomplete sessions are free and Place Details/Geocoding stay inside the India free tier (70,000 a month each) under a daily budget (`GOOGLE_MAPS_DAILY_CAP`, default 2000). Google answers are not cached (their terms); lists show "Google Maps" attribution. Any Google error, an unset key or a used-up budget falls back to OpenStreetMap, and apps before 1.9.0 keep OpenStreetMap results. Map tiles are unchanged (next step). No migration. |
| Ola Maps search | Ola Maps (Krutrim) is tried first for search and addresses when `OLA_MAPS_KEY` is set in Render (server-side key), then Google, then OpenStreetMap. Ola suggestions that come with a point are picked directly; others are looked up with `/geo/place?src=ola`. Lists show "Ola Maps" attribution. Daily budget `OLA_MAPS_DAILY_CAP` (default 3000; Ola free tier 100,000 requests a month per API). Chosen because Google billing needs a card with Indian e-mandate support. Web and the same app 1.9.0; no migration. |
| Phone sign-up closed | `PHONE_SIGNUP=false`: with no SMS provider the OTP is shown on screen (`DEV_MODE=true`), so anyone could open an account with someone else's number. Now only numbers of accounts that already have a PIN (and the owner) get a code; others get 403 `phone_signup_closed` and must use Continue with Google. Existing phone users still log in with number + PIN. Login screens (web + app) say "Phone login is for existing accounts. New here? Sign up with Google above." No migration. |
| Bazaar phase 1 (app 1.10.0) | Migration 0020. Any user can open one shop ("Sell on NeighborDoor") and list products (photos, price, MRP, stock, in-stock switch; removed products are kept as `removed`). Customers see live shops within 3 km of their point, widened to 5 km when nothing is closer; Blinkit/Flipkart-style home (search, category tiles, nearby shops, fresh products), shop and product pages. Search: word-prefix full text, typo-tolerant trigram and a Hinglish key (aata/atta, doodh/dudh). The bazaar home shows only when `SHOP_HOME=true`; sellers can list before. Buying (cart, orders) is phase 2; delivery partners phase 3. |
| Account switching + Seller Hub (app 1.11.0) | Migration 0021. One login, two halves: the customer side (Home bazaar, Bike, Food, Rent, Market, Chats) and business sides with their own simple interface. Account menu: "Switch account" and "Start a business" (Sell products now; Sell food and Become a rider "Coming soon"). Seller Hub (Orders, Products, Shop) replaces the whole customer UI while switched to the shop. The server enforces sides: customer actions need the customer side (403 `switch_to_customer`), shop tools need the shop side (403 `switch_to_shop`). The side belongs to one session. |
| Bazaar orders (app 1.12.0) | Migration 0022. Customers buy from one shop: cart on the device, `POST /orders/quote` re-prices it, `POST /orders` places it inside one transaction (product rows locked, stock reserved, shop live/open, delivery within 5 km, prices snapshotted). Delivery (flat `ORDER_DELIVERY_FEE`, default ₹20) or pickup; cash or UPI (seller marks paid). Customer: My orders, live status, 4-digit delivery OTP, cancel while placed or within 2 min of accepted. Seller Hub Orders tab is real: New/Preparing/Ready/Done, today's numbers, Accept → Mark packed → Out for delivery → Delivered (OTP) or Reject (reason, stock restored), Mark paid. Push + realtime `order` events to both sides. Delivery partners and surge come next. |
| Captains, part 1 (app 1.15.0) | Migration 0027 (built as 0024 on `feat/captains`, renumbered when merged after the stores work; production never ran it). Design in `docs/designs/delivery-captains.md` (3 PRs; this is PR 1). Any user can apply from the account switcher's Start list ("Deliver & Earn": bike/scooter/cycle/on foot + note). The owner/admin approves, suspends or reinstates from the admin panel's Captains card (audited, captain gets a push); approval assigns `CPT-1001…`. Approved captains switch to the captain side (same login) and see the Captain screen: Online/Offline with location (pinged every 60 s in the foreground), today's drops/earnings (0 until PR 2), "No jobs right now". Suspended captains are forced offline and cannot switch. No delivery jobs yet (PR 2), no surge (PR 3). |
| Food customer app: Personal Details (Android 1.17.2) | No server change. Owner decision, 21 December 2026: Profile → **Personal Details** opened the old app's whole account menu (earnings, order history, my orders, switch account, start a business, help, careers, admin panel…). It now opens its own page `lib/food/screens/personal_screen.dart` with only **Edit profile** (name and area; the UPI field is hidden in the food app, a saved UPI ID is kept), **Change PIN** and **Appearance** (Same as phone / Light / Dark, saved on the phone by `lib/core/appearance.dart`, applies to the whole app). Orders, Help Center, About Us and Log out stay as tiles on the Profile tab. The admin panel link is gone from the food app on purpose (staff tools are a separate, secure site). Not in the food app any more: the notifications on/off switch and **Check for updates** (updates are still offered automatically). The old account menu is unchanged for the old app, shops and captains. Tests in `mobile/test/food_v1_test.dart`. |
| Deals: cancelled food at a falling price (server + Android 1.18.0) | Migration 0037. Owner decisions, 21–22 December 2026. **What it is:** when a customer cancels after the restaurant accepted (order `accepted` or `ready`), the food becomes one deal bag, sold once through a normal food order (`food_orders.deal_id`). **Hidden clock:** the discount on the menu price is 30/40/50/60% by quarter of the bag's keeping time (`internal/food/deals`: 40 min crisp food, 60 default, 75 biryani, 180 sweets and bakery; ice cream, drinks, chaat and salads are never resold; staff can set `menu_items.keeps_minutes`). Apps get only the menu price and the price now: no time, no step, no reason. The buyer's price is fixed in their order; they have `pay_minutes` to pay. **Who is offered a deal** (one query + `dealOffered` in `food_deals.go`, used by the list, the quote and the purchase): never the canceller; never within `away_m` of the cancelled address, for the customer's point, every address they ever saved and every place they ordered to; never a customer who once bought a bag of the same canceller; at most `weekly_limit` cancelled bags a week; only in a random half of small areas (about 550 m cells) and to a random third of the customers there, decided by the deal's secret seed so asking again never changes it; only if the food is still good on arrival (`handover_min` + ride + `spare_min`). Every refusal is the same `deal_gone`. **Money:** the buyer pays the deal price, tax, platform fee and delivery fee; rider and tax as always; the restaurant was paid by the first order and gets nothing more (`pricing.Closing.Resale`); the food money stays with NeighborDoor (the designer's default: the Owner was asked and has not answered yet). The first customer's refund is unchanged. **Kitchen:** the cancelled order shows `keepPacked`, the deal order shows `bagOf` (the first order's ND number), and its promised time has no cooking in it. **Customer cancellation policy** stays as designed (free before Accept; after Accept only the delivery fee comes back; full refund when no rider was found for long). **App:** the Deals tab lists deals and re-asks each time it is opened; a deal page shows the bag, the server's bill and Proceed to pay. **Not built yet:** closing-time offers (need the partner panel), a staff page for live deals and deal settings (change `deal_settings` by migration until then), the partner/rider screens for `keepPacked`/`bagOf`. Tests: `internal/food/deals`, `pricing` (`TestCloseResale`), `food_deals_test.go` (includes two buyers at once), `mobile/test/food_v1_test.dart`. |
| Auto current GPS location on food app open/login (`fix/auto-current-location`) | No server change or migration. Fixed why the food app kept showing an old saved city (e.g. Bengaluru) after moving: `FoodSession.start()` now always attempts a fresh GPS fix (`currentLocation()`, then `Geo.reverse`) before falling back to saved addresses or profile `me.lat/lng`. While GPS runs, `loadAddresses()` populates saved addresses without overwriting the point and Home shows a spinner instead of flashing an old address or "Where should we deliver?". A manual address/location choice from the header cancels any in-flight startup GPS or reverse lookup (`_locationEpoch` / `_manualChoice`). Tests added in `mobile/test/food_v1_test.dart`. |
| Food desk: a restaurant's team (web `/ops` + server) | No migration. 22 December 2026: the Owner added a restaurant with the restaurant's own number and then could not open it to list the menu. **Server** (`food_restaurant_team.go`, permission `manage_restaurants`, audited as `food.restaurant.team.add` / `.remove`): `GET` and `POST /admin/food/restaurants/{id}/team`. Add an existing account by phone or Google email as `staff` (at most 10 people); remove a member (never the owner). **Page:** every restaurant on `/ops` → Restaurants has a **Team** button: the list with masked contacts, **Add team member**, **Remove**. **Mind:** a team member is part of that restaurant's orders, so the same person gets `own_order` on refunds and other staff actions for them; staff who add themselves to list a menu should remove themselves afterwards (the dialog says so). Tests: `TestRestaurantTeam`, `tools/test_ops.cjs`; the dialog was clicked through against a stand-in server. |
| Food desk: Restaurants section; owner by Google email (web `/ops` + server) | No migration. Found on 23 December 2026 while the Owner tried to start listing: there was no screen to add a restaurant, and a new owner can only sign up with Google (`PHONE_SIGNUP=false`, no SMS provider), so an owner had no phone number to be named by. **Server:** `POST /admin/food/restaurants` takes `ownerEmail` as well as `ownerPhone` (the phone wins when both are sent); with `ownerEmail` the kitchen's `phone` is required. **Page:** `/ops` has a **Restaurants** tab (permission `manage_restaurants`): the list with status, **Add restaurant** (name, address, location pasted from Google Maps as `28.6280, 77.3649`, owner's mobile number or Google email, kitchen phone, commission %, optional FSSAI, GSTIN, smallest order, cooking time) and the status buttons the server allows: **Kitchen checked** (a passed inspection), **Make live**, **Pause**, **Suspend**, **Close**. Every change asks for a reason and is audited as before. **Partner login without SMS:** the `/partner` login links to the main website's login (its session works on `/partner`) and tells a team number that its code is not sent by SMS. **How a restaurant starts:** owner signs up (Google) → staff: `/ops` → Restaurants → Add restaurant → Kitchen checked → Make live → owner: log in on the website, open `/partner`, add the menu, switch Open. Customers also need a delivery area (`POST /admin/food/areas`, no screen yet) and the `food` switch on. **Not built:** editing a restaurant's details and adding delivery areas from the page. Tests: `TestRestaurantOwnerByGoogleEmail`, `tools/test_ops.cjs`, `tools/test_partner.cjs`; the new tab was clicked through in a browser against a stand-in server (not against the real admin login). |
| Smart spelling-forgiving food search & autocomplete (server + Android) | Migration 0040. Upgrades `GET /v1/food/gallery` from plain `ILIKE` to ranked Hinglish + synonym + `pg_trgm` typo-tolerant search across dish name, tags, description and restaurant name, with optional `open=1` / `maxPrice` filters, `didYouMean` (trigram + Levenshtein fallback), and privacy-safe `search_log` (`scope = 'food'`, coarse area only). Adds `GET /v1/food/suggest` (recent, popular, curated chips, live dish/restaurant autocomplete). Expands `synonyms.go` with food-delivery spellings (`paneer`/`panner`, `cheese`/`chiz`, `biryani`/`biriyani`/`bryani`, `chicken`/`chikn`, `pizza`/`piza`, `burger`/`buurger`, `roll`/`wrap`, `momos`/`momo`, etc.). Upgrades `FoodGalleryScreen` with 200 ms autocomplete dropdown, recent/popular chips, `Veg only`/`Open now`/`Under ₹199` quick filters, and tappable "Did you mean?" chip. Tests: `food_search_test.go`, `mobile/test/food_v1_test.dart`. |
| Auto-sliding promo, sponsor & affiliate banners (server + `/ops` + Android) | Migration 0039. Managed from `/ops` → **Banners** (`manage_settings`, Owner only; zero APK update needed) and shown at the top of Food Home (`lib/food/banner_carousel.dart`). Auto-slides every 3 s, pauses on drag, supports manual swipe, hides when empty, `O(1)` memory (`PageView.builder`). Supports featured restaurants/dishes, Deals tab, internal promos, local sponsor ads, and external Flipkart/Amazon affiliate offers (`https://` only, mandatory visible `AD`/`SPONSORED`/`AFFILIATE`/`NEW`/`FEATURED` badge, opens outside the app via `LaunchMode.externalApplication`, never WebView). Optional PostGIS area targeting (`loc` + `radius_m`), scheduling (`starts_at`/`ends_at`), priority ordering (max 8 live shown), soft archive (`archived_at`), full audit log (`food.banner.create`/`update`/`archive`), and first-party PostgreSQL impressions/clicks + IST daily stats (no third-party trackers). `opsPagePolicy` CSP adds `img-src 'self' blob:;` for same-origin banner thumbnails. Tests: `food_banners_test.go`, `tools/test_ops.cjs`, `mobile/test/food_v1_test.dart`. |
| Partner website `/partner` (web only, restaurants) | Migration 0038. Owner's wireframe of 20 December 2026, built 22 December 2026 so restaurants can start listing their menus. **Page:** `web/partner.html`, one self-contained file served at `/partner` with its own policy (`partnerPagePolicy` in `app.go`: nothing from outside, pictures only from this server). Left: NeighborDoor tile and **Home · Order History · Earnings · Menu · Profile · Reels Promotion · Help Centre · Logout**. Top: restaurant logo and name, **Turn sound on**, the **Open/Closed** switch. Right, beside every section: **Live Order** (asked again every 6 seconds; a new order opens a popup and beeps until answered; the countdown comes from `acceptBy`). **Login** is the app's own: mobile number, SMS code, PIN (`/auth/otp`, `/auth/verify`, `/auth/pin`); a session from the main website works too. Note: every login logs the account out of its other devices, so a restaurant that uses the customer app on the same number is logged out there. **Orders:** Accept, Reject / Cancel with a reason, "A dish is not available", "Need more time" (once), "Food is packed" (photo of the sealed bag, made smaller in the browser), "Give to rider" (the rider's 4-digit code). All through the existing `POST …/orders/{orderId}`; no order rule changed. **Menu:** categories, dishes (name, price, veg/non-veg, portion, description, up to 6 photos), the on/off switch, remove. **New server endpoints** (`food_partner_panel.go`, all through `restaurantForStaff`: 404 for anyone not on the team): `GET /food/partner/restaurants`, `GET …/{id}`, `PUT …/{id}/logo`, `GET …/{id}/earnings`, `GET …/{id}/history`, `GET …/{id}/reels`. Earnings come from `food_ledger` (party `restaurant`), so they are exactly what is owed. The kitchen still never gets a customer's phone, address or bill. **Help Centre** uses the existing `/support` chat (topic `order`). **Profile:** details are read-only (changes go through the NeighborDoor team), logo, Change PIN (`PUT /me/pin`). **Not built:** voice notes and pictures from customers (orders carry only a text note), posting reels from the page (needs the R2 keys), payout status and bank details, hours and holidays, complaints and reviews, a second login for kitchen staff (only the owner's number is on the team; staff are added by SQL until there is a screen). A restaurant is still created by NeighborDoor staff (`POST /admin/food/restaurants` with the owner's phone, who must have signed up first). Tests: `food_partner_panel_test.go`, `tools/test_partner.cjs`; clicked through in a browser at 1280 px and at 360 px in dark mode. |
| Login page in the new brand (Android 1.18.1) | Owner's wireframe, 22 December 2026. `LoginScreen._form` now shows the `BrandWordmark` ("NeighborDoor" + small "Technologies"), the standard **Sign in with Google** button (`GoogleButton`, drawn four-colour G, one tap at a time), the mobile-number field with a mint **Login** button, the `BrandStory` row of five steps (food, rider, bag, door, happy customer; Material icons until the Owner sends his own artwork) and, at the bottom, "I don't have an account" + **Create new account** (starts Google sign-in, or points to the mobile-number field when Google is not configured). The old "Welcome to NeighborDoor / Rides, home food…" text is gone. **No login rule changed:** it is still Google or a phone code, then the PIN. The wireframe's email + password fields are **not built**: that login does not exist on the server and is an Owner decision (password storage, reset, lockout). Android only (food v1 exception, rule 3). Test: `mobile/test/login_screen_test.dart` (320 and 360 px, light and dark). |
| Food customer app: Deals tab, Profile off the bar (Android 1.17.4) | No server change. Owner decision, 21 December 2026: the bottom bar is **Home · Reels · Deals · Waiting**. Profile is no longer a tab (it was reachable twice); it is a page opened by the round button at the top of Home (`openFoodProfile` in `lib/food/screens/profile_screen.dart`). **Deals** (`lib/food/screens/deals_screen.dart`) is a "coming soon" page for now. Planned and NOT built or designed yet: food from cancelled orders offered at a lower price to customers away from the cancelling address (so nobody cancels on purpose to buy it cheaper), and closing-time offers a restaurant posts from the partner panel. Tests in `mobile/test/food_v1_test.dart`. |
| New logo and opening screen (Android 1.17.3) | No server change. Owner decision, 21 December 2026: the logo is the black two-line **Neighbor / Door** wordmark on brand mint `#2AFAC0`. Master picture `mobile/tool/brand/wordmark.png` (taken from the owner's logo picture); `python3 mobile/tool/make_icons.py` (needs Pillow) draws every launcher icon in `mobile/tool/android_res/` and `web/icon-192.png` from it, and the results are committed. Android's start screen is mint in light and dark mode (`drawable*/launch_background.xml`, `values-v31` and `values-night-v31/styles.xml`; on Android 12+ it shows the icon's wordmark). The app's own loading screen is `BrandSplash` in `mobile/lib/ui/brand.dart`: mint, black **NeighborDoor**, a small spinner, same in both modes; an opening animation is planned later. Only the icon and opening screens changed: the app's other colours and the small notification icon are as before. Test `mobile/test/brand_splash_test.dart`. Not built into an APK locally (no Android SDK on the owner's PC); the PR's Android check builds it. |
| Reels, part 1: storage, server and staff review (no app screen yet) | Migration 0036. Videos live in a private Cloudflare R2 bucket (`neighbordoor-reels`, created by the Owner on 20 December 2026; S3-compatible, so AWS S3 later needs only new settings). **New settings** `REELS_S3_ENDPOINT`, `REELS_S3_BUCKET`, `REELS_S3_ACCESS_KEY_ID`, `REELS_S3_SECRET_ACCESS_KEY` (+ optional `REELS_S3_REGION`, default `auto`): all empty = reels off, half set = the server refuses to start. **Not yet set in Render**: until they are, `GET /v1/food/reels` answers `enabled: false`. `objstore.go` signs links itself (AWS Signature V4, standard library only, pinned to the AWS documentation example by a test); video bytes never pass through the server and the keys never leave it. Flow (`food_reels.go`): create (limits: MP4, 40 MB, 3 to 60 s, 3 waiting per person) → the phone uploads to a 10-minute link that fits only that size and type → `uploaded` (the server checks size, type and the file's first bytes) → staff review (`food_reels_admin.go`, new permission `manage_reels` for Owner and operations, audited, author notified) → live feed with 3-hour video links. Author delete and staff take-down are soft; the sweep deletes the video from the bucket (at once for the author, after 30 days for staff decisions) and cleans uploads that never arrived. Staff cannot approve in the first 11 minutes, while the upload link could still swap the file. Tests: `food_reels_test.go` with a fake bucket that checks signatures. **Staff screen:** `/ops` → **Reels** tab (only with `manage_reels`): Waiting / Live / Rejected / Removed, **Watch video** opens the signed link in a new tab (the page policy still loads nothing from outside), **Approve**, **Reject** and **Take down** with the usual reason form; tests in `tools/test_ops.cjs` and `tools/e2e_admin.py`. **Open:** the Reels tab in the app (next); likes, saves, follows, creator share; the links were not yet tried against the real R2 bucket (do one real upload after the keys are in Render); the R2 bucket needs no CORS rule for the Android app but will for a web uploader. |
| Food customer app: design pass 1 (Android 1.17.1) | No server change. After the Owner saw the app on a phone: the bottom bar is now the design's floating card with four tabs **Home · Reels · Waiting · Profile**; **Profile** is the design's grid of tiles (Personal Details, Previous Orders, Saved Addresses, Saved Items, Help Center, Payment Methods, Refer & Earn, About Us, Reels Profile) with **Log out** below; Home shows the customer's initial in the round profile button; new **About Us** page (terms, privacy, refunds, contact). Parts that are designed but not built say so instead of being dead buttons: the **Reels** tab ("Food stories are coming soon", plan 8), Saved Items, Refer & Earn. Payment Methods explains that UPI or card is chosen on the Razorpay page and nothing is stored. Left out on purpose: the Offers & Coupons tile (owner decision: no coupons in v1). Still different from the design (plan 5b): banners, "Order by mood", three-column photo-only gallery, custom icons. Tests in `mobile/test/food_v1_test.dart`. |
| Food app switch in the admin panel (web only) | No migration, endpoint or env var. Admin → **Settings** → **Food delivery app** shows the `food` service switch (Off / On) with **Turn food app on** / **Turn food app off**. Owner only (`manage_settings`), a reason is required, audited as `service.set`; it uses the existing `GET /v1/admin/services` and `PUT /v1/admin/services/food`. On: customers on Android 1.17.0 or newer see only the food app (plan 5a); off: the old app. The confirm sheet warns that the app is empty until restaurants are added. Tests: `tools/test_admin_ui.cjs` (`foodSwitchView`), `tools/e2e_admin.py` (on, the feed says `config.food`, off). Not changed: the customer website (food v1 is Android-only for customers). |
| Food v1, plan 5a: customer app (Android 1.17.0; server prerequisites) | No migration. Plan `docs/superpowers/plans/2026-12-20-food-v1-plan-5a-customer-app.md`. **Nothing changes until the `food` switch is on**: `GET /v1/feed` now sends `config.food`, and only then does a customer see the food app instead of the old tabs (shops and captains keep their sides). **Server:** `GET /v1/food/gallery` (dishes near a point, orderable first, search, veg filter, keyset pages); `checkout.payUrl` and the payment page `GET /pay/food/{id}?k=` with `POST /v1/food/pay/verify` (a signed 30-minute key for one order and one customer; same signature check and Razorpay re-fetch as before). **App** (`mobile/lib/food/`): Home (delivery address, search, restaurants, Food Gallery), restaurant menu, dish page, cart (one restaurant; the bill is always the server's quote; cooking note; tip), saved addresses, payment (opens the payment page in the browser and asks the server until the order is paid; no Razorpay SDK in the app), "Order placed", **Waiting** (live status, delivery code only once the rider has the food, rider name / Call / map, sealed-bag photo, choice when a dish cannot be made with a countdown, cancel with the exact refund amount, last order and Reorder), order history, Profile (orders, addresses, account, help, legal pages, log out). Tabs: Home, Waiting, Profile. New look only inside the food app (`food/theme.dart`, DM Sans bundled under the SIL Open Font License). The cart is kept on the phone; one idempotency key per checkout attempt, so two taps never make two orders. Tests: `server/internal/app/food_customer_app_test.go`, `mobile/test/food_v1_test.dart`. Kept on purpose: food v1 is Android-only for customers (CLAUDE.md rule 3). Not yet (plan 5b and later): moods and banners, ratings and reviews, kitchen photo updates, reels tab, Refer & Earn, account deletion in the app, the three Android flavors (plan 6). Open: the pay page and the app were tested with fakes; one real Razorpay test-mode order on a phone is still needed before the switch goes on. |
| Food desk page (plan 4c; web only) | No migration, endpoint or env var. Plan `docs/superpowers/plans/2026-12-20-food-v1-plan-4c-food-desk-page.md`. New staff page **`/ops`** (`web/ops.html`, "NeighborDoor Food desk"), opened from Admin → **Open food desk** or directly. Same login, PIN and two-step code as the admin panel. Tabs by permission: Overview, Orders (views, search, one order with bill, people, times, delivery, payment, refunds, ledger, notes, history and the actions the server allows), Approvals (refund requests: approve, reject, withdraw), Refunds (send a refused one again), Riders, Kitchens, Team (Owner: create, list and cancel invites). A refund above the staff member's limit becomes a request for approval; **Show number** needs `reveal_contacts` and a reason. The page is served with its own stricter Content-Security-Policy (`opsPagePolicy` in `app.go`: nothing from outside, requests to this server only). Refreshes every 20 s. No Android change. Tests: `tools/test_ops.cjs`, `TestOpsPageIsServed`, `tools/e2e_admin.py`. |
| Staff accounts (plan 4b, part 2; server and web) | Migration 0035. Plan `docs/superpowers/plans/2026-12-19-food-v1-plan-4b2-staff-accounts.md`. **Invitation only:** the Owner invites a phone number, a Google email or an existing account for a role (Admin → Customers → the person → Staff access → **Invite to the team**); the website shows an 8-character code once; the person logs in with that identity and types it under Account → **Staff invite code**. 72 hours, one use, closed after 5 wrong codes. `make_admin` and `set_role` on a customer now answer 409 `invite_only`; changing or ending the access of existing staff is unchanged. **New role** `support_lead` (level 2). **Refund approval:** above the per-order limit (support ₹500, support lead and operations ₹1,000, Owner none) staff ask with `requestApproval`; a second person with `approve_refunds` decides within 24 hours, under their own limit and permissions; nobody decides their own request. **Contact reveal:** `POST /v1/admin/food/orders/{id}/reveal` opens one phone number with a reason, audited as `admin.pii.reveal`. **Fresh code:** while two-step login is on, staff changes, invites and refund approval need an authenticator code typed in the last 5 minutes (`POST /v1/admin/fresh`); the website's confirm sheet asks for it when the server does. Kept on purpose: staff stay in `users.role` / `admin_scope` (no `admin_users` table), roles live in code. Open: web pages for the invite list and the approval queue (plan 4c); `ADMIN_PHONES` / `ADMIN_EMAILS` still make staff at login, keep them empty in production; the server does not yet refuse more than one Owner identity. |
| Staff two-step login (plan 4b, part 1; web) | Migration 0034. Plan `docs/superpowers/plans/2026-12-19-food-v1-plan-4b1-two-step-login.md`. **Off until `ADMIN_SECRET_KEY` is set in Render**, so merging changes nothing by itself. With the key: the admin panel and the care desk open only with the PIN **and** a 6-digit code from an authenticator app (TOTP, RFC 6238). First time after the PIN the website shows "Set up two-step login" (QR code, setup key, then 8 one-time backup codes shown once). A code works once; wrong codes count with wrong PINs (5 lock for 15 min); logging in no longer opens the panel by itself. A staff member moves phones with **Move authenticator to a new phone** (needs a code); the Owner resets another staff member (`reset_2fa`, audited); staff who are removed lose their authenticator. Secrets are stored encrypted and bound to the staff member's id. Web: `web/index.html` (admin lock sheet, setup and backup sheets) and `web/crm.html` (code field). No Android change: the app has no admin screens. |
| Food v1, plan 4a: staff tools for orders (server only) | Migration 0033. Plan `docs/superpowers/plans/2026-12-19-food-v1-plan-4a-staff-tools.md`. Still behind the `food` switch (off), no screens; uses today's staff login (roles Owner / operations / support, PIN unlock) until plan 4b replaces it. **See** (`view_orders`): `/v1/admin/food/overview`, `/orders` (views attention / live / closed / all, search, flags `no_rider`, `late`, `code_locked`, `review`, `refund_failed`), `/orders/{id}` (bill, payment, refunds, ledger, delivery, offers, events, photos, notes; never the hand-over codes; phones masked without `view_contacts`, unmasked reads audited), `/refunds`, `/riders`, `/kitchens/health`. **Do** (`POST /v1/admin/food/orders/{id}`, reason required, audited with before/after, never on an order the staff member is part of): `note`, `reviewed`, `cancel` (before pickup; after Accept the fault decides the money: customer / restaurant / platform), `fail` (after pickup; rider's fault or not), `reassign` (before pickup, not the rider's drop), `unlock` a locked code, `refund` on a closed order (borne by NeighborDoor or deducted from the restaurant, never more than it earned). New permission `refund_orders` (Owner, operations, support) with a per-order limit: support ₹500, operations ₹1,000, Owner none. `POST /v1/admin/food/refunds/{id}/retry` re-sends a refund Razorpay kept refusing. New money rules `pricing.EndPlatformCancel`, `EndFailed`, `EndFailedRider`; new ledger kinds `platform/staff_cancel_cost`, `platform/failed_cost`, `platform/refund_cost`, `restaurant/refund_deduction`. Not yet: approval above the limit, charging a party after a `refused` review, strikes (plans 4b and 7). |
| Food v1, plan 3b: kitchen controls (server only) | Migration 0032. Plan `docs/superpowers/plans/2026-12-19-food-v1-plan-3b-kitchen-controls.md`. Still behind the `food` switch (off), no screens. **A dish cannot be made**: before accepting, once per order, the kitchen names the dishes (`unavailable`); the order waits (`holdUntil`), the kitchen's answer timer stops and the dishes are switched off on the menu. The customer chooses in 3 minutes (`POST /v1/food/orders/{id}/choice`): `send_rest` refunds the dish and its tax at once, shrinks the bill and starts cooking; `cancel` or no answer refunds everything (not a miss for the kitchen). Money rule: `pricing.Remove`; later endings settle on the smaller bill and the ledger still sums to zero. **More time**: once per order, 5 or 10 minutes while cooking; the rider's wait bonus still counts from the first promise. **Busy mode**: `PUT …/busy`, 10 or 20 extra minutes for an hour, shown to customers and added to promised times. |
| Food v1, plan 3: dispatch, riders and delivery (server only) | Migration 0031. Plan `docs/superpowers/plans/2026-12-19-food-v1-plan-3-dispatch.md`. Still behind the `food` switch (off), no screens. **Riders** are approved captains; rider API under `/v1/food/rider` (home, online with position and battery, position ping, break, offers, delivery actions, earnings). **Dispatch**: Accept starts a search; one rider is asked at a time, nearest to the restaurant first, 30 s per offer; a `dispatcher` goroutine runs every 5 s; lock order is order → delivery task → captain. No rider in `riderAlertMinutes`: staff and the kitchen are alerted and the customer may cancel with a full refund; after three times that the server cancels and refunds in full (NeighborDoor bears it). **Hand-over**: the kitchen marks ready with a fresh seal photo and takes the rider's 4-digit pickup code; the customer tells the rider the delivery code; each side sees only its own code; three wrong codes lock entry for 2 minutes. **Tracking**: realtime `food` and `food_loc` events; the customer sees the rider's position only while the delivery is active; the rider sees the flat and the customer's phone only after pickup. **Endings and money**: every ending is one pure rule, `pricing.Close` (delivered, refund-all, customer cancel, restaurant cancel, refused, no rider); rider ledger rows `delivery_fee`, `tip`, `wait_bonus` (₹10 when the kitchen is late past its own promised time), `cancel_pay` (₹20). **Safety nets**: a suspended, paused, offline or silent (3 min) rider loses an order not yet picked up; three unanswered offers take a rider offline; more than three drops in a day pause offers for an hour; a kitchen that misses three orders in a day is closed and staff alerted. An independent review found 14 points; fixed before merge: an order with no rider hanging forever, a silent rider keeping the order and the cancel pay, wait bonus paid when the kitchen was on time, seal photo reuse, flat and phone shown before pickup, paused staff acting, missing battery treated as full, staff of the restaurant delivering its own order. **Open (plan 4 and 7):** staff tools to cancel/fail/reassign after pickup and unlock a code; caps and review for repeated `refused` or restaurant cancels between the same people; a sanity check on jumps in rider position; rider documents. |
| Food v1, plan 2: ordering and money (server only) | Migration 0030. Plan `docs/superpowers/plans/2026-12-19-food-v1-plan-2-ordering.md`. Still behind the `food` switch (off), no screens. **Addresses** (`/v1/food/addresses`). **Ordering**: `POST /v1/food/orders` with an `idempotencyKey` prices the cart with `priceCart` inside the transaction (restaurant row held), refuses a cart below the minimum order, stores the order as `pending_payment` and creates a Razorpay order for the server's total; the same key always returns the same order. **Payment**: the app's signed answer (`POST /v1/food/orders/{id}/pay`) or the Razorpay webhook (same `/hooks/razorpay`; orders that are not deals are tried as food orders) both end in `finishFoodPayment`, which re-fetches the payment from Razorpay, checks order id and amount, captures an authorized payment, and is idempotent. The order becomes `placed` and the restaurant's team is notified; if the order expired, was cancelled or the kitchen can no longer make it, a captured payment is refunded in full and an authorized one is left uncaptured (409 `checkout_gone`). **Restaurant**: list by tab (new/active/done), accept, reject (reason), ready, cancel (reason); it sees the customer's first name only, never phone, address or the customer's bill. **Customer**: list, detail, cancel (free until Accept; after Accept the delivery fee and tip come back, the food, tax and platform fee do not). **Money**: every closed paid order is settled once (`settleFoodOrderTx`) into `food_ledger` rows that must sum to zero before the transaction commits; a full refund leaves Razorpay's fee as a cost of `platform`. **Refunds** are rows first (`pending`) and are sent to Razorpay afterwards with the row id as idempotency key, retried with backoff by the sweep (12 tries, then `failed` for staff); from the second try the server first looks at Razorpay for a refund with that receipt and adopts it, so a lost answer never pays twice. Food ordering needs `RAZORPAY_WEBHOOK_SECRET` as well as the keys (503 `pay_off` otherwise). Before an unpaid order expires the sweep asks Razorpay whether it was paid after all (lost app answer and lost webhook) and keeps it open while Razorpay cannot be reached. **Timers** in the existing sweep: unpaid orders expire after `pay_minutes`, unanswered orders become `missed` with a full refund after `accept_minutes`. Existing orders stay reachable to their owner (view, pay, cancel) while the switch is off. Tests: `food_orders_test.go`. Not yet: riders and delivery (plan 3), staff cancel and the refund queue (plan 4), server-side cart and the apps (plan 5). |
| Food v1, plan 1: foundation (server only) | Migration 0029. Design `docs/designs/food-delivery-v1.md`, roadmap and plans in `docs/superpowers/plans/`. **No screen changes and nothing changes for live users**: existing sections are seeded on and `food` off. **Service switches**: `services` table, `requireService("food")` middleware (503 `service_off`), Owner-only `GET/PUT /v1/admin/services`, audited, also listed in `/v1/auth/config` as `services`. Only `food` can be switched for now: the other sections are seeded but not yet behind the middleware, so changing them answers 409 `not_ready` (wire them in `enforcedServices` when the old sections are turned off at launch). **Pricing engine** `server/internal/food/pricing` (pure Go, integer paise, half-up rounding): `Quote` builds the customer's bill, `DeliveryFee` the distance fee, `Settle` the split between restaurant, rider, tax, gateway, reel creator and NeighborDoor (the platform is the remainder, so the parts always add up to what was paid). **Food settings**: one audited row behind every bill (`/v1/admin/food/settings`, `manage_settings`). **Restaurants**: staff with the new `manage_restaurants` permission (Owner and Operations) create a restaurant for an owner who already signed up, record kitchen inspections (append-only) and move its status; a restaurant goes live only when its latest inspection passed, and leaving live closes the kitchen. **Menu**: the restaurant's own team (`restaurant_staff`) manages categories and dishes under `/v1/food/partner/restaurants/{id}`, which works while food is off so menus are ready before launch; a portion text is required on every dish; photos must be the caller's own uploads; commission is staff-only and capped, and a dish's GST rate is not editable by the restaurant (it starts at the default food GST). Anyone outside the team gets 404. **Customer**: `/v1/food/home` (restaurants that can deliver here, inside an enabled area), restaurant and dish pages, and `POST /v1/food/quote`, the single place a bill is computed (`priceCart`, reused by ordering in plan 2). Road distance is straight line × 1.3 rounded up until the routing provider arrives in plan 3. Tests: `internal/food/pricing/pricing_test.go`, `internal/app/food_test.go`. Not yet built: ordering and payment (plan 2), dispatch (3), admin panel screens (4), the three Android apps (5–6). Local test database port is now 15432 (Windows refuses 55432). |
| Safety first (server only) | No migration, env var or app change. From the 2026-12-03 review. **PIN guessing:** wrong "current PIN" tries on `PUT /v1/me/pin` now count against the stored account lock (`pin_fails`/`pin_locked_until`, 5 tries then 15 minutes, 429 `pin_locked`), the same lock as login; before, only an in-memory limiter stood in the way (about 1,400 guesses a day from a stolen logged-in phone). **Google link:** `POST /v1/auth/google {link:true}` no longer replaces an account's existing Google identity with a different one (409 `google_linked`); linking is audited as `google.linked`. A first link still needs no PIN (the new Flutter apps add re-authentication). **Request deadline:** every `/v1` request except the realtime socket, uploads and APK downloads carries a 25-second context deadline, so a stuck query or outside call returns its database connection; the answer is 503 `timeout`. **Load test guard:** `cmd/loadtest` refuses a database that is not on this machine unless `-allow-remote-db` is passed (it deletes users whose phone starts with +9170). Tests: `safety_first_test.go`, `google_test.go`, `cmd/loadtest/guard_test.go`. Still open from that review: `DEV_MODE` must be `false` on Render (owner check), idempotency keys for order POSTs (comes with food ordering), database `statement_timeout`. |
| Stores, part 3 (app 1.16.0) | Migration 0028. Design in `docs/designs/store-orders.md`. **Store home**: with `SHOP_HOME=true`, a customer inside an active store's range sees one Blinkit-style store (search with typo/Hinglish tolerance, categories, one catalogue price, no shops shown) instead of the shop list; outside every store the bazaar home stays. **Store orders**: cart of catalogue items, delivery only, cash to the captain or UPI to NeighborDoor; the server splits the order into one **bag per shop** (fewest shops), reserves stock and pushes every shop. Shops (Seller Hub → **Bags**) mark Packed or Can't supply (lines move to another shop of the store; lines nobody has are dropped and not charged). **Captain jobs**: when every bag is packed, captains within 3 km get the job (first accept wins, one job at a time), collect each bag with the shop's 4-digit code and deliver with the customer's OTP (5 tries, 10-minute lock); the sweep re-offers untaken jobs every 5 minutes; suspending a captain hands an un-picked job back; a captain can't go offline with a job. **NeighborDoor ledger**: delivery writes `shop_share`, `rider_fee` and `cash_collected` rows; shops and captains see their balance; finance staff settle with a reference (Admin → **Accounts**, audited). Admin → **Store orders**: every order with its bags; cancel before pickup, mark UPI received. **Android** (1.16.0+1000) has the same customer, Seller Hub and captain screens and rules (`lib/features/store/`, `lib/features/captain/captain_jobs.dart`, `test/store_test.dart` mirrors `tools/test_store.cjs`); staff screens stay web-only. Small phone differences: plain store search with category chips (no suggestions), cancel reason in a dialog, a copy button for the UPI ID but no "Open UPI app". Found by the store load test (3,000 customers, 20 shops, 80 captains, 612 orders all delivered, no 5xx, every money check exact) and fixed: a busy shop with more than 60 packed bags waiting for captains could not see new bags to pack (now bags to pack come first and `toPack` is counted separately); the captain job list and the shop bag list ran one query per item (p50 1.3 s → 22 ms). Found by the break-it review and fixed (tests in `store_breakit_test.go`): place vs cancel/can't-supply could deadlock on stock rows (now locked in id order everywhere); giving stock back could break the 100000 stock cap and make an order uncancellable; staff could cancel after the captain had collected some bags; a paused account could still accept deliveries; support staff saw NeighborDoor's margin while finance couldn't list store orders; one captain's two simultaneous accepts gave a 500; UPI could be marked paid while the bill could still shrink (now only once every bag is packed, and a paid order can't be cancelled); the admin's internal cancel reason reached the customer. Added: a bag not packed within 20 minutes moves to another shop (sweep), job re-offers stop after 12 (about an hour), rate limits on store browsing and quotes, and `make test-server` uses a 30-minute race-test timeout with a 35-minute CI server job (the app package passed Go's 10-minute default; a full local race run in Docker on Windows took 22 minutes). Kept on purpose: a paused or hidden shop may still finish bags it already has. Open: a refund flow for paid store orders; the customer order list still loads each order separately. Load tool: `go run ./cmd/loadtest -scenario store`. Not in this phase: online payment for store orders, surge, batching, live map, automatic payouts. |
| Master catalogue (app 1.15.0) | Migration 0026. Admin → **Catalogue** (web): owner/operations staff list a product once (photos, name, brand, unit, category, one fixed customer price, the shop's share, MRP) and give it to shops, from the product or from a store's shop (**Products**: search, tick several, give; take off). A shop's copy is an ordinary product, so bazaar, cart and orders work unchanged; edits and hide/show reach every copy in the same transaction. Sellers (web and Android) see "From the NeighborDoor catalogue · You get ₹X" and only the stock switch; edit/delete answer 409 `catalog_item`. Customers never see the shop's share. Every change audited with a reason; support can view, finance can't. Found while building and fixed: another staff member couldn't edit a product without re-uploading its photos. Found by the break-it review and fixed: orders now keep each line's shop share and NeighborDoor's margin; a price that changed after the customer's quote is refused (`expectSubtotal`, web and Android) instead of charged; bad catalogue ids (NUL) gave 500; Android showed "In stock" for a product NeighborDoor hid (now "Hidden" like the web); a revived copy kept an old 0 count; the 2,000 limit over-counted; copies had post-like `p_` ids; two staff editing at once overwrote each other (409 `stale`); a seller got a photo error instead of the catalogue message. **Open before shops sell catalogue products:** customers still pay the shop the full price (cash/UPI to the shop), so NeighborDoor's margin (`orders.catalog_margin`) is recorded but not yet collected: that is the shop ledger step. Also open: catalogue changes send no realtime refresh/push to sellers; `products.status = hidden` is used only by the catalogue (a future per-shop hide needs its own value). |
| Stores, part 1 (web admin) | Migration 0025. Admin → **Stores**: the owner/operations staff create NeighborDoor stores ("SP1": a dark store made of real shops next to each other), set the centre on the map and the delivery distance (1–5 km), add shops by their code (any spelling) or from the list of free shops within 1 km, remove them, pause/activate. Rules on the server: one store per shop, shops within 1 km of the centre, every change audited with a reason. A seller whose shop is in a store can't change its type or move it more than 1 km away. Support staff can view; finance can't. Customers don't see stores yet (next: master catalogue, then the Blinkit-style home served by the nearest store). Found by the break-it review and fixed: seller moves breaking the 1 km rule, NUL characters in admin reasons (500), invisible store names, sphere/spheroid distance mismatch. |
| Shop codes (app 1.14.0) | Migration 0024. Every shop picks its type when it opens (20 types: G grocery, F fruits, V vegetables, D dairy, B bakery, SW sweets & snacks, M meat & fish, C chemist, BT beauty, AP apparel, FW footwear, H hardware & paint, HK home & kitchen, EL electronics, MB mobiles, ST stationery, GT gifts & toys, PT pet, R restaurant, O other) and gets a unique number from 1001 that never changes. The NeighborDoor code (`C-1001`) shows in the Seller Hub ("write it on the board outside your shop"), on shop cards, the shop and product pages and orders, and customers can search it. Editing a shop no longer uses up numbers (plain UPDATE, not an upsert). Groundwork for shop clusters ("Store P1") and rider pickup bags labelled by code. No QR codes. |
| Hub and search gaps (app 1.13.1) | No migration. Seller Hub: the Done chip counts today's finished orders (`counts.done`); acting on a finished order answers 409 `closed` "This order is already finished." instead of "wrong step". Customer cancel after the 2-minute window no longer points to a shop chat that doesn't exist; it points to Support in Chats. Search results up to 5 km away now open their item/dish sheet on web and Android (the sheets fall back to the search result when the 3 km feed has no copy). |
| Search everywhere (app 1.13.0) | Migration 0023. One search engine for Home (bazaar), Food, Rent and Market: typo-tolerant, Hinglish-normalised, with a Hindi↔English synonym vocabulary (`synonyms.go`: doodh↔milk, nal wala↔plumber…), type-ahead suggestions (`/search/suggest`: matching names, recent and popular searches), "Did you mean" on empty results, nearest-first 3 km → 5 km. Every search is logged (no coordinates) and the owner's Activity/Overview gets a Search report (`/admin/search-report`): what people looked for and did not find. Bike keeps no search. |
| Security, support and search fixes | Server only; no migration, env var or app change. **Client IP (backlog A6):** with `TRUST_PROXY=true` the IP is the rightmost `X-Forwarded-For` address that isn't a private network or Cloudflare (Render sends "<caller's text>, <client>, <Cloudflare>"), so a forged header no longer escapes the per-IP PIN/OTP/login limits or fakes the IP in audit rows. **Support:** only the customer's latest ticket can be reopened (409 `newer_ticket`); the customer's Help screen and new messages use their open ticket first, so a ticket reopened by the old code can't block their chat with a 500. **Search:** "Popular" suggestions need at least 3 different people in the searcher's own area, and the area always comes from the account (the website's map point used to file every web search under an empty, nationwide area), so one person's searches never show to others. **Delivery code:** 5 tries per order, right or wrong, then one every 5 minutes (429 `otp_locked`). A flaky order test (wrong code "0000") was fixed. Backlog A7 and B12 confirmed fixed and removed from `07-known-issues.md`. |

### 14. Troubleshooting

| Problem | Fix |
|---|---|
| `git push` refused: token can't update `workflow` | `cmdkey /delete:git:https://github.com`, then `git push` and sign in again in the browser |
| Website slow on first open | Render free tier wakes from sleep (~1 min). A paid instance removes this. |
| Gmail login in the APK returns to the login page | The Android OAuth client (package + SHA-1 above) is missing or wrong in Google Cloud. A new signing key needs its SHA-1 added. |
| Google button is a white square in dark mode | Fixed in v20 (`color-scheme: light` wrapper + `filled_black` theme) |
| "Pay online" button doesn't appear | `RAZORPAY_KEY_*` not set, or the receiver hasn't finished **Get paid online** (status must be ready) |
| Razorpay payout setup fails | Route is not enabled on the account, or the name doesn't match the PAN |
| Render deploy fails at start with a config error | Read the log line. `config.go` explains every rule (for example both Razorpay keys or neither; `OTP_PEPPER` at least 16 characters). |
| No pop-ups on Android | Check the account notification status: unavailable client configuration, backend setup unavailable, blocked permission, retrying registration or stopping cleanup are distinct. On means registration was acknowledged, not that a phone received a message. Verify the Firebase project/service account and `push_deliveries`/provider error logs, then test a real phone. Configuration/provider failures must not be treated as an invalid device token. |
| No pop-ups on the website | The browser blocked them (lock icon next to the address → Notifications → Allow), or it's iPhone Safari without "Add to Home Screen". |
| App can't reach the server | Check `/healthz` in a browser. The APK uses the Render URL baked in at build time (`API_BASE`). |
