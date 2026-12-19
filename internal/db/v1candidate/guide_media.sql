ALTER TABLE owner_domain_audit DROP CONSTRAINT IF EXISTS owner_domain_audit_resource_check;
ALTER TABLE owner_domain_audit DROP CONSTRAINT IF EXISTS owner_domain_audit_subject_id_check;
ALTER TABLE owner_domain_audit DROP CONSTRAINT IF EXISTS owner_domain_audit_action_check;
ALTER TABLE owner_domain_audit DROP CONSTRAINT IF EXISTS owner_domain_audit_reason_code_check;
ALTER TABLE owner_domain_audit ADD COLUMN operation_id uuid NOT NULL DEFAULT gen_random_uuid();
ALTER TABLE owner_domain_audit ADD CONSTRAINT owner_domain_audit_operation_id_key UNIQUE(operation_id);
ALTER TABLE owner_domain_audit ADD CONSTRAINT owner_domain_audit_resource_check
 CHECK(resource IN ('staff_security','guide_image','user_access','mailing','tariff','gb_package','team','bypass_config','promo','support_template','notification_settings','settings','automation'));
ALTER TABLE owner_domain_audit ADD CONSTRAINT owner_domain_audit_subject_id_check
 CHECK(subject_id ~ '^([0-9a-f-]{36}|[1-9][0-9]{0,18})$' OR (subject_id='singleton' AND resource IN ('settings','notification_settings','bypass_config')));
ALTER TABLE owner_domain_audit DROP CONSTRAINT IF EXISTS owner_domain_audit_action_check;
ALTER TABLE owner_domain_audit ADD CONSTRAINT owner_domain_audit_action_check CHECK(action IN ('create','update','delete'));
ALTER TABLE owner_domain_audit ADD CONSTRAINT owner_domain_audit_reason_code_check
 CHECK(reason_code IN ('owner_create','owner_update','owner_delete','owner_compensate','security_setup_mfa','security_enable_mfa','security_disable_mfa','security_password','security_revoke_all'));
CREATE SEQUENCE guide_image_owner_revision_seq AS BIGINT NO CYCLE;
CREATE FUNCTION advance_guide_image_owner_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN NEW.owner_revision := nextval('guide_image_owner_revision_seq'); RETURN NEW; END $$;
CREATE TABLE settings (
 key text PRIMARY KEY CHECK(key IN ('storage_backend','guide_articles')),
 value text NOT NULL
);
INSERT INTO settings(key,value) VALUES('storage_backend','local'),('guide_articles','[]');
CREATE TABLE guide_images (
 id uuid PRIMARY KEY,
 created_by integer REFERENCES admin_users(id) ON DELETE SET NULL,
 request_hash text NOT NULL CHECK(length(request_hash)=64),
 storage_backend text NOT NULL CHECK(storage_backend='local'),
 storage_key text NOT NULL UNIQUE,
 mime_type text NOT NULL CHECK(mime_type IN ('image/jpeg','image/png')),
 size bigint NOT NULL CHECK(size BETWEEN 1 AND 20971520),
 original_size bigint NOT NULL CHECK(original_size BETWEEN 1 AND 20971520),
 width integer NOT NULL CHECK(width BETWEEN 1 AND 20000),
 height integer NOT NULL CHECK(height BETWEEN 1 AND 20000),
 created_at timestamptz NOT NULL DEFAULT NOW(),
 delete_requested_at timestamptz,
 purged_at timestamptz,
 owner_revision bigint NOT NULL DEFAULT nextval('guide_image_owner_revision_seq') CHECK(owner_revision>0),
 delete_operation_id uuid,
 CHECK(width::bigint*height<=24000000),
 CHECK(purged_at IS NULL OR delete_requested_at IS NOT NULL)
);
CREATE INDEX guide_images_live_created_idx ON guide_images(created_at DESC) WHERE purged_at IS NULL;
CREATE TRIGGER guide_image_owner_revision_stamp BEFORE INSERT OR UPDATE ON guide_images
 FOR EACH ROW EXECUTE FUNCTION advance_guide_image_owner_revision();
