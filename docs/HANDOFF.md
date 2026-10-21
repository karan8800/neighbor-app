# NeighborDoor: complete project handoff

**Status:** 21 October 2026, project version **v30** (Android app 1.2.1). The app is called **NeighborDoor** (it was "Neighbor" until v27).
**Owner:** Karan Kumar · GitHub `karan8800` · repo `karan8800/neighbor-app` (private) · live at <https://neighbor-app.onrender.com>.

> **Detailed reference:** every feature, rule, limit, algorithm, API field and screen is in [`docs/SPEC.md`](SPEC.md)
> (parts in `docs/spec/01…07`). Known bugs found on 21 Oct 2026 are listed in `docs/spec/07-known-issues.md`.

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
| Google login setup | Google Cloud project "Neighbor" | aapka Google account |
| App notifications | Firebase project (same "Neighbor" project) | aapka Google account |
| Online payments | Razorpay Dashboard | aapka Razorpay account |
| Android APK | GitHub → Actions → Artifacts | aapka GitHub |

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
| **Notifications** | Pop-ups on Android (Firebase Cloud Messaging) and websites (Web Push) for every chat message, a new offer on my request, being chosen, cooking steps, and admin announcements. On/off in the account menu; tapping opens that chat or section. Only the current login's device gets them. | `push.go`, `push_fcm.go`, `push_web.go`, `push_events.go`, trigger in `0011_push.sql` |
| **Account** | Profile (nick, area, home location rounded to ~100 m, UPI ID), history of every deal, earnings, "Get paid online" (Razorpay payout), login PIN, help, About, Careers. | `auth.go`, `history.go`, `sweep.go` (careers) |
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
| Maps / place search | OpenStreetMap tiles; Photon (`GEO_URL`, default photon.komoot.io), proxied and cached by the server | Swap to a paid tile/search provider when traffic grows. |
| Android builds | GitHub Actions `.github/workflows/android.yml` | APK artifact `neighbordoor-android-apk`, kept 30 days. Sideloaded (Play Store later). |
| Policy pages | `/privacy`, `/terms`, `/refund`, `/shipping`, `/contact` | Needed by Google and Razorpay. Contact: karanshrivastav359@gmail.com, Khora Colony, Ghaziabad, UP 201309; grievance officer Karan Kumar. |

**Render environment variables.** Only the names are listed here; the values are in Render. Check them in Render → Environment.

| Name | Purpose |
|---|---|
| `DATABASE_URL` | Neon connection string (**secret**). |
| `OTP_PEPPER` | 40+ random chars mixed into code hashes and file-link signatures (**secret**). |
| `ADMIN_PHONES`, `ADMIN_EMAILS` | Who becomes admin at login. |
| `GOOGLE_CLIENT_ID` | Public web client ID. |
| `DEV_MODE`, `SMS_PROVIDER` | `true` + `console` = the phone code is shown on screen (testing). For real launch: `false` + `msg91`. |
| `DEV_SHOW_ADMIN_OTP` | Must stay `false` (admin codes never on screen). |
| `COOKIE_SECURE=true`, `TRUST_PROXY=true`, `DB_MAX_CONNS=5` | Hosting settings for Render. |
| `EMAIL_PROVIDER`, `EMAIL_API_KEY`, `EMAIL_FROM` | "Forgot PIN" emails (resend/brevo). Not set yet, so forgotten PINs are reset by the admin. |
| `RAZORPAY_KEY_ID`, `RAZORPAY_KEY_SECRET`, `RAZORPAY_WEBHOOK_SECRET` | Online payments. **Add only after Route is enabled.** The two secrets are **secret**. |
| `FCM_SERVICE_ACCOUNT` (or `FCM_SERVICE_ACCOUNT_FILE`) | Android notifications: the Firebase service-account JSON (**secret**). Empty = no Android pop-ups (website pop-ups still work). |
| Optional | `GEO_URL`, `UPLOAD_STORE`, `ALLOWED_ORIGINS`, `MSG91_AUTH_KEY`, `MSG91_TEMPLATE_ID`, `PUSH_CONTACT`, `RAZORPAY_API` / `FCM_API` (tests only). |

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
  `messages_push` database trigger, other events through `a.enqueuePush`. A `NOTIFY neighbor_push` wakes every
  instance, and one of them claims the rows with `FOR UPDATE SKIP LOCKED` and sends them, so nothing goes out
  twice. Devices are tied to the login session.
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
Makefile                  run / test / e2e / build / load
docker-compose.yml        local PostGIS + API
.env.example              every env var, documented
.github/workflows/android.yml
server/
  Dockerfile              multi-stage → alpine, runs as non-root, serves web/
  cmd/api/main.go         config → db.Open → db.Migrate → app.New → HTTP server, graceful shutdown
  cmd/loadtest            seeds users/posts and measures throughput (docs/performance.md)
  internal/config         env vars + validation (config_test.go)
  internal/db             pool + embedded migrations 0001…0010
  internal/app            handlers and rules (table below)
