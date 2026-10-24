-- Snapshot eligible sessions in the same transaction as the notification. A later login must
-- never inherit an earlier login's queued private message. Delivery acknowledgements are per
-- device, so one failing provider does not replay successful devices.
CREATE TABLE IF NOT EXISTS push_deliveries (
  id BIGSERIAL PRIMARY KEY,
  outbox_id BIGINT NOT NULL REFERENCES push_outbox(id) ON DELETE CASCADE,
  device_id BIGINT NOT NULL REFERENCES push_devices(id) ON DELETE CASCADE,
  session_hash TEXT NOT NULL,
  attempts INTEGER NOT NULL DEFAULT 0,
  next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  lease_until TIMESTAMPTZ,
  UNIQUE (outbox_id, device_id)
);
CREATE INDEX IF NOT EXISTS push_deliveries_due_idx ON push_deliveries (next_attempt_at, id);
CREATE INDEX IF NOT EXISTS push_deliveries_device_idx ON push_deliveries (device_id);

CREATE OR REPLACE FUNCTION snapshot_push_devices() RETURNS trigger AS $$
BEGIN
  INSERT INTO push_deliveries (outbox_id, device_id, session_hash)
  SELECT NEW.id, d.id, d.session_hash FROM push_devices d
  JOIN sessions s ON s.token_hash = d.session_hash AND s.user_id = d.user_id
  WHERE d.user_id = NEW.user_id AND s.revoked_at IS NULL AND s.expires_at > now();
  RETURN NEW;
END
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS push_outbox_devices ON push_outbox;
CREATE TRIGGER push_outbox_devices AFTER INSERT ON push_outbox
FOR EACH ROW EXECUTE FUNCTION snapshot_push_devices();

-- Best-effort conversion of unclaimed rows from the old worker. Only devices that existed at
-- the time of the event qualify; new registrations do not receive old private alerts.
INSERT INTO push_deliveries (outbox_id, device_id, session_hash)
SELECT o.id, d.id, d.session_hash FROM push_outbox o
JOIN push_devices d ON d.user_id = o.user_id AND d.seen_at <= o.created_at
JOIN sessions s ON s.token_hash = d.session_hash AND s.user_id = d.user_id
WHERE o.created_at > now() - interval '1 hour' AND s.revoked_at IS NULL AND s.expires_at > now()
ON CONFLICT DO NOTHING;
