ALTER TABLE orders ADD COLUMN payment_method integer NOT NULL DEFAULT 0
 CHECK (payment_method IN (0,2,3,5,11,12,13,14) AND (payment_method=0 OR kind='ordinary_period'));
ALTER TABLE payment_attempts ADD COLUMN superseded_at timestamptz;
ALTER TABLE payment_attempts ADD COLUMN invoice_expires_at timestamptz;
DROP INDEX one_active_attempt_per_user;
CREATE UNIQUE INDEX one_creating_attempt_per_user ON payment_attempts(user_id) WHERE state='creating';
CREATE INDEX outstanding_attempts_by_user ON payment_attempts(user_id)
 WHERE state IN ('creating','unknown','pending') AND superseded_at IS NULL;
CREATE OR REPLACE FUNCTION immutable_order_terms() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'immutable_order'; END IF;
 IF ROW(NEW.id,NEW.user_id,NEW.kind,NEW.schema_version,NEW.snapshot,NEW.snapshot_hash,NEW.amount_minor,NEW.currency,NEW.valid_until,NEW.account_revision,NEW.channel,NEW.created_at,NEW.payment_method)
 IS DISTINCT FROM ROW(OLD.id,OLD.user_id,OLD.kind,OLD.schema_version,OLD.snapshot,OLD.snapshot_hash,OLD.amount_minor,OLD.currency,OLD.valid_until,OLD.account_revision,OLD.channel,OLD.created_at,OLD.payment_method)
 THEN RAISE EXCEPTION 'immutable_order_terms'; END IF; RETURN NEW;
END $$;
CREATE OR REPLACE FUNCTION immutable_attempt_binding() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'immutable_attempt_history'; END IF;
 IF ROW(NEW.id,NEW.order_id,NEW.user_id,NEW.provider,NEW.merchant,NEW.created_at,NEW.recovery_context)
 IS DISTINCT FROM ROW(OLD.id,OLD.order_id,OLD.user_id,OLD.provider,OLD.merchant,OLD.created_at,OLD.recovery_context)
 OR (OLD.external_tx IS NOT NULL AND NEW.external_tx IS DISTINCT FROM OLD.external_tx)
 OR (OLD.payment_url IS NOT NULL AND NEW.payment_url IS DISTINCT FROM OLD.payment_url)
 OR (OLD.state='terminal' AND ROW(NEW.state,NEW.external_tx,NEW.provider_status,NEW.last_evidence) IS DISTINCT FROM ROW(OLD.state,OLD.external_tx,OLD.provider_status,OLD.last_evidence))
 OR (OLD.superseded_at IS NOT NULL AND NEW.superseded_at IS DISTINCT FROM OLD.superseded_at)
 OR (OLD.invoice_expires_at IS NOT NULL AND (NEW.invoice_expires_at IS NULL OR NEW.invoice_expires_at>OLD.invoice_expires_at))
 OR (OLD.state IN ('unknown','pending') AND NEW.state='creating')
 THEN RAISE EXCEPTION 'immutable_attempt_binding'; END IF; RETURN NEW;
END $$;
