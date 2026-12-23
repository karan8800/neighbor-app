# CLAUDE.md: start here

You are working on **NeighborDoor** (renamed from "Neighbor" in v28), a live app that is used by real people. Read this file fully before you
change anything. The complete project history, the setup of every outside account and the open tasks are in
[`docs/HANDOFF.md`](docs/HANDOFF.md). The detailed reference of every feature, rule and algorithm (with exact limits,
formulas, API fields and screens) is [`docs/SPEC.md`](docs/SPEC.md) and its parts in `docs/spec/`. Read the parts that
touch your task. `docs/spec/07-known-issues.md` records the backlog found on 21 October 2026;
the validation reports linked from `docs/HANDOFF.md` record subsequent verified fixes.
Then read [`.claude/README.md`](.claude/README.md): owner decisions, roadmap and the project skills in
`.claude/skills/` (use `neighbordoor-change` for every change).

## The owner

- **Karan Kumar** (GitHub `karan8800`, help email `karanshrivastav359@gmail.com`). He is not a programmer. He
  speaks Hinglish (Hindi + English in Latin script) and works on Windows with VS Code.
- When you talk to him, use **simple Hinglish, short numbered steps, and exact button names**. Say exactly
  what to click, where it is, and what he should see. Ask for a screenshot when he might get lost.
- He wants company-grade work: error-free, fast, secure, and professional.

## Name

The brand is **NeighborDoor**: use it in every user-visible text, page title, email and notification. Technical
names stay `neighbor` on purpose, because changing them would break logins, app updates or links:
- Android package `com.aitainment.neighbor`;
- the Render URL `neighbor-app.onrender.com` and the repo `neighbor-app`;
- Go module `github.com/neighbor-app/server`;
- the cookie `nb_session`, the header `X-Requested-With: neighbor`, and `neighbor:` storage keys;
- database names and the Android channel id `neighbor_alerts`.

The word "neighbor/neighbors" for people (for example "3 neighbors messaged") is normal English, not the brand.

## What NeighborDoor is

People within **3 km** of each other help each other. The sections are:

- **Bike Friend**: rides, either a direct request or shared "segmented" trips.
- **Food Friend**: ask for food that cooks make for you, or order ready home food (dishes).
- **Rent Friend**: borrow things for a few hours.
- **Secondhand Friend**: a marketplace.
- **Chats**, which support photos, PDF bills and voice notes.
- **Payments**: cash, UPI, or online through Razorpay Route.
- **Ratings**, an **admin panel**, and a **Careers** page.

It is live at <https://neighbor-app.onrender.com>.

## Repo map

```
server/            Go 1.24 API + realtime + serves the website (module github.com/neighbor-app/server)
  cmd/api          main: config → DB → migrations → HTTP server
  cmd/loadtest     load generator
  internal/app     every handler and rule (one file per area, see docs/HANDOFF.md §6)
  internal/db      pool + embedded SQL migrations (migrations/00NN_name.sql, run at startup)
  internal/config  every environment variable (config.go is the list)
web/index.html     the whole website: one HTML file with CSS + vanilla JS (~4,800 lines)
web/*.html         privacy, terms, refund, shipping, contact (served at /privacy etc.)
web/partner.html   the restaurant's own website, served at /partner (ops.html = staff food desk at /ops, crm.html = /crm)
mobile/            Flutter Android app (same features, calls the same /v1 API). Read mobile/AGENTS.md
.github/workflows/checks.yml    PR/push/manual Quality gate: Go, web/tools, Android and browser
.github/workflows/android.yml   reusable strict Flutter checks + TEST ONLY APK; manual production candidate
tools/e2e.py       Playwright browser test of a full deal (needs the server on :8080 in DEV_MODE)
tools/check_release.py   rejects skipped Go tests and unsafe Android release configuration
docs/              HANDOFF, api, deploy, security, performance, RELEASE_CHECKS
```

## Commands

