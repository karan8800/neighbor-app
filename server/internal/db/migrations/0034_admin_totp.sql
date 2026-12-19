-- Staff two-step login, plan 4b part 1 (docs/designs/food-delivery-v1.md §9.5: "mandatory TOTP with recovery codes").
--
-- Design notes
--   * The authenticator secret is stored encrypted (AES-256-GCM, key derived from the ADMIN_SECRET_KEY setting,
--     bound to the staff member's id), never in plain text. Backup codes are stored only as keyed hashes.
--   * last_step remembers the newest 30-second step that was accepted, so a code can never be used twice.
--   * sessions gains one nullable column: no table rewrite, no long lock.
--   * These are technical credential rows (like sessions and codes), so they are deleted on reset, not archived.

CREATE TABLE IF NOT EXISTS admin_totp (
  user_id       BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  secret_enc    BYTEA NOT NULL,
  confirmed_at  TIMESTAMPTZ,                       -- NULL until the first code from the app was accepted
  last_step     BIGINT NOT NULL DEFAULT 0,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS admin_backup_codes (
  id          BIGSERIAL PRIMARY KEY,
  user_id     BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  code_hash   TEXT NOT NULL,
  used_at     TIMESTAMPTZ,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (user_id, code_hash)
);

-- the PIN was right and the staff member may now set up the authenticator app, nothing else
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS admin_setup_until TIMESTAMPTZ;
