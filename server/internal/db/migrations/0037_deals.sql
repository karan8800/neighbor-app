-- Deals: food at a lower price (docs/designs/food-deals.md).
--
-- Design notes
--   * One table for every kind of deal. `cancelled` is the packed food of an order its customer cancelled
--     after the restaurant accepted; `closing` (a restaurant's closing-time offer) comes with the partner panel.
--     A new kind adds a value to the CHECK and a way to create the row; listing, buying and money are shared.
--   * Buying a deal makes a normal food order that points at the deal (food_orders.deal_id). A deal is "taken"
--     while such an order is waiting for payment or was paid; an unpaid order that expires frees it again.
--     Nothing has to be swept for that: it is read from the orders, under a lock on the deal row when buying.
--   * The price is never stored on the deal. It falls with time between ready_at and fresh_until, and only the
--     server knows the clock. The price a buyer pays is fixed in their order row, like every bill.
--   * origin_loc and origin_user_id say where the first order was going and who cancelled it. They exist only
--     to keep the deal away from that place and person, and are never sent to an app.
--   * The numbers that decide who may see a deal are copied onto the deal when it is made, so changing the
--     settings never changes a deal that is already running.
--   * New tables and nullable columns only: no table rewrite and no long lock.

CREATE TABLE IF NOT EXISTS deal_settings (
  id             SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
  enabled        BOOLEAN NOT NULL DEFAULT true,
  away_m         INTEGER NOT NULL DEFAULT 1000 CHECK (away_m BETWEEN 200 AND 5000),    -- never shown this close to the cancelled address
  area_pct       INTEGER NOT NULL DEFAULT 50   CHECK (area_pct BETWEEN 1 AND 100),     -- share of small areas a deal is offered in
  show_pct       INTEGER NOT NULL DEFAULT 34   CHECK (show_pct BETWEEN 1 AND 100),     -- share of customers there who are offered it
  handover_min   INTEGER NOT NULL DEFAULT 8    CHECK (handover_min BETWEEN 0 AND 30),  -- restaurant's answer + rider reaching the restaurant
  spare_min      INTEGER NOT NULL DEFAULT 5    CHECK (spare_min BETWEEN 0 AND 30),     -- food must still be good this long after arriving
  pay_minutes    INTEGER NOT NULL DEFAULT 5    CHECK (pay_minutes BETWEEN 2 AND 15),   -- a buyer's time to pay; the price is fixed meanwhile
  weekly_limit   INTEGER NOT NULL DEFAULT 3    CHECK (weekly_limit BETWEEN 1 AND 50),  -- cancelled-food deals one customer may buy in 7 days
  updated_by     BIGINT REFERENCES users(id),
  updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO deal_settings (id) VALUES (1) ON CONFLICT (id) DO NOTHING;

-- How long a dish keeps after it is ready, in minutes. NULL = the server guesses from the dish's name;
-- 0 = never resell this dish.
ALTER TABLE menu_items
  ADD COLUMN IF NOT EXISTS keeps_minutes INTEGER CHECK (keeps_minutes BETWEEN 0 AND 600);

CREATE TABLE IF NOT EXISTS deals (
  id               BIGSERIAL PRIMARY KEY,
  public_id        TEXT UNIQUE NOT NULL,
  kind             TEXT NOT NULL CHECK (kind IN ('cancelled', 'closing')),
  restaurant_id    BIGINT NOT NULL REFERENCES restaurants(id),
  source_order_id  BIGINT UNIQUE REFERENCES food_orders(id),       -- the cancelled order whose food this is
  origin_user_id   BIGINT REFERENCES users(id),
  origin_loc       GEOGRAPHY(POINT, 4326),
  seed             BIGINT NOT NULL,                                -- secret; decides by chance who is offered the deal
  menu_total_paise BIGINT NOT NULL CHECK (menu_total_paise > 0),   -- the food at its real menu price
  qty_total        INTEGER NOT NULL DEFAULT 1 CHECK (qty_total BETWEEN 1 AND 500),
  ready_at         TIMESTAMPTZ NOT NULL,                           -- the price clock starts here
  fresh_until      TIMESTAMPTZ NOT NULL,                           -- after this the food is not sold
  away_m           INTEGER NOT NULL,
  area_pct         INTEGER NOT NULL,
  show_pct         INTEGER NOT NULL,
  ended_at         TIMESTAMPTZ,                                    -- staff or the restaurant stopped it early
  end_reason       TEXT NOT NULL DEFAULT '' CHECK (char_length(end_reason) <= 200),
  created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  CONSTRAINT deals_keeps CHECK (fresh_until > ready_at),
  CONSTRAINT deals_cancelled_has_origin CHECK (kind <> 'cancelled'
    OR (source_order_id IS NOT NULL AND origin_user_id IS NOT NULL AND origin_loc IS NOT NULL AND qty_total = 1))
);
CREATE INDEX IF NOT EXISTS deals_live_idx ON deals (fresh_until) WHERE ended_at IS NULL;
CREATE INDEX IF NOT EXISTS deals_origin_user_idx ON deals (origin_user_id);

ALTER TABLE food_orders
  ADD COLUMN IF NOT EXISTS deal_id BIGINT REFERENCES deals(id);
CREATE INDEX IF NOT EXISTS food_orders_deal_idx ON food_orders (deal_id) WHERE deal_id IS NOT NULL;
