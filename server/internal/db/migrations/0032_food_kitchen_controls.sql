-- Food v1, plan 3b: what a kitchen can do to a placed order besides accept and reject
-- (docs/designs/food-delivery-v1.md §7.4 "One item unavailable", §8.1, §8.2).

-- how long the customer has to choose when a dish cannot be made
ALTER TABLE food_settings
  ADD COLUMN IF NOT EXISTS item_choice_minutes INTEGER NOT NULL DEFAULT 3 CHECK (item_choice_minutes BETWEEN 1 AND 15);

ALTER TABLE food_orders
  ADD COLUMN IF NOT EXISTS hold_until    TIMESTAMPTZ,                                              -- waiting for the customer's choice until then
  ADD COLUMN IF NOT EXISTS removed_paise BIGINT NOT NULL DEFAULT 0 CHECK (removed_paise >= 0),     -- dishes taken off the bill, with their tax
  ADD COLUMN IF NOT EXISTS extended_min  INTEGER NOT NULL DEFAULT 0 CHECK (extended_min IN (0, 5, 10)); -- extra time the kitchen asked for, once

-- The bill columns of an order shrink when a dish is taken off, and that part is refunded at once. The
-- customer paid to_pay_paise + removed_paise, so that is the most that can ever go back.
ALTER TABLE food_orders DROP CONSTRAINT IF EXISTS food_orders_refund_within_paid;
ALTER TABLE food_orders ADD CONSTRAINT food_orders_refund_within_paid
  CHECK (refunded_paise <= to_pay_paise + removed_paise) NOT VALID;
ALTER TABLE food_orders VALIDATE CONSTRAINT food_orders_refund_within_paid;

CREATE INDEX IF NOT EXISTS food_orders_hold_idx ON food_orders (hold_until) WHERE status = 'placed' AND hold_until IS NOT NULL;

-- Lines the kitchen could not make. food_order_items stays append-only: a removal is its own row.
CREATE TABLE IF NOT EXISTS food_order_item_removals (
  id             BIGSERIAL PRIMARY KEY,
  order_id       BIGINT NOT NULL REFERENCES food_orders(id),
  order_item_id  BIGINT NOT NULL UNIQUE REFERENCES food_order_items(id),
  by_user        BIGINT NOT NULL REFERENCES users(id),
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS food_order_item_removals_order_idx ON food_order_item_removals (order_id);
DROP TRIGGER IF EXISTS food_order_item_removals_append_only ON food_order_item_removals;
CREATE TRIGGER food_order_item_removals_append_only BEFORE UPDATE OR DELETE ON food_order_item_removals
  FOR EACH ROW EXECUTE FUNCTION append_only();
DROP TRIGGER IF EXISTS food_order_item_removals_no_truncate ON food_order_item_removals;
CREATE TRIGGER food_order_item_removals_no_truncate BEFORE TRUNCATE ON food_order_item_removals
  FOR EACH STATEMENT EXECUTE FUNCTION append_only();
