-- Provisional R1 candidate, fresh disposable database only. Not a legacy upgrade.
CREATE EXTENSION btree_gist;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
CREATE TABLE schema_fingerprint (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 schema_version integer NOT NULL CHECK(schema_version=1), source_hash text NOT NULL, catalog_hash text NOT NULL
);
CREATE TABLE users (
 id uuid PRIMARY KEY, verified_email text UNIQUE, telegram_id bigint UNIQUE,
 access_state text NOT NULL CHECK(access_state IN ('enabled','disabled','banned','recovery_hold')),
 disabled_reason text, last_seen_at timestamptz, delivery_state text NOT NULL DEFAULT 'unknown' CHECK(delivery_state IN ('unknown','available','unreachable')),
 revision bigint NOT NULL CHECK(revision>0), created_at timestamptz NOT NULL DEFAULT NOW(),
 CHECK(access_state='enabled' OR NULLIF(disabled_reason,'') IS NOT NULL)
);
CREATE TABLE product_policy (
 id uuid PRIMARY KEY, singleton boolean NOT NULL DEFAULT true UNIQUE CHECK(singleton), revision bigint NOT NULL CHECK(revision>0), included_devices integer NOT NULL CHECK(included_devices=3), ordinary_policy jsonb NOT NULL CHECK(jsonb_typeof(ordinary_policy)='object')
);
CREATE TABLE tariffs (
 id uuid PRIMARY KEY, policy_id uuid NOT NULL REFERENCES product_policy,
 duration_days integer NOT NULL CHECK(duration_days>0), base_price_minor bigint NOT NULL CHECK(base_price_minor>0 AND base_price_minor<=9007199254740991),
 included_devices integer NOT NULL CHECK(included_devices=3), extra_seat_rate jsonb NOT NULL CHECK(jsonb_typeof(extra_seat_rate)='object'),
 currency text NOT NULL CHECK(currency='RUB'), sale_state text NOT NULL CHECK(sale_state IN ('draft','available','paused','retired')), revision bigint NOT NULL CHECK(revision>0)
);
CREATE TABLE bypass_packages (
 id uuid PRIMARY KEY, bytes bigint NOT NULL CHECK(bytes>0), price_minor bigint NOT NULL CHECK(price_minor>0 AND price_minor<=9007199254740991), currency text NOT NULL CHECK(currency='RUB'),
 sale_state text NOT NULL CHECK(sale_state IN ('draft','available','paused','retired')), revision bigint NOT NULL CHECK(revision>0),
 rounding_policy text NOT NULL CHECK(rounding_policy IN ('half_up','floor','ceil')), psp_minimum_minor bigint NOT NULL CHECK(psp_minimum_minor>=0),
 squad_uuids jsonb NOT NULL CHECK(jsonb_typeof(squad_uuids)='array')
);
CREATE TABLE orders (
 id uuid PRIMARY KEY, user_id uuid NOT NULL REFERENCES users,
 kind text NOT NULL CHECK(kind IN ('ordinary_period','device_extension','bypass_pack')),
 schema_version integer NOT NULL CHECK(schema_version=1), snapshot jsonb NOT NULL CHECK(jsonb_typeof(snapshot)='object' AND snapshot ? 'rounding_policy' AND snapshot->>'rounding_policy' IN ('half_up','floor','ceil')), snapshot_hash text NOT NULL CHECK(snapshot_hash ~ '^[a-f0-9]{64}$'),
 amount_minor bigint NOT NULL CHECK(amount_minor>0 AND amount_minor<=9007199254740991), currency text NOT NULL CHECK(currency='RUB'),
 valid_until timestamptz NOT NULL, account_revision bigint NOT NULL CHECK(account_revision>0), channel text NOT NULL CHECK(channel IN ('web','miniapp','telegram','operator')),
 status text NOT NULL CHECK(status IN ('draft','creating','unknown','pending','paid','access_pending','purchased_scheduled','fulfilled','failed','cancelled','expired','resolution_required','refunded')),
 allowed_actions text[] NOT NULL DEFAULT '{}' CHECK(allowed_actions <@ ARRAY['pay','resume','refresh','resolve','cancel','view','refund_request']::text[]), created_at timestamptz NOT NULL DEFAULT NOW(), UNIQUE(id,user_id), CHECK(valid_until>created_at)
);
CREATE FUNCTION immutable_order_terms() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'immutable_order'; END IF;
 IF ROW(NEW.id,NEW.user_id,NEW.kind,NEW.schema_version,NEW.snapshot,NEW.snapshot_hash,NEW.amount_minor,NEW.currency,NEW.valid_until,NEW.account_revision,NEW.channel,NEW.created_at)
 IS DISTINCT FROM ROW(OLD.id,OLD.user_id,OLD.kind,OLD.schema_version,OLD.snapshot,OLD.snapshot_hash,OLD.amount_minor,OLD.currency,OLD.valid_until,OLD.account_revision,OLD.channel,OLD.created_at)
 THEN RAISE EXCEPTION 'immutable_order_terms'; END IF; RETURN NEW;
END $$;
CREATE TRIGGER immutable_order BEFORE UPDATE OR DELETE ON orders FOR EACH ROW EXECUTE FUNCTION immutable_order_terms();
CREATE TABLE payment_attempts (
 id uuid PRIMARY KEY, order_id uuid NOT NULL, user_id uuid NOT NULL, provider text NOT NULL CHECK(provider<>''), merchant text NOT NULL CHECK(merchant<>''), external_tx text,
 state text NOT NULL CHECK(state IN ('creating','unknown','pending','terminal')), provider_status text, last_checked_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT NOW(), reconcile_after timestamptz NOT NULL DEFAULT NOW(), recovery_context jsonb, last_evidence jsonb NOT NULL DEFAULT '{}' CHECK(jsonb_typeof(last_evidence)='object'), payment_url text CHECK(payment_url IS NULL OR (length(payment_url)<=8192 AND payment_url LIKE 'https://%')),
 CHECK(recovery_context IS NULL OR COALESCE((jsonb_typeof(recovery_context)='object' AND recovery_context->'version'='1'::jsonb AND recovery_context->>'order_id'=order_id::text AND recovery_context->>'owner_id'=user_id::text),false)),
 CHECK(state='terminal' OR recovery_context IS NOT NULL), CHECK(external_tx IS NULL OR external_tx<>''),
 UNIQUE(provider,merchant,external_tx), UNIQUE(id,order_id,user_id), FOREIGN KEY(order_id,user_id) REFERENCES orders(id,user_id)
);
CREATE UNIQUE INDEX one_unresolved_attempt ON payment_attempts(order_id) WHERE state IN ('creating','unknown','pending');
-- Binding and original recovery context survive unknown/retry/abandon and cannot ABA.
CREATE FUNCTION immutable_attempt_binding() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'immutable_attempt_history'; END IF;
 IF ROW(NEW.id,NEW.order_id,NEW.user_id,NEW.provider,NEW.merchant,NEW.created_at,NEW.recovery_context)
 IS DISTINCT FROM ROW(OLD.id,OLD.order_id,OLD.user_id,OLD.provider,OLD.merchant,OLD.created_at,OLD.recovery_context)
 OR (OLD.external_tx IS NOT NULL AND NEW.external_tx IS DISTINCT FROM OLD.external_tx)
 OR (OLD.payment_url IS NOT NULL AND NEW.payment_url IS DISTINCT FROM OLD.payment_url)
 OR (OLD.state='terminal' AND ROW(NEW.state,NEW.external_tx,NEW.provider_status,NEW.last_evidence) IS DISTINCT FROM ROW(OLD.state,OLD.external_tx,OLD.provider_status,OLD.last_evidence))
 OR (OLD.state IN ('unknown','pending') AND NEW.state='creating')
 THEN RAISE EXCEPTION 'immutable_attempt_binding'; END IF; RETURN NEW;
