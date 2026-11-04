-- Shops and their products: the neighbourhood bazaar on the home page (Blinkit/Flipkart style).
-- Any user can open one shop. Products are found by name (full text + typo-tolerant trigram) among
-- shops within a few km of the customer's current point. Prices are whole rupees, kept separately
-- from the MRP. Nothing is hard-deleted: shops pause/close and products are hidden.

CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE TABLE IF NOT EXISTS shops (
  id            BIGSERIAL PRIMARY KEY,
  public_id     TEXT UNIQUE NOT NULL,
  owner_id      BIGINT NOT NULL UNIQUE REFERENCES users(id),           -- one shop per account for now
  name          TEXT NOT NULL CHECK (char_length(name) BETWEEN 2 AND 60),
  about         TEXT NOT NULL DEFAULT '' CHECK (char_length(about) <= 300),
  category      TEXT NOT NULL,
  area          TEXT NOT NULL DEFAULT '',
  address       TEXT NOT NULL DEFAULT '' CHECK (char_length(address) <= 200),
  loc           GEOGRAPHY(POINT, 4326) NOT NULL,
  hours         TEXT NOT NULL DEFAULT '' CHECK (char_length(hours) <= 60),
  logo          TEXT NOT NULL DEFAULT '',                               -- upload id
  is_open       BOOLEAN NOT NULL DEFAULT TRUE,                          -- the seller's "open now" switch
  status        TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'closed', 'hidden')), -- hidden = by admin
  verification  TEXT NOT NULL DEFAULT 'unverified' CHECK (verification IN ('unverified', 'pending', 'verified', 'rejected')),
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS shops_loc_gix ON shops USING GIST (loc) WHERE status = 'active';
CREATE INDEX IF NOT EXISTS shops_name_trgm ON shops USING GIN (lower(name) gin_trgm_ops);

CREATE TABLE IF NOT EXISTS products (
  id            BIGSERIAL PRIMARY KEY,
  public_id     TEXT UNIQUE NOT NULL,
  shop_id       BIGINT NOT NULL REFERENCES shops(id),
  name          TEXT NOT NULL CHECK (char_length(name) BETWEEN 2 AND 80),
  brand         TEXT NOT NULL DEFAULT '' CHECK (char_length(brand) <= 40),
  details       TEXT NOT NULL DEFAULT '' CHECK (char_length(details) <= 600),
  category      TEXT NOT NULL,
  unit          TEXT NOT NULL DEFAULT '' CHECK (char_length(unit) <= 24),  -- "1 kg", "500 ml", "1 piece"
  price         INTEGER NOT NULL CHECK (price BETWEEN 1 AND 500000),       -- selling price, rupees
  mrp           INTEGER CHECK (mrp IS NULL OR mrp BETWEEN 1 AND 500000),   -- printed price, if higher
  stock         INTEGER CHECK (stock IS NULL OR stock BETWEEN 0 AND 100000), -- NULL = not tracked
  in_stock      BOOLEAN NOT NULL DEFAULT TRUE,                             -- the seller's on/off switch
  photos        TEXT[] NOT NULL DEFAULT '{}',
  status        TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'removed', 'hidden')),
  search        TSVECTOR GENERATED ALWAYS AS (
                  setweight(to_tsvector('simple', coalesce(name, '')), 'A') ||
                  setweight(to_tsvector('simple', coalesce(brand, '')), 'B') ||
                  setweight(to_tsvector('simple', coalesce(category, '')), 'C') ||
                  setweight(to_tsvector('simple', coalesce(details, '')), 'D')) STORED,
  -- name/brand/category in a spelling-forgiving form written by the server ("aata", "atta" -> "ata";
  -- "doodh", "dudh" -> "dudh"), so Hinglish spellings find each other
  search_key    TEXT NOT NULL DEFAULT '',
  skey          TSVECTOR GENERATED ALWAYS AS (to_tsvector('simple', search_key)) STORED,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS products_shop_idx ON products (shop_id, status, id DESC);
CREATE INDEX IF NOT EXISTS products_search_gin ON products USING GIN (search);
CREATE INDEX IF NOT EXISTS products_name_trgm ON products USING GIN (lower(name) gin_trgm_ops);
CREATE INDEX IF NOT EXISTS products_skey_gin ON products USING GIN (skey);
CREATE INDEX IF NOT EXISTS products_search_key_trgm ON products USING GIN (search_key gin_trgm_ops);
CREATE INDEX IF NOT EXISTS products_category_idx ON products (category) WHERE status = 'active';
