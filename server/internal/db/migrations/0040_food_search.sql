-- 0040: spelling-forgiving, Hinglish-aware, indexed search for Food Gallery and autocomplete.
--   * Uses pg_trgm (already enabled in 0020_shops_products.sql) — zero third-party search service or tracker.
--   * Tags stay in server-written search_key (not inside generated search) because array_to_string is not immutable.
--   * Partial GIN indexes keep live dish and restaurant lookups fast as menus grow.

ALTER TABLE restaurants ADD COLUMN IF NOT EXISTS search_key TEXT NOT NULL DEFAULT '';
ALTER TABLE restaurants ADD COLUMN IF NOT EXISTS skey TSVECTOR
  GENERATED ALWAYS AS (to_tsvector('simple', search_key)) STORED;

CREATE INDEX IF NOT EXISTS restaurants_name_trgm
  ON restaurants USING GIN (lower(name) gin_trgm_ops)
  WHERE archived_at IS NULL;
CREATE INDEX IF NOT EXISTS restaurants_skey_gin
  ON restaurants USING GIN (skey)
  WHERE status = 'live' AND archived_at IS NULL;
CREATE INDEX IF NOT EXISTS restaurants_skey_trgm
  ON restaurants USING GIN (search_key gin_trgm_ops)
  WHERE status = 'live' AND archived_at IS NULL;

ALTER TABLE menu_items ADD COLUMN IF NOT EXISTS search_key TEXT NOT NULL DEFAULT '';
ALTER TABLE menu_items ADD COLUMN IF NOT EXISTS search TSVECTOR
  GENERATED ALWAYS AS (
    setweight(to_tsvector('simple', coalesce(name, '')), 'A') ||
    setweight(to_tsvector('simple', coalesce(description, '')), 'C')
  ) STORED;
ALTER TABLE menu_items ADD COLUMN IF NOT EXISTS skey TSVECTOR
  GENERATED ALWAYS AS (to_tsvector('simple', search_key)) STORED;

CREATE INDEX IF NOT EXISTS menu_items_search_gin
  ON menu_items USING GIN (search)
  WHERE archived_at IS NULL;
CREATE INDEX IF NOT EXISTS menu_items_skey_gin
  ON menu_items USING GIN (skey)
  WHERE archived_at IS NULL;
CREATE INDEX IF NOT EXISTS menu_items_name_trgm
  ON menu_items USING GIN (lower(name) gin_trgm_ops)
  WHERE archived_at IS NULL;
CREATE INDEX IF NOT EXISTS menu_items_skey_trgm
  ON menu_items USING GIN (search_key gin_trgm_ops)
  WHERE archived_at IS NULL;

-- Backfill existing rows using the same Hinglish folding as Go's normWord.
UPDATE restaurants
SET search_key = btrim(regexp_replace(
  regexp_replace(
    replace(replace(replace(replace(replace(replace(
      regexp_replace(lower(name), '[^[:alnum:] ]+', ' ', 'g'),
      'oo', 'u'), 'ee', 'i'), 'ph', 'f'), 'w', 'v'), 'q', 'k'), 'z', 'j'),
    '(.)\1+', '\1', 'g'
  ),
  '\s+', ' ', 'g'
))
WHERE search_key = '';

UPDATE menu_items i
SET search_key = btrim(regexp_replace(
  regexp_replace(
    replace(replace(replace(replace(replace(replace(
      regexp_replace(lower(
        coalesce(i.name, '') || ' ' ||
        coalesce(array_to_string(i.tags, ' '), '') || ' ' ||
        coalesce(i.description, '')
      ), '[^[:alnum:] ]+', ' ', 'g'),
      'oo', 'u'), 'ee', 'i'), 'ph', 'f'), 'w', 'v'), 'q', 'k'), 'z', 'j'),
    '(.)\1+', '\1', 'g'
  ),
  '\s+', ' ', 'g'
))
WHERE search_key = '';
