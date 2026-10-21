-- Every login has two steps: first Google or a phone code, then the account PIN.
-- login_tickets hold the half-finished login between the two steps (10 minutes at most).
ALTER TABLE users ADD COLUMN IF NOT EXISTS pin_fails INT NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN IF NOT EXISTS pin_locked_until TIMESTAMPTZ;

CREATE TABLE IF NOT EXISTS login_tickets (
  token_hash      TEXT PRIMARY KEY,
  user_id         BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  method          TEXT NOT NULL,                 -- otp | google
  new_user        BOOLEAN NOT NULL DEFAULT false,
  expires_at      TIMESTAMPTZ NOT NULL,
  pin_tries       INT NOT NULL DEFAULT 0,
  reset_ok        BOOLEAN NOT NULL DEFAULT false, -- email code checked: may set a new PIN
  code_hash       TEXT NOT NULL DEFAULT '',
  code_expires_at TIMESTAMPTZ,
  code_sent_at    TIMESTAMPTZ,
  code_sends      INT NOT NULL DEFAULT 0,
  code_tries      INT NOT NULL DEFAULT 0,
  created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS login_tickets_exp_idx ON login_tickets (expires_at);
CREATE INDEX IF NOT EXISTS login_tickets_user_idx ON login_tickets (user_id);
