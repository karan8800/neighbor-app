-- Bazaar orders (phase 2 of the shop marketplace): a customer buys from ONE shop per order.
--
-- Design notes
--   * Prices are snapshots. order_items copies the product name, unit and price at the time of the
--     order, so a later price change never alters an old bill. Money keeps its breakdown (subtotal,
--     delivery fee, app fee, total) rather than a single number.
--   * Order numbers are human: a sequence shown as ND-100001.
--   * Nothing is deleted. An order ends as delivered, cancelled or rejected.
--   * order_events is append-only history written by a trigger (same pattern as deal_events), so
--     every status change keeps who did it (customer / seller / rider / admin) and when.
--   * rider_id and the delivery OTP are here already so the delivery-partner phase only has to fill
--     them in; nothing about the table shape changes then.

CREATE SEQUENCE IF NOT EXISTS order_no START 100001;

CREATE TABLE IF NOT EXISTS orders (
  id              BIGSERIAL PRIMARY KEY,
  number          BIGINT UNIQUE NOT NULL DEFAULT nextval('order_no'),   -- shown as ND-100001
  shop_id         BIGINT NOT NULL REFERENCES shops(id),
  customer_id     BIGINT NOT NULL REFERENCES users(id),
  status          TEXT NOT NULL DEFAULT 'placed'
                  CHECK (status IN ('placed', 'accepted', 'ready', 'out', 'delivered', 'cancelled', 'rejected')),
  fulfilment      TEXT NOT NULL CHECK (fulfilment IN ('delivery', 'pickup')),
  -- money, in whole rupees, always with its breakdown
  subtotal        INTEGER NOT NULL CHECK (subtotal >= 0),
  delivery_fee    INTEGER NOT NULL DEFAULT 0 CHECK (delivery_fee >= 0),
  app_fee         INTEGER NOT NULL DEFAULT 0 CHECK (app_fee >= 0),       -- platform commission (0 until a pricing decision)
  total           INTEGER NOT NULL CHECK (total >= 0),
  payment_method  TEXT NOT NULL CHECK (payment_method IN ('cash', 'upi')), -- online (Razorpay) comes later
  payment_state   TEXT NOT NULL DEFAULT 'unpaid' CHECK (payment_state IN ('unpaid', 'paid')),
  paid_at         TIMESTAMPTZ,
  -- where it goes (delivery orders); the customer's text address and a point for riders
  address         TEXT NOT NULL DEFAULT '' CHECK (char_length(address) <= 200),
  landmark        TEXT NOT NULL DEFAULT '' CHECK (char_length(landmark) <= 80),
  drop_loc        GEOGRAPHY(POINT, 4326),
  note            TEXT NOT NULL DEFAULT '' CHECK (char_length(note) <= 200), -- "ring the bell twice"
  -- delivery partner (filled in by the delivery phase)
  rider_id        BIGINT REFERENCES users(id),
  delivery_otp    TEXT NOT NULL DEFAULT '',                                -- 4 digits the customer tells the rider
  -- how it ended
  cancel_reason   TEXT NOT NULL DEFAULT '' CHECK (char_length(cancel_reason) <= 200),
  cancelled_by    TEXT NOT NULL DEFAULT '' CHECK (cancelled_by IN ('', 'customer', 'seller', 'admin', 'system')),
  -- timeline
  accepted_at     TIMESTAMPTZ,
  ready_at        TIMESTAMPTZ,
  out_at          TIMESTAMPTZ,
  delivered_at    TIMESTAMPTZ,
  closed_at       TIMESTAMPTZ,                                           -- delivered, cancelled or rejected
  created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- the seller's queue (open orders first) and the customer's history
CREATE INDEX IF NOT EXISTS orders_shop_open_idx ON orders (shop_id, created_at DESC) WHERE closed_at IS NULL;
CREATE INDEX IF NOT EXISTS orders_shop_idx ON orders (shop_id, id DESC);
CREATE INDEX IF NOT EXISTS orders_customer_idx ON orders (customer_id, id DESC);

CREATE TABLE IF NOT EXISTS order_items (
  id          BIGSERIAL PRIMARY KEY,
  order_id    BIGINT NOT NULL REFERENCES orders(id),
  product_id  BIGINT NOT NULL REFERENCES products(id),
  name        TEXT NOT NULL,          -- snapshot of the product at order time
  unit        TEXT NOT NULL DEFAULT '',
  photo       TEXT NOT NULL DEFAULT '',
  price       INTEGER NOT NULL CHECK (price >= 1),
  qty         INTEGER NOT NULL CHECK (qty BETWEEN 1 AND 50),
  line_total  INTEGER NOT NULL CHECK (line_total >= 1)
);
CREATE INDEX IF NOT EXISTS order_items_order_idx ON order_items (order_id);

-- append-only history of every status / payment / rider change
CREATE TABLE IF NOT EXISTS order_events (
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
CREATE INDEX IF NOT EXISTS order_events_order_idx ON order_events (order_id, id);
DROP TRIGGER IF EXISTS order_events_append_only ON order_events;
CREATE TRIGGER order_events_append_only BEFORE UPDATE OR DELETE ON order_events FOR EACH ROW EXECUTE FUNCTION append_only();
DROP TRIGGER IF EXISTS order_events_no_truncate ON order_events;
CREATE TRIGGER order_events_no_truncate BEFORE TRUNCATE ON order_events FOR EACH STATEMENT EXECUTE FUNCTION append_only();
DROP TRIGGER IF EXISTS order_items_append_only ON order_items;
CREATE TRIGGER order_items_append_only BEFORE UPDATE OR DELETE ON order_items FOR EACH ROW EXECUTE FUNCTION append_only();

CREATE OR REPLACE FUNCTION record_order_event() RETURNS trigger AS $$
BEGIN
  IF TG_OP = 'UPDATE' AND OLD.status IS NOT DISTINCT FROM NEW.status
     AND OLD.payment_state IS NOT DISTINCT FROM NEW.payment_state
     AND OLD.rider_id IS NOT DISTINCT FROM NEW.rider_id THEN
    RETURN NEW;
  END IF;
  INSERT INTO order_events (order_id, order_number, from_status, to_status, payment_state, rider_id, actor_id, source)
  VALUES (NEW.id, NEW.number, CASE WHEN TG_OP = 'UPDATE' THEN OLD.status END, NEW.status, NEW.payment_state, NEW.rider_id,
          COALESCE(neighbor_actor(), CASE WHEN TG_OP = 'INSERT' THEN NEW.customer_id END), neighbor_source());
  RETURN NEW;
END
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS orders_events ON orders;
CREATE TRIGGER orders_events AFTER INSERT OR UPDATE OF status, payment_state, rider_id ON orders
  FOR EACH ROW EXECUTE FUNCTION record_order_event();