```bash
# Pinned CI runtimes: Go 1.24.7, Flutter 3.44.0, Java 17, Node 22, Python 3.12.
# TEST_DATABASE_URL MUST point at a disposable PostgreSQL 16/PostGIS database:
# integration tests DROP and recreate its public schema. Never use production.
make test-server     # requires TEST_DATABASE_URL; vet + race tests + no-skipped-tests gate
make test-web        # web/Python syntax, all tools/test_*.cjs and Python safeguard tests
make test-mobile     # locked Flutter dependencies, strict analyzer and tests
make check           # all three groups above

# Run locally (DEV_MODE shows OTP codes on screen; no SMS/email needed)
make run             # needs DATABASE_URL pointing at a development PostGIS database

# Docker (API + PostGIS), then open http://localhost:8080
cp .env.example .env && docker compose up -d --build

# Prepare a test APK project; keep the committed dependency lockfile unchanged.
cd mobile && bash tool/prepare_android.sh && flutter pub get --enforce-lockfile
flutter analyze --fatal-infos --fatal-warnings && flutter test --concurrency=1
```

The complete local/CI and production-candidate checklist is in [`docs/RELEASE_CHECKS.md`](docs/RELEASE_CHECKS.md).
Real browser regressions use `tools/e2e_payment_order.py`, `tools/e2e_reliability.py` and
`tools/e2e_nearby.py` against a disposable DEV_MODE server on `http://127.0.0.1:8089`; CI runs all three.

To install PostGIS on a fresh Ubuntu VM: `sudo apt-get install -y postgresql postgresql-16-postgis-3`
(the version number may differ), then `sudo -u postgres createdb neighbor_test` and run
`CREATE EXTENSION postgis` in it.

## Rules (do not break these)

1. **Secrets never go into code, chat, or Git.** That covers `DATABASE_URL`, `OTP_PEPPER`, Razorpay key
   secret and webhook secret, email/SMS API keys, and GitHub tokens. Backend secrets live in Render →
   Environment; private Android signing material belongs in GitHub Actions secrets or a local secret store.
   Never ask Karan to paste them to you. Public values are fine to use: the Google OAuth client ID, the
   Razorpay **key ID**, and the test keystore password (test only).
2. **The repo stays private.** Don't add analytics, trackers or third-party scripts. The website's CSP lives in
   `server/internal/app/app.go`; a new outside domain must be added there on purpose.
3. **Web and Android must stay in sync.** A user-visible feature or rule change goes into `web/index.html`
   **and** `mobile/lib/...` (and the Go server if needed). Same wording, same rules. Food v1 is the one
   exception, on purpose (`docs/designs/food-delivery-v1.md` §9): customers, restaurants and riders use the
   Android apps and staff use the web admin panel, so a food rule lives in Go and in the app that shows it.
4. **The server decides.** Every permission, price, fee and state change is checked in Go, inside a
   transaction with row locks where money or a deal's state is involved. Client checks only make screens
   friendlier.
5. **Migrations only go forward.** Add `server/internal/db/migrations/00NN_<name>.sql` (next number; the
   latest is `0041_restaurant_best_for.sql`). Never edit an old migration because production has already run it. Use
   `IF NOT EXISTS` and avoid long table locks.
6. **Tests must pass** (`make test-server`, with a real disposable PostGIS database; skipped tests fail). Add a test for every new endpoint or rule. Integration tests live
   in `server/internal/app/*_test.go` and use the helpers in `app_test.go`: `setup(t)` (a test server plus
   clients), `c.login`, `c.pin(step)`, `c.must`/`c.do`, `testPin` (`4826`), `memMail`, and fake
   Google/Razorpay servers in `google_test.go`/`razorpay_test.go`.
   Use TDD for behavior changes: first reproduce the defect or desired rule with a failing test, then implement it.
   Cover isolated logic with unit tests and API/database behavior with integration tests. After implementation,
   independently try permission bypasses, invalid state changes and failure/race paths; report findings explicitly.
7. **Errors users see are friendly.** Go handlers return `errf(status, code, message)`, `badRequest(msg)` or
   `conflict(msg)`. The message is shown to the user as-is.
8. **Rate-limit anything expensive or abusable** with `a.rl.allow(key, burst, perMin)`. Audit admin actions
   with `a.auditTx` in the same transaction as the change so audit failure rolls the change back.
   Notify watchers after a change with `a.changed(...)`, which sends a realtime update.
