-- Stable Fusion bearer, separate from Panel credentials and JWT sessions.
CREATE TABLE combined_subscriptions (
 user_id uuid PRIMARY KEY REFERENCES users(id),
 token text NOT NULL UNIQUE CHECK(token ~ '^[a-f0-9]{64}$')
);
DO $$ DECLARE r record; BEGIN
 FOR r IN
  SELECT p.rolname,bool_or(a.privilege_type='SELECT') AS can_read,
   bool_or(a.privilege_type IN ('INSERT','UPDATE')) AS can_write
  FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
  CROSS JOIN LATERAL aclexplode(COALESCE(c.relacl,acldefault('r',c.relowner))) a
  JOIN pg_roles p ON p.oid=a.grantee
  WHERE n.nspname='public' AND c.relname='users' AND a.grantee<>c.relowner
  GROUP BY p.rolname
 LOOP
  IF r.can_read THEN EXECUTE format('GRANT SELECT ON TABLE public.combined_subscriptions TO %I',r.rolname); END IF;
  IF r.can_write THEN EXECUTE format('GRANT SELECT,INSERT,UPDATE,DELETE ON TABLE public.combined_subscriptions TO %I',r.rolname); END IF;
 END LOOP;
END $$;