END $$;
CREATE TRIGGER immutable_attempt BEFORE UPDATE OR DELETE ON payment_attempts FOR EACH ROW EXECUTE FUNCTION immutable_attempt_binding();
CREATE INDEX payment_reconcile_due ON payment_attempts(provider,merchant,reconcile_after,created_at,id) WHERE state IN ('creating','unknown','pending') AND external_tx IS NOT NULL;
CREATE TABLE financial_events (
 id uuid PRIMARY KEY, order_id uuid NOT NULL, user_id uuid NOT NULL, attempt_id uuid NOT NULL,
 kind text NOT NULL CHECK(kind IN ('paid','refund','adjustment')), amount_minor bigint NOT NULL CHECK(amount_minor>0 AND amount_minor<=9007199254740991), currency text NOT NULL CHECK(currency='RUB'),
 source_ref text NOT NULL UNIQUE CHECK(source_ref<>''), evidence jsonb NOT NULL CHECK(jsonb_typeof(evidence)='object' AND evidence<>'{}'::jsonb), actor text NOT NULL CHECK(actor<>''),
 paid_at timestamptz NOT NULL, received_at timestamptz NOT NULL, applied_at timestamptz NOT NULL DEFAULT NOW(),
 UNIQUE(id,order_id,user_id), FOREIGN KEY(attempt_id,order_id,user_id) REFERENCES payment_attempts(id,order_id,user_id)
);
CREATE UNIQUE INDEX one_paid_event ON financial_events(order_id) WHERE kind='paid';
CREATE FUNCTION append_only() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'append_only'; END $$;
CREATE TRIGGER immutable_financial BEFORE UPDATE OR DELETE ON financial_events FOR EACH ROW EXECUTE FUNCTION append_only();
-- Authenticated observations survive missing paid-at/binding/backup outages.
CREATE TABLE payment_inbox (
 id uuid PRIMARY KEY, provider text NOT NULL CHECK(provider<>''), merchant text NOT NULL CHECK(merchant<>''), external_tx text NOT NULL CHECK(external_tx<>''),
 status text NOT NULL CHECK(status IN ('PENDING','CONFIRMED','CANCELED','CHARGEBACKED')), amount_minor bigint NOT NULL CHECK(amount_minor>0 AND amount_minor<=9007199254740991), currency text NOT NULL CHECK(currency='RUB'),
 payload text NOT NULL CHECK(length(payload)<=8192), binding jsonb CHECK(binding IS NULL OR jsonb_typeof(binding)='object'), origin text NOT NULL CHECK(origin IN ('webhook','poll')), source_hash text NOT NULL CHECK(source_hash ~ '^[a-f0-9]{64}$'),
 received_at timestamptz NOT NULL, paid_at timestamptz, paid_time_reference text, CHECK((paid_at IS NULL)=(paid_time_reference IS NULL)), state text NOT NULL CHECK(state IN ('received','awaiting_time','processed','resolution_required','ignored')),
 safe_error text, UNIQUE(provider,merchant,source_hash)
);
CREATE FUNCTION immutable_money_observation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'immutable_money_observation'; END IF;
 IF ROW(NEW.id,NEW.provider,NEW.merchant,NEW.external_tx,NEW.status,NEW.amount_minor,NEW.currency,NEW.payload,NEW.binding,NEW.origin,NEW.source_hash,NEW.received_at,NEW.paid_at,NEW.paid_time_reference)
 IS DISTINCT FROM ROW(OLD.id,OLD.provider,OLD.merchant,OLD.external_tx,OLD.status,OLD.amount_minor,OLD.currency,OLD.payload,OLD.binding,OLD.origin,OLD.source_hash,OLD.received_at,OLD.paid_at,OLD.paid_time_reference)
 OR (OLD.state='processed' AND NEW.state<>'processed') THEN RAISE EXCEPTION 'immutable_money_observation'; END IF; RETURN NEW;
END $$;
CREATE TRIGGER immutable_observation BEFORE UPDATE OR DELETE ON payment_inbox FOR EACH ROW EXECUTE FUNCTION immutable_money_observation();
CREATE TABLE fulfillment_jobs (
 order_id uuid PRIMARY KEY, user_id uuid NOT NULL, paid_event_id uuid NOT NULL UNIQUE,
 state text NOT NULL CHECK(state IN ('pending','leased','allocated','purchased_scheduled','applied','resolution_required')),
 lease_token uuid, lease_until timestamptz, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL,
 FOREIGN KEY(paid_event_id,order_id,user_id) REFERENCES financial_events(id,order_id,user_id), CHECK((lease_token IS NULL)=(lease_until IS NULL))
);
CREATE FUNCTION immutable_fulfillment_source() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'immutable_fulfillment_source'; END IF;
 IF ROW(NEW.order_id,NEW.user_id,NEW.paid_event_id,NEW.created_at) IS DISTINCT FROM ROW(OLD.order_id,OLD.user_id,OLD.paid_event_id,OLD.created_at)
 THEN RAISE EXCEPTION 'immutable_fulfillment_source'; END IF; RETURN NEW;
END $$;
CREATE TRIGGER immutable_fulfillment BEFORE UPDATE OR DELETE ON fulfillment_jobs FOR EACH ROW EXECUTE FUNCTION immutable_fulfillment_source();
CREATE FUNCTION paid_fulfillment_source() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NOT EXISTS(SELECT 1 FROM financial_events WHERE id=NEW.paid_event_id AND order_id=NEW.order_id AND user_id=NEW.user_id AND kind='paid') THEN RAISE EXCEPTION 'paid_fulfillment_required'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER paid_fulfillment BEFORE INSERT OR UPDATE ON fulfillment_jobs FOR EACH ROW EXECUTE FUNCTION paid_fulfillment_source();
CREATE TABLE refund_requests (
 id uuid PRIMARY KEY, paid_event_id uuid NOT NULL, order_id uuid NOT NULL, user_id uuid NOT NULL,
 amount_minor bigint NOT NULL CHECK(amount_minor>0), request_ref text NOT NULL UNIQUE CHECK(request_ref<>''), external_ref text UNIQUE,
 operator text NOT NULL CHECK(operator<>''), reason text NOT NULL CHECK(reason<>''), state text NOT NULL CHECK(state IN ('requested','unknown','confirmed','failed','cancelled')),
 FOREIGN KEY(paid_event_id,order_id,user_id) REFERENCES financial_events(id,order_id,user_id),
 CHECK(state<>'confirmed' OR NULLIF(external_ref,'') IS NOT NULL)
);
CREATE FUNCTION bounded_refunds() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE paid bigint; allocated numeric;
BEGIN
 SELECT amount_minor INTO paid FROM financial_events WHERE id=NEW.paid_event_id AND kind='paid' FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION 'paid_event_required'; END IF;
 IF TG_OP='UPDATE' AND ROW(NEW.paid_event_id,NEW.order_id,NEW.user_id,NEW.amount_minor,NEW.request_ref) IS DISTINCT FROM ROW(OLD.paid_event_id,OLD.order_id,OLD.user_id,OLD.amount_minor,OLD.request_ref) THEN RAISE EXCEPTION 'immutable_refund_request'; END IF;
 SELECT COALESCE(SUM(amount_minor),0) INTO allocated FROM refund_requests WHERE paid_event_id=NEW.paid_event_id AND id<>NEW.id AND state IN ('requested','unknown','confirmed');
 IF NEW.state IN ('requested','unknown','confirmed') AND allocated+NEW.amount_minor>paid THEN RAISE EXCEPTION 'refund_exceeds_paid'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER refund_bound BEFORE INSERT OR UPDATE ON refund_requests FOR EACH ROW EXECUTE FUNCTION bounded_refunds();
