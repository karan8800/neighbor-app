-- NeighborDoor Food v1, ordering and money (docs/designs/food-delivery-v1.md §6–§8, plan 2).
--
-- Design notes
--   * New tables, plus two new columns on food_settings (ADD COLUMN with a constant default: no table rewrite).
--   * An order keeps its whole bill as separate paise columns, and a CHECK proves they add up.
--   * food_order_items, food_order_events and food_ledger are append-only history.
--   * Ledger convention: amount_paise > 0 means NeighborDoor owes the party (or, for `platform`, keeps it);
--     the customer's payment is a negative `customer` row. The rows of one order always sum to zero.
--   * A refund is first a row here (decided inside the order's transaction) and only then a call to Razorpay,
--     so a crash between the two can never lose a refund: the sweep sends what is still pending.

ALTER TABLE food_settings
  ADD COLUMN IF NOT EXISTS pay_minutes    INTEGER NOT NULL DEFAULT 15 CHECK (pay_minutes BETWEEN 5 AND 60),
  ADD COLUMN IF NOT EXISTS accept_minutes INTEGER NOT NULL DEFAULT 5  CHECK (accept_minutes BETWEEN 2 AND 30);

-- ---------- delivery addresses ----------
CREATE TABLE IF NOT EXISTS addresses (
  id           BIGSERIAL PRIMARY KEY,
  public_id    TEXT UNIQUE NOT NULL,
  user_id      BIGINT NOT NULL REFERENCES users(id),
  label        TEXT NOT NULL DEFAULT 'home' CHECK (label IN ('home', 'work', 'other')),
  flat         TEXT NOT NULL CHECK (char_length(btrim(flat)) BETWEEN 1 AND 80),      -- house / flat / floor
  landmark     TEXT NOT NULL DEFAULT '' CHECK (char_length(landmark) <= 120),
  area         TEXT NOT NULL CHECK (char_length(btrim(area)) BETWEEN 2 AND 200),      -- street, sector, city
  loc          GEOGRAPHY(POINT, 4326) NOT NULL,
  archived_at  TIMESTAMPTZ,
  created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS addresses_user_idx ON addresses (user_id, id DESC) WHERE archived_at IS NULL;

-- ---------- orders ----------
CREATE TABLE IF NOT EXISTS food_orders (
  id                 BIGSERIAL PRIMARY KEY,
  public_id          TEXT UNIQUE NOT NULL,
  number             BIGINT UNIQUE NOT NULL DEFAULT nextval('order_no'),       -- shown as ND-100001
  customer_id        BIGINT NOT NULL REFERENCES users(id),
  restaurant_id      BIGINT NOT NULL REFERENCES restaurants(id),
  status             TEXT NOT NULL DEFAULT 'pending_payment' CHECK (status IN (
                       'pending_payment', 'placed', 'accepted', 'ready', 'picked_up', 'arrived', 'delivered',
                       'expired', 'rejected', 'missed', 'cancelled', 'not_found', 'refused', 'failed')),
  idempotency_key    TEXT NOT NULL CHECK (idempotency_key ~ '^[A-Za-z0-9_-]{8,64}$'),
  -- the address as it was when the order was placed; it never changes afterwards
  address_id         BIGINT REFERENCES addresses(id),
  drop_flat          TEXT NOT NULL,
  drop_landmark      TEXT NOT NULL DEFAULT '',
  drop_area          TEXT NOT NULL,
  drop_loc           GEOGRAPHY(POINT, 4326) NOT NULL,
  distance_m         INTEGER NOT NULL CHECK (distance_m >= 0),
  note               TEXT NOT NULL DEFAULT '' CHECK (char_length(note) <= 200),
  -- the bill (design §7.1)
  item_total_paise   BIGINT NOT NULL CHECK (item_total_paise > 0),
  delivery_fee_paise BIGINT NOT NULL CHECK (delivery_fee_paise >= 0),
  food_tax_paise     BIGINT NOT NULL CHECK (food_tax_paise >= 0),
  platform_fee_paise BIGINT NOT NULL CHECK (platform_fee_paise >= 0),
  platform_gst_paise BIGINT NOT NULL CHECK (platform_gst_paise >= 0),
  tip_paise          BIGINT NOT NULL DEFAULT 0 CHECK (tip_paise >= 0),
  to_pay_paise       BIGINT NOT NULL,
  refunded_paise     BIGINT NOT NULL DEFAULT 0 CHECK (refunded_paise >= 0),
  settings           JSONB NOT NULL,                                           -- the food_settings used for this bill
  -- who ended it and why
  cancel_by          TEXT NOT NULL DEFAULT '' CHECK (cancel_by IN ('', 'customer', 'restaurant', 'admin', 'system')),
  cancel_reason      TEXT NOT NULL DEFAULT '' CHECK (char_length(cancel_reason) <= 200),
  -- deadlines the sweep acts on
  pay_by             TIMESTAMPTZ NOT NULL,
  accept_by          TIMESTAMPTZ,
  -- timeline
  created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
  placed_at          TIMESTAMPTZ,
  accepted_at        TIMESTAMPTZ,
  ready_at           TIMESTAMPTZ,
  closed_at          TIMESTAMPTZ,
  settled_at         TIMESTAMPTZ,                                              -- ledger rows written
  updated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
  CONSTRAINT food_orders_bill_adds_up CHECK (to_pay_paise =
    item_total_paise + delivery_fee_paise + food_tax_paise + platform_fee_paise + platform_gst_paise + tip_paise),
  CONSTRAINT food_orders_refund_within_paid CHECK (refunded_paise <= to_pay_paise),
  UNIQUE (customer_id, idempotency_key)
);
CREATE INDEX IF NOT EXISTS food_orders_customer_idx ON food_orders (customer_id, id DESC);
CREATE INDEX IF NOT EXISTS food_orders_restaurant_idx ON food_orders (restaurant_id, status, id DESC);
CREATE INDEX IF NOT EXISTS food_orders_pay_by_idx ON food_orders (pay_by) WHERE status = 'pending_payment';
CREATE INDEX IF NOT EXISTS food_orders_accept_by_idx ON food_orders (accept_by) WHERE status = 'placed';

-- what was ordered, exactly as it was priced
CREATE TABLE IF NOT EXISTS food_order_items (
  id              BIGSERIAL PRIMARY KEY,
  order_id        BIGINT NOT NULL REFERENCES food_orders(id),
  item_id         BIGINT NOT NULL REFERENCES menu_items(id),
  name            TEXT NOT NULL,
  portion         TEXT NOT NULL,
  is_veg          BOOLEAN NOT NULL,
  unit_paise      BIGINT NOT NULL CHECK (unit_paise > 0),
  qty             INTEGER NOT NULL CHECK (qty BETWEEN 1 AND 50),
  gst_bps         INTEGER NOT NULL CHECK (gst_bps BETWEEN 0 AND 2800),
  commission_bps  INTEGER NOT NULL CHECK (commission_bps BETWEEN 0 AND 1700),
  created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS food_order_items_order_idx ON food_order_items (order_id, id);
DROP TRIGGER IF EXISTS food_order_items_append_only ON food_order_items;
CREATE TRIGGER food_order_items_append_only BEFORE UPDATE OR DELETE ON food_order_items
  FOR EACH ROW EXECUTE FUNCTION append_only();
DROP TRIGGER IF EXISTS food_order_items_no_truncate ON food_order_items;
CREATE TRIGGER food_order_items_no_truncate BEFORE TRUNCATE ON food_order_items
  FOR EACH STATEMENT EXECUTE FUNCTION append_only();

-- every status change, written by trigger so no code path can forget it
CREATE TABLE IF NOT EXISTS food_order_events (
  id           BIGSERIAL PRIMARY KEY,
  order_id     BIGINT NOT NULL REFERENCES food_orders(id),
  from_status  TEXT NOT NULL DEFAULT '',
  to_status    TEXT NOT NULL,
  actor_id     BIGINT REFERENCES users(id),
  source       TEXT NOT NULL DEFAULT '',
  created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS food_order_events_order_idx ON food_order_events (order_id, id);
DROP TRIGGER IF EXISTS food_order_events_append_only ON food_order_events;
CREATE TRIGGER food_order_events_append_only BEFORE UPDATE OR DELETE ON food_order_events
  FOR EACH ROW EXECUTE FUNCTION append_only();
DROP TRIGGER IF EXISTS food_order_events_no_truncate ON food_order_events;
CREATE TRIGGER food_order_events_no_truncate BEFORE TRUNCATE ON food_order_events
  FOR EACH STATEMENT EXECUTE FUNCTION append_only();

CREATE OR REPLACE FUNCTION food_order_event() RETURNS trigger AS $$
BEGIN
  IF TG_OP = 'INSERT' THEN
    INSERT INTO food_order_events (order_id, to_status, actor_id, source)
    VALUES (NEW.id, NEW.status, COALESCE(neighbor_actor(), NEW.customer_id), COALESCE(current_setting('neighbor.source', true), ''));
  ELSIF NEW.status IS DISTINCT FROM OLD.status THEN
    INSERT INTO food_order_events (order_id, from_status, to_status, actor_id, source)
    VALUES (NEW.id, OLD.status, NEW.status, neighbor_actor(), COALESCE(current_setting('neighbor.source', true), ''));
  END IF;
  RETURN NULL;
END
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS food_orders_event ON food_orders;
CREATE TRIGGER food_orders_event AFTER INSERT OR UPDATE OF status ON food_orders
  FOR EACH ROW EXECUTE FUNCTION food_order_event();

-- ---------- money ----------
-- One row per Razorpay order we created for a food order. Never card, UPI or bank details.
CREATE TABLE IF NOT EXISTS food_payments (
  id              BIGSERIAL PRIMARY KEY,
  order_id        BIGINT UNIQUE NOT NULL REFERENCES food_orders(id),   -- one checkout per order
  rzp_order_id    TEXT UNIQUE NOT NULL,
  rzp_payment_id  TEXT UNIQUE,                                   -- set when captured
  amount_paise    BIGINT NOT NULL CHECK (amount_paise > 0),
  gateway_paise   BIGINT NOT NULL DEFAULT 0 CHECK (gateway_paise >= 0),   -- Razorpay's fee incl. its GST
  method          TEXT NOT NULL DEFAULT '' CHECK (char_length(method) <= 20), -- "upi", "card": a label only
  status          TEXT NOT NULL DEFAULT 'created' CHECK (status IN ('created', 'captured')),
  created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
  captured_at     TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS food_refunds (
  id             BIGSERIAL PRIMARY KEY,
  public_id      TEXT UNIQUE NOT NULL,                           -- also the idempotency key sent to Razorpay
  order_id       BIGINT NOT NULL REFERENCES food_orders(id),
  payment_id     BIGINT NOT NULL REFERENCES food_payments(id),
  amount_paise   BIGINT NOT NULL CHECK (amount_paise > 0),
  reason         TEXT NOT NULL CHECK (char_length(reason) BETWEEN 2 AND 60),   -- a code: expired, rejected, …
  decided_by     BIGINT REFERENCES users(id),                    -- NULL = the system
  status         TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'started', 'processed', 'failed')),
  rzp_refund_id  TEXT UNIQUE,
  tries          INTEGER NOT NULL DEFAULT 0,
  next_try_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  last_error     TEXT NOT NULL DEFAULT '' CHECK (char_length(last_error) <= 300),
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS food_refunds_order_idx ON food_refunds (order_id);
CREATE INDEX IF NOT EXISTS food_refunds_pending_idx ON food_refunds (next_try_at) WHERE status = 'pending';

CREATE TABLE IF NOT EXISTS food_ledger (
  id            BIGSERIAL PRIMARY KEY,
  order_id      BIGINT NOT NULL REFERENCES food_orders(id),
  party         TEXT NOT NULL CHECK (party IN ('customer', 'restaurant', 'rider', 'creator', 'platform', 'tax', 'gateway')),
  kind          TEXT NOT NULL CHECK (kind ~ '^[a-z_]{2,30}$'),
  amount_paise  BIGINT NOT NULL,
  party_ref     BIGINT,                                          -- restaurants.id / users.id for the party, when it has one
  actor_id      BIGINT REFERENCES users(id),
  ref           TEXT NOT NULL DEFAULT '',                        -- '' or the payment/refund it belongs to
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- each automatic row posts once, however many times its code path runs
CREATE UNIQUE INDEX IF NOT EXISTS food_ledger_once_idx ON food_ledger (order_id, party, kind, ref);
CREATE INDEX IF NOT EXISTS food_ledger_party_idx ON food_ledger (party, party_ref, id);
DROP TRIGGER IF EXISTS food_ledger_append_only ON food_ledger;
CREATE TRIGGER food_ledger_append_only BEFORE UPDATE OR DELETE ON food_ledger
  FOR EACH ROW EXECUTE FUNCTION append_only();
DROP TRIGGER IF EXISTS food_ledger_no_truncate ON food_ledger;
CREATE TRIGGER food_ledger_no_truncate BEFORE TRUNCATE ON food_ledger
  FOR EACH STATEMENT EXECUTE FUNCTION append_only();
