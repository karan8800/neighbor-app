-- NeighborDoor Food v1, dispatch: riders, offers, hand-over codes, seal photo and tracking
-- (docs/designs/food-delivery-v1.md §6 "Delivery", §8.2–§8.4, plan 3).
--
-- Design notes
--   * Riders are the existing `captains` rows (one row per rider, current location in captains.loc). Three
--     nullable columns are added; nothing about store-order jobs changes.
--   * New columns use a constant default or are nullable, so no table is rewritten and locks are brief.
--   * delivery_tasks is one row per food order. The order row is always locked before its task row.
--   * delivery_offers is one rider being asked about one task. Two partial unique indexes make "one open offer
--     per task" and "one open offer per rider" impossible to break, however many servers run the dispatcher.
--   * The two hand-over codes are kept as text because each app must show its code for the whole order
--     (as store_orders.delivery_otp does). Each is returned only to the one party that should see it, and wrong
--     tries are counted and locked on the task row.
--   * rider_track holds sampled points only while a task is active; rows older than 90 days are purged.

ALTER TABLE food_settings
  ADD COLUMN IF NOT EXISTS offer_seconds        INTEGER NOT NULL DEFAULT 30   CHECK (offer_seconds BETWEEN 10 AND 120),
  ADD COLUMN IF NOT EXISTS rider_alert_minutes  INTEGER NOT NULL DEFAULT 10   CHECK (rider_alert_minutes BETWEEN 2 AND 60),
  ADD COLUMN IF NOT EXISTS wait_bonus_after_min INTEGER NOT NULL DEFAULT 10   CHECK (wait_bonus_after_min BETWEEN 1 AND 60),
  ADD COLUMN IF NOT EXISTS wait_bonus_paise     BIGINT  NOT NULL DEFAULT 1000 CHECK (wait_bonus_paise BETWEEN 0 AND 10000),
  ADD COLUMN IF NOT EXISTS rider_cancel_paise   BIGINT  NOT NULL DEFAULT 2000 CHECK (rider_cancel_paise BETWEEN 0 AND 10000),
  ADD COLUMN IF NOT EXISTS not_found_minutes    INTEGER NOT NULL DEFAULT 10   CHECK (not_found_minutes BETWEEN 2 AND 30),
  ADD COLUMN IF NOT EXISTS ride_speed_kmph      INTEGER NOT NULL DEFAULT 20   CHECK (ride_speed_kmph BETWEEN 5 AND 60);

-- the number a rider calls when the kitchen cannot be found
ALTER TABLE restaurants
  ADD COLUMN IF NOT EXISTS phone TEXT NOT NULL DEFAULT '' CHECK (char_length(phone) <= 16);

ALTER TABLE captains
  ADD COLUMN IF NOT EXISTS battery_pct         SMALLINT CHECK (battery_pct BETWEEN 0 AND 100),
  ADD COLUMN IF NOT EXISTS break_until         TIMESTAMPTZ,        -- on a break: no offers until then
  ADD COLUMN IF NOT EXISTS offers_paused_until TIMESTAMPTZ;        -- too many drops today: no offers until then

ALTER TABLE food_orders
  ADD COLUMN IF NOT EXISTS promised_at TIMESTAMPTZ,                -- when the customer was told to expect it
  ADD COLUMN IF NOT EXISTS ready_by    TIMESTAMPTZ,                -- when the kitchen said the food would be packed
  ADD COLUMN IF NOT EXISTS picked_at   TIMESTAMPTZ,
  ADD COLUMN IF NOT EXISTS arrived_at  TIMESTAMPTZ;

-- ---------- one delivery per order ----------
CREATE TABLE IF NOT EXISTS delivery_tasks (
  id                    BIGSERIAL PRIMARY KEY,
  public_id             TEXT UNIQUE NOT NULL,
  order_id              BIGINT UNIQUE NOT NULL REFERENCES food_orders(id),
  status                TEXT NOT NULL DEFAULT 'searching' CHECK (status IN (
                          'searching', 'assigned', 'at_restaurant', 'picked_up', 'at_door',
                          'delivered', 'not_found', 'refused', 'cancelled', 'failed')),
  rider_id              BIGINT REFERENCES users(id),
  fee_paise             BIGINT  NOT NULL CHECK (fee_paise >= 0),          -- the customer's delivery fee = the rider's pay
  tip_paise             BIGINT  NOT NULL DEFAULT 0 CHECK (tip_paise >= 0),
  wait_bonus_paise      BIGINT  NOT NULL DEFAULT 0 CHECK (wait_bonus_paise >= 0),
  distance_m            INTEGER NOT NULL CHECK (distance_m >= 0),         -- restaurant → customer, by road
  pickup_otp            TEXT NOT NULL CHECK (pickup_otp ~ '^[0-9]{4}$'),   -- the rider tells it, the restaurant enters it
  delivery_otp          TEXT NOT NULL CHECK (delivery_otp ~ '^[0-9]{4}$'), -- the customer tells it, the rider enters it
  pickup_tries          INTEGER NOT NULL DEFAULT 0,
  pickup_locked_until   TIMESTAMPTZ,
  delivery_tries        INTEGER NOT NULL DEFAULT 0,
  delivery_locked_until TIMESTAMPTZ,
  call_tries            INTEGER NOT NULL DEFAULT 0,                       -- times the rider called from the door
  last_call_at          TIMESTAMPTZ,
  offer_round           INTEGER NOT NULL DEFAULT 1,
  next_offer_at         TIMESTAMPTZ NOT NULL DEFAULT now(),               -- when the dispatcher looks at it again
  search_started_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  staff_alerted_at      TIMESTAMPTZ,                                      -- "no rider yet" was raised
  last_track_at         TIMESTAMPTZ,
  assigned_at           TIMESTAMPTZ,
  at_restaurant_at      TIMESTAMPTZ,
  picked_at             TIMESTAMPTZ,
  arrived_at            TIMESTAMPTZ,
  closed_at             TIMESTAMPTZ,
  created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
  CONSTRAINT delivery_tasks_rider_when_active CHECK (
    (status = 'searching' AND rider_id IS NULL)
    OR (status IN ('assigned', 'at_restaurant', 'picked_up', 'at_door', 'delivered', 'not_found', 'refused') AND rider_id IS NOT NULL)
    OR status IN ('cancelled', 'failed'))
);
-- a rider carries one order at a time
CREATE UNIQUE INDEX IF NOT EXISTS delivery_tasks_one_active_idx ON delivery_tasks (rider_id)
  WHERE status IN ('assigned', 'at_restaurant', 'picked_up', 'at_door');
