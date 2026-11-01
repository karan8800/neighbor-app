-- History that is never rewritten: every deal status change (deal_events) and every money change
-- (payment_ledger). Triggers write them in the same transaction as the change itself, so no code path
-- can forget them. The app tags a transaction with set_config('neighbor.actor' / 'neighbor.source')
-- so each row says who made the change. No foreign keys: history must outlive purged posts and must
-- never block or cascade a delete.

CREATE TABLE IF NOT EXISTS deal_events (
  id             BIGSERIAL PRIMARY KEY,
  post_id        BIGINT NOT NULL,
  post_public_id TEXT NOT NULL,
  kind           TEXT NOT NULL,
  from_status    TEXT,                              -- NULL when the post was created
  to_status      TEXT NOT NULL,
  helper_id      BIGINT,
  price          INTEGER NOT NULL,
  actor_id       BIGINT,                            -- NULL: system (sweeper, webhook) or not recorded
  source         TEXT NOT NULL DEFAULT '',          -- '' = the user themselves; 'admin', 'razorpay', 'sweep', 'migration'
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS deal_events_post_idx ON deal_events (post_id, id);
CREATE INDEX IF NOT EXISTS deal_events_time_idx ON deal_events (created_at);

-- entry:
--   payment          a payment row was created or changed; the columns are its new state
--   payment_removed  a payment row was deleted (deal reopened); the columns are its last state
--   fee_paid         the app fee of one order was settled; amount = that fee
--   dues_claimed     a user's claimed dues total changed; amount = change, balance = new total
--   dues_verified    the admin-verified dues total changed; amount = change, balance = new total
CREATE TABLE IF NOT EXISTS payment_ledger (
  id          BIGSERIAL PRIMARY KEY,
  entry       TEXT NOT NULL CHECK (entry IN ('payment', 'payment_removed', 'fee_paid', 'dues_claimed', 'dues_verified')),
  post_id     BIGINT,
  user_id     BIGINT,                               -- whose dues (dues entries only)
  payer_id    BIGINT,
  payee_id    BIGINT,
  method      TEXT,
  state       TEXT,
  amount      INTEGER NOT NULL DEFAULT 0,           -- rupees
  fee         INTEGER NOT NULL DEFAULT 0,
  balance     INTEGER,
  ref         TEXT NOT NULL DEFAULT '',
  actor_id    BIGINT,
  source      TEXT NOT NULL DEFAULT '',
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS payment_ledger_post_idx ON payment_ledger (post_id, id) WHERE post_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS payment_ledger_user_idx ON payment_ledger (user_id, id) WHERE user_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS payment_ledger_payee_idx ON payment_ledger (payee_id, id) WHERE payee_id IS NOT NULL;

CREATE OR REPLACE FUNCTION neighbor_actor() RETURNS BIGINT AS $$
  SELECT NULLIF(current_setting('neighbor.actor', true), '')::bigint
$$ LANGUAGE sql STABLE;

CREATE OR REPLACE FUNCTION neighbor_source() RETURNS TEXT AS $$
  SELECT COALESCE(current_setting('neighbor.source', true), '')
$$ LANGUAGE sql STABLE;

CREATE OR REPLACE FUNCTION append_only() RETURNS trigger AS $$
BEGIN
  RAISE EXCEPTION '% is append-only: add a correcting row instead', TG_TABLE_NAME;
END
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS deal_events_append_only ON deal_events;
CREATE TRIGGER deal_events_append_only BEFORE UPDATE OR DELETE ON deal_events FOR EACH ROW EXECUTE FUNCTION append_only();
DROP TRIGGER IF EXISTS deal_events_no_truncate ON deal_events;
CREATE TRIGGER deal_events_no_truncate BEFORE TRUNCATE ON deal_events FOR EACH STATEMENT EXECUTE FUNCTION append_only();
DROP TRIGGER IF EXISTS payment_ledger_append_only ON payment_ledger;
CREATE TRIGGER payment_ledger_append_only BEFORE UPDATE OR DELETE ON payment_ledger FOR EACH ROW EXECUTE FUNCTION append_only();
DROP TRIGGER IF EXISTS payment_ledger_no_truncate ON payment_ledger;
CREATE TRIGGER payment_ledger_no_truncate BEFORE TRUNCATE ON payment_ledger FOR EACH STATEMENT EXECUTE FUNCTION append_only();

CREATE OR REPLACE FUNCTION record_deal_event() RETURNS trigger AS $$
BEGIN
  IF TG_OP = 'UPDATE' AND OLD.status IS NOT DISTINCT FROM NEW.status AND OLD.helper_id IS NOT DISTINCT FROM NEW.helper_id THEN
    RETURN NEW;
  END IF;
  INSERT INTO deal_events (post_id, post_public_id, kind, from_status, to_status, helper_id, price, actor_id, source)
  VALUES (NEW.id, NEW.public_id, NEW.kind, CASE WHEN TG_OP = 'UPDATE' THEN OLD.status END, NEW.status, NEW.helper_id, NEW.price,
          COALESCE(neighbor_actor(), CASE WHEN TG_OP = 'INSERT' THEN NEW.user_id END), -- a post is always created by its owner
          neighbor_source());
  RETURN NEW;
END
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS posts_deal_events ON posts;
CREATE TRIGGER posts_deal_events AFTER INSERT OR UPDATE OF status, helper_id ON posts
  FOR EACH ROW EXECUTE FUNCTION record_deal_event();

CREATE OR REPLACE FUNCTION record_payment_ledger() RETURNS trigger AS $$
BEGIN
  IF TG_OP = 'DELETE' THEN
    INSERT INTO payment_ledger (entry, post_id, payer_id, payee_id, method, state, amount, fee, ref, actor_id, source)
    VALUES ('payment_removed', OLD.post_id, OLD.payer_id, OLD.payee_id, OLD.method, OLD.state, OLD.amount, OLD.fee, OLD.ref,
            neighbor_actor(), neighbor_source());
    RETURN OLD;
  END IF;
  IF TG_OP = 'INSERT' OR (OLD.payer_id, OLD.payee_id, OLD.method, OLD.state, OLD.amount, OLD.fee, OLD.ref)
                         IS DISTINCT FROM (NEW.payer_id, NEW.payee_id, NEW.method, NEW.state, NEW.amount, NEW.fee, NEW.ref) THEN
    INSERT INTO payment_ledger (entry, post_id, payer_id, payee_id, method, state, amount, fee, ref, actor_id, source)
    VALUES ('payment', NEW.post_id, NEW.payer_id, NEW.payee_id, NEW.method, NEW.state, NEW.amount, NEW.fee, NEW.ref,
            neighbor_actor(), neighbor_source());
  END IF;
  IF NEW.fee > 0 AND NEW.fee_paid_at IS NOT NULL AND (TG_OP = 'INSERT' OR OLD.fee_paid_at IS NULL) THEN
    INSERT INTO payment_ledger (entry, post_id, payer_id, payee_id, method, state, amount, ref, actor_id, source)
    VALUES ('fee_paid', NEW.post_id, NEW.payer_id, NEW.payee_id, NEW.method, NEW.state, NEW.fee, NEW.fee_ref,
            neighbor_actor(), neighbor_source());
  END IF;
  RETURN NEW;
END
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS payments_ledger ON payments;
CREATE TRIGGER payments_ledger AFTER INSERT OR UPDATE OR DELETE ON payments
  FOR EACH ROW EXECUTE FUNCTION record_payment_ledger();

CREATE OR REPLACE FUNCTION record_dues_ledger() RETURNS trigger AS $$
BEGIN
  IF NEW.dues_claimed <> OLD.dues_claimed THEN
    INSERT INTO payment_ledger (entry, user_id, amount, balance, actor_id, source)
    VALUES ('dues_claimed', NEW.id, NEW.dues_claimed - OLD.dues_claimed, NEW.dues_claimed, neighbor_actor(), neighbor_source());
  END IF;
  IF NEW.dues_verified <> OLD.dues_verified THEN
    INSERT INTO payment_ledger (entry, user_id, amount, balance, actor_id, source)
    VALUES ('dues_verified', NEW.id, NEW.dues_verified - OLD.dues_verified, NEW.dues_verified, neighbor_actor(), neighbor_source());
  END IF;
  RETURN NEW;
END
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS users_dues_ledger ON users;
CREATE TRIGGER users_dues_ledger AFTER UPDATE OF dues_claimed, dues_verified ON users
  FOR EACH ROW EXECUTE FUNCTION record_dues_ledger();

-- Opening rows: today's state of existing deals and money, so history is complete from here on.
INSERT INTO deal_events (post_id, post_public_id, kind, to_status, helper_id, price, source)
SELECT id, public_id, kind, status, helper_id, price, 'migration' FROM posts;

INSERT INTO payment_ledger (entry, post_id, payer_id, payee_id, method, state, amount, fee, ref, source)
SELECT 'payment', post_id, payer_id, payee_id, method, state, amount, fee, ref, 'migration' FROM payments;

INSERT INTO payment_ledger (entry, post_id, payer_id, payee_id, method, state, amount, ref, source)
SELECT 'fee_paid', post_id, payer_id, payee_id, method, state, fee, fee_ref, 'migration' FROM payments
WHERE fee > 0 AND fee_paid_at IS NOT NULL;

INSERT INTO payment_ledger (entry, user_id, amount, balance, source)
SELECT 'dues_claimed', id, dues_claimed, dues_claimed, 'migration' FROM users WHERE dues_claimed > 0;

INSERT INTO payment_ledger (entry, user_id, amount, balance, source)
SELECT 'dues_verified', id, dues_verified, dues_verified, 'migration' FROM users WHERE dues_verified > 0;
