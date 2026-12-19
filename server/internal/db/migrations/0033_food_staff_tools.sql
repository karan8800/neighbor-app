-- Food v1, plan 4a: what NeighborDoor staff need to run the day
-- (docs/designs/food-delivery-v1.md §7.4, §8.1, §8.3, §9.5).
--
-- Design notes
--   * One new table and four partial indexes. The food tables are still empty in production (the `food`
--     switch is off), so building the indexes takes no time and blocks nobody.
--   * Staff actions themselves need no new columns: an order already records who ended it (cancel_by = 'admin'),
--     every money row is in food_ledger, and every action is written to audit_log in its own transaction.

-- What staff wrote on an order: a note for the next person, or "reviewed" once a refused, not-found or failed
-- order has been looked at. Append-only: a correction is a new note.
CREATE TABLE IF NOT EXISTS food_order_notes (
  id          BIGSERIAL PRIMARY KEY,
  order_id    BIGINT NOT NULL REFERENCES food_orders(id),
  by_id       BIGINT NOT NULL REFERENCES users(id),
  kind        TEXT NOT NULL CHECK (kind IN ('note', 'reviewed')),
  body        TEXT NOT NULL CHECK (char_length(body) BETWEEN 3 AND 300),
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS food_order_notes_order_idx ON food_order_notes (order_id, id);
DROP TRIGGER IF EXISTS food_order_notes_append_only ON food_order_notes;
CREATE TRIGGER food_order_notes_append_only BEFORE UPDATE OR DELETE ON food_order_notes
  FOR EACH ROW EXECUTE FUNCTION append_only();
DROP TRIGGER IF EXISTS food_order_notes_no_truncate ON food_order_notes;
CREATE TRIGGER food_order_notes_no_truncate BEFORE TRUNCATE ON food_order_notes
  FOR EACH STATEMENT EXECUTE FUNCTION append_only();

-- The staff lists read small slices of a table that only grows: orders in progress, orders that ended in a way
-- a person must look at, and refunds Razorpay would not take.
CREATE INDEX IF NOT EXISTS food_orders_live_idx ON food_orders (id DESC)
  WHERE status IN ('placed', 'accepted', 'ready', 'picked_up', 'arrived');
CREATE INDEX IF NOT EXISTS food_orders_review_idx ON food_orders (closed_at)
  WHERE status IN ('refused', 'not_found', 'failed');
-- today's numbers and the kitchen health report read orders by when they reached the kitchen
CREATE INDEX IF NOT EXISTS food_orders_placed_idx ON food_orders (placed_at) WHERE placed_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS food_refunds_failed_idx ON food_refunds (order_id) WHERE status = 'failed';
