-- Verified delivered-order reels (max 30s), restaurant promo reels, dish/restaurant share referral links,
-- and creator commissions unlocked only after the restaurant's payout is marked paid.

DO $$
DECLARE r RECORD;
BEGIN
  FOR r IN
    SELECT conname FROM pg_constraint
    WHERE conrelid = 'reels'::regclass AND contype = 'c'
      AND pg_get_constraintdef(oid) LIKE '%item_id IS NULL%'
  LOOP
    EXECUTE 'ALTER TABLE reels DROP CONSTRAINT ' || quote_ident(r.conname);
  END LOOP;
END $$;

ALTER TABLE reels
  ADD COLUMN IF NOT EXISTS source TEXT NOT NULL DEFAULT 'customer',
  ADD COLUMN IF NOT EXISTS source_order_id BIGINT REFERENCES food_orders(id);

DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'reels'::regclass AND conname = 'reels_source_check') THEN
    ALTER TABLE reels ADD CONSTRAINT reels_source_check CHECK (source IN ('customer', 'restaurant'));
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'reels'::regclass AND conname = 'reels_item_rest_check') THEN
    ALTER TABLE reels ADD CONSTRAINT reels_item_rest_check CHECK (item_id IS NULL OR restaurant_id IS NOT NULL);
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'reels'::regclass AND conname = 'reels_rest_source_check') THEN
    ALTER TABLE reels ADD CONSTRAINT reels_rest_source_check CHECK (source = 'customer' OR restaurant_id IS NOT NULL);
  END IF;
END $$;

CREATE UNIQUE INDEX IF NOT EXISTS reels_source_order_uniq
  ON reels (source_order_id) WHERE source_order_id IS NOT NULL AND status <> 'removed';

CREATE INDEX IF NOT EXISTS reels_restaurant_idx
  ON reels (restaurant_id, id DESC) WHERE restaurant_id IS NOT NULL AND status <> 'removed';

ALTER TABLE users
  ADD COLUMN IF NOT EXISTS ref_code TEXT UNIQUE;

ALTER TABLE food_orders
  ADD COLUMN IF NOT EXISTS source_reel_id BIGINT REFERENCES reels(id),
  ADD COLUMN IF NOT EXISTS source_share_user_id BIGINT REFERENCES users(id),
  ADD COLUMN IF NOT EXISTS source_share_kind TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS restaurant_paid_out_at TIMESTAMPTZ;

DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'food_orders'::regclass AND conname = 'food_orders_share_kind_check') THEN
    ALTER TABLE food_orders ADD CONSTRAINT food_orders_share_kind_check
      CHECK (source_share_kind IN ('', 'reel', 'dish', 'restaurant'));
  END IF;
END $$;

CREATE INDEX IF NOT EXISTS food_orders_rest_payout_idx
  ON food_orders (restaurant_id) WHERE status = 'delivered' AND restaurant_paid_out_at IS NULL;

CREATE TABLE IF NOT EXISTS creator_commissions (
  id                     BIGSERIAL PRIMARY KEY,
  order_id               BIGINT UNIQUE NOT NULL REFERENCES food_orders(id),
  creator_id             BIGINT NOT NULL REFERENCES users(id),
  restaurant_id          BIGINT NOT NULL REFERENCES restaurants(id),
  reel_id                BIGINT REFERENCES reels(id),
  source                 TEXT NOT NULL CHECK (source IN ('reel', 'share_dish', 'share_restaurant')),
  amount_paise           BIGINT NOT NULL CHECK (amount_paise > 0),
  status                 TEXT NOT NULL DEFAULT 'pending_restaurant_payout'
                         CHECK (status IN ('pending_restaurant_payout', 'eligible', 'paid', 'reversed')),
  restaurant_paid_out_at TIMESTAMPTZ,
  paid_at                TIMESTAMPTZ,
  paid_by                BIGINT REFERENCES users(id),
  created_at             TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at             TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS creator_commissions_creator_idx
  ON creator_commissions (creator_id, id DESC);
CREATE INDEX IF NOT EXISTS creator_commissions_rest_pending_idx
  ON creator_commissions (restaurant_id) WHERE status = 'pending_restaurant_payout';
