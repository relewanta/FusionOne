-- Fresh install administrative step only. No login/password or cluster ownership.
DO $$ BEGIN
 IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname='fusion_migration') THEN
  CREATE ROLE fusion_migration NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
 ELSIF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='fusion_migration' AND (rolcanlogin OR rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls)) THEN
  RAISE EXCEPTION 'unsafe fusion_migration role attributes';
 END IF;
 IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname='fusion_runtime') THEN
  CREATE ROLE fusion_runtime NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
 ELSIF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='fusion_runtime' AND (rolcanlogin OR rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls)) THEN
  RAISE EXCEPTION 'unsafe fusion_runtime role attributes';
 END IF;
 IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname='fusion_backup') THEN
  CREATE ROLE fusion_backup NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
 ELSIF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='fusion_backup' AND (rolcanlogin OR rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls)) THEN
  RAISE EXCEPTION 'unsafe fusion_backup role attributes';
 END IF;
END $$;
DO $$ BEGIN
 EXECUTE format('REVOKE TEMPORARY ON DATABASE %I FROM PUBLIC',current_database());
 EXECUTE format('GRANT CREATE ON DATABASE %I TO fusion_migration',current_database());
END $$;
REVOKE ALL ON SCHEMA public FROM PUBLIC;
ALTER SCHEMA public OWNER TO fusion_migration;
GRANT USAGE ON SCHEMA public TO fusion_runtime,fusion_backup;
DO $$ DECLARE obj record; BEGIN
 FOR obj IN SELECT tablename FROM pg_tables WHERE schemaname='public' LOOP
 EXECUTE format('ALTER TABLE public.%I OWNER TO fusion_migration',obj.tablename);
 END LOOP;
 FOR obj IN SELECT sequence_name FROM information_schema.sequences WHERE sequence_schema='public' LOOP
 EXECUTE format('ALTER SEQUENCE public.%I OWNER TO fusion_migration',obj.sequence_name);
 END LOOP;
 FOR obj IN SELECT viewname FROM pg_views WHERE schemaname='public' LOOP
 EXECUTE format('ALTER VIEW public.%I OWNER TO fusion_migration',obj.viewname);
 END LOOP;
 FOR obj IN SELECT p.oid::regprocedure AS signature FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace WHERE n.nspname='public' AND p.prokind='f' AND NOT EXISTS(SELECT 1 FROM pg_depend d WHERE d.objid=p.oid AND d.deptype='e') LOOP
 EXECUTE format('ALTER FUNCTION %s OWNER TO fusion_migration',obj.signature);
 END LOOP;
END $$;
REVOKE ALL ON ALL TABLES IN SCHEMA public FROM PUBLIC;
REVOKE ALL ON ALL SEQUENCES IN SCHEMA public FROM PUBLIC;
REVOKE EXECUTE ON ALL FUNCTIONS IN SCHEMA public FROM PUBLIC;
GRANT SELECT,INSERT,UPDATE,DELETE ON ALL TABLES IN SCHEMA public TO fusion_runtime;

GRANT USAGE,SELECT ON ALL SEQUENCES IN SCHEMA public TO fusion_runtime;
GRANT SELECT ON ALL TABLES IN SCHEMA public TO fusion_backup;
GRANT SELECT ON ALL SEQUENCES IN SCHEMA public TO fusion_backup;
ALTER DEFAULT PRIVILEGES FOR ROLE fusion_migration REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC;
ALTER DEFAULT PRIVILEGES FOR ROLE fusion_migration IN SCHEMA public GRANT SELECT,INSERT,UPDATE,DELETE ON TABLES TO fusion_runtime;
ALTER DEFAULT PRIVILEGES FOR ROLE fusion_migration IN SCHEMA public GRANT SELECT ON TABLES TO fusion_backup;
ALTER DEFAULT PRIVILEGES FOR ROLE fusion_migration IN SCHEMA public GRANT USAGE,SELECT ON SEQUENCES TO fusion_runtime;
ALTER DEFAULT PRIVILEGES FOR ROLE fusion_migration IN SCHEMA public GRANT SELECT ON SEQUENCES TO fusion_backup;
