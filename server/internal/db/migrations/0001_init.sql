-- Neighbor: initial schema
CREATE EXTENSION IF NOT EXISTS postgis;

CREATE TABLE users (
  id              BIGSERIAL PRIMARY KEY,
  public_id       TEXT UNIQUE NOT NULL,
  phone           TEXT UNIQUE NOT NULL,                -- E.164, e.g. +919876543210
  name            TEXT NOT NULL DEFAULT '',
  area            TEXT NOT NULL DEFAULT '',
  loc             GEOGRAPHY(POINT, 4326),              -- coarse home area
  upi             TEXT NOT NULL DEFAULT '',
  role            TEXT NOT NULL DEFAULT 'user' CHECK (role IN ('user', 'admin')),
  paused          BOOLEAN NOT NULL DEFAULT FALSE,
  dues_claimed    INTEGER NOT NULL DEFAULT 0 CHECK (dues_claimed >= 0),
  dues_verified   INTEGER NOT NULL DEFAULT 0 CHECK (dues_verified >= 0),
  pin_hash        TEXT NOT NULL DEFAULT '',            -- admin PIN (PBKDF2), empty = no PIN
  recovery_hash   TEXT NOT NULL DEFAULT '',
  created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX users_loc_gix ON users USING GIST (loc);

CREATE TABLE otp_codes (
  phone         TEXT PRIMARY KEY,
  code_hash     TEXT NOT NULL,
  expires_at    TIMESTAMPTZ NOT NULL,
  attempts      INTEGER NOT NULL DEFAULT 0,
  sent_count    INTEGER NOT NULL DEFAULT 1,
  window_start  TIMESTAMPTZ NOT NULL DEFAULT now(),
  last_sent_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE sessions (
  token_hash            TEXT PRIMARY KEY,
  user_id               BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
  expires_at            TIMESTAMPTZ NOT NULL,
  admin_unlocked_until  TIMESTAMPTZ
);
CREATE INDEX sessions_user_idx ON sessions (user_id);

CREATE TABLE posts (
  id            BIGSERIAL PRIMARY KEY,
  public_id     TEXT UNIQUE NOT NULL,
  user_id       BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  kind          TEXT NOT NULL CHECK (kind IN ('bike', 'food', 'rent', 'sell')),
  status        TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'accepted', 'done', 'closed')),
  loc           GEOGRAPHY(POINT, 4326) NOT NULL,
  area          TEXT NOT NULL DEFAULT '',
  title         TEXT NOT NULL DEFAULT '',
  details       TEXT NOT NULL DEFAULT '',
  price         INTEGER NOT NULL CHECK (price BETWEEN 0 AND 100000),
  extra         JSONB NOT NULL DEFAULT '{}'::jsonb,  -- per-kind fields (destination, plates, duration, condition)
  helper_id     BIGINT REFERENCES users(id),
  deal_at       TIMESTAMPTZ,
  drop_info     JSONB,                               -- food delivery details: only owner (and helper once accepted) ever see it
  rating        SMALLINT CHECK (rating BETWEEN 1 AND 5),
  hidden        BOOLEAN NOT NULL DEFAULT FALSE,
  admin_edited  BOOLEAN NOT NULL DEFAULT FALSE,
  expires_at    TIMESTAMPTZ NOT NULL,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX posts_loc_gix ON posts USING GIST (loc);
CREATE INDEX posts_open_idx ON posts (expires_at) WHERE status = 'open' AND NOT hidden;
CREATE INDEX posts_user_idx ON posts (user_id, created_at DESC);
CREATE INDEX posts_helper_idx ON posts (helper_id) WHERE helper_id IS NOT NULL;

CREATE TABLE offers (
  post_id     BIGINT NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
  user_id     BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  price       INTEGER NOT NULL CHECK (price BETWEEN 0 AND 100000),
  eta_min     INTEGER NOT NULL DEFAULT 0 CHECK (eta_min BETWEEN 0 AND 600),
  note        TEXT NOT NULL DEFAULT '',
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (post_id, user_id)
);
CREATE INDEX offers_user_idx ON offers (user_id);

CREATE TABLE track_updates (
  id          BIGSERIAL PRIMARY KEY,
  post_id     BIGINT NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
  stage       TEXT NOT NULL CHECK (stage IN ('accepted','shopping','cooking','packing','ready','onway','delivered')),
  note        TEXT NOT NULL DEFAULT '',
  eta_min     INTEGER NOT NULL DEFAULT 0 CHECK (eta_min BETWEEN 0 AND 600),
  photo       TEXT NOT NULL DEFAULT '',
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX track_post_idx ON track_updates (post_id, created_at);

-- One payment per deal. Fee is computed by the server at confirmation; users never send it.
CREATE TABLE payments (
  post_id       BIGINT PRIMARY KEY REFERENCES posts(id) ON DELETE CASCADE,
  payer_id      BIGINT NOT NULL REFERENCES users(id),
  payee_id      BIGINT NOT NULL REFERENCES users(id),
  method        TEXT NOT NULL CHECK (method IN ('cash', 'upi')),
  state         TEXT NOT NULL CHECK (state IN ('paid', 'confirmed', 'notreceived')),
  amount        INTEGER NOT NULL CHECK (amount BETWEEN 0 AND 100000),
  ref           TEXT NOT NULL DEFAULT '',
  fee           INTEGER NOT NULL DEFAULT 0 CHECK (fee >= 0),
  paid_at       TIMESTAMPTZ,
  confirmed_at  TIMESTAMPTZ,
  updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX payments_payee_idx ON payments (payee_id) WHERE state = 'confirmed';

-- Chat: one thread per (post, helper). Sender is always the logged-in user.
CREATE TABLE messages (
  id          BIGSERIAL PRIMARY KEY,
  post_id     BIGINT NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
  helper_id   BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  sender_id   BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  body        TEXT NOT NULL CHECK (char_length(body) BETWEEN 1 AND 500),
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX messages_thread_idx ON messages (post_id, helper_id, id);
CREATE INDEX messages_helper_idx ON messages (helper_id, created_at DESC);

CREATE TABLE uploads (
  id          TEXT PRIMARY KEY,
  user_id     BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  mime        TEXT NOT NULL,
  size_bytes  INTEGER NOT NULL,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE app_config (
  id          INTEGER PRIMARY KEY DEFAULT 1 CHECK (id = 1),
  admin_name  TEXT NOT NULL DEFAULT 'Karan',
  notice      TEXT NOT NULL DEFAULT '',
  fee_pct     NUMERIC(4,1) NOT NULL DEFAULT 5 CHECK (fee_pct BETWEEN 0 AND 20),
  admin_upi   TEXT NOT NULL DEFAULT '',
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO app_config DEFAULT VALUES;

CREATE TABLE audit_log (
  id          BIGSERIAL PRIMARY KEY,
  actor_id    BIGINT REFERENCES users(id) ON DELETE SET NULL,
  action      TEXT NOT NULL,
  target      TEXT NOT NULL DEFAULT '',
  detail      JSONB NOT NULL DEFAULT '{}'::jsonb,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
