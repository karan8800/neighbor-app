-- When an order was completed (for the order history / bill).
ALTER TABLE posts ADD COLUMN IF NOT EXISTS done_at TIMESTAMPTZ;
UPDATE posts SET done_at = updated_at WHERE status = 'done' AND done_at IS NULL;
