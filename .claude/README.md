# .claude — project record for every Claude session

Read this after `CLAUDE.md`. It records **decisions the code can't show**, the roadmap, and how Claude is set up
for this repo. Keep it short and current: when a decision changes, edit the line and add the date.

## What lives here

| Path | Purpose |
|---|---|
| `settings.json` | Shared project settings. Blocks reading/editing `.env`, Firebase service-account keys and Android keystores (CLAUDE.md rule 1). Allows a few read-only commands. |
| `settings.local.json` | Personal settings on one PC only (git-ignored). |
| `skills/neighbordoor-change/` | Required workflow for any change: branch → failing test → fix → full checks → docs → PR → Hinglish report. |
| `skills/run-server-tests/` | Running the Go suite on Karan's Windows PC (Docker PostGIS, Linux `-race`, pitfalls). |
| `skills/add-migration/` | Safe forward-only schema changes, history tables, testing on existing data. |
| `../docs/architecture.html` | One web page with the architecture, request/deal/payment flows and the class/data diagram. Also published as a private Claude artifact: <https://claude.ai/artifact/2Ynf8iEYLQdGKaFJtXwhYu> (republish after edits). |

## Decisions (newest first)

- **2026-12-19 — Food v1 (Karan approved the design; `docs/designs/food-delivery-v1.md`).** NeighborDoor becomes a
  food delivery app; the other sections are switched off with the new service switches, never deleted. v1 is
  restaurants only (home kitchens later), launch area Noida Sector 62. Money: customer pays a ₹11 platform fee
  + 18% GST; restaurant commission at most 17% (per restaurant, optional per dish); rider fee ₹30 up to 3 km
  then ₹8 per started km, no delivery past 5 km; tips go to the rider; a reel creator's share (4 of 17) comes
  out of NeighborDoor's commission. No cash on delivery, no coupons or offers; Refer & Earn stays. Exactly one
  Owner (Karan). Three Android apps from one Flutter codebase (customer, partner, rider) plus the web admin
  panel. Roadmap: `docs/superpowers/plans/2026-12-19-food-v1-roadmap.md` (plans 0–9). Built so far: plan 1,
  foundation (0029: switches, settings, restaurants, menu, browse, quote; `feat/food-foundation`).
  Working style from the same day: build without check-in questions, stop only for a main decision; never
  merge to `main` or touch production settings without Karan.
- **2026-11-12 — Phase 2 answers (Karan chose all four recommended options).** (1) NeighborDoor staff form the
  stores ("SP1") by hand; each customer is served by their nearest active store and sees only its stock. (2) The
  master catalogue sets one fixed customer price per product, plus the shop's share (NeighborDoor keeps the rest).
  (3) NeighborDoor keeps the accounts: the shop's share goes to the ledger and is settled daily/weekly.
  (4) Captains (riders, `feat/captains`) are finished before multi-shop store orders go live. Built so far: shop
  codes (0024), stores (0025), catalogue (0026), captains part 1 (0027) and store orders (0028: store home,
  one bag per shop with pickup codes, captain jobs, the NeighborDoor ledger; `feat/phase2`, app 1.16.0). Next:
  online payment for store orders, surge (Captains PR 3), automatic payouts.
