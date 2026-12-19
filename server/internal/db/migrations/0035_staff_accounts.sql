-- Staff accounts, plan 4b part 2 (docs/designs/food-delivery-v1.md §9.5).
--
-- Design notes
--   * Staff keep living in users.role / users.admin_scope: one permission system, not two. This migration only
--     adds a fourth staff role, `support_lead`.
--   * Staff join by invitation only. An invite is for one verified phone number or Google email, carries the role,
--     expires, and its code is stored only as a hash. Invites are kept (accepted, revoked or expired) as history.
--   * A refund above a staff member's own limit becomes an approval request that a second person decides.
--     Requests are kept forever; a decision changes status once and is never edited afterwards. A request nobody
--     decided in time counts as expired from that moment and is marked so when the next one is written.
--   * sessions gains one nullable column: no table rewrite, no long lock.

-- NOT VALID then VALIDATE: the check is added without scanning the table under a heavy lock.
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_admin_scope_check;
ALTER TABLE users ADD CONSTRAINT users_admin_scope_check
  CHECK (admin_scope IN ('operations', 'support', 'support_lead', 'finance')) NOT VALID;
ALTER TABLE users VALIDATE CONSTRAINT users_admin_scope_check;

CREATE TABLE IF NOT EXISTS admin_invites (
  id           BIGSERIAL PRIMARY KEY,
  public_id    TEXT NOT NULL UNIQUE,
  role         TEXT NOT NULL CHECK (role IN ('operations', 'support', 'support_lead', 'finance')),
  phone        TEXT,                               -- exactly one of phone / email names the invited person
  email        TEXT,
  code_hash    TEXT NOT NULL,
  fails        INT NOT NULL DEFAULT 0,             -- wrong codes typed; the invite closes after a few
  invited_by   BIGINT NOT NULL REFERENCES users(id),
  expires_at   TIMESTAMPTZ NOT NULL,
  accepted_at  TIMESTAMPTZ,
  accepted_by  BIGINT REFERENCES users(id),
  revoked_at   TIMESTAMPTZ,
  created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
  CHECK ((phone IS NULL) <> (email IS NULL))
);
-- one open invite per person; an expired one is closed by the server before a new one is written
CREATE UNIQUE INDEX IF NOT EXISTS admin_invites_open_phone_idx ON admin_invites (phone)
  WHERE phone IS NOT NULL AND accepted_at IS NULL AND revoked_at IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS admin_invites_open_email_idx ON admin_invites (lower(email))
  WHERE email IS NOT NULL AND accepted_at IS NULL AND revoked_at IS NULL;

CREATE TABLE IF NOT EXISTS approval_requests (
  id            BIGSERIAL PRIMARY KEY,
  public_id     TEXT NOT NULL UNIQUE,
  kind          TEXT NOT NULL CHECK (kind IN ('food_refund')),
  order_id      BIGINT NOT NULL REFERENCES food_orders(id),
  amount_paise  BIGINT NOT NULL CHECK (amount_paise > 0),
  bearer        TEXT NOT NULL CHECK (bearer IN ('platform', 'restaurant')),
  reason        TEXT NOT NULL,
  requested_by  BIGINT NOT NULL REFERENCES users(id),
  status        TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected', 'cancelled', 'expired')),
  decided_by    BIGINT REFERENCES users(id),
  decided_at    TIMESTAMPTZ,
  decision_note TEXT NOT NULL DEFAULT '',
  expires_at    TIMESTAMPTZ NOT NULL,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  CHECK ((status = 'pending') = (decided_at IS NULL))
);
-- one request waiting per order, and a short list of what is waiting
CREATE UNIQUE INDEX IF NOT EXISTS approval_requests_pending_order_idx ON approval_requests (order_id) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS approval_requests_pending_idx ON approval_requests (created_at) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS approval_requests_requester_idx ON approval_requests (requested_by, id DESC);

-- a code from the authenticator app was typed a moment ago: needed for high-risk actions
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS admin_fresh_until TIMESTAMPTZ;
