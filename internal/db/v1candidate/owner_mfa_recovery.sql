-- Short-lived root-issued Owner MFA recovery capability. Tokens are stored only
-- as SHA-256 hashes; plaintext tokens exist only in the operator's terminal.
CREATE TABLE owner_mfa_recovery (
 admin_id integer PRIMARY KEY REFERENCES admin_users ON DELETE CASCADE,
 token_hash text NOT NULL UNIQUE CHECK(token_hash ~ '^[a-f0-9]{64}$'),
 restore_epoch uuid NOT NULL,
 expires_at timestamptz NOT NULL,
 password_attempts integer NOT NULL DEFAULT 0 CHECK(password_attempts BETWEEN 0 AND 5),
 stage_hash text UNIQUE CHECK(stage_hash IS NULL OR stage_hash ~ '^[a-f0-9]{64}$'),
 encrypted_secret text,
 code_attempts integer NOT NULL DEFAULT 0 CHECK(code_attempts BETWEEN 0 AND 10),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 CHECK((stage_hash IS NULL)=(encrypted_secret IS NULL))
);
CREATE INDEX owner_mfa_recovery_expiry ON owner_mfa_recovery(expires_at);
DO $$ DECLARE r record; BEGIN
 FOR r IN
  SELECT p.rolname,bool_or(a.privilege_type IN ('SELECT','INSERT','UPDATE','DELETE')) AS can_write
  FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
  CROSS JOIN LATERAL aclexplode(COALESCE(c.relacl,acldefault('r',c.relowner))) a
  JOIN pg_roles p ON p.oid=a.grantee
  WHERE n.nspname='public' AND c.relname='admin_users' AND a.grantee<>c.relowner
  GROUP BY p.rolname
 LOOP
  IF r.can_write THEN EXECUTE format('GRANT SELECT,INSERT,UPDATE,DELETE ON TABLE public.owner_mfa_recovery TO %I',r.rolname); END IF;
 END LOOP;
END $$;
