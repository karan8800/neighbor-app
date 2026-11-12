-- The NeighborDoor catalogue: staff list each product once, with one fixed price for customers and the shop's
-- share, then give it to shops. A shop's copy is an ordinary products row (catalog_id set), so the bazaar,
-- cart and orders keep working; the server keeps the copies in step with the catalogue.

CREATE TABLE IF NOT EXISTS catalog_items (
  id          BIGSERIAL PRIMARY KEY,
  public_id   TEXT UNIQUE NOT NULL,
  name        TEXT NOT NULL CHECK (char_length(name) BETWEEN 2 AND 80),
  brand       TEXT NOT NULL DEFAULT '' CHECK (char_length(brand) <= 40),
  details     TEXT NOT NULL DEFAULT '' CHECK (char_length(details) <= 600),
  category    TEXT NOT NULL,
  unit        TEXT NOT NULL DEFAULT '' CHECK (char_length(unit) <= 24),
  price       INTEGER NOT NULL CHECK (price BETWEEN 1 AND 500000),             -- what the customer pays
  shop_price  INTEGER NOT NULL CHECK (shop_price >= 1 AND shop_price <= price), -- the shop's share of it
  mrp         INTEGER CHECK (mrp IS NULL OR (mrp >= price AND mrp <= 500000)),
  photos      TEXT[] NOT NULL DEFAULT '{}',
  status      TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'hidden')),
  search_key  TEXT NOT NULL DEFAULT '',                                      -- written by the server (Hinglish-forgiving)
  created_by  BIGINT REFERENCES users(id),
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS catalog_items_name_trgm ON catalog_items USING GIN (lower(name) gin_trgm_ops);
CREATE INDEX IF NOT EXISTS catalog_items_key_trgm ON catalog_items USING GIN (search_key gin_trgm_ops);
CREATE INDEX IF NOT EXISTS catalog_items_category_idx ON catalog_items (category, id DESC);

-- new nullable columns without defaults: no table rewrite
ALTER TABLE products ADD COLUMN IF NOT EXISTS catalog_id BIGINT REFERENCES catalog_items(id);
ALTER TABLE products ADD COLUMN IF NOT EXISTS shop_price INTEGER;
DO $$ BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'products_shop_price_check') THEN
    ALTER TABLE products ADD CONSTRAINT products_shop_price_check CHECK (shop_price IS NULL OR (shop_price >= 1 AND shop_price <= price));
  END IF;
END $$;
CREATE UNIQUE INDEX IF NOT EXISTS products_shop_catalog_key ON products (shop_id, catalog_id) WHERE catalog_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS products_catalog_idx ON products (catalog_id) WHERE catalog_id IS NOT NULL;

-- Every order keeps the money breakdown of catalogue lines as it was at order time: the shop's share per line
-- (NULL = the shop's own product, the shop gets the whole price) and NeighborDoor's margin for the order.
ALTER TABLE order_items ADD COLUMN IF NOT EXISTS shop_price INTEGER;
ALTER TABLE orders ADD COLUMN IF NOT EXISTS catalog_margin INTEGER NOT NULL DEFAULT 0;
DO $$ BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'order_items_shop_price_check') THEN
    ALTER TABLE order_items ADD CONSTRAINT order_items_shop_price_check CHECK (shop_price IS NULL OR (shop_price >= 1 AND shop_price <= price));
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'orders_catalog_margin_check') THEN
    ALTER TABLE orders ADD CONSTRAINT orders_catalog_margin_check CHECK (catalog_margin >= 0);
  END IF;
END $$;
