ALTER TABLE guide_images ADD COLUMN owner_revision BIGINT NOT NULL DEFAULT nextval('owner_revision_seq') CHECK(owner_revision>0);
ALTER TABLE guide_images ADD COLUMN delete_operation_id UUID;
CREATE TRIGGER owner_revision_stamp BEFORE INSERT OR UPDATE ON guide_images FOR EACH ROW EXECUTE FUNCTION advance_owner_revision();
ALTER TABLE owner_domain_audit DROP CONSTRAINT owner_domain_audit_resource_check;
ALTER TABLE owner_domain_audit ADD CHECK(resource IN ('tariff','gb_package','automation','settings','promo','support_template','notification_settings','team','bypass_config','mailing','staff_security','user_access','guide_image'));
