-- Food v1: reels, short food videos (docs/designs/food-delivery-v1.md §9; owner design sections F and H).
--
-- Design notes
--   * The video itself is NOT in PostgreSQL. It lives in a private S3-compatible bucket (Cloudflare R2) and this
--     table keeps only where it is (object_key) and what the server allowed (bytes, duration). The phone uploads
--     and plays through short-lived signed links made by the server.
--   * One row per reel, one status column:
--       uploading -> review -> live            the normal path; staff look at every reel before it is public
--                    review -> rejected        staff said no (status_reason is shown to the author)
--       anything  -> removed                   the author deleted it, staff took it down, or the upload never came
--     Rows are never deleted (soft delete). The heavy part, the video object, is deleted from the bucket once
--     purge_after has passed; object_deleted_at records that it is gone.
--   * A new, empty table: creating it and its indexes takes no time and locks nothing that is in use.

CREATE TABLE IF NOT EXISTS reels (
  id                 BIGSERIAL PRIMARY KEY,
  public_id          TEXT UNIQUE NOT NULL,
  user_id            BIGINT NOT NULL REFERENCES users(id),
  -- the dish this reel shows, so a viewer can order it; restaurant_id is the dish's restaurant, kept beside it
  -- so the feed does not need the menu to know whose kitchen a reel belongs to
  item_id            BIGINT REFERENCES menu_items(id),
  restaurant_id      BIGINT REFERENCES restaurants(id),
  caption            TEXT NOT NULL DEFAULT '' CHECK (char_length(caption) <= 300),
  object_key         TEXT UNIQUE NOT NULL,
  -- the limits that matter are in Go (reelMaxBytes, reelMaxMs); these only stop nonsense
  bytes              BIGINT NOT NULL CHECK (bytes BETWEEN 1 AND 209715200),
  duration_ms        INTEGER NOT NULL CHECK (duration_ms BETWEEN 1 AND 600000),
  status             TEXT NOT NULL DEFAULT 'uploading' CHECK (status IN ('uploading', 'review', 'live', 'rejected', 'removed')),
  status_reason      TEXT NOT NULL DEFAULT '' CHECK (char_length(status_reason) <= 300),
  reviewed_by        BIGINT REFERENCES users(id),
  reviewed_at        TIMESTAMPTZ,
  published_at       TIMESTAMPTZ,
  removed_at         TIMESTAMPTZ,
  purge_after        TIMESTAMPTZ,
  object_deleted_at  TIMESTAMPTZ,
  created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
  CHECK ((item_id IS NULL) = (restaurant_id IS NULL))
);
-- the public feed: newest first, keyset pages on id
CREATE INDEX IF NOT EXISTS reels_live_idx ON reels (id DESC) WHERE status = 'live';
-- "my reels" and the per-person limit on reels that are waiting
CREATE INDEX IF NOT EXISTS reels_user_idx ON reels (user_id, id DESC) WHERE status <> 'removed';
-- the staff review queue, oldest first
CREATE INDEX IF NOT EXISTS reels_review_idx ON reels (id) WHERE status = 'review';
-- the sweep: uploads that never arrived, and videos whose time in the bucket is over
CREATE INDEX IF NOT EXISTS reels_uploading_idx ON reels (created_at) WHERE status = 'uploading';
CREATE INDEX IF NOT EXISTS reels_purge_idx ON reels (purge_after) WHERE purge_after IS NOT NULL AND object_deleted_at IS NULL;
