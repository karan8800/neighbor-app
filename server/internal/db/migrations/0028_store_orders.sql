-- Store orders (docs/designs/store-orders.md): a customer orders catalogue products from their nearest NeighborDoor
-- store; the server splits the order into one bag per shop; a captain collects the bags and delivers; the customer
-- pays NeighborDoor, and an append-only ledger keeps what NeighborDoor owes each shop and captain.
--
-- Design notes
--   * New tables only: the live one-shop orders (0022) don't change. Refs share the order_no sequence (ND-…).
--   * store_order_items and every *_events / ledger table are append-only (the existing append_only()).
--   * Money keeps its breakdown: subtotal, delivery fee, total, the shops' share, NeighborDoor's margin, rider fee.

CREATE TABLE IF NOT EXISTS store_orders (
  id             BIGSERIAL PRIMARY KEY,
  number         BIGINT UNIQUE NOT NULL DEFAULT nextval('order_no'),
  store_id       BIGINT NOT NULL REFERENCES stores(id),
  customer_id    BIGINT NOT NULL REFERENCES users(id),
  status         TEXT NOT NULL DEFAULT 'placed'
                 CHECK (status IN ('placed', 'packing', 'ready', 'picked', 'delivered', 'cancelled')),
  subtotal       INTEGER NOT NULL CHECK (subtotal >= 0),
  delivery_fee   INTEGER NOT NULL DEFAULT 0 CHECK (delivery_fee >= 0),
  total          INTEGER NOT NULL CHECK (total >= 0),
  shops_share    INTEGER NOT NULL DEFAULT 0 CHECK (shops_share >= 0),
  margin         INTEGER NOT NULL DEFAULT 0 CHECK (margin >= 0),
  rider_fee      INTEGER NOT NULL DEFAULT 0 CHECK (rider_fee >= 0),
  payment_method TEXT NOT NULL CHECK (payment_method IN ('cash', 'upi')),
  payment_state  TEXT NOT NULL DEFAULT 'unpaid' CHECK (payment_state IN ('unpaid', 'paid')),
  paid_at        TIMESTAMPTZ,
  address        TEXT NOT NULL CHECK (char_length(address) BETWEEN 5 AND 200),
  landmark       TEXT NOT NULL DEFAULT '' CHECK (char_length(landmark) <= 80),
  drop_loc       GEOGRAPHY(POINT, 4326) NOT NULL,
  note           TEXT NOT NULL DEFAULT '' CHECK (char_length(note) <= 200),
  delivery_otp   TEXT NOT NULL,
  rider_id       BIGINT REFERENCES users(id),
  cancel_reason  TEXT NOT NULL DEFAULT '' CHECK (char_length(cancel_reason) <= 200),
  cancelled_by   TEXT NOT NULL DEFAULT '' CHECK (cancelled_by IN ('', 'customer', 'admin', 'system')),
  ready_at       TIMESTAMPTZ,
  picked_at      TIMESTAMPTZ,
  delivered_at   TIMESTAMPTZ,
  closed_at      TIMESTAMPTZ,
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  CHECK (total = subtotal + delivery_fee),
  CHECK (subtotal = shops_share + margin)
);
CREATE INDEX IF NOT EXISTS store_orders_customer_idx ON store_orders (customer_id, id DESC);
CREATE INDEX IF NOT EXISTS store_orders_open_idx ON store_orders (store_id, id DESC) WHERE closed_at IS NULL;