CREATE TABLE access_periods (
 id uuid PRIMARY KEY, user_id uuid NOT NULL REFERENCES users,
 source_kind text NOT NULL CHECK(source_kind IN ('paid','trial','promo_days','automation','operator')), source_ref text NOT NULL CHECK(source_ref<>''),
 source_order uuid UNIQUE, actor text NOT NULL CHECK(actor<>''), reason text NOT NULL CHECK(reason<>''),
 duration_days integer NOT NULL CHECK(duration_days>0), policy_snapshot jsonb NOT NULL CHECK(jsonb_typeof(policy_snapshot)='object'), policy_hash text NOT NULL,
 schema_version integer NOT NULL CHECK(schema_version=1), base_devices integer NOT NULL CHECK(base_devices=3), paid_devices integer NOT NULL CHECK(paid_devices>=0),
 starts_at timestamptz NOT NULL, ends_at timestamptz NOT NULL, allocated_at timestamptz NOT NULL DEFAULT NOW(), activation_confirmed_at timestamptz,
 allocated_starts_at timestamptz NOT NULL, allocated_ends_at timestamptz NOT NULL,
 needs_activation_anchor boolean NOT NULL DEFAULT false, applied_anchor_version bigint NOT NULL DEFAULT 0 CHECK(applied_anchor_version>=0 AND applied_anchor_version<=anchor_version),
 anchor_version bigint NOT NULL CHECK(anchor_version>0), revision bigint NOT NULL CHECK(revision>0),
 state text NOT NULL CHECK(state IN ('pending_activation','active','future','completed','cancelled')),
 UNIQUE(source_kind,source_ref), UNIQUE(id,user_id), FOREIGN KEY(source_order,user_id) REFERENCES orders(id,user_id),
 CHECK(isfinite(starts_at) AND isfinite(ends_at) AND ends_at>starts_at), CHECK((source_kind='paid')=(source_order IS NOT NULL)),
 CHECK(source_kind='paid' OR paid_devices=0), CHECK(isfinite(allocated_starts_at) AND isfinite(allocated_ends_at) AND allocated_ends_at>allocated_starts_at),
 EXCLUDE USING gist(user_id WITH =, tstzrange(starts_at,ends_at,'[)') WITH &&) WHERE (state IN ('pending_activation','active','future')) DEFERRABLE INITIALLY IMMEDIATE
);
CREATE INDEX access_history ON access_periods(user_id,starts_at,id);
CREATE FUNCTION guard_period_source() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='INSERT' THEN
  NEW.allocated_starts_at=COALESCE(NEW.allocated_starts_at,NEW.starts_at);
  NEW.allocated_ends_at=COALESCE(NEW.allocated_ends_at,NEW.ends_at);
 END IF;
 IF TG_OP='UPDATE' AND ROW(NEW.user_id,NEW.source_kind,NEW.source_ref,NEW.source_order,NEW.actor,NEW.reason,NEW.duration_days,NEW.policy_snapshot,NEW.policy_hash,NEW.base_devices,NEW.paid_devices,NEW.allocated_at,NEW.allocated_starts_at,NEW.allocated_ends_at)
 IS DISTINCT FROM ROW(OLD.user_id,OLD.source_kind,OLD.source_ref,OLD.source_order,OLD.actor,OLD.reason,OLD.duration_days,OLD.policy_snapshot,OLD.policy_hash,OLD.base_devices,OLD.paid_devices,OLD.allocated_at,OLD.allocated_starts_at,OLD.allocated_ends_at)
 THEN RAISE EXCEPTION 'immutable_period_source'; END IF;
 IF TG_OP='UPDATE' AND ((OLD.activation_confirmed_at IS NOT NULL AND NEW.activation_confirmed_at IS DISTINCT FROM OLD.activation_confirmed_at) OR NEW.anchor_version<OLD.anchor_version OR NEW.applied_anchor_version<OLD.applied_anchor_version OR (NOT OLD.needs_activation_anchor AND NEW.needs_activation_anchor)) THEN RAISE EXCEPTION 'immutable_activation_progress'; END IF;
 IF NEW.source_kind='paid' AND NOT EXISTS(SELECT 1 FROM financial_events f JOIN orders o ON o.id=f.order_id WHERE f.order_id=NEW.source_order AND f.user_id=NEW.user_id AND f.kind='paid' AND o.kind='ordinary_period') THEN RAISE EXCEPTION 'paid_fact_required'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER period_source BEFORE INSERT OR UPDATE ON access_periods FOR EACH ROW EXECUTE FUNCTION guard_period_source();
CREATE TRIGGER immutable_period_history BEFORE DELETE ON access_periods FOR EACH ROW EXECUTE FUNCTION append_only();
CREATE TABLE entitlement_adjustments (
 command_id uuid PRIMARY KEY, period_id uuid NOT NULL, user_id uuid NOT NULL,
 old_end timestamptz NOT NULL, new_end timestamptz NOT NULL, as_of timestamptz NOT NULL,
 expected_revision bigint NOT NULL CHECK(expected_revision>0), actor text NOT NULL CHECK(actor<>''), reason text NOT NULL CHECK(reason<>''),
 paid_resolution_event uuid, applied_at timestamptz NOT NULL DEFAULT NOW(),
 FOREIGN KEY(period_id,user_id) REFERENCES access_periods(id,user_id), FOREIGN KEY(paid_resolution_event) REFERENCES financial_events,
 CHECK(new_end>=as_of AND new_end<old_end)
);
CREATE FUNCTION bounded_entitlement_adjustment() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE p access_periods;
BEGIN
 SELECT * INTO STRICT p FROM access_periods WHERE id=NEW.period_id FOR UPDATE;
 IF NEW.old_end<>p.ends_at OR NEW.new_end<p.starts_at OR NEW.expected_revision<>p.revision THEN RAISE EXCEPTION 'adjustment_bounds_or_revision'; END IF;
 IF p.source_kind='paid' AND NOT EXISTS(SELECT 1 FROM financial_events WHERE id=NEW.paid_resolution_event AND order_id=p.source_order AND user_id=p.user_id AND kind IN ('refund','adjustment')) THEN RAISE EXCEPTION 'paid_resolution_required'; END IF;
 IF p.source_kind<>'paid' AND NEW.paid_resolution_event IS NOT NULL THEN RAISE EXCEPTION 'nonpaid_resolution_mismatch'; END IF;
 IF NEW.new_end=p.starts_at THEN
  -- Whole unconsumed nonpaid source: retain original bounds/history instead
  -- of creating an invalid empty interval. Paid sources still require the
  -- source-specific financial resolution check above.
  UPDATE access_periods SET state='cancelled',revision=revision+1 WHERE id=NEW.period_id;
 ELSE
  UPDATE access_periods SET ends_at=NEW.new_end,revision=revision+1 WHERE id=NEW.period_id;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER adjustment_bounds BEFORE INSERT ON entitlement_adjustments FOR EACH ROW EXECUTE FUNCTION bounded_entitlement_adjustment();
CREATE TRIGGER immutable_adjustment BEFORE UPDATE OR DELETE ON entitlement_adjustments FOR EACH ROW EXECUTE FUNCTION append_only();
CREATE TABLE activation_compensations (
 period_id uuid PRIMARY KEY REFERENCES access_periods, source_order uuid UNIQUE REFERENCES orders, anchor_version bigint NOT NULL CHECK(anchor_version>0), delay_microseconds bigint NOT NULL CHECK(delay_microseconds>=0), applied_at timestamptz NOT NULL DEFAULT NOW()
);
CREATE TRIGGER immutable_activation_compensation BEFORE UPDATE OR DELETE ON activation_compensations FOR EACH ROW EXECUTE FUNCTION append_only();
CREATE TABLE device_extensions (
 id uuid PRIMARY KEY, source_order uuid NOT NULL UNIQUE, user_id uuid NOT NULL, period_id uuid NOT NULL, quantity integer NOT NULL CHECK(quantity>0),
 starts_at timestamptz NOT NULL, ends_at timestamptz NOT NULL CHECK(ends_at>starts_at), revision bigint NOT NULL CHECK(revision>0),
 state text NOT NULL CHECK(state IN ('active','revoked')), FOREIGN KEY(source_order,user_id) REFERENCES orders(id,user_id), FOREIGN KEY(period_id,user_id) REFERENCES access_periods(id,user_id)
);
CREATE FUNCTION extension_bounds() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 PERFORM 1 FROM access_periods WHERE id=NEW.period_id AND user_id=NEW.user_id AND starts_at<=NEW.starts_at AND ends_at>=NEW.ends_at FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION 'extension_outside_period'; END IF;
 IF NOT EXISTS(SELECT 1 FROM orders o JOIN financial_events f ON f.order_id=o.id AND f.kind='paid' WHERE o.id=NEW.source_order AND o.user_id=NEW.user_id AND o.kind='device_extension') THEN RAISE EXCEPTION 'paid_extension_fact_required'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER extension_interval BEFORE INSERT OR UPDATE ON device_extensions FOR EACH ROW EXECUTE FUNCTION extension_bounds();
CREATE TABLE registered_devices (
 id uuid PRIMARY KEY, user_id uuid NOT NULL REFERENCES users, hwid_hash text NOT NULL CHECK(hwid_hash<>''), slot_no integer NOT NULL CHECK(slot_no>0), source_period uuid NOT NULL,
 retention_rank bigint NOT NULL CHECK(retention_rank>=0), revision bigint NOT NULL CHECK(revision>0), state text NOT NULL CHECK(state IN ('registered','revoked')),
 registered_at timestamptz NOT NULL DEFAULT NOW() CHECK(isfinite(registered_at)),
 UNIQUE(user_id,hwid_hash), FOREIGN KEY(source_period,user_id) REFERENCES access_periods(id,user_id)
);
CREATE UNIQUE INDEX active_device_slot ON registered_devices(user_id,slot_no) WHERE state='registered';
-- Registry revision is SUM(row revisions), including tombstones. No deletion,
-- changed owner/HWID or revision reuse can make an old registry scope current.
CREATE FUNCTION guard_registered_device() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'device_history_required'; END IF;
 PERFORM 1 FROM users WHERE id=NEW.user_id FOR UPDATE;
 IF TG_OP='INSERT' THEN
  IF NEW.revision<>1 THEN RAISE EXCEPTION 'device_initial_revision_required'; END IF;
 ELSE
  IF ROW(NEW.id,NEW.user_id,NEW.hwid_hash,NEW.registered_at) IS DISTINCT FROM ROW(OLD.id,OLD.user_id,OLD.hwid_hash,OLD.registered_at)
   OR NEW.revision<>OLD.revision+1 THEN RAISE EXCEPTION 'device_revision_required'; END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER registered_device_history BEFORE INSERT OR UPDATE OR DELETE ON registered_devices FOR EACH ROW EXECUTE FUNCTION guard_registered_device();
