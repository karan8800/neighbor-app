---
name: add-migration
description: How to change the NeighborDoor database schema safely (forward-only Neon migrations, append-only history tables, triggers, tests on existing data). Use for any new table, column, index, trigger or data fix.
---

# Adding a database migration

Production (Neon) already ran every existing migration. A mistake here can stop the live server from starting.

1. **New file only:** `server/internal/db/migrations/00NN_<name>.sql` with the next number (see `CLAUDE.md`
   rule 5 for the latest). Never edit an old file. The whole file runs in one transaction at server start.
2. **Re-runnable and gentle:** `CREATE TABLE/INDEX IF NOT EXISTS`, `ADD COLUMN IF NOT EXISTS`,
   `CREATE OR REPLACE FUNCTION`, `DROP TRIGGER IF EXISTS` before `CREATE TRIGGER`. Avoid long locks on big tables
   (no table rewrites; add columns with constant defaults; backfill in bounded statements).
3. **Follow the database principles** in `CLAUDE.md`:
   - money history goes to `payment_ledger`, deal status history to `deal_events` (both append-only, written by
     triggers from migration 0017 — never UPDATE/DELETE them; correct with a new row);
   - keep price breakdowns (amount, fee, commission, transfer), integer rupees, `TIMESTAMPTZ`;
   - geography(POINT, 4326) + GiST + `ST_DWithin` for distance;
   - soft delete (hide/close/archive) for user-facing data;
   - index every column used in a hot `WHERE`; partial indexes for hot states.
4. **Who did it:** new deal/money code paths start transactions with `a.begin(ctx, source)` so triggers record
   the actor (`""` user, `"admin"`, `"razorpay"`, `"sweep"`).
5. **Test it on existing data,** not only on an empty database: create data through the API, roll the migration
   back in the test (drop its objects and `DELETE FROM schema_migrations WHERE version = '00NN_<name>'`),
   run `db.Migrate` again and assert the result. See `TestLedgerMigrationOpensExistingDataAndSweepIsTagged` in
   `server/internal/app/ledger_test.go`.
6. **Docs:** add the migration to the data model table in `docs/HANDOFF.md` §5 and update the latest number in
   `CLAUDE.md` rule 5.
7. Before release: Karan should check that Neon has a recent backup/restore point.
