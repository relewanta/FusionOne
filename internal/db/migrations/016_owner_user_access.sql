ALTER TABLE users ADD COLUMN owner_revision BIGINT NOT NULL DEFAULT nextval('owner_revision_seq') CHECK(owner_revision>0);
CREATE FUNCTION advance_owner_user_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='INSERT' THEN NEW.owner_revision:=nextval('owner_revision_seq'); RETURN NEW; END IF;
 IF NEW.owner_revision IS DISTINCT FROM OLD.owner_revision OR NEW.expire_at IS DISTINCT FROM OLD.expire_at OR NEW.devices_count IS DISTINCT FROM OLD.devices_count OR NEW.is_active IS DISTINCT FROM OLD.is_active OR NEW.tariff_id IS DISTINCT FROM OLD.tariff_id THEN
  NEW.owner_revision:=nextval('owner_revision_seq');
 ELSE NEW.owner_revision:=OLD.owner_revision;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER owner_user_revision BEFORE INSERT OR UPDATE ON users FOR EACH ROW EXECUTE FUNCTION advance_owner_user_revision();
ALTER TABLE owner_domain_audit ADD COLUMN operation_id UUID NOT NULL DEFAULT gen_random_uuid();
CREATE INDEX owner_domain_audit_operation ON owner_domain_audit(operation_id,id);
ALTER TABLE owner_domain_audit DROP CONSTRAINT owner_domain_audit_resource_check;
ALTER TABLE owner_domain_audit ADD CHECK(resource IN ('tariff','gb_package','automation','settings','promo','support_template','notification_settings','team','bypass_config','mailing','staff_security','user_access'));
ALTER TABLE owner_domain_audit DROP CONSTRAINT owner_domain_audit_reason_code_check;
ALTER TABLE owner_domain_audit ADD CHECK(reason_code IN ('owner_create','owner_update','owner_delete','owner_compensate','security_setup_mfa','security_enable_mfa','security_disable_mfa','security_password','security_revoke_all'));