-- A device decrease is a next-boundary selection/preference, never a grant.
CREATE TABLE device_change_plans (
 user_id uuid PRIMARY KEY REFERENCES users, command_id uuid NOT NULL UNIQUE, command_hash text NOT NULL,
 source_period uuid NOT NULL, target_period uuid, source_anchor bigint NOT NULL CHECK(source_anchor>0),
 target_limit integer NOT NULL CHECK(target_limit>=3), applies_at timestamptz NOT NULL CHECK(isfinite(applies_at)),
 retained_devices jsonb NOT NULL CHECK(jsonb_typeof(retained_devices)='array'), registry_hash text NOT NULL,
 revision bigint NOT NULL CHECK(revision>0), updated_at timestamptz NOT NULL,
 FOREIGN KEY(source_period,user_id) REFERENCES access_periods(id,user_id), FOREIGN KEY(target_period,user_id) REFERENCES access_periods(id,user_id)
);
CREATE FUNCTION guard_device_plan_history() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'device_plan_history_required'; END IF;
 IF NEW.user_id<>OLD.user_id OR NEW.revision<>OLD.revision+1 THEN RAISE EXCEPTION 'device_plan_revision_required'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER device_plan_history BEFORE UPDATE OR DELETE ON device_change_plans FOR EACH ROW EXECUTE FUNCTION guard_device_plan_history();
CREATE TABLE account_entitlement_projection (
 user_id uuid PRIMARY KEY REFERENCES users, next_transition_at timestamptz, due_at timestamptz, last_effective_hash text NOT NULL, generation bigint NOT NULL CHECK(generation>=0),
 expiry_at timestamptz, devices integer NOT NULL CHECK(devices>=0), CHECK((next_transition_at IS NULL)=(due_at IS NULL))
);
CREATE INDEX entitlement_due ON account_entitlement_projection(next_transition_at,user_id) WHERE next_transition_at IS NOT NULL;
-- Users have no independently writable expiry/device count. This view is derived only.
CREATE VIEW user_access_read_model AS SELECT u.id,u.access_state,p.expiry_at,p.devices,p.generation FROM users u LEFT JOIN account_entitlement_projection p ON p.user_id=u.id;
CREATE TABLE security_recovery_state (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), restore_epoch uuid NOT NULL, recovery_hold boolean NOT NULL, restore_completed_at timestamptz, revision bigint NOT NULL CHECK(revision>0)
);
CREATE TABLE sales_policy (
 scope text PRIMARY KEY CHECK(scope IN ('all','ordinary_period','device_extension','bypass_pack')), mode text NOT NULL CHECK(mode IN ('open','paused','recovery_hold')),
 revision bigint NOT NULL CHECK(revision>0), actor text NOT NULL CHECK(actor<>''), reason text NOT NULL CHECK(reason<>''), changed_at timestamptz NOT NULL DEFAULT NOW()
);
-- Policy revisions cannot go backwards or return to a previous CAS token.
CREATE FUNCTION sales_policy_revision_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'sales policy cannot be deleted'; END IF;
 IF TG_OP='INSERT' THEN
  IF NEW.revision<>1 THEN RAISE EXCEPTION 'initial sales revision must be one'; END IF;
 ELSE
  IF NEW.scope<>OLD.scope OR NEW.revision<>OLD.revision+1 THEN RAISE EXCEPTION 'sales revision must advance exactly once'; END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER sales_policy_revision BEFORE INSERT OR UPDATE OR DELETE ON sales_policy FOR EACH ROW EXECUTE FUNCTION sales_policy_revision_guard();
CREATE TABLE remote_identities (
 id uuid PRIMARY KEY, user_id uuid NOT NULL REFERENCES users, mode text NOT NULL CHECK(mode IN ('ordinary','bypass')), epoch bigint NOT NULL CHECK(epoch>0), remote_ref text NOT NULL CHECK(remote_ref<>''),
 state text NOT NULL CHECK(state IN ('current','retired','unknown')), UNIQUE(id,user_id), UNIQUE(remote_ref)
);
CREATE TABLE inbound_guard_state (
 singleton boolean PRIMARY KEY DEFAULT TRUE CHECK(singleton), bypass_hash text NOT NULL, observed_at timestamptz NOT NULL, revision bigint NOT NULL CHECK(revision>0)
);

CREATE TABLE inbound_policy_checks (
 policy_hash text PRIMARY KEY CHECK(policy_hash ~ '^[a-f0-9]{64}$'), bypass_hash text NOT NULL,
 state text NOT NULL CHECK(state IN ('clear','quarantined','unknown')), reason text NOT NULL,
 observation_hash text NOT NULL, checked_at timestamptz NOT NULL, valid_until timestamptz NOT NULL,
 revision bigint NOT NULL CHECK(revision>0), CHECK(valid_until>checked_at)
);
CREATE UNIQUE INDEX one_current_identity ON remote_identities(user_id,mode) WHERE state='current';
CREATE TABLE vpn_projection (
 identity_id uuid PRIMARY KEY REFERENCES remote_identities, desired_generation bigint NOT NULL CHECK(desired_generation>=0), applied_generation bigint NOT NULL CHECK(applied_generation>=0 AND applied_generation<=desired_generation),
 desired jsonb NOT NULL CHECK(jsonb_typeof(desired)='object'), last_attempt_id uuid, phase text NOT NULL CHECK(phase IN ('idle','inflight','unknown','terminal')),
 lease_token uuid, lease_until timestamptz, next_attempt_at timestamptz NOT NULL, oldest_due_at timestamptz NOT NULL, last_safe_error text,
 safety_due_at timestamptz, applied_at timestamptz, applied_proof jsonb CHECK(applied_proof IS NULL OR jsonb_typeof(applied_proof)='object'),
 CHECK((lease_token IS NULL)=(lease_until IS NULL)), CHECK(phase NOT IN ('inflight','unknown') OR last_attempt_id IS NOT NULL)
);
CREATE INDEX vpn_due ON vpn_projection(phase,next_attempt_at,identity_id);
CREATE TABLE vpn_write_attempts (
 id uuid PRIMARY KEY, identity_id uuid NOT NULL REFERENCES remote_identities, restore_epoch uuid NOT NULL, identity_epoch bigint NOT NULL CHECK(identity_epoch>0), generation bigint NOT NULL CHECK(generation>0),
 desired jsonb NOT NULL CHECK(jsonb_typeof(desired)='object'), phase text NOT NULL CHECK(phase IN ('inflight','unknown','terminal')),
 started_at timestamptz NOT NULL DEFAULT NOW(), terminal_at timestamptz, terminal_proof jsonb,
 UNIQUE(id,identity_id), CHECK((phase='terminal')=(terminal_at IS NOT NULL AND terminal_proof IS NOT NULL)), CHECK(terminal_proof IS NULL OR (jsonb_typeof(terminal_proof)='object' AND terminal_proof<>'{}'::jsonb))
);
CREATE UNIQUE INDEX one_open_remote_write ON vpn_write_attempts(identity_id) WHERE phase IN ('inflight','unknown');
ALTER TABLE vpn_projection ADD CONSTRAINT projection_attempt_identity FOREIGN KEY(last_attempt_id,identity_id) REFERENCES vpn_write_attempts(id,identity_id);
CREATE FUNCTION immutable_vpn_attempt() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'remote_attempt_history_required'; END IF;
 IF ROW(NEW.id,NEW.identity_id,NEW.restore_epoch,NEW.identity_epoch,NEW.generation,NEW.desired,NEW.started_at) IS DISTINCT FROM ROW(OLD.id,OLD.identity_id,OLD.restore_epoch,OLD.identity_epoch,OLD.generation,OLD.desired,OLD.started_at)
 OR (OLD.phase='terminal' AND ROW(NEW.phase,NEW.terminal_at,NEW.terminal_proof) IS DISTINCT FROM ROW(OLD.phase,OLD.terminal_at,OLD.terminal_proof))
 OR (OLD.phase='unknown' AND NEW.phase='inflight') THEN RAISE EXCEPTION 'immutable_remote_attempt'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER remote_attempt_history BEFORE UPDATE OR DELETE ON vpn_write_attempts FOR EACH ROW EXECUTE FUNCTION immutable_vpn_attempt();
