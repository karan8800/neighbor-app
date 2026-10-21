-- Home food listings: neighbours post what they cooked, with photos, items and prices.
ALTER TABLE posts DROP CONSTRAINT IF EXISTS posts_kind_check;
ALTER TABLE posts ADD CONSTRAINT posts_kind_check CHECK (kind IN ('bike', 'food', 'rent', 'sell', 'dish'));
-- Photos attached to a listing can be seen by any logged-in neighbour.
ALTER TABLE uploads ADD COLUMN IF NOT EXISTS public BOOLEAN NOT NULL DEFAULT FALSE;
-- Orders placed from a listing point back to it (also kept in extra for the website).
ALTER TABLE posts ADD COLUMN IF NOT EXISTS from_dish BIGINT REFERENCES posts(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS posts_from_dish_idx ON posts (from_dish) WHERE from_dish IS NOT NULL;
