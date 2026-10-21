-- Push notifications: devices that want pop-ups, and an outbox the server sends from.

-- One row per phone (FCM token) or browser (Web Push subscription). A device belongs to the login
-- session that registered it: logging out or logging in on another device stops its notifications.
CREATE TABLE IF NOT EXISTS push_devices (
  id            BIGSERIAL PRIMARY KEY,
  user_id       BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  session_hash  TEXT NOT NULL,
  kind          TEXT NOT NULL CHECK (kind IN ('fcm', 'web')),
  token         TEXT NOT NULL UNIQUE,              -- FCM registration token, or the Web Push endpoint URL
  p256dh        TEXT NOT NULL DEFAULT '',          -- Web Push only: the browser's public key
  auth          TEXT NOT NULL DEFAULT '',          -- Web Push only: the browser's auth secret
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  seen_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS push_devices_user_idx ON push_devices (user_id);
CREATE INDEX IF NOT EXISTS push_devices_session_idx ON push_devices (session_hash);

-- Notifications waiting to be sent. Rows are written in the same transaction as the change they
-- announce, and an API instance claims and sends them right after (FOR UPDATE SKIP LOCKED, so
-- several instances never send one twice).
CREATE TABLE IF NOT EXISTS push_outbox (
  id          BIGSERIAL PRIMARY KEY,
  user_id     BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  kind        TEXT NOT NULL,                       -- chat | deal | news
  title       TEXT NOT NULL,
  body        TEXT NOT NULL,
  tag         TEXT NOT NULL DEFAULT '',            -- a newer notification with the same tag replaces the older one
  data        JSONB NOT NULL DEFAULT '{}'::jsonb,  -- where a tap goes: {type: chat, post, with} | {type: post, post} | {type: news}
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Web Push (VAPID) keys, created by the server on first use.
ALTER TABLE app_config ADD COLUMN IF NOT EXISTS vapid_private TEXT NOT NULL DEFAULT '';
ALTER TABLE app_config ADD COLUMN IF NOT EXISTS vapid_public TEXT NOT NULL DEFAULT '';

-- Every chat message (typed or automatic) notifies the other person in that chat, if they have a
-- device registered. Doing it in the database covers every place that writes a message.
CREATE OR REPLACE FUNCTION push_on_message() RETURNS trigger AS $$
DECLARE
  p_owner BIGINT;
  p_pub   TEXT;
  rcpt    BIGINT;
  who     TEXT;
  hid_pub TEXT;
  txt     TEXT;
  att_mime TEXT;
  att_name TEXT;
BEGIN
  SELECT user_id, public_id INTO p_owner, p_pub FROM posts WHERE id = NEW.post_id;
  IF NOT FOUND THEN
    RETURN NEW;
  END IF;
  rcpt := CASE WHEN NEW.sender_id = p_owner THEN NEW.helper_id ELSE p_owner END;
  IF rcpt IS NULL OR rcpt = NEW.sender_id THEN
    RETURN NEW;
  END IF;
  IF NOT EXISTS (SELECT 1 FROM push_devices WHERE user_id = rcpt) THEN
    RETURN NEW;
  END IF;
  SELECT COALESCE(NULLIF(name, ''), 'A neighbor') INTO who FROM users WHERE id = NEW.sender_id;
  SELECT public_id INTO hid_pub FROM users WHERE id = NEW.helper_id;
  txt := NEW.body;
  IF NEW.att IS NOT NULL THEN
    SELECT mime, name INTO att_mime, att_name FROM uploads WHERE id = NEW.att;
    IF att_mime LIKE 'image/%' THEN
      txt := '📷 Photo' || CASE WHEN NEW.body <> '' THEN ' · ' || NEW.body ELSE '' END;
    ELSIF att_mime LIKE 'audio/%' THEN
      txt := '🎤 Voice message';
    ELSIF att_mime = 'application/pdf' THEN
      txt := '📄 ' || COALESCE(NULLIF(att_name, ''), 'PDF') || CASE WHEN NEW.body <> '' THEN ' · ' || NEW.body ELSE '' END;
    END IF;
  END IF;
  INSERT INTO push_outbox (user_id, kind, title, body, tag, data)
  VALUES (rcpt, 'chat', left(COALESCE(who, 'A neighbor'), 60), left(txt, 300), 'chat-' || p_pub || '-' || hid_pub,
          jsonb_build_object('type', 'chat', 'post', p_pub, 'with', hid_pub));
  PERFORM pg_notify('neighbor_push', '');
  RETURN NEW;
END
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS messages_push ON messages;
CREATE TRIGGER messages_push AFTER INSERT ON messages FOR EACH ROW EXECUTE FUNCTION push_on_message();