CREATE FUNCTION guard_vpn_generation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'projection_history_required'; END IF;
 IF NEW.identity_id<>OLD.identity_id OR NEW.desired_generation<OLD.desired_generation OR NEW.applied_generation<OLD.applied_generation
 OR (NEW.desired IS DISTINCT FROM OLD.desired AND NEW.desired_generation<=OLD.desired_generation)
 OR (OLD.phase IN ('inflight','unknown') AND NEW.last_attempt_id IS DISTINCT FROM OLD.last_attempt_id) THEN RAISE EXCEPTION 'projection_fence_required'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER projection_generation BEFORE UPDATE OR DELETE ON vpn_projection FOR EACH ROW EXECUTE FUNCTION guard_vpn_generation();
CREATE FUNCTION immutable_remote_scope() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'remote_identity_history_required'; END IF;
 IF ROW(NEW.id,NEW.user_id,NEW.mode,NEW.remote_ref) IS DISTINCT FROM ROW(OLD.id,OLD.user_id,OLD.mode,OLD.remote_ref) OR NEW.epoch<OLD.epoch THEN RAISE EXCEPTION 'immutable_remote_identity'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER remote_identity_scope BEFORE UPDATE OR DELETE ON remote_identities FOR EACH ROW EXECUTE FUNCTION immutable_remote_scope();
CREATE TABLE bypass_accounts (
 user_id uuid PRIMARY KEY REFERENCES users, remote_identity uuid, credited_bytes bigint NOT NULL CHECK(credited_bytes>=0), billable_used_bytes bigint NOT NULL CHECK(billable_used_bytes>=0), raw_highwater bigint NOT NULL CHECK(raw_highwater>=0),
 counter_offset bigint NOT NULL CHECK(counter_offset>=0), counter_epoch bigint NOT NULL CHECK(counter_epoch>0), quota_generation bigint NOT NULL CHECK(quota_generation>=0),
 applied_state text NOT NULL CHECK(applied_state IN ('pending','applied','unknown','paused','exhausted')), FOREIGN KEY(remote_identity,user_id) REFERENCES remote_identities(id,user_id),
 effective_highwater bigint NOT NULL DEFAULT 0 CHECK(effective_highwater>=raw_highwater), overrun_bytes bigint NOT NULL DEFAULT 0 CHECK(overrun_bytes>=0),
 period_highwater bigint NOT NULL DEFAULT 0 CHECK(period_highwater>=0), limited_floor bigint NOT NULL DEFAULT 0 CHECK(limited_floor>=0 AND limited_floor<=effective_highwater),
 limited_seen boolean NOT NULL DEFAULT FALSE, generation_closed boolean NOT NULL DEFAULT TRUE,
 billable_ceiling bigint NOT NULL DEFAULT 0 CHECK(billable_ceiling>=billable_used_bytes), revision bigint NOT NULL DEFAULT 1 CHECK(revision>0), last_observed_at timestamptz
);
CREATE TABLE bypass_grants (
 id uuid PRIMARY KEY, user_id uuid NOT NULL REFERENCES users, source_kind text NOT NULL CHECK(source_kind IN ('paid','trial','operator')), source_ref text NOT NULL CHECK(source_ref<>''), source_order uuid UNIQUE,
 credited_bytes bigint NOT NULL CHECK(credited_bytes>0), allocated_used_bytes bigint NOT NULL CHECK(allocated_used_bytes>=0), refunded_unused_bytes bigint NOT NULL CHECK(refunded_unused_bytes>=0),
 actor text NOT NULL CHECK(actor<>''), reason text NOT NULL CHECK(reason<>''), UNIQUE(source_kind,source_ref), UNIQUE(id,user_id),
 FOREIGN KEY(source_order,user_id) REFERENCES orders(id,user_id), CHECK((source_kind='paid')=(source_order IS NOT NULL)), CHECK(allocated_used_bytes::numeric+refunded_unused_bytes<=credited_bytes),
 credit_sequence bigserial UNIQUE, granted_at timestamptz NOT NULL DEFAULT NOW()
);
CREATE FUNCTION immutable_bypass_grant() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'bypass_source_history_required'; END IF;
 IF ROW(NEW.id,NEW.user_id,NEW.source_kind,NEW.source_ref,NEW.source_order,NEW.credited_bytes,NEW.actor,NEW.reason,NEW.credit_sequence,NEW.granted_at) IS DISTINCT FROM ROW(OLD.id,OLD.user_id,OLD.source_kind,OLD.source_ref,OLD.source_order,OLD.credited_bytes,OLD.actor,OLD.reason,OLD.credit_sequence,OLD.granted_at)
 OR NEW.allocated_used_bytes<OLD.allocated_used_bytes OR NEW.refunded_unused_bytes<OLD.refunded_unused_bytes THEN RAISE EXCEPTION 'immutable_bypass_source'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER bypass_grant_history BEFORE UPDATE OR DELETE ON bypass_grants FOR EACH ROW EXECUTE FUNCTION immutable_bypass_grant();
CREATE TABLE traffic_observations (
 id uuid PRIMARY KEY, user_id uuid NOT NULL, identity_id uuid NOT NULL, restore_epoch uuid NOT NULL,
 identity_epoch bigint NOT NULL CHECK(identity_epoch>0), quota_generation bigint NOT NULL CHECK(quota_generation>=0),
 raw_lifetime bigint NOT NULL CHECK(raw_lifetime>=0), period_counter bigint NOT NULL CHECK(period_counter>=0), native_limit bigint NOT NULL CHECK(native_limit>0), limited boolean NOT NULL,
 evidence_ref text NOT NULL CHECK(evidence_ref<>''), observed_at timestamptz NOT NULL, kind text NOT NULL CHECK(kind IN ('sample','closed')),
 FOREIGN KEY(identity_id,user_id) REFERENCES remote_identities(id,user_id), UNIQUE(identity_id,identity_epoch,quota_generation,evidence_ref)
);
CREATE TRIGGER immutable_traffic_observation BEFORE UPDATE OR DELETE ON traffic_observations FOR EACH ROW EXECUTE FUNCTION append_only();
-- Immutable generation boundaries; aggregate overrun is history, never debt.
CREATE TABLE quota_generation_history (
 user_id uuid NOT NULL, identity_id uuid NOT NULL, restore_epoch uuid NOT NULL,
 identity_epoch bigint NOT NULL CHECK(identity_epoch>0), quota_generation bigint NOT NULL CHECK(quota_generation>0),
 kind text NOT NULL CHECK(kind IN ('open','closed')), snapshot jsonb NOT NULL CHECK(jsonb_typeof(snapshot)='object'),
 recorded_at timestamptz NOT NULL,
 PRIMARY KEY(identity_id,identity_epoch,quota_generation,kind),
 FOREIGN KEY(identity_id,user_id) REFERENCES remote_identities(id,user_id)
);
CREATE TRIGGER immutable_quota_generation BEFORE UPDATE OR DELETE ON quota_generation_history FOR EACH ROW EXECUTE FUNCTION append_only();
CREATE TABLE quota_late_observations (
 user_id uuid NOT NULL, identity_id uuid NOT NULL, restore_epoch uuid NOT NULL,
 identity_epoch bigint NOT NULL CHECK(identity_epoch>0), quota_generation bigint NOT NULL CHECK(quota_generation>0),
 evidence_ref text NOT NULL CHECK(evidence_ref<>''), sample jsonb NOT NULL CHECK(jsonb_typeof(sample)='object'),
 observed_at timestamptz NOT NULL, received_at timestamptz NOT NULL,
 disposition text NOT NULL CHECK(disposition IN ('covered','contradictory')),
 PRIMARY KEY(identity_id,identity_epoch,quota_generation,evidence_ref),
 FOREIGN KEY(identity_id,user_id) REFERENCES remote_identities(id,user_id)
);
CREATE TRIGGER immutable_quota_late_observation BEFORE UPDATE OR DELETE ON quota_late_observations FOR EACH ROW EXECUTE FUNCTION append_only();
CREATE TABLE quota_exhaustion_notifications (
 user_id uuid NOT NULL, identity_id uuid NOT NULL, restore_epoch uuid NOT NULL,
 identity_epoch bigint NOT NULL CHECK(identity_epoch>0), quota_generation bigint NOT NULL CHECK(quota_generation>0),
 credited_bytes bigint NOT NULL CHECK(credited_bytes>0), original_due_at timestamptz NOT NULL, next_attempt_at timestamptz NOT NULL,
 attempts bigint NOT NULL DEFAULT 0 CHECK(attempts>=0), lease_token uuid, lease_until timestamptz,
 delivered_at timestamptz, cancelled_at timestamptz,
 PRIMARY KEY(identity_id,identity_epoch,quota_generation), FOREIGN KEY(identity_id,user_id) REFERENCES remote_identities(id,user_id),
 CHECK((lease_token IS NULL)=(lease_until IS NULL)), CHECK(delivered_at IS NULL OR cancelled_at IS NULL)
);
CREATE INDEX quota_notice_due ON quota_exhaustion_notifications(next_attempt_at,original_due_at) WHERE delivered_at IS NULL AND cancelled_at IS NULL;
CREATE FUNCTION quota_notice_history() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'quota_notice_history_required'; END IF;
 IF ROW(NEW.user_id,NEW.identity_id,NEW.restore_epoch,NEW.identity_epoch,NEW.quota_generation,NEW.credited_bytes,NEW.original_due_at) IS DISTINCT FROM ROW(OLD.user_id,OLD.identity_id,OLD.restore_epoch,OLD.identity_epoch,OLD.quota_generation,OLD.credited_bytes,OLD.original_due_at)
 OR NEW.attempts<OLD.attempts OR (OLD.delivered_at IS NOT NULL AND NEW.delivered_at IS DISTINCT FROM OLD.delivered_at) OR (OLD.cancelled_at IS NOT NULL AND NEW.cancelled_at IS DISTINCT FROM OLD.cancelled_at) THEN RAISE EXCEPTION 'immutable_quota_notice_source'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER quota_notice_history BEFORE UPDATE OR DELETE ON quota_exhaustion_notifications FOR EACH ROW EXECUTE FUNCTION quota_notice_history();