-- one bag per shop in an order; the shop packs it, the captain picks it up with its code
CREATE TABLE IF NOT EXISTS store_bags (
  id            BIGSERIAL PRIMARY KEY,
  order_id      BIGINT NOT NULL REFERENCES store_orders(id),
  shop_id       BIGINT NOT NULL REFERENCES shops(id),
  status        TEXT NOT NULL DEFAULT 'placed' CHECK (status IN ('placed', 'packed', 'picked', 'rejected', 'cancelled')),
  pickup_code   TEXT NOT NULL,                                   -- 4 digits only the shop sees
  share         INTEGER NOT NULL DEFAULT 0 CHECK (share >= 0),   -- what the shop earns for this bag
  reject_reason TEXT NOT NULL DEFAULT '' CHECK (char_length(reject_reason) <= 200),
  packed_at     TIMESTAMPTZ,
  picked_at     TIMESTAMPTZ,
  closed_at     TIMESTAMPTZ,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS store_bags_order_shop ON store_bags (order_id, shop_id); -- a shop has one bag per order
CREATE INDEX IF NOT EXISTS store_bags_shop_idx ON store_bags (shop_id, id DESC);
CREATE INDEX IF NOT EXISTS store_bags_shop_open_idx ON store_bags (shop_id) WHERE closed_at IS NULL;

-- price snapshots per line and which bag packs it (append-only: a moved line is a new row in the new bag)
CREATE TABLE IF NOT EXISTS store_order_items (
  id          BIGSERIAL PRIMARY KEY,
  order_id    BIGINT NOT NULL REFERENCES store_orders(id),
  bag_id      BIGINT NOT NULL REFERENCES store_bags(id),
  catalog_id  BIGINT NOT NULL REFERENCES catalog_items(id),
  product_id  BIGINT NOT NULL REFERENCES products(id),        -- the shop's copy whose stock was reserved
  name        TEXT NOT NULL,
  unit        TEXT NOT NULL DEFAULT '',
  photo       TEXT NOT NULL DEFAULT '',
  price       INTEGER NOT NULL CHECK (price >= 1),
  shop_price  INTEGER NOT NULL CHECK (shop_price >= 1 AND shop_price <= price),
  qty         INTEGER NOT NULL CHECK (qty BETWEEN 1 AND 50),
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS store_order_items_order_idx ON store_order_items (order_id);
CREATE INDEX IF NOT EXISTS store_order_items_bag_idx ON store_order_items (bag_id);

-- one delivery job per store order
CREATE TABLE IF NOT EXISTS delivery_jobs (
  id            BIGSERIAL PRIMARY KEY,
  public_id     TEXT UNIQUE NOT NULL,
  order_id      BIGINT UNIQUE NOT NULL REFERENCES store_orders(id),
  status        TEXT NOT NULL DEFAULT 'offered' CHECK (status IN ('offered', 'assigned', 'picked', 'delivered', 'cancelled')),
  captain_id    BIGINT REFERENCES users(id),
  fee           INTEGER NOT NULL CHECK (fee >= 0),            -- the delivery fee the customer pays
  payout        INTEGER NOT NULL CHECK (payout >= 0),         -- the captain's part of it
  code_tries    INTEGER NOT NULL DEFAULT 0,
  otp_tries     INTEGER NOT NULL DEFAULT 0,
  locked_until  TIMESTAMPTZ,
  offers        INTEGER NOT NULL DEFAULT 0,                   -- how many times it was offered (the sweep re-offers)
  offered_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  assigned_at   TIMESTAMPTZ,
  picked_at     TIMESTAMPTZ,
  delivered_at  TIMESTAMPTZ,
  closed_at     TIMESTAMPTZ,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS delivery_jobs_offered_idx ON delivery_jobs (offered_at) WHERE status = 'offered';
CREATE UNIQUE INDEX IF NOT EXISTS delivery_jobs_one_active ON delivery_jobs (captain_id) WHERE status IN ('assigned', 'picked');

-- NeighborDoor's ledger with shops and captains: + NeighborDoor owes the party, − the party owes NeighborDoor
CREATE TABLE IF NOT EXISTS store_ledger (
  id          BIGSERIAL PRIMARY KEY,
  party       TEXT NOT NULL CHECK (party IN ('shop', 'captain')),
  party_id    BIGINT NOT NULL,                                -- shops.id or the captain's users.id
  order_id    BIGINT REFERENCES store_orders(id),
  kind        TEXT NOT NULL CHECK (kind IN ('shop_share', 'rider_fee', 'cash_collected', 'settlement')),
  amount      INTEGER NOT NULL CHECK (amount <> 0),
  note        TEXT NOT NULL DEFAULT '' CHECK (char_length(note) <= 200),  -- settlement reference
  actor_id    BIGINT REFERENCES users(id),
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS store_ledger_party_idx ON store_ledger (party, party_id, id DESC);
CREATE UNIQUE INDEX IF NOT EXISTS store_ledger_once ON store_ledger (party, party_id, order_id, kind) WHERE kind <> 'settlement';

CREATE TABLE IF NOT EXISTS store_order_events (
  id            BIGSERIAL PRIMARY KEY,
  order_id      BIGINT NOT NULL,
  order_number  BIGINT NOT NULL,
  from_status   TEXT,
  to_status     TEXT NOT NULL,
  payment_state TEXT NOT NULL,
  rider_id      BIGINT,
  actor_id      BIGINT,
  source        TEXT NOT NULL DEFAULT '',
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS store_order_events_order_idx ON store_order_events (order_id, id);

CREATE OR REPLACE FUNCTION record_store_order_event() RETURNS trigger AS $$
BEGIN
  IF TG_OP = 'UPDATE' AND OLD.status IS NOT DISTINCT FROM NEW.status
     AND OLD.payment_state IS NOT DISTINCT FROM NEW.payment_state
     AND OLD.rider_id IS NOT DISTINCT FROM NEW.rider_id THEN
    RETURN NEW;
  END IF;
  INSERT INTO store_order_events (order_id, order_number, from_status, to_status, payment_state, rider_id, actor_id, source)
  VALUES (NEW.id, NEW.number, CASE WHEN TG_OP = 'UPDATE' THEN OLD.status END, NEW.status, NEW.payment_state, NEW.rider_id,
          COALESCE(neighbor_actor(), CASE WHEN TG_OP = 'INSERT' THEN NEW.customer_id END), neighbor_source());
  RETURN NEW;
END
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS store_orders_events ON store_orders;
CREATE TRIGGER store_orders_events AFTER INSERT OR UPDATE OF status, payment_state, rider_id ON store_orders
  FOR EACH ROW EXECUTE FUNCTION record_store_order_event();

DO $$
DECLARE t TEXT;
BEGIN
  FOREACH t IN ARRAY ARRAY['store_order_items', 'store_order_events', 'store_ledger'] LOOP
    EXECUTE format('DROP TRIGGER IF EXISTS %1$s_append_only ON %1$s', t);
    EXECUTE format('CREATE TRIGGER %1$s_append_only BEFORE UPDATE OR DELETE ON %1$s FOR EACH ROW EXECUTE FUNCTION append_only()', t);
    EXECUTE format('DROP TRIGGER IF EXISTS %1$s_no_truncate ON %1$s', t);
    EXECUTE format('CREATE TRIGGER %1$s_no_truncate BEFORE TRUNCATE ON %1$s FOR EACH STATEMENT EXECUTE FUNCTION append_only()', t);
  END LOOP;
END $$;
