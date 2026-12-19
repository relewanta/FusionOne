CREATE TABLE support_file_requests (
 actor_key text NOT NULL CHECK(actor_key<>''), request_key uuid NOT NULL,
 fingerprint text NOT NULL CHECK(fingerprint ~ '^[0-9a-f]{64}$'),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(), PRIMARY KEY(actor_key,request_key)
);
ALTER TABLE files ADD COLUMN original_filename text NOT NULL DEFAULT 'attachment';
ALTER TABLE files ADD COLUMN mime_type text NOT NULL DEFAULT 'application/octet-stream';
ALTER TABLE files ADD COLUMN support_actor_key text;
ALTER TABLE files ADD COLUMN support_request_key uuid;
ALTER TABLE files ADD CONSTRAINT support_file_provenance CHECK((support_actor_key IS NULL)=(support_request_key IS NULL));
ALTER TABLE files ADD CONSTRAINT support_file_request_fk FOREIGN KEY(support_actor_key,support_request_key) REFERENCES support_file_requests(actor_key,request_key);
CREATE INDEX support_file_orphans ON files(created_at,id) WHERE state='staged' AND support_request_key IS NOT NULL;
CREATE INDEX support_file_request_files ON files(support_actor_key,support_request_key);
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
  IF r.can_read THEN EXECUTE format('GRANT SELECT ON TABLE public.support_file_requests TO %I',r.rolname); END IF;
  IF r.can_write THEN EXECUTE format('GRANT SELECT,INSERT,UPDATE ON TABLE public.support_file_requests TO %I',r.rolname); END IF;
 END LOOP;
END $$;
