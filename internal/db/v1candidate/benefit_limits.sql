-- Additive R1 automation policy and monotone issuance counters.
ALTER TABLE benefit_rules ADD COLUMN name text NOT NULL DEFAULT '';
UPDATE benefit_rules SET name='Rule '||id::text WHERE name='';
ALTER TABLE benefit_rules ADD COLUMN daily_limit_days bigint NOT NULL DEFAULT 0 CHECK(daily_limit_days BETWEEN 0 AND 365000);
ALTER TABLE benefit_rules ADD COLUMN account_limit_days bigint NOT NULL DEFAULT 0 CHECK(account_limit_days BETWEEN 0 AND 3650);
ALTER TABLE benefit_rules ADD CONSTRAINT benefit_rule_name CHECK(length(name) BETWEEN 1 AND 100);
ALTER TABLE promo_definitions ADD COLUMN revision bigint NOT NULL DEFAULT 1 CHECK(revision>0);
ALTER TABLE promo_definitions ADD COLUMN disabled_at timestamptz;
ALTER TABLE benefit_preferences ADD COLUMN reminders boolean NOT NULL DEFAULT true;
ALTER TABLE benefit_preferences ADD COLUMN traffic boolean NOT NULL DEFAULT true;
ALTER TABLE benefit_preferences ADD COLUMN support boolean NOT NULL DEFAULT true;
ALTER TABLE benefit_preferences ADD COLUMN timezone text NOT NULL DEFAULT 'UTC' CHECK(length(timezone) BETWEEN 1 AND 100);
ALTER TABLE benefit_preferences ADD COLUMN quiet_hours boolean NOT NULL DEFAULT false;
ALTER TABLE benefit_preferences ADD COLUMN quiet_start smallint NOT NULL DEFAULT 22 CHECK(quiet_start BETWEEN 0 AND 23);
ALTER TABLE benefit_preferences ADD COLUMN quiet_end smallint NOT NULL DEFAULT 8 CHECK(quiet_end BETWEEN 0 AND 23);
ALTER TABLE benefit_preferences ADD COLUMN marketing_consent_at timestamptz;
ALTER TABLE benefit_preferences ADD CONSTRAINT benefit_marketing_consent_consistent CHECK(marketing_consent_at IS NULL OR marketing);
ALTER TABLE users ADD COLUMN onboarding_completed boolean NOT NULL DEFAULT false;

CREATE TABLE benefit_rule_daily_budget (
 rule_id bigint NOT NULL REFERENCES benefit_rules, utc_day date NOT NULL,
 granted_days bigint NOT NULL CHECK(granted_days>=0), PRIMARY KEY(rule_id,utc_day)
);
CREATE FUNCTION monotone_benefit_rule_budget() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'benefit_rule_budget_is_monotone'; END IF;
 IF NEW.rule_id<>OLD.rule_id OR NEW.utc_day<>OLD.utc_day OR NEW.granted_days<OLD.granted_days THEN
  RAISE EXCEPTION 'benefit_rule_budget_is_monotone';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER benefit_rule_daily_budget_monotone BEFORE UPDATE OR DELETE ON benefit_rule_daily_budget FOR EACH ROW EXECUTE FUNCTION monotone_benefit_rule_budget();

CREATE TABLE benefit_rule_account_budget (
 rule_id bigint NOT NULL REFERENCES benefit_rules, user_id uuid NOT NULL REFERENCES users,
 granted_days bigint NOT NULL CHECK(granted_days>=0), PRIMARY KEY(rule_id,user_id)
);
CREATE FUNCTION monotone_benefit_rule_account_budget() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'benefit_rule_budget_is_monotone'; END IF;
 IF NEW.rule_id<>OLD.rule_id OR NEW.user_id<>OLD.user_id OR NEW.granted_days<OLD.granted_days THEN
  RAISE EXCEPTION 'benefit_rule_budget_is_monotone';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER benefit_rule_account_budget_monotone BEFORE UPDATE OR DELETE ON benefit_rule_account_budget FOR EACH ROW EXECUTE FUNCTION monotone_benefit_rule_account_budget();

-- Preserve historical awards when limits become configurable. The unique
-- execution ledger is the source of truth; only automation periods count.
INSERT INTO benefit_rule_daily_budget(rule_id,utc_day,granted_days)
SELECT e.rule_id,(e.executed_at AT TIME ZONE 'UTC')::date,sum(p.duration_days)::bigint
FROM benefit_executions e JOIN access_periods p ON p.id=e.period_id
GROUP BY e.rule_id,(e.executed_at AT TIME ZONE 'UTC')::date;
INSERT INTO benefit_rule_account_budget(rule_id,user_id,granted_days)
SELECT e.rule_id,e.user_id,sum(p.duration_days)::bigint
FROM benefit_executions e JOIN access_periods p ON p.id=e.period_id
GROUP BY e.rule_id,e.user_id;

CREATE SEQUENCE benefit_rule_id_seq AS bigint;
SELECT setval('benefit_rule_id_seq',COALESCE((SELECT max(id) FROM benefit_rules),0)+1,false);
