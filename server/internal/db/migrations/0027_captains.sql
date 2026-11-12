-- Captains: NeighborDoor's own delivery partners (PR 1 of docs/designs/delivery-captains.md).
--
-- Design notes
--   * A captain is a user with an approved application. Applying is self-service; approval is an
--     admin action (audited). Approved captains get a human number shown as CPT-1001.
--   * The captain's current location is kept only while online (for job offers near a shop); it is
--     never shown to other users and never used for pricing.
--   * captain_events is append-only history (applied, approved, online, offline, suspended, strike…)
--     so every status change keeps who did it and why.
--   * Delivery jobs, settlements and surge come in the next migration; nothing here changes then.

CREATE SEQUENCE IF NOT EXISTS captain_no START 1001;

CREATE TABLE IF NOT EXISTS captains (
  user_id      BIGINT PRIMARY KEY REFERENCES users(id),
  number       BIGINT UNIQUE,                                   -- CPT-1001, given on approval
  status       TEXT NOT NULL DEFAULT 'pending'
               CHECK (status IN ('pending', 'approved', 'suspended')),
  vehicle      TEXT NOT NULL CHECK (vehicle IN ('bike', 'scooter', 'cycle', 'walk')),
  note         TEXT NOT NULL DEFAULT '' CHECK (char_length(note) <= 200),  -- "evenings only", area…
  online       BOOLEAN NOT NULL DEFAULT false,
  loc          GEOGRAPHY(POINT, 4326),                          -- last ping while online
  loc_at       TIMESTAMPTZ,
  strikes      INTEGER NOT NULL DEFAULT 0 CHECK (strikes >= 0), -- dropped jobs; 3 in 30 days = suspended
  applied_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
  approved_at  TIMESTAMPTZ,
  approved_by  BIGINT REFERENCES users(id),
  updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS captains_online_loc_idx ON captains USING GIST (loc) WHERE online AND status = 'approved';
CREATE INDEX IF NOT EXISTS captains_status_idx ON captains (status, applied_at);

CREATE TABLE IF NOT EXISTS captain_events (
  id          BIGSERIAL PRIMARY KEY,
  captain_id  BIGINT NOT NULL REFERENCES users(id),
  kind        TEXT NOT NULL,                 -- applied | approved | suspended | reinstated | online | offline | strike
  note        TEXT NOT NULL DEFAULT '',
  actor_id    BIGINT REFERENCES users(id),   -- who did it (the captain, an admin, or the sweep = NULL)
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS captain_events_captain_idx ON captain_events (captain_id, id);
DROP TRIGGER IF EXISTS captain_events_append_only ON captain_events;
CREATE TRIGGER captain_events_append_only BEFORE UPDATE OR DELETE ON captain_events FOR EACH ROW EXECUTE FUNCTION append_only();
DROP TRIGGER IF EXISTS captain_events_no_truncate ON captain_events;
CREATE TRIGGER captain_events_no_truncate BEFORE TRUNCATE ON captain_events FOR EACH STATEMENT EXECUTE FUNCTION append_only();
