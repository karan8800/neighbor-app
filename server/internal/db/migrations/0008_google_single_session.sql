-- Sign in with Google (an account can have a phone, a Google login, or both), and one device at a
-- time: a new login ends the older sessions, which are kept briefly so that device can be told why.

ALTER TABLE users ALTER COLUMN phone DROP NOT NULL;
ALTER TABLE users ADD COLUMN IF NOT EXISTS email TEXT;
ALTER TABLE users ADD COLUMN IF NOT EXISTS google_sub TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS users_email_uq ON users (lower(email)) WHERE email IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS users_google_uq ON users (google_sub) WHERE google_sub IS NOT NULL;
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_has_login;
ALTER TABLE users ADD CONSTRAINT users_has_login CHECK (phone IS NOT NULL OR google_sub IS NOT NULL);

ALTER TABLE sessions ADD COLUMN IF NOT EXISTS revoked_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS sessions_live_idx ON sessions (user_id) WHERE revoked_at IS NULL;
