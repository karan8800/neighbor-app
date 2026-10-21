# NeighborDoor

Rides, home-cooked food, rentals and secondhand finds between people within 3 km of each other.
Live: <https://neighbor-app.onrender.com> · Android app in `mobile/`.

> **New here (developer or Claude)?** Read [`CLAUDE.md`](CLAUDE.md) first, then [`docs/HANDOFF.md`](docs/HANDOFF.md):
> the full project history, hosting and accounts setup, and open tasks.

- **Bike Friend**: ask for a ride (type-ahead pickup and destination, map pin) and choose from neighbors' offers, or share
  "segmented" trips that the planner joins into one journey.
- **Food Friend**: ask cooks for food (offers, live cooking steps with photos, private delivery landmark) or order ready home food.
- **Rent Friend**: borrow a helmet, charger or ladder for a few hours.
- **Secondhand Friend**: buy and sell used items nearby, with photos and an optional private bill.
- **Chat** with photos, PDFs and voice notes. **Payments**: cash, UPI, or online with Razorpay Route (automatic split).
  **Ratings**, **history**, **earnings**.
- **Notifications**: pop-ups on Android and in the browser for messages, offers, deal updates and admin announcements.
- **Login**: Google or phone OTP, then the account PIN on every login; one device at a time.
- **Admin panel** with a server-checked PIN lock: stats, manage any post or user, notice, commission, payments ledger.

## Stack

| Part | What |
|---|---|
| API | Go 1.24, `chi`, `database/sql` + `lib/pq` (prepared statements), WebSocket (`coder/websocket`) |
| Database | PostgreSQL 16 + PostGIS 3 (3 km search with a GiST index); files stored in the database by default |
| Realtime | WebSocket; events fan out across instances with Postgres `LISTEN/NOTIFY` |
| Website | One HTML file in `web/`, served by the API |
| Android | Flutter app in `mobile/`, APK built by GitHub Actions |
| Hosting now | Render (Docker) + Neon (Postgres) |

```
server/cmd/api           the server          server/internal/app     handlers, rules, realtime hub
server/cmd/loadtest      load test           server/internal/db      pool + embedded SQL migrations
server/internal/config   env settings        web/                    website + policy pages
mobile/                  Flutter Android app tools/                  e2e browser test
docs/                    handoff, API, deployment, security, performance
```

## Run it locally

**With Docker (easiest):**

```bash
cp .env.example .env        # set POSTGRES_PASSWORD and OTP_PEPPER
docker compose up -d --build
open http://localhost:8080
```

With `DEV_MODE=true` the login screen shows the OTP code, so SMS isn't needed for testing. After the code, create a 4–8 digit account PIN.

**Without Docker** (needs Go 1.24 and PostgreSQL with PostGIS):

```bash
createdb neighbor && psql -d neighbor -c "CREATE EXTENSION postgis"
cd server
DATABASE_URL="postgres://localhost/neighbor?sslmode=disable" DEV_MODE=true \
OTP_PEPPER=$(openssl rand -hex 32) COOKIE_SECURE=false ADMIN_PHONES=+91XXXXXXXXXX \
WEB_DIR=../web go run ./cmd/api
```

Migrations run automatically at startup.

## Tests

```bash
# API integration tests (need a throwaway database with PostGIS)
cd server && TEST_DATABASE_URL="postgres://localhost/neighbor_test?sslmode=disable" go test ./...

# Browser end-to-end test (server running in DEV_MODE on :8080, Python Playwright installed)
python3 tools/e2e.py

# Android app
cd mobile && bash tool/prepare_android.sh && flutter pub get && flutter analyze && flutter test
```

## Deploying and going live

See [docs/deploy.md](docs/deploy.md) (Render + Neon, a single VPS, or AWS) and the checklist in
[docs/HANDOFF.md](docs/HANDOFF.md) §12.