CREATE TABLE traffic_adjustments (
 command_id uuid PRIMARY KEY, grant_id uuid NOT NULL, user_id uuid NOT NULL, signed_bytes bigint NOT NULL CHECK(signed_bytes<>0), actor text NOT NULL CHECK(actor<>''), reason text NOT NULL CHECK(reason<>''),
 evidence jsonb NOT NULL CHECK(jsonb_typeof(evidence)='object'), applied_at timestamptz NOT NULL DEFAULT NOW(), FOREIGN KEY(grant_id,user_id) REFERENCES bypass_grants(id,user_id)
);
CREATE UNIQUE INDEX traffic_adjustment_source ON traffic_adjustments(user_id,(evidence->>'source_kind'),(evidence->>'source_ref')) WHERE evidence ? 'source_ref';
CREATE TABLE promo_definitions (
 code text PRIMARY KEY CHECK(code ~ '^[A-Z0-9_-]{1,64}$'), kind text NOT NULL CHECK(kind IN ('discount','days')),
 reward bigint NOT NULL CHECK(reward>0), max_uses bigint NOT NULL CHECK(max_uses>0), current_uses bigint NOT NULL DEFAULT 0 CHECK(current_uses>=0 AND current_uses<=max_uses),
 only_new boolean NOT NULL, expires_at timestamptz, grant_valid_until timestamptz,
 terms jsonb NOT NULL CHECK(jsonb_typeof(terms)='object'), CHECK(kind<>'discount' OR reward<=100)
);
CREATE TABLE promo_grants (
 ref text PRIMARY KEY CHECK(ref::uuid::text=ref), user_id uuid NOT NULL REFERENCES users, code text NOT NULL REFERENCES promo_definitions,
 kind text NOT NULL CHECK(kind IN ('discount','days')), reward bigint NOT NULL CHECK(reward>0), terms jsonb NOT NULL CHECK(jsonb_typeof(terms)='object'),
 state text NOT NULL CHECK(state IN ('available','consumed','granted')), revision bigint NOT NULL CHECK(revision>0),
 redeemed_at timestamptz NOT NULL, valid_until timestamptz, period_id uuid,
 UNIQUE(user_id,code), FOREIGN KEY(period_id,user_id) REFERENCES access_periods(id,user_id), CHECK((kind='days')=(period_id IS NOT NULL))
);
CREATE FUNCTION immutable_promo_grant() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'promo_grant_history_required'; END IF;
 IF ROW(NEW.ref,NEW.user_id,NEW.code,NEW.kind,NEW.reward,NEW.terms,NEW.redeemed_at,NEW.valid_until,NEW.period_id)
 IS DISTINCT FROM ROW(OLD.ref,OLD.user_id,OLD.code,OLD.kind,OLD.reward,OLD.terms,OLD.redeemed_at,OLD.valid_until,OLD.period_id)
 OR NEW.revision<>OLD.revision+1 OR OLD.state<>'available' OR NEW.state<>'consumed' THEN RAISE EXCEPTION 'immutable_promo_grant'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER promo_grant_history BEFORE UPDATE OR DELETE ON promo_grants FOR EACH ROW EXECUTE FUNCTION immutable_promo_grant();
CREATE TABLE promo_reservations (
 id uuid PRIMARY KEY, grant_ref text NOT NULL UNIQUE CHECK(grant_ref<>''), order_id uuid NOT NULL, user_id uuid NOT NULL,
 state text NOT NULL CHECK(state IN ('reserved','consumed','released','resolution_required')), revision bigint NOT NULL CHECK(revision>0), FOREIGN KEY(order_id,user_id) REFERENCES orders(id,user_id)
);
CREATE FUNCTION guard_promo_reservation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'promo_reservation_history_required'; END IF;
 IF NEW.grant_ref<>OLD.grant_ref OR NEW.user_id<>OLD.user_id OR NEW.id<>OLD.id OR NEW.revision<>OLD.revision+1
 OR OLD.state='consumed' OR (NEW.order_id<>OLD.order_id AND NOT(OLD.state='released' AND NEW.state='reserved')) THEN RAISE EXCEPTION 'promo_reservation_conflict'; END IF;
 IF NEW.state='released' AND (EXISTS(SELECT 1 FROM financial_events WHERE order_id=OLD.order_id AND kind='paid') OR EXISTS(SELECT 1 FROM payment_attempts WHERE order_id=OLD.order_id AND (state<>'terminal' OR external_tx IS NOT NULL OR COALESCE(provider_status,'') NOT IN ('definite_no_charge','local_no_send')))) THEN RAISE EXCEPTION 'promo_obligation_unresolved'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER promo_reservation_history BEFORE UPDATE OR DELETE ON promo_reservations FOR EACH ROW EXECUTE FUNCTION guard_promo_reservation();
CREATE TABLE admin_audit (
 id uuid PRIMARY KEY, actor text NOT NULL CHECK(actor<>''), reason text NOT NULL CHECK(reason<>''), action text NOT NULL CHECK(action<>''), safe_diff jsonb NOT NULL CHECK(jsonb_typeof(safe_diff)='object'), occurred_at timestamptz NOT NULL DEFAULT NOW()
);
CREATE TRIGGER immutable_audit BEFORE UPDATE OR DELETE ON admin_audit FOR EACH ROW EXECUTE FUNCTION append_only();
CREATE TABLE legal_versions (
 id uuid PRIMARY KEY, version text NOT NULL UNIQUE CHECK(version<>''), content_hash text NOT NULL CHECK(content_hash ~ '^[a-f0-9]{64}$')
);
CREATE TABLE legal_acceptances (
 user_id uuid NOT NULL REFERENCES users, legal_version uuid NOT NULL REFERENCES legal_versions, accepted_at timestamptz NOT NULL DEFAULT NOW(), channel text NOT NULL CHECK(channel IN ('web','miniapp','telegram')), PRIMARY KEY(user_id,legal_version)
);
CREATE TABLE files (
 id uuid PRIMARY KEY, user_id uuid NOT NULL REFERENCES users, object_ref text NOT NULL UNIQUE CHECK(object_ref<>''), state text NOT NULL CHECK(state IN ('staged','attached','orphan')),
 size_bytes bigint NOT NULL CHECK(size_bytes>0), content_hash text NOT NULL, created_at timestamptz NOT NULL DEFAULT NOW(), UNIQUE(id,user_id)
);
CREATE TABLE support_tickets (
 id uuid PRIMARY KEY, user_id uuid NOT NULL REFERENCES users, revision bigint NOT NULL CHECK(revision>0), state text NOT NULL CHECK(state IN ('open','closed')), UNIQUE(id,user_id)
);
CREATE TABLE support_messages (
 id uuid PRIMARY KEY, ticket_id uuid NOT NULL, user_id uuid NOT NULL, body text NOT NULL, attachment_id uuid,
 created_at timestamptz NOT NULL DEFAULT NOW(), FOREIGN KEY(ticket_id,user_id) REFERENCES support_tickets(id,user_id), FOREIGN KEY(attachment_id,user_id) REFERENCES files(id,user_id)
);
CREATE TABLE delivery_jobs (
 id uuid PRIMARY KEY, user_id uuid NOT NULL REFERENCES users, source_ref text NOT NULL UNIQUE, state text NOT NULL CHECK(state IN ('pending','leased','delivered','failed','unknown')),
 lease_token uuid, lease_until timestamptz, next_attempt_at timestamptz NOT NULL, attempts integer NOT NULL CHECK(attempts>=0), safe_error text, CHECK((lease_token IS NULL)=(lease_until IS NULL))
);
CREATE INDEX delivery_due ON delivery_jobs(state,next_attempt_at,id);