- **2026-11-12 — Shop codes, no QR (Karan's design).** Every shop picks its type when it opens and gets a
  unique number that never changes: the NeighborDoor code (`C-1001`, `G-1002`), written on a board outside
  the shop. Karan named G, H, C, AP, F, V; the rest follow the biggest quick-commerce categories (list in
  `server/internal/app/shop_types.go`, same order on web and Android). QR codes were rejected. Phase 2 (not built):
  nearby shops (≈200 m–1 km) grouped into a virtual dark store ("Store P1"/"SP1"); customers browse the cluster's
  products, one rider collects from each shop in bags labelled by shop code. Shops only list the shop; NeighborDoor
  lists the products from a master catalogue. Open questions before Phase 2: who forms clusters (admin or
  automatic), radius, shops outside clusters, multi-shop orders and cash split, and riders (`feat/captains`).
- **2026-11-04 — Ola Maps first.** Karan's debit card failed Google Cloud billing (RBI e-mandate), so search and
  addresses try **Ola Maps** first (`OLA_MAPS_KEY`, prepaid, generous free allowance, Indian data), then Google if
  its key is ever set, then OpenStreetMap. Map tiles are still OpenStreetMap.

- **2026-11-04 — Google Maps (Karan asked for it).** Step 1 done: place search + addresses via Google Places
  API (New) + Geocoding, called only by the server (`GOOGLE_MAPS_KEY` in Render), suggestions first and one
  Place Details call per pick (free autocomplete sessions), daily budget, OpenStreetMap fallback. Next steps:
  Google map tiles on Android (Maps SDK, unlimited free in India; needs an Android-restricted key in the
  build) and on the website (Dynamic Maps, 70,000 free loads; needs CSP changes and a browser key).

- **2026-11-02 — Support roadmap (from Karan's Zomato/Flipkart-style brief).** Phase A (live desk, view audit
  with IP, priority, escalate to senior = Operations/Owner) → B (order picker + order card, rule-based quick-help
  buttons, photo/PDF, typing/seen, CSAT) → C (canned replies, auto-assign, SLA) → D (refunds) → E (paid/later:
  Exotel masked calls, CRM on its own subdomain). **Refunds:** an agent may refund up to ₹200; above that needs a
  senior/admin approval. Money moves cash/UPI between users today (no Razorpay Route payouts live), so refunds
  must be provider-agnostic: manual UPI now, a gateway refund later as just another method. Rejected from the
  brief: Supabase/Socket.io/Firebase, JWT, auto-refund bot, separate codebases.

- **2026-11-02 — CRM phase 1 built (Karan asked to start it now).** The desk is the `/crm` page on the same site;
  agents use their normal NeighborDoor login + admin PIN and get the **Support** role from the owner (no separate
  passwords). The customer phone is visible to agents **only while the customer has asked for a call**, and each
  view is audited. Phase 1 = tickets, support chat, call requests, internal notes, customer timeline. Phase 2 =
  refund requests (agent requests, Owner/Finance approve).

- **2026-11-01 — Database stays Neon + our own login.** Supabase, Supabase Auth/JWT, sqlc rewrite, connection
  pooler (breaks LISTEN/NOTIFY realtime) and PostHog/Mixpanel were considered and rejected. A pasted generic
  "marketplace" schema (`server/migrations/001_init.sql`) was deleted. Good ideas from it are adopted gradually
  as migrations (see the database principles in `CLAUDE.md`).
- **2026-11-01 — History is append-only.** Migration 0017 added `deal_events` and `payment_ledger`, written by
  triggers. Base for growth numbers and the CRM.
- **2026-11-01 — Roadmap order:** 1) make the database best-practice, 2) the owner's feature changes,
  3) only then the CRM. Don't start CRM work early.
- **2026-11-01 — CRM (customer-care tool) plan:**
  - A separate browser tool for support agents (Karan's friends). The admin panel stays Owner/admin only;
    Karan can open both. Build on the existing admin roles (Owner, Operations, Support, Finance).
  - Agent accounts are created only by an admin; login with a second factor (Google login is the free option;
    SMS OTP needs a paid DLT provider).
  - Customer app: Help → Start chat only, **no in-app calling**. A customer can ask for a call back; the agent
    calls from the CRM using the company care number.
  - Tickets with issue/reference IDs. Agents may *request* refunds; only Owner/Finance approve. Everything audited.
- **2026-11-01 — Claude plugins:** `caveman` (auto-activates terse English every session, conflicts with the
  "simple Hinglish" rule; its CLI sends usage stats) and `claude-mem` (by default sends session content to a
  hosted service; auto-installs Bun/uv) were **not** enabled for the project pending Karan's decision.
  Project memory is this file + `CLAUDE.md` + skills, which every session loads.

## Backlog status

`docs/spec/07-known-issues.md` is the backlog. Fixed so far: A1, A2 (already fixed earlier), A3 (PR #4), A6
(branch `fix/security-support-search`), A7 and B12 (confirmed 2026-11-12). Suggested next: B1 (reopen deletes a
"paid" payment), A12 (hidden listing photos stay public), order stock restore clamping, then A4/A5 before Razorpay
Route goes live.

## Owner-side checks still open

- Neon backup / point-in-time-restore retention: confirm in the Neon console and try one restore to a branch.
- GitHub → Settings → Branches: make **Quality gate** a required check on `main`, so a red build can't merge.
- Pending items in `docs/HANDOFF.md` §12 (SMS provider, Forgot-PIN email domain, Razorpay Route test, Play Store).
