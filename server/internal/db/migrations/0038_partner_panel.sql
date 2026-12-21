-- 0038: the restaurant's own website (/partner).
--   * A restaurant can show its logo. It is one of the team's own uploads, made public like a dish photo.
--   * Order history is read by restaurant and the day the order was placed.
-- Adding a column with a constant default and building a small index do not hold a long lock.

ALTER TABLE restaurants
  ADD COLUMN IF NOT EXISTS logo_file TEXT NOT NULL DEFAULT '' CHECK (char_length(logo_file) <= 64);

CREATE INDEX IF NOT EXISTS food_orders_restaurant_placed_idx ON food_orders (restaurant_id, number DESC) WHERE placed_at IS NOT NULL;