-- Grants hold the sole balance; adjustments are immutable linked receipts.
-- A negative receipt consumes an already recorded unused withdrawal once.
CREATE FUNCTION bounded_traffic_adjustment() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE g bypass_grants; withdrawn numeric;
BEGIN
 SELECT * INTO STRICT g FROM bypass_grants WHERE id=NEW.grant_id FOR UPDATE;
 IF NEW.signed_bytes>0 THEN
  IF g.credited_bytes<>NEW.signed_bytes OR g.allocated_used_bytes<>0 OR g.refunded_unused_bytes<>0
   OR g.source_kind NOT IN ('operator','trial')
   OR g.source_kind IS DISTINCT FROM NEW.evidence->>'source_kind'
   OR g.source_ref IS DISTINCT FROM NEW.evidence->>'source_ref'
   OR EXISTS(SELECT 1 FROM traffic_adjustments WHERE grant_id=NEW.grant_id) THEN
   RAISE EXCEPTION 'positive_adjustment_requires_unique_backing_grant';
  END IF;
 ELSE
  SELECT COALESCE(SUM(-signed_bytes::numeric),0) INTO withdrawn FROM traffic_adjustments WHERE grant_id=NEW.grant_id AND signed_bytes<0;
  IF withdrawn-NEW.signed_bytes::numeric>g.refunded_unused_bytes THEN RAISE EXCEPTION 'traffic_adjustment_exceeds_unused'; END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER traffic_bound BEFORE INSERT ON traffic_adjustments FOR EACH ROW EXECUTE FUNCTION bounded_traffic_adjustment();
CREATE TRIGGER immutable_traffic_adjustment BEFORE UPDATE OR DELETE ON traffic_adjustments FOR EACH ROW EXECUTE FUNCTION append_only();
CREATE TRIGGER immutable_compensation BEFORE UPDATE OR DELETE ON activation_compensations FOR EACH ROW EXECUTE FUNCTION append_only();

CREATE FUNCTION exact_paid_event() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE o orders;
BEGIN
 SELECT * INTO STRICT o FROM orders WHERE id=NEW.order_id FOR UPDATE;
 IF NEW.kind='paid' AND (NEW.amount_minor<>o.amount_minor OR NEW.currency<>o.currency) THEN RAISE EXCEPTION 'paid_amount_currency_mismatch'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER exact_paid BEFORE INSERT ON financial_events FOR EACH ROW EXECUTE FUNCTION exact_paid_event();
CREATE FUNCTION preserve_extension_bounds() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF EXISTS(SELECT 1 FROM device_extensions e JOIN access_periods p ON p.id=e.period_id WHERE p.id=NEW.id AND e.state='active' AND (e.starts_at<p.starts_at OR e.ends_at>p.ends_at)) THEN RAISE EXCEPTION 'extension_outside_period'; END IF;
 RETURN NEW;
END $$;
CREATE CONSTRAINT TRIGGER period_extension_bounds AFTER UPDATE ON access_periods DEFERRABLE INITIALLY IMMEDIATE FOR EACH ROW EXECUTE FUNCTION preserve_extension_bounds();

-- T098 source consumers: consent/pending/rule/execution share the allocator DB.
-- No programme/rule is enabled by installing this schema.
CREATE TABLE benefit_configuration (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), revision bigint NOT NULL CHECK(revision>0),
 legal_version text NOT NULL CHECK(legal_version<>''), trial_enabled boolean NOT NULL DEFAULT false,
 trial_days integer NOT NULL CHECK(trial_days BETWEEN 0 AND 3650), ordinary_policy jsonb NOT NULL CHECK(jsonb_typeof(ordinary_policy)='object'),
 CHECK(NOT trial_enabled OR trial_days>0)
);
CREATE TABLE benefit_consents (
 user_id uuid NOT NULL REFERENCES users, version text NOT NULL CHECK(version<>''),
 source text NOT NULL CHECK(source IN ('web','miniapp','bot')), accepted_at timestamptz NOT NULL,
 PRIMARY KEY(user_id,version)
);
CREATE TRIGGER immutable_benefit_consent BEFORE UPDATE OR DELETE ON benefit_consents FOR EACH ROW EXECUTE FUNCTION append_only();
CREATE TABLE benefit_preferences (
 user_id uuid PRIMARY KEY REFERENCES users, marketing boolean NOT NULL DEFAULT false, changed_at timestamptz NOT NULL
);
CREATE TABLE benefit_trials (
 user_id uuid PRIMARY KEY REFERENCES users, consent_version text NOT NULL, days integer NOT NULL CHECK(days BETWEEN 0 AND 3650),
 policy_snapshot jsonb NOT NULL CHECK(jsonb_typeof(policy_snapshot)='object'),
 state text NOT NULL CHECK(state IN ('pending','granted','cancelled')), period_id uuid UNIQUE,
 created_at timestamptz NOT NULL, next_attempt_at timestamptz NOT NULL, attempts bigint NOT NULL DEFAULT 0 CHECK(attempts>=0),
 FOREIGN KEY(user_id,consent_version) REFERENCES benefit_consents(user_id,version), FOREIGN KEY(period_id,user_id) REFERENCES access_periods(id,user_id),
 CHECK((state='granted')=(period_id IS NOT NULL)), CHECK(state<>'pending' OR days>0)
);
CREATE TABLE benefit_rules (
 id bigint PRIMARY KEY CHECK(id>0), revision bigint NOT NULL CHECK(revision>0), active boolean NOT NULL DEFAULT false,
 inactivity_days integer NOT NULL CHECK(inactivity_days BETWEEN 0 AND 3650), days integer NOT NULL CHECK(days BETWEEN 1 AND 3650),
 notification text NOT NULL DEFAULT '' CHECK(length(notification)<=4096)
);
CREATE TABLE benefit_automation_pending (
 user_id uuid NOT NULL REFERENCES users, rule_id bigint NOT NULL REFERENCES benefit_rules,
 created_at timestamptz NOT NULL, next_attempt_at timestamptz NOT NULL, attempts bigint NOT NULL DEFAULT 0 CHECK(attempts>=0),
 PRIMARY KEY(user_id,rule_id)
);
CREATE TABLE benefit_executions (
 user_id uuid NOT NULL REFERENCES users, rule_id bigint NOT NULL REFERENCES benefit_rules,
 period_id uuid NOT NULL UNIQUE, executed_at timestamptz NOT NULL,
 PRIMARY KEY(user_id,rule_id), FOREIGN KEY(period_id,user_id) REFERENCES access_periods(id,user_id)
);
CREATE TRIGGER immutable_benefit_execution BEFORE UPDATE OR DELETE ON benefit_executions FOR EACH ROW EXECUTE FUNCTION append_only();
CREATE TABLE benefit_notifications (
 user_id uuid NOT NULL, rule_id bigint NOT NULL, body text NOT NULL CHECK(length(body) BETWEEN 1 AND 4096), created_at timestamptz NOT NULL,
 PRIMARY KEY(user_id,rule_id), FOREIGN KEY(user_id,rule_id) REFERENCES benefit_executions(user_id,rule_id)
);
CREATE TRIGGER immutable_benefit_notification BEFORE UPDATE OR DELETE ON benefit_notifications FOR EACH ROW EXECUTE FUNCTION append_only();
CREATE FUNCTION preserve_benefit_trial() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' OR ROW(NEW.user_id,NEW.consent_version,NEW.days,NEW.policy_snapshot,NEW.created_at) IS DISTINCT FROM ROW(OLD.user_id,OLD.consent_version,OLD.days,OLD.policy_snapshot,OLD.created_at)
 OR (OLD.state<>'pending' AND ROW(NEW.state,NEW.period_id) IS DISTINCT FROM ROW(OLD.state,OLD.period_id))
 THEN RAISE EXCEPTION 'immutable_initial_trial_source'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER bounded_benefit_trial BEFORE UPDATE OR DELETE ON benefit_trials FOR EACH ROW EXECUTE FUNCTION preserve_benefit_trial();
