-- Chat attachments (photos, PDFs, voice notes), marketplace listings with photos and a bill,
-- and file storage inside the database so files survive redeploys on hosts with a temporary disk.

ALTER TABLE uploads ADD COLUMN IF NOT EXISTS name TEXT NOT NULL DEFAULT '';
ALTER TABLE uploads ADD COLUMN IF NOT EXISTS dur_s INTEGER NOT NULL DEFAULT 0 CHECK (dur_s BETWEEN 0 AND 600);
-- files that were uploaded but never attached to anything are cleaned up after a day;
-- everything uploaded before this migration counts as attached
ALTER TABLE uploads ADD COLUMN IF NOT EXISTS used BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE uploads ALTER COLUMN used SET DEFAULT FALSE;
CREATE INDEX IF NOT EXISTS uploads_unused_idx ON uploads (created_at) WHERE NOT used;
CREATE INDEX IF NOT EXISTS uploads_user_idx ON uploads (user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS upload_data (
  id    TEXT PRIMARY KEY REFERENCES uploads(id) ON DELETE CASCADE,
  data  BYTEA NOT NULL
);

-- a message can carry one file; the text is then optional
ALTER TABLE messages ADD COLUMN IF NOT EXISTS att TEXT REFERENCES uploads(id);
ALTER TABLE messages DROP CONSTRAINT IF EXISTS messages_body_check;
ALTER TABLE messages ADD CONSTRAINT messages_body_check CHECK (char_length(body) <= 500 AND (char_length(body) >= 1 OR att IS NOT NULL));
CREATE INDEX IF NOT EXISTS messages_att_idx ON messages (att) WHERE att IS NOT NULL;

-- marketplace bill/invoice lookups (who may open it)
CREATE INDEX IF NOT EXISTS posts_bill_idx ON posts ((extra->>'bill')) WHERE kind = 'sell' AND extra ? 'bill';
