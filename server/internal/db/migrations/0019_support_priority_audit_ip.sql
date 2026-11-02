-- Care desk phase A: ticket priority and escalation to a senior (Operations/Owner), their history,
-- and the client IP on every audit row (who looked at or changed what, from where).

ALTER TABLE audit_log ADD COLUMN IF NOT EXISTS ip TEXT NOT NULL DEFAULT '';
-- "did this agent already open this ticket recently?" (view audits are de-duplicated per 30 min)
CREATE INDEX IF NOT EXISTS audit_log_actor_target_idx ON audit_log (actor_id, target, created_at DESC);

ALTER TABLE support_tickets ADD COLUMN IF NOT EXISTS priority TEXT NOT NULL DEFAULT 'normal';
ALTER TABLE support_tickets ADD COLUMN IF NOT EXISTS escalated_at TIMESTAMPTZ;
ALTER TABLE support_tickets ADD COLUMN IF NOT EXISTS escalated_by BIGINT REFERENCES users(id) ON DELETE SET NULL;
DO $$ BEGIN
  ALTER TABLE support_tickets ADD CONSTRAINT support_tickets_priority_check CHECK (priority IN ('normal', 'high', 'urgent'));
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;
-- safety issues always start urgent
UPDATE support_tickets SET priority = 'urgent' WHERE topic = 'safety' AND priority = 'normal';
CREATE INDEX IF NOT EXISTS support_tickets_escalated_idx ON support_tickets (escalated_at) WHERE escalated_at IS NOT NULL AND status <> 'resolved';

ALTER TABLE support_ticket_events ADD COLUMN IF NOT EXISTS priority TEXT;
ALTER TABLE support_ticket_events ADD COLUMN IF NOT EXISTS escalated BOOLEAN;

CREATE OR REPLACE FUNCTION record_support_ticket_event() RETURNS trigger AS $$
DECLARE
  c TEXT := '';
  pr TEXT := NULL;
  esc BOOLEAN := NULL;
BEGIN
  IF TG_OP = 'UPDATE' THEN
    IF NEW.call_requested_at IS DISTINCT FROM OLD.call_requested_at AND NEW.call_requested_at IS NOT NULL THEN
      c := 'requested';
    ELSIF NEW.call_done_at IS DISTINCT FROM OLD.call_done_at AND NEW.call_done_at IS NOT NULL THEN
      c := 'done';
    END IF;
    IF NEW.priority IS DISTINCT FROM OLD.priority THEN
      pr := NEW.priority;
    END IF;
    IF (NEW.escalated_at IS NULL) IS DISTINCT FROM (OLD.escalated_at IS NULL) THEN
      esc := NEW.escalated_at IS NOT NULL;
    END IF;
    IF OLD.status IS NOT DISTINCT FROM NEW.status AND OLD.assignee_id IS NOT DISTINCT FROM NEW.assignee_id
       AND c = '' AND pr IS NULL AND esc IS NULL THEN
      RETURN NEW;
    END IF;
  ELSE
    pr := NEW.priority;
  END IF;
  INSERT INTO support_ticket_events (ticket_id, from_status, to_status, assignee_id, call, priority, escalated, actor_id, source)
  VALUES (NEW.id, CASE WHEN TG_OP = 'UPDATE' THEN OLD.status END, NEW.status, NEW.assignee_id, c, pr, esc,
          COALESCE(neighbor_actor(), CASE WHEN TG_OP = 'INSERT' THEN NEW.user_id END), neighbor_source());
  RETURN NEW;
END
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS support_tickets_events ON support_tickets;
CREATE TRIGGER support_tickets_events
  AFTER INSERT OR UPDATE OF status, assignee_id, call_requested_at, call_done_at, priority, escalated_at ON support_tickets
  FOR EACH ROW EXECUTE FUNCTION record_support_ticket_event();