9. **Notifications:** queue new deal events with `a.enqueuePushTx(ctx, tx, users, pushNote{...})` inside
   the same transaction as the business change and handle its error. Chat messages are covered by the
   `messages_push` trigger. Device/session snapshots and retry acknowledgements are durable; delivery
   is at least once within retry/age limits, not exactly once or guaranteed phone receipt. Keep texts
   short and friendly; they show on lock screens.
10. **Payments:** amounts always come from the server. A Razorpay payment counts only after an HMAC signature
   check plus a re-fetch from Razorpay (see `razorpay.go`). Keep `finishOnline` idempotent.
11. **Plain English UI text**, short and friendly. Use Indian rupees (₹), with `inr()` on web and mobile.

## Database principles

The database is Neon (PostgreSQL + PostGIS) with our own login. Do not add Supabase, a connection pooler
(realtime needs LISTEN/NOTIFY) or third-party analytics.

1. **Every schema change is a new migration** (rule 5). Never change the database by hand.
2. **Money history is append-only.** `payment_ledger` is never updated or deleted (a trigger refuses it);
   a correction is a new row. Triggers on `payments` and `users` dues write it automatically.
3. **Every deal status change has an event.** A trigger on `posts` writes a `deal_events` row in the same
   transaction. Start deal/money transactions with `a.begin(ctx, source)` so each row records who did it.
4. **Prices keep their breakdown**, never only a total: amount, app fee, commission and transfer are stored
   separately and come from the server.
5. **Soft delete for user-facing data**: hide, close or archive instead of deleting. Hard delete only for
   devices, sessions, codes and other technical rows (and the documented 90-day purge of expired requests).
6. **Device info is never an input to pricing.** It is only for notifications, debugging and fraud checks.

## How changes reach production

- `main` on GitHub → **Render** builds `server/Dockerfile` (the API + the `web/` folder) and deploys. Migrations
  run at startup. The database is on **Neon** (Postgres + PostGIS).
- Every PR/push runs **Quality checks**, including the reusable Android workflow. Ordinary APK artifacts
  are `neighbordoor-android-TEST-ONLY-<run>` and use the public bundled test key. Main pushes additionally run
  **Publish Android update**: quality gate, private-signed Android 9+ build, verification and publication.
  Configure private-key/lineage secrets and pinned certificate first; see `docs/RELEASE_CHECKS.md`.
- Make **Quality gate** required in the GitHub branch rule before customer rollout. The workflow files do
  not themselves change branch protection, and no remote settings were changed by the local fixes.
- Sideload updates use the private GitHub release proxy and automatic **Publish Android update** workflow;
  read `docs/APP_UPDATES.md`. Never put the GitHub token in an APK. Existing TEST-ONLY installs need one
  manual Android 9+ installation of the private-signed lineage APK without uninstalling. Keep the private
  key and lineage stable for subsequent Update Now installations. Publication can also be retried manually.
- Work on a branch, open a PR, and tell Karan in simple steps how to merge it (GitHub → Pull requests → the PR →
  **Merge pull request** → **Confirm merge**). After the merge, Render deploys by itself in about 3–5 minutes.
- Pushes that change `.github/workflows/*` need GitHub's `workflow` permission. If a push is refused for
  that, tell Karan; don't work around it.
- Update the visible `mobile/pubspec.yaml` version when appropriate. Automatic releases override the Android
  version code with `1000 + GITHUB_RUN_NUMBER`, stable across retries. Do not distribute manual builds with
  version codes ahead of that sequence; package/signing identity must remain unchanged.

## Before you say "done"

- `make test-server` is green with zero skipped tests, and `make test-web` passes. For web changes, open the page (Playwright is fine) and click through the
  changed flow on a phone-width screen (360 px) and in dark mode.
- For Flutter, `flutter pub get --enforce-lockfile`, the fatal-info/warning analyzer and all tests pass.
  The review checklist at the end of `mobile/AGENTS.md` is satisfied (layout overflow, `mounted` after `await`, unique FAB hero tags, and so on).
- Update `docs/HANDOFF.md`: the version history and status tables, plus anything that changed in setup, env
  vars or API. Update `docs/api.md` for API changes and `.env.example` for new env vars.
- Tell Karan in Hinglish what changed, what he has to do (if anything, like a new Render env var), and how to
  test it on the phone or website.
