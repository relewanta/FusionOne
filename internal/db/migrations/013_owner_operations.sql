DO $$ DECLARE relation TEXT; BEGIN
 FOREACH relation IN ARRAY ARRAY['admin_users','bypass_config'] LOOP
  EXECUTE format('ALTER TABLE %I ADD COLUMN owner_revision BIGINT NOT NULL DEFAULT nextval(''owner_revision_seq'') CHECK(owner_revision>0)',relation);
  EXECUTE format('CREATE TRIGGER owner_revision_stamp BEFORE INSERT OR UPDATE ON %I FOR EACH ROW EXECUTE FUNCTION advance_owner_revision()',relation);
 END LOOP;
END $$;
ALTER TABLE owner_domain_audit DROP CONSTRAINT owner_domain_audit_resource_check;
ALTER TABLE owner_domain_audit ADD CHECK(resource IN ('tariff','gb_package','automation','settings','promo','support_template','notification_settings','team','bypass_config'));
ALTER TABLE owner_domain_audit DROP CONSTRAINT owner_domain_audit_subject_id_check;
ALTER TABLE owner_domain_audit ADD CONSTRAINT owner_domain_audit_subject_id_check CHECK(subject_id ~ '^([0-9a-f-]{36}|[1-9][0-9]{0,18})$' OR (resource IN ('settings','notification_settings','bypass_config') AND subject_id='singleton'));
