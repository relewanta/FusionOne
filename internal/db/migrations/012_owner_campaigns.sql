-- Owner campaign/template mutations share the non-cycling revision mechanism.
DO $$ DECLARE relation TEXT; BEGIN
 FOREACH relation IN ARRAY ARRAY['promocodes','support_templates'] LOOP
  EXECUTE format('ALTER TABLE %I ADD COLUMN owner_revision BIGINT NOT NULL DEFAULT nextval(''owner_revision_seq'') CHECK(owner_revision>0)',relation);
  EXECUTE format('CREATE TRIGGER owner_revision_stamp BEFORE INSERT OR UPDATE ON %I FOR EACH ROW EXECUTE FUNCTION advance_owner_revision()',relation);
 END LOOP;
END $$;
-- Coupon text is never an audit subject (nor a reversible dictionary hash).
ALTER TABLE promocodes ADD COLUMN owner_audit_id UUID NOT NULL DEFAULT gen_random_uuid() UNIQUE;
ALTER TABLE owner_config_revisions DROP CONSTRAINT owner_config_revisions_kind_check;
ALTER TABLE owner_config_revisions ADD CHECK(kind IN ('settings','notifications'));
INSERT INTO owner_config_revisions(kind) VALUES('notifications');
CREATE FUNCTION advance_notification_owner_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE owner_config_revisions SET revision=nextval('owner_revision_seq') WHERE kind='notifications';
 IF NOT FOUND THEN RAISE EXCEPTION 'notification revision unavailable'; END IF;
 RETURN NULL;
END $$;
CREATE TRIGGER notification_owner_revision BEFORE INSERT OR UPDATE OR DELETE ON notification_scenarios FOR EACH STATEMENT EXECUTE FUNCTION advance_notification_owner_revision();
ALTER TABLE owner_domain_audit DROP CONSTRAINT owner_domain_audit_resource_check;
ALTER TABLE owner_domain_audit ADD CHECK(resource IN ('tariff','gb_package','automation','settings','promo','support_template','notification_settings'));
ALTER TABLE owner_domain_audit DROP CONSTRAINT owner_domain_audit_check;
ALTER TABLE owner_domain_audit ADD CONSTRAINT owner_domain_audit_subject_id_check CHECK(subject_id ~ '^([0-9a-f-]{36}|[1-9][0-9]{0,18})$' OR (resource IN ('settings','notification_settings') AND subject_id='singleton'));
