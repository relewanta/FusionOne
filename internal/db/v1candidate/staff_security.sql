-- Existing staff-security service compatibility. No money/access policy changes.
CREATE SEQUENCE canonical_staff_revision_seq AS BIGINT NO CYCLE;
ALTER TABLE admin_users ADD COLUMN owner_revision BIGINT NOT NULL DEFAULT nextval('canonical_staff_revision_seq') CHECK(owner_revision>0);
CREATE FUNCTION advance_canonical_staff_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN NEW.owner_revision:=nextval('canonical_staff_revision_seq'); RETURN NEW; END $$;
CREATE TRIGGER canonical_staff_revision BEFORE INSERT OR UPDATE ON admin_users FOR EACH ROW EXECUTE FUNCTION advance_canonical_staff_revision();
CREATE TABLE owner_domain_audit (
 id BIGSERIAL PRIMARY KEY, actor_id INTEGER NOT NULL CHECK(actor_id>0),
 resource TEXT NOT NULL CHECK(resource='staff_security'),
 subject_id TEXT NOT NULL CHECK(subject_id ~ '^[1-9][0-9]{0,18}$'),
 action TEXT NOT NULL CHECK(action='update'),
 reason_code TEXT NOT NULL CHECK(reason_code IN ('security_setup_mfa','security_enable_mfa','security_disable_mfa','security_password','security_revoke_all')),
 before_revision TEXT NOT NULL CHECK(length(before_revision)<=128),
 after_revision TEXT NOT NULL CHECK(length(after_revision)<=128),
 changed_fields JSONB NOT NULL CHECK(jsonb_typeof(changed_fields)='array'),
 created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);
CREATE TRIGGER canonical_staff_audit_immutable BEFORE UPDATE OR DELETE ON owner_domain_audit FOR EACH ROW EXECUTE FUNCTION append_only();
CREATE FUNCTION advance_canonical_staff_mfa_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='UPDATE' AND NEW.secret IS NOT DISTINCT FROM OLD.secret AND NEW.enabled IS NOT DISTINCT FROM OLD.enabled THEN RETURN NEW; END IF;
 IF TG_OP='DELETE' THEN
  UPDATE admin_users SET owner_revision=owner_revision WHERE id=OLD.admin_id; RETURN OLD;
 END IF;
 UPDATE admin_users SET owner_revision=owner_revision WHERE id=NEW.admin_id; RETURN NEW;
END $$;
CREATE TRIGGER canonical_staff_mfa_revision AFTER INSERT OR UPDATE OR DELETE ON admin_mfa FOR EACH ROW EXECUTE FUNCTION advance_canonical_staff_mfa_revision();
-- Preserve the existing runtime DB perimeter during a held additive upgrade.
-- PUBLIC gets nothing; readers remain readers. Only existing table-level staff
-- writers receive audit INSERT/sequence use needed by the same service.
DO $$ DECLARE r record; BEGIN
 FOR r IN
  SELECT p.rolname,
   bool_or(a.privilege_type='SELECT') AS can_read,
   bool_or(a.privilege_type IN ('INSERT','UPDATE')) AS can_write
  FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
  CROSS JOIN LATERAL aclexplode(COALESCE(c.relacl,acldefault('r',c.relowner))) a
  JOIN pg_roles p ON p.oid=a.grantee
  WHERE n.nspname='public' AND c.relname='admin_users' AND a.grantee<>c.relowner
  GROUP BY p.rolname
 LOOP
  IF r.can_read THEN
   EXECUTE format('GRANT SELECT ON TABLE public.owner_domain_audit TO %I',r.rolname);
  END IF;
  IF r.can_write THEN
   EXECUTE format('GRANT INSERT ON TABLE public.owner_domain_audit TO %I',r.rolname);
   EXECUTE format('GRANT USAGE,SELECT ON SEQUENCE public.canonical_staff_revision_seq,public.owner_domain_audit_id_seq TO %I',r.rolname);
  END IF;
 END LOOP;
END $$;
