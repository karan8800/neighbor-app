-- Segmented rides: riders publish the trips they're making anyway; people who need a ride save
-- where and when they want to go. Each matched part of a journey is a normal bike post (a "leg")
-- that the other person accepts.

CREATE TABLE IF NOT EXISTS trips (
  id            BIGSERIAL PRIMARY KEY,
  public_id     TEXT UNIQUE NOT NULL,
  user_id       BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  vehicle       TEXT NOT NULL DEFAULT 'bike' CHECK (vehicle IN ('bike', 'car')),
  seats         SMALLINT NOT NULL DEFAULT 1 CHECK (seats BETWEEN 1 AND 4),
  from_lat      DOUBLE PRECISION NOT NULL,
  from_lng      DOUBLE PRECISION NOT NULL,
  from_name     TEXT NOT NULL DEFAULT '',
  to_lat        DOUBLE PRECISION NOT NULL,
  to_lng        DOUBLE PRECISION NOT NULL,
  to_name       TEXT NOT NULL DEFAULT '',
  depart_at     TIMESTAMPTZ NOT NULL,
  max_detour_km REAL NOT NULL DEFAULT 3 CHECK (max_detour_km BETWEEN 0.5 AND 10),
  note          TEXT NOT NULL DEFAULT '',
  status        TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'closed')),
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS trips_open_idx ON trips (depart_at) WHERE status = 'open';
CREATE INDEX IF NOT EXISTS trips_user_idx ON trips (user_id, depart_at DESC);

CREATE TABLE IF NOT EXISTS ride_wants (
  id          BIGSERIAL PRIMARY KEY,
  public_id   TEXT UNIQUE NOT NULL,
  user_id     BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  from_lat    DOUBLE PRECISION NOT NULL,
  from_lng    DOUBLE PRECISION NOT NULL,
  from_name   TEXT NOT NULL DEFAULT '',
  to_lat      DOUBLE PRECISION NOT NULL,
  to_lng      DOUBLE PRECISION NOT NULL,
  to_name     TEXT NOT NULL DEFAULT '',
  at          TIMESTAMPTZ NOT NULL,
  flex_min    SMALLINT NOT NULL DEFAULT 30 CHECK (flex_min BETWEEN 0 AND 240),
  status      TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'closed')),
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS ride_wants_open_idx ON ride_wants (at) WHERE status = 'open';
CREATE UNIQUE INDEX IF NOT EXISTS ride_wants_one_open ON ride_wants (user_id) WHERE status = 'open';

-- legs waiting for someone to say yes, and legs per trip (seats)
CREATE INDEX IF NOT EXISTS posts_invite_idx ON posts ((extra->>'invite')) WHERE status = 'open' AND extra ? 'invite';
CREATE INDEX IF NOT EXISTS posts_trip_idx ON posts ((extra->'seg'->>'trip')) WHERE extra ? 'seg';
