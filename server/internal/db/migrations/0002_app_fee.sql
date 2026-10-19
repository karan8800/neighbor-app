-- Per-order app fee: the earner taps "Pay app fee" after the order is complete.
ALTER TABLE payments ADD COLUMN IF NOT EXISTS fee_paid_at TIMESTAMPTZ;
ALTER TABLE payments ADD COLUMN IF NOT EXISTS fee_ref TEXT NOT NULL DEFAULT '';