CREATE INDEX IF NOT EXISTS delivery_tasks_searching_idx ON delivery_tasks (next_offer_at) WHERE status = 'searching';
CREATE INDEX IF NOT EXISTS delivery_tasks_rider_idx ON delivery_tasks (rider_id, id DESC);
-- the few deliveries waiting for their rider to reach the kitchen (checked every few seconds for a silent rider)
CREATE INDEX IF NOT EXISTS delivery_tasks_coming_idx ON delivery_tasks (rider_id) WHERE status IN ('assigned', 'at_restaurant');

-- ---------- one rider being asked about one delivery ----------
CREATE TABLE IF NOT EXISTS delivery_offers (
  id           BIGSERIAL PRIMARY KEY,
  public_id    TEXT UNIQUE NOT NULL,
  task_id      BIGINT NOT NULL REFERENCES delivery_tasks(id),
  rider_id     BIGINT NOT NULL REFERENCES users(id),
  round        INTEGER NOT NULL,
  result       TEXT NOT NULL DEFAULT 'open'
               CHECK (result IN ('open', 'accepted', 'declined', 'timeout', 'withdrawn', 'dropped')),
  offered_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
  expires_at   TIMESTAMPTZ NOT NULL,
  answered_at  TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS delivery_offers_open_task_idx ON delivery_offers (task_id) WHERE result = 'open';
CREATE UNIQUE INDEX IF NOT EXISTS delivery_offers_open_rider_idx ON delivery_offers (rider_id) WHERE result = 'open';
CREATE INDEX IF NOT EXISTS delivery_offers_task_idx ON delivery_offers (task_id, rider_id);
CREATE INDEX IF NOT EXISTS delivery_offers_rider_idx ON delivery_offers (rider_id, id DESC);

-- ---------- where the rider was, sampled, only during a delivery ----------
CREATE TABLE IF NOT EXISTS rider_track (
  id        BIGSERIAL PRIMARY KEY,
  task_id   BIGINT NOT NULL REFERENCES delivery_tasks(id),
  rider_id  BIGINT NOT NULL REFERENCES users(id),
  loc       GEOGRAPHY(POINT, 4326) NOT NULL,
  at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS rider_track_task_idx ON rider_track (task_id, id);
CREATE INDEX IF NOT EXISTS rider_track_at_idx ON rider_track (at);

-- ---------- photos that are evidence: the sealed bag, and a problem with it ----------
CREATE TABLE IF NOT EXISTS order_photos (
  id          BIGSERIAL PRIMARY KEY,
  order_id    BIGINT NOT NULL REFERENCES food_orders(id),
  kind        TEXT NOT NULL CHECK (kind IN ('seal', 'seal_problem', 'refused')),
  upload_id   TEXT NOT NULL REFERENCES uploads(id),
  by_id       BIGINT NOT NULL REFERENCES users(id),
  note        TEXT NOT NULL DEFAULT '' CHECK (char_length(note) <= 200),
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS order_photos_order_idx ON order_photos (order_id, id);
-- one photo is evidence for one moment of one order: it can never be attached twice
CREATE UNIQUE INDEX IF NOT EXISTS order_photos_upload_idx ON order_photos (upload_id);
DROP TRIGGER IF EXISTS order_photos_append_only ON order_photos;
CREATE TRIGGER order_photos_append_only BEFORE UPDATE OR DELETE ON order_photos
  FOR EACH ROW EXECUTE FUNCTION append_only();
DROP TRIGGER IF EXISTS order_photos_no_truncate ON order_photos;
CREATE TRIGGER order_photos_no_truncate BEFORE TRUNCATE ON order_photos
  FOR EACH STATEMENT EXECUTE FUNCTION append_only();
