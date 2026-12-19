-- MFA configuration participates in the staff revision. Login OTP consumption
-- is authentication state and does not invalidate an editor's config snapshot.
CREATE FUNCTION advance_staff_mfa_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='UPDATE' AND NEW.secret IS NOT DISTINCT FROM OLD.secret AND NEW.enabled IS NOT DISTINCT FROM OLD.enabled THEN RETURN NEW; END IF;
 IF TG_OP='DELETE' THEN
  UPDATE admin_users SET owner_revision=owner_revision WHERE id=OLD.admin_id;
  RETURN OLD;
 END IF;
 UPDATE admin_users SET owner_revision=owner_revision WHERE id=NEW.admin_id;
 RETURN NEW;
END $$;
CREATE TRIGGER staff_mfa_revision AFTER INSERT OR UPDATE OR DELETE ON admin_mfa FOR EACH ROW EXECUTE FUNCTION advance_staff_mfa_revision();
ALTER TABLE owner_domain_audit DROP CONSTRAINT owner_domain_audit_resource_check;
ALTER TABLE owner_domain_audit ADD CHECK(resource IN ('tariff','gb_package','automation','settings','promo','support_template','notification_settings','team','bypass_config','mailing','staff_security'));
ALTER TABLE owner_domain_audit DROP CONSTRAINT owner_domain_audit_reason_code_check;
ALTER TABLE owner_domain_audit ADD CHECK(reason_code IN ('owner_create','owner_update','owner_delete','security_setup_mfa','security_enable_mfa','security_disable_mfa','security_password','security_revoke_all'));
