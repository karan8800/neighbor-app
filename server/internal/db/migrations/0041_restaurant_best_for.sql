-- 0041: staff-curated "Best for ..." specialty line shown on Home restaurant cards.
--   * Edited only from /ops (manage_restaurants permission, audited) so claims stay trustworthy.
--   * Empty string hides the badge cleanly; forward-only with IF NOT EXISTS.

ALTER TABLE restaurants
  ADD COLUMN IF NOT EXISTS best_for TEXT NOT NULL DEFAULT '' CHECK (char_length(best_for) <= 50);
