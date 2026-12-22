-- 0039: promo, sponsor and affiliate banners for the food home screen.
--   * Managed from /ops (no app update needed to add, reorder, schedule or turn off banners).
--   * First-party impressions and clicks are tracked here without third-party trackers.
--   * Soft delete via archived_at keeps campaign history and billing notes intact.

CREATE TABLE IF NOT EXISTS food_banners (
  id             BIGSERIAL PRIMARY KEY,
  public_id      TEXT UNIQUE NOT NULL,
  title          TEXT NOT NULL CHECK (char_length(btrim(title)) BETWEEN 2 AND 80),
  subtitle       TEXT NOT NULL DEFAULT '' CHECK (char_length(subtitle) <= 120),
  badge          TEXT NOT NULL DEFAULT 'none'
                 CHECK (badge IN ('none', 'ad', 'sponsored', 'affiliate', 'new', 'featured')),
  image_id       TEXT NOT NULL CHECK (char_length(image_id) BETWEEN 1 AND 64),
  action_type    TEXT NOT NULL DEFAULT 'none'
                 CHECK (action_type IN ('none', 'restaurant', 'dish', 'deals', 'url')),
  action_target  TEXT NOT NULL DEFAULT '' CHECK (char_length(action_target) <= 500),
  sponsor_name   TEXT NOT NULL DEFAULT '' CHECK (char_length(sponsor_name) <= 80),
  fee_paise      BIGINT NOT NULL DEFAULT 0 CHECK (fee_paise BETWEEN 0 AND 1000000000),
  loc            GEOGRAPHY(POINT, 4326),
  radius_m       INTEGER CHECK (radius_m IS NULL OR radius_m BETWEEN 500 AND 100000),
  priority       INTEGER NOT NULL DEFAULT 0 CHECK (priority BETWEEN -100 AND 1000),
  starts_at      TIMESTAMPTZ,
  ends_at        TIMESTAMPTZ,
  enabled        BOOLEAN NOT NULL DEFAULT true,
  impressions    BIGINT NOT NULL DEFAULT 0 CHECK (impressions >= 0),
  clicks         BIGINT NOT NULL DEFAULT 0 CHECK (clicks >= 0),
  created_by     BIGINT REFERENCES users(id),
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  archived_at    TIMESTAMPTZ,
  CHECK ((loc IS NULL) = (radius_m IS NULL)),
  CHECK (starts_at IS NULL OR ends_at IS NULL OR ends_at > starts_at),
  CHECK (action_type <> 'url' OR action_target ~ '^https://')
);

CREATE INDEX IF NOT EXISTS food_banners_active_idx
  ON food_banners (priority DESC, id DESC)
  WHERE enabled AND archived_at IS NULL;

CREATE INDEX IF NOT EXISTS food_banners_active_gix
  ON food_banners USING GIST (loc)
  WHERE enabled AND archived_at IS NULL AND loc IS NOT NULL;

-- Daily totals per banner (India IST day) for sponsor reports and billing proof.
CREATE TABLE IF NOT EXISTS food_banner_daily_stats (
  banner_id    BIGINT NOT NULL REFERENCES food_banners(id),
  day          DATE NOT NULL,
  impressions  INTEGER NOT NULL DEFAULT 0 CHECK (impressions >= 0),
  clicks       INTEGER NOT NULL DEFAULT 0 CHECK (clicks >= 0),
  PRIMARY KEY (banner_id, day)
);
