-- Short domain evidence commits with the sensitive mutation, independently of
-- best-effort transport access events. No request bodies or arbitrary diff values.
CREATE TABLE owner_domain_audit (
 id BIGSERIAL PRIMARY KEY,
 actor_id INTEGER NOT NULL CHECK(actor_id>0),
 resource TEXT NOT NULL CHECK(resource IN ('tariff','gb_package','automation')),
 subject_id TEXT NOT NULL CHECK(subject_id ~ '^([0-9a-f-]{36}|[1-9][0-9]{0,18})$'),
 action TEXT NOT NULL CHECK(action IN ('create','update','delete')),
 reason_code TEXT NOT NULL CHECK(reason_code IN ('owner_create','owner_update','owner_delete')),
 before_revision TEXT NOT NULL CHECK(length(before_revision)<=128),
 after_revision TEXT NOT NULL CHECK(length(after_revision)<=128),
 changed_fields JSONB NOT NULL CHECK(jsonb_typeof(changed_fields)='array'),
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE FUNCTION owner_audit_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN RAISE EXCEPTION 'domain audit is append only'; END $$;
CREATE TRIGGER owner_audit_no_edit BEFORE UPDATE OR DELETE ON owner_domain_audit FOR EACH ROW EXECUTE FUNCTION owner_audit_append_only();
