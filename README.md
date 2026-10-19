# Neighbor

Rides, home-cooked food, rentals and secondhand finds between people within 3 km of each other.

- **Bike Friend**: request a ride (type-ahead pickup and destination, map pin), neighbors offer, you choose one; fare estimate, route map, Google Maps directions.
- **Food Friend**: cooks send offers with their price and ready time; you pick one; live cooking steps with photos; private delivery landmark shared only with your cook.
- **Rent Friend**: borrow a helmet, charger or ladder for a few hours.
- **Secondhand Friend**: buy and sell used items nearby.
- **Chat**, **cash or UPI payments** (commission tracked as dues, paid to the admin's UPI), **ratings**.
- **Admin panel** with server-checked PIN lock: stats, manage any request, user history, pause users, notice, commission, payments ledger.

## Stack

| Part | What |
|---|---|
| API | Go 1.24, `chi` router, `database/sql` + `lib/pq` (prepared statements) |
| Database | PostgreSQL 16 + PostGIS 3 (3 km search uses a GiST index) |
| Realtime | WebSocket; events fan out across instances with Postgres `LISTEN/NOTIFY` |
| Login | Phone OTP (MSG91 in production, console in dev), HttpOnly session cookie or Bearer token |
| Website | One HTML file in `web/`, served by the API |

```
server/
  cmd/api          the server
  cmd/loadtest     seeds data and measures throughput
  internal/app     HTTP handlers, rules, realtime hub
  internal/db      connection pool + embedded SQL migrations
  internal/config  settings from environment variables
web/index.html     the website (talks to /v1)
tools/             e2e browser test, web build script
docs/              API, deployment, security, performance
```

## Run it locally

**With Docker (easiest):**

```bash
cp .env.example .env        # set POSTGRES_PASSWORD and OTP_PEPPER
docker compose up -d --build
open http://localhost:8080
```

With `DEV_MODE=true` the login screen shows the OTP code, so you don't need SMS while testing.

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
```

## Before real users

1. `DEV_MODE=false`, `SMS_PROVIDER=msg91` with a DLT-approved OTP template.
2. HTTPS in front (ALB, Nginx or Caddy), `COOKIE_SECURE=true`, `TRUST_PROXY=true` behind a load balancer.
3. Strong `OTP_PEPPER` and database password from a secrets manager.
4. Put your number in `ADMIN_PHONES`, log in, set the admin PIN, then your UPI ID and commission in the admin panel.
5. Backups for PostgreSQL (RDS automated backups or `pg_dump` daily).

See [docs/deploy.md](docs/deploy.md).
