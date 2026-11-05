-- One search engine for the whole app (step 2 of the marketplace plan).
--
--   * posts (food requests, home-food dishes, rent, marketplace items/services) get the same
--     spelling-forgiving search columns products already have: a generated full-text vector and a
--     server-written Hinglish key, both indexed; a trigram index on the title catches typos.
--   * search_log records what people search and how many results they got, per scope and area.
--     Zero-result searches are the owner's "what to add next" report, and the popular ones feed
--     "Popular near you". It stores no free text beyond the query itself and no coordinates.

ALTER TABLE posts ADD COLUMN IF NOT EXISTS search_key TEXT NOT NULL DEFAULT '';
ALTER TABLE posts ADD COLUMN IF NOT EXISTS search TSVECTOR
  GENERATED ALWAYS AS (
    setweight(to_tsvector('simple', coalesce(title, '')), 'A') ||
    setweight(to_tsvector('simple', coalesce(details, '')), 'C')) STORED;
ALTER TABLE posts ADD COLUMN IF NOT EXISTS skey TSVECTOR
  GENERATED ALWAYS AS (to_tsvector('simple', search_key)) STORED;
CREATE INDEX IF NOT EXISTS posts_search_gin ON posts USING GIN (search) WHERE status = 'open' AND NOT hidden;
CREATE INDEX IF NOT EXISTS posts_skey_gin ON posts USING GIN (skey) WHERE status = 'open' AND NOT hidden;
CREATE INDEX IF NOT EXISTS posts_title_trgm ON posts USING GIN (lower(title) gin_trgm_ops);

-- a plain backfill for existing posts: lower-cased words of the title, details and item names
UPDATE posts SET search_key = lower(regexp_replace(
  coalesce(title, '') || ' ' || coalesce(details, '') || ' ' ||
  coalesce((SELECT string_agg(i->>'name', ' ') FROM jsonb_array_elements(CASE WHEN jsonb_typeof(extra->'items') = 'array' THEN extra->'items' ELSE '[]'::jsonb END) i), ''),
  '[^[:alnum:] ]+', ' ', 'g'))
WHERE search_key = '';

CREATE TABLE IF NOT EXISTS search_log (
  id          BIGSERIAL PRIMARY KEY,
  scope       TEXT NOT NULL CHECK (scope IN ('bazaar', 'food', 'rent', 'market')),
  query       TEXT NOT NULL CHECK (char_length(query) BETWEEN 1 AND 80),
  normalised  TEXT NOT NULL DEFAULT '',
  results     INTEGER NOT NULL DEFAULT 0,
  area        TEXT NOT NULL DEFAULT '',   -- coarse area label, never a point
  user_id     BIGINT,                     -- for "your recent searches"; no FK so accounts can go
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS search_log_recent_idx ON search_log (scope, created_at DESC);
CREATE INDEX IF NOT EXISTS search_log_popular_idx ON search_log (scope, area, normalised, created_at DESC);
CREATE INDEX IF NOT EXISTS search_log_user_idx ON search_log (user_id, created_at DESC);
