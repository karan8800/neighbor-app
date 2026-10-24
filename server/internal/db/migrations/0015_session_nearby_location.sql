-- Foreground discovery is private to one login. Saved public profile locations and
-- the immutable pickup/delivery snapshots on posts and trips are not changed.
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS nearby_mode TEXT NOT NULL DEFAULT 'auto' CHECK (nearby_mode IN ('auto', 'manual'));
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS nearby_loc geography(Point,4326);
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS nearby_area TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS nearby_revision BIGINT NOT NULL DEFAULT 0 CHECK (nearby_revision >= 0);
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS nearby_observed_at TIMESTAMPTZ;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS nearby_updated_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS sessions_nearby_gix ON sessions USING GIST (nearby_loc) WHERE revoked_at IS NULL AND nearby_loc IS NOT NULL;