CREATE FUNCTION exact_benefit_source() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE p access_periods;
BEGIN
 IF TG_TABLE_NAME='benefit_trials' THEN
  IF NEW.state<>'granted' THEN RETURN NEW; END IF;
 END IF;
 SELECT * INTO STRICT p FROM access_periods WHERE id=NEW.period_id AND user_id=NEW.user_id;
 IF TG_TABLE_NAME='benefit_trials' THEN
  IF p.source_kind<>'trial' OR p.source_ref<>NEW.user_id::text||':initial_trial' OR p.duration_days<>NEW.days OR p.policy_snapshot<>NEW.policy_snapshot THEN RAISE EXCEPTION 'trial_source_mismatch'; END IF;
 ELSE
  IF p.source_kind<>'automation' OR p.source_ref<>NEW.user_id::text||':automation:'||NEW.rule_id::text THEN RAISE EXCEPTION 'automation_source_mismatch'; END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER exact_trial_source BEFORE INSERT OR UPDATE ON benefit_trials FOR EACH ROW EXECUTE FUNCTION exact_benefit_source();
CREATE TRIGGER exact_automation_source BEFORE INSERT ON benefit_executions FOR EACH ROW EXECUTE FUNCTION exact_benefit_source();
-- T018: public approved bytes, never downloaded/mutable third-party legal URLs.
CREATE TABLE legal_revisions (
 version text PRIMARY KEY CHECK(version ~ '^[a-f0-9]{64}$'), bundle jsonb NOT NULL CHECK(jsonb_typeof(bundle)='object'),
 content_hashes jsonb NOT NULL CHECK(jsonb_typeof(content_hashes)='object'),
 publisher text NOT NULL CHECK(publisher<>''), created_at timestamptz NOT NULL
);
CREATE TRIGGER immutable_legal_revision BEFORE UPDATE OR DELETE ON legal_revisions FOR EACH ROW EXECUTE FUNCTION append_only();
CREATE TABLE legal_current (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), revision bigint NOT NULL CHECK(revision>0),
 version text NOT NULL REFERENCES legal_revisions
);

-- T070 explicit ordinary-trial budget. No policy or programme is seeded/enabled.
CREATE TABLE trial_budget_policy (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), revision bigint NOT NULL CHECK(revision>0),
 enabled boolean NOT NULL, approval_ref text NOT NULL CHECK(approval_ref<>''),
 policy_hash text NOT NULL CHECK(policy_hash ~ '^[a-f0-9]{64}$'), trial_days integer NOT NULL CHECK(trial_days BETWEEN 1 AND 3650),
 loss_per_grant_minor bigint NOT NULL CHECK(loss_per_grant_minor>=0),
 daily_loss_limit_minor bigint NOT NULL CHECK(daily_loss_limit_minor>=0), daily_issuance_limit bigint NOT NULL CHECK(daily_issuance_limit>=0)
);
CREATE FUNCTION trial_budget_policy_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'trial_budget_policy_history_required'; END IF;
 IF (TG_OP='INSERT' AND NEW.revision<>1) OR (TG_OP='UPDATE' AND NEW.revision<>OLD.revision+1) THEN RAISE EXCEPTION 'trial_budget_revision_required'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER trial_budget_revision BEFORE INSERT OR UPDATE OR DELETE ON trial_budget_policy FOR EACH ROW EXECUTE FUNCTION trial_budget_policy_revision();
CREATE TABLE trial_budget_days (
 utc_day date PRIMARY KEY, loss_reserved_minor bigint NOT NULL CHECK(loss_reserved_minor>=0), grants bigint NOT NULL CHECK(grants>=0)
);
CREATE FUNCTION monotone_trial_budget_day() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'trial_budget_day_history_required'; END IF;
 IF TG_OP='UPDATE' AND (NEW.utc_day<>OLD.utc_day OR NEW.loss_reserved_minor<OLD.loss_reserved_minor OR NEW.grants<OLD.grants) THEN RAISE EXCEPTION 'trial_budget_day_cannot_reset'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER trial_budget_monotone BEFORE UPDATE OR DELETE ON trial_budget_days FOR EACH ROW EXECUTE FUNCTION monotone_trial_budget_day();
CREATE TABLE trial_budget_reservations (
 user_id uuid PRIMARY KEY REFERENCES users, utc_day date NOT NULL REFERENCES trial_budget_days,
 source_kind text NOT NULL DEFAULT 'trial' CHECK(source_kind='trial'), source_ref text GENERATED ALWAYS AS (user_id::text||':initial_trial') STORED,
 policy_revision bigint NOT NULL CHECK(policy_revision>0), policy_snapshot jsonb NOT NULL CHECK(jsonb_typeof(policy_snapshot)='object'),
 policy_hash text NOT NULL, trial_days integer NOT NULL CHECK(trial_days BETWEEN 1 AND 3650),
 loss_minor bigint NOT NULL CHECK(loss_minor>=0), reserved_at timestamptz NOT NULL CHECK(isfinite(reserved_at)),
 CHECK(utc_day=(reserved_at AT TIME ZONE 'UTC')::date),
 FOREIGN KEY(source_kind,source_ref) REFERENCES access_periods(source_kind,source_ref) DEFERRABLE INITIALLY DEFERRED
);
CREATE INDEX trial_budget_reservation_day ON trial_budget_reservations(utc_day);
CREATE TRIGGER trial_budget_receipt_history BEFORE UPDATE OR DELETE ON trial_budget_reservations FOR EACH ROW EXECUTE FUNCTION append_only();
CREATE FUNCTION exact_trial_budget_day() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE d date; actual_loss numeric; actual_grants bigint; reserved bigint; granted bigint;
BEGIN
 d:=NEW.utc_day;
 SELECT COALESCE(sum(loss_minor),0),count(*) INTO actual_loss,actual_grants FROM trial_budget_reservations WHERE utc_day=d;
 SELECT loss_reserved_minor,grants INTO reserved,granted FROM trial_budget_days WHERE utc_day=d;
 IF NOT FOUND OR reserved<>actual_loss OR granted<>actual_grants THEN RAISE EXCEPTION 'trial_budget_counter_receipt_mismatch'; END IF;
 IF TG_TABLE_NAME='trial_budget_reservations' THEN
  IF NOT EXISTS(SELECT 1 FROM access_periods p WHERE p.source_kind='trial' AND p.source_ref=NEW.source_ref AND p.user_id=NEW.user_id AND p.policy_hash=NEW.policy_hash AND p.duration_days=NEW.trial_days AND p.base_devices=3 AND p.paid_devices=0) THEN RAISE EXCEPTION 'trial_budget_source_mismatch'; END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE CONSTRAINT TRIGGER trial_budget_counter_exact AFTER INSERT OR UPDATE ON trial_budget_days DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION exact_trial_budget_day();
CREATE CONSTRAINT TRIGGER trial_budget_receipt_exact AFTER INSERT ON trial_budget_reservations DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION exact_trial_budget_day();

-- Canonical authentication state, in the same primary as commercial rights.
-- Fresh-install baseline only; never run legacy migrations against this schema.
CREATE TABLE admin_users (
 id serial PRIMARY KEY, login text NOT NULL UNIQUE CHECK(login<>''),
 password_hash text NOT NULL CHECK(password_hash<>''),
 role text NOT NULL CHECK(role IN ('admin','moderator','disabled')),
 name text NOT NULL DEFAULT '', telegram_id bigint NOT NULL DEFAULT 0,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE UNIQUE INDEX canonical_admin_telegram ON admin_users(telegram_id) WHERE telegram_id>0;
CREATE TABLE admin_mfa (
 admin_id integer PRIMARY KEY REFERENCES admin_users ON DELETE CASCADE,
 secret text NOT NULL CHECK(secret<>''), enabled boolean NOT NULL DEFAULT false,
 last_counter bigint NOT NULL DEFAULT 0 CHECK(last_counter>=0)
);
CREATE TABLE revoked_sessions (
 token_hash text PRIMARY KEY CHECK(token_hash ~ '^[a-f0-9]{64}$'), expires_at timestamptz NOT NULL
);
CREATE TABLE session_barriers (
 kind text NOT NULL CHECK(kind IN ('admin','user')), subject text NOT NULL CHECK(subject<>''),
 not_before timestamptz NOT NULL DEFAULT clock_timestamp(), PRIMARY KEY(kind,subject)
);
CREATE TABLE security_restrictions (
 operation_id uuid PRIMARY KEY,
 subject_kind text NOT NULL CHECK(subject_kind IN ('admin','user','remote_identity')),
 subject_id text NOT NULL CHECK(length(subject_id) BETWEEN 1 AND 256),
 revision bigint NOT NULL CHECK(revision>0),
 kind text NOT NULL CHECK(kind IN ('logout','revoke_all','role_remove','role_downgrade','ban','auth_revision','password_change','vpn_retire')),
 payload_hash text NOT NULL CHECK(payload_hash ~ '^[a-f0-9]{64}$'), restore_epoch uuid NOT NULL,
 recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 protection_state text NOT NULL DEFAULT 'confirmed' CHECK(protection_state IN ('pending','confirmed'))
);
CREATE INDEX security_restriction_subject ON security_restrictions(subject_kind,subject_id,kind);
