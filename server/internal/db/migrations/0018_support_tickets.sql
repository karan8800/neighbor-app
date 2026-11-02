-- Customer care: a support ticket per issue, its chat (replies + internal agent notes) and an
-- append-only history of every status/assignee/call change. Agents work in the /crm page.

CREATE SEQUENCE IF NOT EXISTS support_ticket_no START 100001;

CREATE TABLE IF NOT EXISTS support_tickets (
  id                BIGSERIAL PRIMARY KEY,
  number            BIGINT UNIQUE NOT NULL DEFAULT nextval('support_ticket_no'), -- shown as T-100001
  user_id           BIGINT NOT NULL REFERENCES users(id),
  topic             TEXT NOT NULL DEFAULT 'other' CHECK (topic IN ('payment', 'order', 'ride', 'account', 'safety', 'other')),
  post_id           BIGINT REFERENCES posts(id) ON DELETE SET NULL,
  status            TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'waiting', 'resolved')),
  assignee_id       BIGINT REFERENCES users(id) ON DELETE SET NULL,
  call_requested_at TIMESTAMPTZ,
  call_done_at      TIMESTAMPTZ,
  last_customer_at  TIMESTAMPTZ,
  last_agent_at     TIMESTAMPTZ,
  resolved_at       TIMESTAMPTZ,
  created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- one active (open/waiting) ticket per customer; a new chat continues it
CREATE UNIQUE INDEX IF NOT EXISTS support_tickets_one_active ON support_tickets (user_id) WHERE status IN ('open', 'waiting');
CREATE INDEX IF NOT EXISTS support_tickets_user_idx ON support_tickets (user_id, id DESC);
CREATE INDEX IF NOT EXISTS support_tickets_queue_idx ON support_tickets (status, updated_at DESC);

CREATE TABLE IF NOT EXISTS support_messages (
  id          BIGSERIAL PRIMARY KEY,
  ticket_id   BIGINT NOT NULL REFERENCES support_tickets(id),
  sender_id   BIGINT REFERENCES users(id) ON DELETE SET NULL,
  from_agent  BOOLEAN NOT NULL DEFAULT FALSE,
  internal    BOOLEAN NOT NULL DEFAULT FALSE CHECK (from_agent OR NOT internal), -- agent notes customers never see
  body        TEXT NOT NULL CHECK (char_length(body) BETWEEN 1 AND 1000),
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS support_messages_ticket_idx ON support_messages (ticket_id, id);

CREATE TABLE IF NOT EXISTS support_ticket_events (
  id           BIGSERIAL PRIMARY KEY,
  ticket_id    BIGINT NOT NULL,
  from_status  TEXT,
  to_status    TEXT NOT NULL,
  assignee_id  BIGINT,
  call         TEXT NOT NULL DEFAULT '' CHECK (call IN ('', 'requested', 'done')),
  actor_id     BIGINT,
  source       TEXT NOT NULL DEFAULT '',
  created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS support_ticket_events_ticket_idx ON support_ticket_events (ticket_id, id);

DROP TRIGGER IF EXISTS support_messages_append_only ON support_messages;
CREATE TRIGGER support_messages_append_only BEFORE UPDATE OR DELETE ON support_messages FOR EACH ROW EXECUTE FUNCTION append_only();
DROP TRIGGER IF EXISTS support_messages_no_truncate ON support_messages;
CREATE TRIGGER support_messages_no_truncate BEFORE TRUNCATE ON support_messages FOR EACH STATEMENT EXECUTE FUNCTION append_only();
DROP TRIGGER IF EXISTS support_ticket_events_append_only ON support_ticket_events;
CREATE TRIGGER support_ticket_events_append_only BEFORE UPDATE OR DELETE ON support_ticket_events FOR EACH ROW EXECUTE FUNCTION append_only();
DROP TRIGGER IF EXISTS support_ticket_events_no_truncate ON support_ticket_events;
CREATE TRIGGER support_ticket_events_no_truncate BEFORE TRUNCATE ON support_ticket_events FOR EACH STATEMENT EXECUTE FUNCTION append_only();

CREATE OR REPLACE FUNCTION record_support_ticket_event() RETURNS trigger AS $$
DECLARE
  c TEXT := '';
BEGIN
  IF TG_OP = 'UPDATE' THEN
    IF NEW.call_requested_at IS DISTINCT FROM OLD.call_requested_at AND NEW.call_requested_at IS NOT NULL THEN
      c := 'requested';
    ELSIF NEW.call_done_at IS DISTINCT FROM OLD.call_done_at AND NEW.call_done_at IS NOT NULL THEN
      c := 'done';
    END IF;
    IF OLD.status IS NOT DISTINCT FROM NEW.status AND OLD.assignee_id IS NOT DISTINCT FROM NEW.assignee_id AND c = '' THEN
      RETURN NEW;
    END IF;
  END IF;
  INSERT INTO support_ticket_events (ticket_id, from_status, to_status, assignee_id, call, actor_id, source)
  VALUES (NEW.id, CASE WHEN TG_OP = 'UPDATE' THEN OLD.status END, NEW.status, NEW.assignee_id, c,
          COALESCE(neighbor_actor(), CASE WHEN TG_OP = 'INSERT' THEN NEW.user_id END), neighbor_source());
  RETURN NEW;
END
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS support_tickets_events ON support_tickets;
CREATE TRIGGER support_tickets_events AFTER INSERT OR UPDATE OF status, assignee_id, call_requested_at, call_done_at ON support_tickets
  FOR EACH ROW EXECUTE FUNCTION record_support_ticket_event();