web/index.html            entire website (HTML + CSS + JS)
web/{privacy,terms,refund,shipping,contact}.html
mobile/                   Flutter app (section 9)
tools/e2e.py              browser end-to-end test (Playwright)
tools/build_web.py        historical one-time converter (not used any more)
docs/                     HANDOFF.md (this), api.md, deploy.md, security.md, performance.md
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
| `geo.go` | place search / reverse geocode via Photon, with cache + budgets |
| `history.go` | a person's full deal history |
| `hub.go` | WebSocket hub, NOTIFY/LISTEN, kick on new login, `audit` |
| `limiter.go` | token-bucket limiter |
| `sweep.go` | request expiry, purges, "Post again" (`repost`), careers notify-me |
| `razorpay.go` | Route linked accounts (payout), online pay orders, checkout page, verify, webhook, `finishOnline` |
| `push.go` | notification outbox worker, device register/remove, admin announcement, cleanup |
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
(`POST /posts/{id}/fee` or `/me/dues`), and the admin confirms (`dues_confirm`).

**Online: Razorpay Route.** The code is finished and tested, but it is **waiting for Razorpay to enable Route**.

1. **Receiver setup:** the receiver opens **Get paid online** and enters their name (as on PAN), PAN, and a UPI ID or bank account.
   The server calls `POST /v2/accounts` (type route, individual) and sets the settlement account. NeighborDoor stores only a masked
   destination (for example "UPI ra****@okaxis") and the status.
2. **Buyer pays:** the buyer taps **Pay ₹X online**. `POST /v1/posts/{id}/pay/online` creates (or reuses) a Razorpay order with
   `transfers: [{account: payee, amount: price − commission}]`, in paise. The commission is `round(price × fee% / 100)`.
3. The app or website opens `/pay/{order}?k=…`, a 30-minute signed link to a server page that runs Razorpay checkout.js.
4. **Confirmation:** after payment, `POST /v1/rzp/verify` checks HMAC(order|payment, key secret), re-fetches the payment, checks the
   order id and amount, and captures it. The webhook `/hooks/razorpay` (HMAC of the body with the webhook secret; events
   `payment.captured`, `order.paid`) is the backup path.
5. **Recording:** `finishOnline` is idempotent. It records the payment (method `razorpay`, fee already settled), marks the deal done
   and posts a chat message.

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

- **Location:** `mobile/`. Package `com.aitainment.neighbor`, app name "NeighborDoor", version in `pubspec.yaml` (now `1.2.1+4`).
- **Server address:** the default API is the Render URL; another server can be set with `--dart-define=API_BASE=…`.
- **Tech:**
  - Material 3.
  - `dart:io` HttpClient API client (Bearer token, `X-Requested-With: neighbor`) and a `dart:io` WebSocket with reconnect.
  - `AppStore` (ChangeNotifier singleton) + `AppScope`, `AppNav` for tabs/inner tabs, `IndexedStack` shell, overlay toasts.
  - Token in `flutter_secure_storage`.
- **Packages:** google_sign_in 7 (`serverClientId` = web client ID), geolocator, image_picker, file_selector, record, audioplayers,
  path_provider, url_launcher, flutter_map + latlong2 (OSM tiles), firebase_core + firebase_messaging (notifications).
