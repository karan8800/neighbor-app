-- An order and its retry receipt commit together, so a lost response cannot take
-- stock twice. Keep the result ID even if an administrator later deletes that
-- order: replaying the original request must never place a replacement order.
CREATE TABLE IF NOT EXISTS food_order_requests (
    buyer_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    dish_id BIGINT NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
    request_id TEXT NOT NULL CHECK (request_id ~ '^[A-Za-z0-9_-]{16,128}$'),
    request_hash BYTEA NOT NULL CHECK (octet_length(request_hash) = 32),
    order_public_id TEXT NOT NULL,
    total INTEGER NOT NULL CHECK (total > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (buyer_id, dish_id, request_id)
);
CREATE INDEX IF NOT EXISTS food_order_requests_dish_idx ON food_order_requests (dish_id);
