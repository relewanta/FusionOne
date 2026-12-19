-- Durable service-channel delivery for canonical R1 support replies.
CREATE TABLE support_notification_outbox (
 message_id uuid PRIMARY KEY REFERENCES support_messages(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 state text NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','leased','delivered','cancelled')),
 lease_token uuid,
 lease_until timestamptz,
 attempts integer NOT NULL DEFAULT 0 CHECK(attempts>=0),
 next_attempt_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 delivered_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 CHECK((state='leased')=(lease_token IS NOT NULL)),
 CHECK((state='leased')=(lease_until IS NOT NULL)),
 CHECK((state='delivered')=(delivered_at IS NOT NULL))
);
CREATE INDEX support_notification_due ON support_notification_outbox(next_attempt_at,message_id) WHERE state IN ('pending','leased');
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
  IF r.can_read THEN EXECUTE format('GRANT SELECT ON TABLE public.support_notification_outbox TO %I',r.rolname); END IF;
  IF r.can_write THEN EXECUTE format('GRANT SELECT,INSERT,UPDATE ON TABLE public.support_notification_outbox TO %I',r.rolname); END IF;
 END LOOP;
END $$;
