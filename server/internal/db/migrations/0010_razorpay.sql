-- Online payments through Razorpay Route.
-- A person who receives money (seller, cook, rider, lender) adds a payout account (UPI or bank);
-- Razorpay creates a "linked account" for them. A buyer pays the order online; Razorpay sends the
-- price minus Neighbor's commission to that linked account.
ALTER TABLE payments DROP CONSTRAINT IF EXISTS payments_method_check;
ALTER TABLE payments ADD CONSTRAINT payments_method_check CHECK (method IN ('cash', 'upi', 'razorpay'));

ALTER TABLE users ADD COLUMN IF NOT EXISTS rzp_account TEXT NOT NULL DEFAULT '';   -- acc_...
ALTER TABLE users ADD COLUMN IF NOT EXISTS rzp_status TEXT NOT NULL DEFAULT '';    -- Razorpay's product activation status
ALTER TABLE users ADD COLUMN IF NOT EXISTS rzp_dest TEXT NOT NULL DEFAULT '';      -- where money goes, masked: "UPI ra***@okhdfc" / "Bank ••56"
ALTER TABLE users ADD COLUMN IF NOT EXISTS rzp_name TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS rzp_checked_at TIMESTAMPTZ;

CREATE TABLE IF NOT EXISTS rzp_orders (
  order_id    TEXT PRIMARY KEY,                 -- order_... from Razorpay
  post_id     BIGINT NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
  payer_id    BIGINT NOT NULL REFERENCES users(id),
  payee_id    BIGINT NOT NULL REFERENCES users(id),
  amount      INTEGER NOT NULL,                 -- rupees the payer pays
  commission  INTEGER NOT NULL,                 -- rupees Neighbor keeps
  transfer    INTEGER NOT NULL,                 -- rupees sent to the payee's linked account
  status      TEXT NOT NULL DEFAULT 'created',  -- created | paid
  payment_id  TEXT NOT NULL DEFAULT '',
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  paid_at     TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS rzp_orders_post_idx ON rzp_orders (post_id);
