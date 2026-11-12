-- NeighborDoor stores ("SP1"): a dark store made of real shops that stand next to each other. The owner
-- forms them in the admin panel; a customer is served by the nearest active store, and one rider collects
-- an order from that store's shops. A shop is in one store at most.

CREATE SEQUENCE IF NOT EXISTS store_no START 1;

CREATE TABLE IF NOT EXISTS stores (
  id          BIGSERIAL PRIMARY KEY,
  number      BIGINT UNIQUE NOT NULL DEFAULT nextval('store_no'),          -- shown as SP1
  name        TEXT NOT NULL CHECK (char_length(name) BETWEEN 2 AND 60),     -- "HSR 27th Main"
  area        TEXT NOT NULL DEFAULT '' CHECK (char_length(area) <= 80),
  loc         GEOGRAPHY(POINT, 4326) NOT NULL,                              -- the centre; shops stand within 1 km
  serve_m     INTEGER NOT NULL DEFAULT 3000 CHECK (serve_m BETWEEN 1000 AND 5000), -- customers it delivers to
  status      TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'paused')),
  created_by  BIGINT REFERENCES users(id),
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER SEQUENCE store_no OWNED BY stores.number;
CREATE INDEX IF NOT EXISTS stores_loc_gix ON stores USING GIST (loc) WHERE status = 'active';

-- every shop row is NULL here, so adding the column is instant and checking its foreign key is a quick scan
ALTER TABLE shops ADD COLUMN IF NOT EXISTS store_id BIGINT REFERENCES stores(id);
CREATE INDEX IF NOT EXISTS shops_store_idx ON shops (store_id) WHERE store_id IS NOT NULL;
