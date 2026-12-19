-- Append-only estimates; never provider facts or a rewrite of historical cash.
CREATE TABLE finance_settings (
 revision bigint PRIMARY KEY CHECK(revision>0),
 effective_at timestamptz NOT NULL UNIQUE,
 platega_fee_bps integer NOT NULL CHECK(platega_fee_bps BETWEEN 0 AND 10000),
 expenses jsonb NOT NULL CHECK(jsonb_typeof(expenses)='array' AND jsonb_array_length(expenses)<=100),
 actor text NOT NULL CHECK(actor<>''),
 CHECK(isfinite(effective_at))
);
CREATE TRIGGER immutable_finance_settings BEFORE UPDATE OR DELETE ON finance_settings FOR EACH ROW EXECUTE FUNCTION append_only();
CREATE TABLE finance_expense_charges (
 expense_id uuid PRIMARY KEY, settings_revision bigint NOT NULL REFERENCES finance_settings,
 incurred_at timestamptz NOT NULL CHECK(isfinite(incurred_at)),
 amount_minor bigint NOT NULL CHECK(amount_minor BETWEEN 0 AND 100000000000),
 label text NOT NULL CHECK(length(label) BETWEEN 1 AND 80)
);
CREATE TRIGGER immutable_finance_charges BEFORE UPDATE OR DELETE ON finance_expense_charges FOR EACH ROW EXECUTE FUNCTION append_only();
CREATE TABLE finance_test_orders (
 order_id uuid PRIMARY KEY REFERENCES orders,
 actor text NOT NULL CHECK(actor<>''), recorded_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE TRIGGER immutable_finance_test_orders BEFORE UPDATE OR DELETE ON finance_test_orders FOR EACH ROW EXECUTE FUNCTION append_only();
-- Preserve explicit runtime/backup readers during held upgrades; a reader never
-- becomes a writer. Match the established owner audit service boundary.
DO $$ DECLARE r record; BEGIN
 FOR r IN
  SELECT p.rolname,bool_or(a.privilege_type='SELECT') can_read,
   bool_or(a.privilege_type IN ('INSERT','UPDATE')) can_write
  FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
  CROSS JOIN LATERAL aclexplode(COALESCE(c.relacl,acldefault('r',c.relowner))) a
  JOIN pg_roles p ON p.oid=a.grantee
  WHERE n.nspname='public' AND c.relname='admin_users' AND a.grantee<>c.relowner
  GROUP BY p.rolname
 LOOP
  IF r.can_read THEN EXECUTE format('GRANT SELECT ON TABLE public.finance_settings,public.finance_expense_charges,public.finance_test_orders TO %I',r.rolname); END IF;
  IF r.can_write THEN EXECUTE format('GRANT INSERT ON TABLE public.finance_settings,public.finance_expense_charges,public.finance_test_orders TO %I',r.rolname); END IF;
 END LOOP;
END $$;
