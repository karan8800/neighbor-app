-- Account switching: one login, separate customer and business interfaces. Each session remembers
-- which side it is on; the server only allows customer actions on the customer side and business
-- actions on that business's side.
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS mode TEXT NOT NULL DEFAULT 'customer';
DO $$ BEGIN
  ALTER TABLE sessions ADD CONSTRAINT sessions_mode_check CHECK (mode IN ('customer', 'shop', 'kitchen', 'captain'));
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;