- **Notifications:** `lib/features/notify/push.dart` registers the FCM token after every login, handles taps (opens
  the chat or section) and the on/off switch in the account menu. `tool/patch_android.py` adds the
  `POST_NOTIFICATIONS` permission, the status-bar icon `ic_stat_neighbor`, the high-importance channel
  `neighbor_alerts` (created in `MainActivity`), and the Google Services plugin when `mobile/firebase/google-services.json`
  exists. Without that file the app builds without notifications.
- **Structure:**
  - `lib/core` holds the API, models, store, media, geo, format, prefs, google_auth.
  - `lib/ui` holds the theme, widgets and shell.
  - `lib/features/{auth,home,bike,food,rent,market,chats,deals,account,maps}` has one folder per section.
  - `mobile/AGENTS.md` lists every shared helper and a **runtime review checklist**.
- **Build (CI):**
  1. `tool/prepare_android.sh` runs `flutter create --platforms=android --org com.aitainment --project-name neighbor`.
  2. `tool/patch_android.py` patches minSdk 24+, signing, R8 rules, manifest (permissions, label, icon, `allowBackup=false`) and icons.
  3. Then `flutter pub get`, `flutter analyze`, `flutter test`, and `flutter build apk --release`.
- **Signing:** builds use the test key `mobile/android-keys/neighbor-test.p12` (alias `neighbor`, password `neighbor-test-key`). It is
  **for testing only**. Same key means updates install over the old app, and its SHA-1 is registered in Google Cloud. For the Play Store,
  use Play App Signing plus an upload key stored as a GitHub secret (`patch_android.py` already reads `NEIGHBOR_UPLOAD_KEYSTORE`, `NEIGHBOR_UPLOAD_STORE_PASSWORD`,
  `NEIGHBOR_UPLOAD_KEY_ALIAS`, `NEIGHBOR_UPLOAD_KEY_PASSWORD`).
- **Install:** GitHub → Actions → **Android app** → latest green run → Artifacts → `neighbordoor-android-apk` → unzip → copy to the phone →
  install (allow "unknown apps").

### 10. Testing

| What | How |
|---|---|
| Go integration tests | `cd server && TEST_DATABASE_URL=… go test ./...` (needs PostGIS). Covers the full food deal, admin/auth guards, OTP limits, concurrent offers, dev-mode admin OTP, receiver confirm, chat privacy, dish orders, market, rides planner + bookings, sweeps, Google login (fake JWKS), login PIN, Razorpay Route (fake Razorpay server), config. |
| Browser E2E | Server on :8080 with `DEV_MODE=true`, then `python3 tools/e2e.py` (Playwright). Two neighbors do a food deal; PIN `4826`. |
| Flutter | `flutter analyze` + `flutter test` (CI runs both). |
| Load | `make load` (see `docs/performance.md`; about 250 req/s on 2 vCPU with everything on one box). |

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

**Done and live (or ready):**

- Everything in section 1: all five sections, chats with attachments, ratings, history, earnings, admin, About, Careers (8 roles,
  shown as "Not open", with a notify-me option).
- Google + phone login, the one-device rule, the login PIN with lockout, Forgot PIN (needs an email provider), and admin PIN reset.
- Android app 1.1.0, built by CI and installed on Karan's phone; Google login on Android works.
- Policy pages (privacy, terms, refund, shipping/delivery, contact).
- Push notifications (v27): website pop-ups work once deployed; Android pop-ups need the Firebase setup below.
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
   - install APK 1.2.0.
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
| No pop-ups on Android | Account menu → Notifications says "Not available": the APK was built without `mobile/firebase/google-services.json`. Says "Blocked": allow notifications in phone Settings → Apps → NeighborDoor. On but nothing comes: `FCM_SERVICE_ACCOUNT` missing in Render, or the Render log shows `fcm:` errors (`SERVICE_DISABLED` → enable "Firebase Cloud Messaging API" in Google Cloud). |
| No pop-ups on the website | The browser blocked them (lock icon next to the address → Notifications → Allow), or it's iPhone Safari without "Add to Home Screen". |
| App can't reach the server | Check `/healthz` in a browser. The APK uses the Render URL baked in at build time (`API_BASE`). |
