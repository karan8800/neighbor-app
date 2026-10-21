-- Requests (bike, food, rent) that nobody was chosen for in time are closed by the server and kept
-- only as history for the person who asked. Careers: people who want to hear when hiring opens.

ALTER TABLE posts ADD COLUMN IF NOT EXISTS expired_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS posts_expired_idx ON posts (user_id, expired_at DESC) WHERE expired_at IS NOT NULL;

-- requests now get 30 minutes; ones already older than that are closed by the next sweep
UPDATE posts SET expires_at = LEAST(expires_at, created_at + interval '30 minutes')
WHERE status = 'open' AND kind IN ('bike', 'food', 'rent');

ALTER TABLE users ADD COLUMN IF NOT EXISTS career_notify_at TIMESTAMPTZ;
