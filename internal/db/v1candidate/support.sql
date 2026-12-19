-- Canonical support message metadata, not a second source of tickets/messages.
ALTER TABLE support_tickets ADD COLUMN created_at timestamptz NOT NULL DEFAULT NOW();
ALTER TABLE support_tickets ADD COLUMN updated_at timestamptz NOT NULL DEFAULT NOW();
CREATE UNIQUE INDEX support_one_open_per_user ON support_tickets(user_id) WHERE state='open';
ALTER TABLE support_messages ADD COLUMN message_number bigserial UNIQUE;
ALTER TABLE support_messages ADD COLUMN sender_type text NOT NULL DEFAULT 'user' CHECK(sender_type IN ('user','admin'));
ALTER TABLE support_messages ADD COLUMN sender_id text NOT NULL DEFAULT '';
ALTER TABLE support_messages ADD COLUMN request_key uuid;
CREATE UNIQUE INDEX support_message_request ON support_messages(sender_type,sender_id,request_key) WHERE request_key IS NOT NULL;
CREATE INDEX support_message_page ON support_messages(user_id,message_number DESC);
CREATE TABLE support_ingress_usage (
 actor_key text NOT NULL, day date NOT NULL, staff_bytes bigint NOT NULL DEFAULT 0 CHECK(staff_bytes>=0),
 window_start timestamptz NOT NULL, requests integer NOT NULL CHECK(requests BETWEEN 1 AND 15),
 PRIMARY KEY(actor_key,day)
);
CREATE TABLE support_read_cursors (
 ticket_id uuid NOT NULL REFERENCES support_tickets,
 viewer text NOT NULL, message_id bigint NOT NULL CHECK(message_id>0),
 PRIMARY KEY(ticket_id,viewer)
);
-- Match existing support limits. No files can be uploaded through text-only
-- binding; staged attachment adapters/channel delivery remain separately pending.
-- Preserve established runtime/backup ACLs when explicitly upgrading held TEST.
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
  IF r.can_read THEN EXECUTE format('GRANT SELECT ON TABLE public.support_ingress_usage,public.support_read_cursors TO %I',r.rolname); END IF;
  IF r.can_write THEN
   EXECUTE format('GRANT SELECT,INSERT,UPDATE ON TABLE public.support_ingress_usage,public.support_read_cursors TO %I',r.rolname);
   EXECUTE format('GRANT USAGE,SELECT ON SEQUENCE public.support_messages_message_number_seq TO %I',r.rolname);
  END IF;
 END LOOP;
END $$;
