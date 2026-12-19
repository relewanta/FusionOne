ALTER TABLE mailings ADD COLUMN owner_revision BIGINT NOT NULL DEFAULT nextval('owner_revision_seq') CHECK(owner_revision>0);
CREATE TRIGGER owner_revision_stamp BEFORE INSERT OR UPDATE ON mailings FOR EACH ROW EXECUTE FUNCTION advance_owner_revision();
ALTER TABLE owner_domain_audit DROP CONSTRAINT owner_domain_audit_resource_check;
ALTER TABLE owner_domain_audit ADD CHECK(resource IN ('tariff','gb_package','automation','settings','promo','support_template','notification_settings','team','bypass_config','mailing'));
