-- NeighborDoor Food v1, foundation (docs/designs/food-delivery-v1.md §5–§7, plan 1).
--
-- Design notes
--   * New tables only. Nothing that exists changes, so the live app behaves exactly as before.
--   * services: one switch per section. Existing sections are seeded ON (production must not change when
--     this runs); `food` is seeded OFF until the closed beta. The owner switches the others off at launch.
--   * Money is BIGINT paise and rates are basis points (1 bps = 0.01%) in every food table.
--   * The 17% commission cap (1700 bps) is enforced here as well as in Go, so no code path can exceed it.
--   * Inspections are append-only history. The rule that a restaurant goes live only after a passed
--     inspection, and that a dish's category belongs to the same restaurant, is enforced in Go.

-- ---------- service switches ----------
CREATE TABLE IF NOT EXISTS services (
  key         TEXT PRIMARY KEY CHECK (key ~ '^[a-z]{2,20}$'),
  enabled     BOOLEAN NOT NULL,
  updated_by  BIGINT REFERENCES users(id),
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO services (key, enabled) VALUES
  ('bike', true), ('oldfood', true), ('rent', true), ('market', true), ('bazaar', true), ('store', true),
  ('food', false)
ON CONFLICT (key) DO NOTHING;

-- ---------- owner-editable food settings (one row) ----------
CREATE TABLE IF NOT EXISTS food_settings (
  id                    INTEGER PRIMARY KEY DEFAULT 1 CHECK (id = 1),
  platform_fee_paise    BIGINT  NOT NULL DEFAULT 1100 CHECK (platform_fee_paise BETWEEN 0 AND 10000),
  platform_gst_bps      INTEGER NOT NULL DEFAULT 1800 CHECK (platform_gst_bps BETWEEN 0 AND 2800),
  base_delivery_paise   BIGINT  NOT NULL DEFAULT 3000 CHECK (base_delivery_paise BETWEEN 0 AND 20000),
  base_distance_m       INTEGER NOT NULL DEFAULT 3000 CHECK (base_distance_m BETWEEN 500 AND 10000),
  per_km_paise          BIGINT  NOT NULL DEFAULT 800  CHECK (per_km_paise BETWEEN 0 AND 5000),
  max_distance_m        INTEGER NOT NULL DEFAULT 5000 CHECK (max_distance_m <= 15000),
  commission_cap_bps    INTEGER NOT NULL DEFAULT 1700 CHECK (commission_cap_bps BETWEEN 0 AND 1700),
  commission_gst_bps    INTEGER NOT NULL DEFAULT 1800 CHECK (commission_gst_bps BETWEEN 0 AND 2800),
  reel_share_num        INTEGER NOT NULL DEFAULT 4    CHECK (reel_share_num >= 0),
  reel_share_den        INTEGER NOT NULL DEFAULT 17   CHECK (reel_share_den >= 1),
  default_food_gst_bps  INTEGER NOT NULL DEFAULT 500  CHECK (default_food_gst_bps BETWEEN 0 AND 2800),
  orders_paused         BOOLEAN NOT NULL DEFAULT false,
  updated_by            BIGINT REFERENCES users(id),
  updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
  CHECK (max_distance_m >= base_distance_m),
  CHECK (reel_share_num <= reel_share_den)
);
INSERT INTO food_settings (id) VALUES (1) ON CONFLICT (id) DO NOTHING;

-- ---------- where NeighborDoor delivers ----------
CREATE TABLE IF NOT EXISTS service_areas (
  id          BIGSERIAL PRIMARY KEY,
  public_id   TEXT UNIQUE NOT NULL,
  name        TEXT NOT NULL CHECK (char_length(btrim(name)) BETWEEN 2 AND 60),
  area        GEOGRAPHY(POLYGON, 4326) NOT NULL,
  enabled     BOOLEAN NOT NULL DEFAULT true,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS service_areas_gix ON service_areas USING GIST (area) WHERE enabled;

-- ---------- restaurants ----------
CREATE TABLE IF NOT EXISTS restaurants (
  id               BIGSERIAL PRIMARY KEY,
  public_id        TEXT UNIQUE NOT NULL,
  name             TEXT NOT NULL CHECK (char_length(btrim(name)) BETWEEN 2 AND 80),
  kind             TEXT NOT NULL DEFAULT 'restaurant' CHECK (kind IN ('restaurant', 'home')),
  status           TEXT NOT NULL DEFAULT 'draft'
                   CHECK (status IN ('draft', 'inspected', 'live', 'paused', 'suspended', 'closed')),
  loc              GEOGRAPHY(POINT, 4326) NOT NULL,
  address          TEXT NOT NULL CHECK (char_length(btrim(address)) BETWEEN 5 AND 200),
  fssai_no         TEXT NOT NULL DEFAULT '' CHECK (char_length(fssai_no) <= 20),
  gstin            TEXT NOT NULL DEFAULT '' CHECK (char_length(gstin) <= 20),
  commission_bps   INTEGER NOT NULL CHECK (commission_bps BETWEEN 0 AND 1700),
  min_order_paise  BIGINT  NOT NULL DEFAULT 0  CHECK (min_order_paise BETWEEN 0 AND 500000),
  prep_minutes     INTEGER NOT NULL DEFAULT 20 CHECK (prep_minutes BETWEEN 5 AND 120),
  is_open          BOOLEAN NOT NULL DEFAULT false,
  busy_until       TIMESTAMPTZ,
  busy_extra_min   INTEGER NOT NULL DEFAULT 0 CHECK (busy_extra_min BETWEEN 0 AND 60),
  rating_sum       BIGINT  NOT NULL DEFAULT 0 CHECK (rating_sum >= 0),
  rating_count     INTEGER NOT NULL DEFAULT 0 CHECK (rating_count >= 0),
  archived_at      TIMESTAMPTZ,
  created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS restaurants_live_gix ON restaurants USING GIST (loc) WHERE status = 'live' AND archived_at IS NULL;
CREATE INDEX IF NOT EXISTS restaurants_status_idx ON restaurants (status, id DESC);

CREATE TABLE IF NOT EXISTS restaurant_staff (
  restaurant_id  BIGINT NOT NULL REFERENCES restaurants(id),
  user_id        BIGINT NOT NULL REFERENCES users(id),
  role           TEXT NOT NULL CHECK (role IN ('owner', 'staff')),
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (restaurant_id, user_id)
);
CREATE INDEX IF NOT EXISTS restaurant_staff_user_idx ON restaurant_staff (user_id);

CREATE TABLE IF NOT EXISTS restaurant_hours (
  restaurant_id  BIGINT NOT NULL REFERENCES restaurants(id),
  weekday        SMALLINT NOT NULL CHECK (weekday BETWEEN 0 AND 6),   -- 0 = Sunday
  opens          TIME NOT NULL,
  closes         TIME NOT NULL,
  PRIMARY KEY (restaurant_id, weekday, opens)
);

CREATE TABLE IF NOT EXISTS restaurant_holidays (
  restaurant_id  BIGINT NOT NULL REFERENCES restaurants(id),
  day            DATE NOT NULL,
  PRIMARY KEY (restaurant_id, day)
);

-- every kitchen visit, kept forever (who went, what they saw, the result)
CREATE TABLE IF NOT EXISTS restaurant_inspections (
  id             BIGSERIAL PRIMARY KEY,
  restaurant_id  BIGINT NOT NULL REFERENCES restaurants(id),
  inspector_id   BIGINT NOT NULL REFERENCES users(id),
  passed         BOOLEAN NOT NULL,
  checklist      JSONB NOT NULL DEFAULT '{}'::jsonb,
  note           TEXT NOT NULL DEFAULT '' CHECK (char_length(note) <= 500),
  visited_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS restaurant_inspections_rest_idx ON restaurant_inspections (restaurant_id, id DESC);
DROP TRIGGER IF EXISTS restaurant_inspections_append_only ON restaurant_inspections;
CREATE TRIGGER restaurant_inspections_append_only BEFORE UPDATE OR DELETE ON restaurant_inspections
  FOR EACH ROW EXECUTE FUNCTION append_only();
DROP TRIGGER IF EXISTS restaurant_inspections_no_truncate ON restaurant_inspections;
CREATE TRIGGER restaurant_inspections_no_truncate BEFORE TRUNCATE ON restaurant_inspections
  FOR EACH STATEMENT EXECUTE FUNCTION append_only();

-- ---------- menu ----------
CREATE TABLE IF NOT EXISTS menu_categories (
  id             BIGSERIAL PRIMARY KEY,
  public_id      TEXT UNIQUE NOT NULL,
  restaurant_id  BIGINT NOT NULL REFERENCES restaurants(id),
  name           TEXT NOT NULL CHECK (char_length(btrim(name)) BETWEEN 2 AND 40),
  sort           INTEGER NOT NULL DEFAULT 0,
  archived_at    TIMESTAMPTZ,
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS menu_categories_rest_idx ON menu_categories (restaurant_id, sort, id) WHERE archived_at IS NULL;

CREATE TABLE IF NOT EXISTS menu_items (
  id              BIGSERIAL PRIMARY KEY,
  public_id       TEXT UNIQUE NOT NULL,
  restaurant_id   BIGINT NOT NULL REFERENCES restaurants(id),
  category_id     BIGINT NOT NULL REFERENCES menu_categories(id),
  name            TEXT NOT NULL CHECK (char_length(btrim(name)) BETWEEN 2 AND 80),
  description     TEXT NOT NULL DEFAULT '' CHECK (char_length(description) <= 300),
  price_paise     BIGINT NOT NULL CHECK (price_paise BETWEEN 100 AND 5000000),
  is_veg          BOOLEAN NOT NULL,
  portion         TEXT NOT NULL CHECK (char_length(btrim(portion)) BETWEEN 2 AND 60),  -- "250 g · serves 1"
  photos          TEXT[] NOT NULL DEFAULT '{}' CHECK (cardinality(photos) <= 6),
  available       BOOLEAN NOT NULL DEFAULT true,
  commission_bps  INTEGER CHECK (commission_bps BETWEEN 0 AND 1700),                   -- NULL = the restaurant's rate
  gst_bps         INTEGER NOT NULL DEFAULT 500 CHECK (gst_bps BETWEEN 0 AND 2800),
  tags            TEXT[] NOT NULL DEFAULT '{}' CHECK (cardinality(tags) <= 12),
  archived_at     TIMESTAMPTZ,
  created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS menu_items_rest_idx ON menu_items (restaurant_id, category_id, id) WHERE archived_at IS NULL;
