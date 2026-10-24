-- A checkout belongs to one accepted deal, including when the same helper is chosen again.
-- Leave legacy snapshots NULL: their original deal cannot be proved. New checkouts are required.
ALTER TABLE rzp_orders ADD COLUMN IF NOT EXISTS deal_at TIMESTAMPTZ;

-- Captures from an obsolete checkout or after another payment require manual reconciliation.
-- Keep every provider payment id, even if another capture already settled the order.
CREATE TABLE IF NOT EXISTS rzp_payment_reviews (
  payment_id TEXT PRIMARY KEY,
  -- Independent snapshots survive normal expired-post cleanup without blocking that cleanup.
  order_id TEXT NOT NULL,
  post_id BIGINT NOT NULL,
  post_public_id TEXT NOT NULL,
  payer_id BIGINT NOT NULL,
  payee_id BIGINT NOT NULL,
  amount INTEGER NOT NULL,
  reason TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  resolved_at TIMESTAMPTZ,
  resolution_note TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS rzp_payment_reviews_pending_idx ON rzp_payment_reviews(created_at) WHERE resolved_at IS NULL;
CREATE INDEX IF NOT EXISTS rzp_payment_reviews_post_idx ON rzp_payment_reviews(post_id) WHERE resolved_at IS NULL;
