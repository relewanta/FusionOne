CREATE SEQUENCE support_template_revision_seq AS bigint;
CREATE TABLE support_templates (
 id serial PRIMARY KEY,
 title text NOT NULL CHECK(char_length(title) BETWEEN 1 AND 100),
 text text NOT NULL CHECK(char_length(text) BETWEEN 1 AND 4096),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 owner_revision bigint NOT NULL CHECK(owner_revision>0)
);
CREATE FUNCTION stamp_support_template() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 NEW.owner_revision := nextval('public.support_template_revision_seq'::regclass);
 RETURN NEW;
END $$;
CREATE TRIGGER support_template_stamp BEFORE INSERT OR UPDATE ON support_templates FOR EACH ROW EXECUTE FUNCTION stamp_support_template();
-- Preserve the configured runtime/backup perimeter when explicitly upgrading TEST.
DO $$ DECLARE r record; BEGIN
 FOR r IN
  SELECT p.rolname,bool_or(a.privilege_type='SELECT') AS can_read,
   bool_or(a.privilege_type IN ('INSERT','UPDATE')) AS can_write
  FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
  CROSS JOIN LATERAL aclexplode(COALESCE(c.relacl,acldefault('r',c.relowner))) a
  JOIN pg_roles p ON p.oid=a.grantee
  WHERE n.nspname='public' AND c.relname='support_messages' AND a.grantee<>c.relowner
  GROUP BY p.rolname
 LOOP
  IF r.can_read THEN
   EXECUTE format('GRANT SELECT ON TABLE public.support_templates TO %I',r.rolname);
   EXECUTE format('GRANT SELECT ON SEQUENCE public.support_templates_id_seq,public.support_template_revision_seq TO %I',r.rolname);
  END IF;
  IF r.can_write THEN
   EXECUTE format('GRANT SELECT,INSERT,UPDATE,DELETE ON TABLE public.support_templates TO %I',r.rolname);
   EXECUTE format('GRANT USAGE,SELECT ON SEQUENCE public.support_templates_id_seq,public.support_template_revision_seq TO %I',r.rolname);
  END IF;
 END LOOP;
END $$;
