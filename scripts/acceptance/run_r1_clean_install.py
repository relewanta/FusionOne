#!/usr/bin/env python3
"""Exercise R1 clean install, role separation, owner bootstrap and restore.

Uses only the fixed disposable integration PostgreSQL container. Every run gets
new randomly named databases and login roles; it never drops existing objects.
"""

from pathlib import Path
import secrets
import subprocess
import sys
import uuid

ROOT = Path(__file__).resolve().parents[2]
NETWORK = "fusion-prod-integration-20261215"
PG_CONTAINER = "fusion-prod-integration-postgres-20261215"
GO_IMAGE = "golang@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f"


def run(args, *, input_text=None, capture=True):
    result = subprocess.run(args, input=input_text, text=True, stdout=subprocess.PIPE if capture else None,
                            stderr=subprocess.PIPE if capture else None)
    if result.returncode:
        detail = (result.stderr or "")[-1200:] if capture else ""
        raise RuntimeError(f"command failed ({result.returncode}): {args[0]} {detail}")
    return result.stdout or ""


def main():
    inspect = run(["docker", "inspect", "-f", "{{.State.Running}}", PG_CONTAINER]).strip()
    if inspect != "true":
        raise SystemExit("required disposable P014 PostgreSQL container is not running")
    suffix = uuid.uuid4().hex[:12]
    database = "r1_clean_" + suffix
    restored = "r1_restore_" + suffix
    operator, app, backup = ("r1op_" + suffix, "r1app_" + suffix, "r1bak_" + suffix)
    op_password, app_password, backup_password = (secrets.token_hex(24) for _ in range(3))
    admin_password = secrets.token_urlsafe(32)
    role_sql = f"""
DO $$ BEGIN
 IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname='fusion_migration') THEN EXECUTE 'CREATE ROLE fusion_migration NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS'; END IF;
 IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname='fusion_runtime') THEN EXECUTE 'CREATE ROLE fusion_runtime NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS'; END IF;
 IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname='fusion_backup') THEN EXECUTE 'CREATE ROLE fusion_backup NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS'; END IF;
END $$;
CREATE ROLE {operator} LOGIN PASSWORD '{op_password}' NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
CREATE ROLE {app} LOGIN PASSWORD '{app_password}' NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
CREATE ROLE {backup} LOGIN PASSWORD '{backup_password}' NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
GRANT fusion_migration TO {operator};
GRANT fusion_runtime TO {app};
GRANT fusion_backup TO {backup};
"""
    run(["docker", "exec", "-i", PG_CONTAINER, "psql", "-U", "p014", "-d", "postgres", "-v", "ON_ERROR_STOP=1"], input_text=role_sql)
    run(["docker", "exec", PG_CONTAINER, "createdb", "-U", "p014", "--owner=fusion_migration", database])
    run(["docker", "exec", PG_CONTAINER, "createdb", "-U", "p014", "--owner=fusion_migration", restored])
    for dbname in (database, restored):
        run(["docker", "exec", "-i", PG_CONTAINER, "psql", "-U", "p014", "-d", dbname,
             "-v", "ON_ERROR_STOP=1"], input_text="ALTER SCHEMA public OWNER TO fusion_migration;")

    operator_dsn = f"postgres://{operator}:{op_password}@postgres:5432/{database}?sslmode=disable&options=-crole%3Dfusion_migration"
    operator_restore_dsn = f"postgres://{operator}:{op_password}@postgres:5432/{restored}?sslmode=disable&options=-crole%3Dfusion_migration"
    app_dsn = f"postgres://{app}:{app_password}@postgres:5432/{database}?sslmode=disable"
    backup_dsn = f"postgres://{backup}:{backup_password}@postgres:5432/{database}?sslmode=disable"
    restored_app_dsn = f"postgres://{app}:{app_password}@postgres:5432/{restored}?sslmode=disable"
    environment = {
        "MIGRATION_DATABASE_URL": operator_dsn, "RESTORE_MIGRATION_DATABASE_URL": operator_restore_dsn,
        "DATABASE_URL": app_dsn,
        "RESTORE_DATABASE_URL": restored_app_dsn, "ADMIN_LOGIN": "release-owner",
        "ADMIN_PASSWORD": admin_password, "BACKUP_DATABASE_URL": backup_dsn,
        "PGPASSWORD": "p014-local-only", "PGHOST": "postgres", "PGPORT": "5432",
        "R1_CLEAN_DB": database, "R1_RESTORE_DB": restored,
        "R1_OPERATOR": operator, "R1_APP": app, "R1_BACKUP": backup,
    }
    docker = ["docker", "run", "--rm", "--network", NETWORK, "-v", f"{ROOT}:/workspace",
              "-v", f"{ROOT / '.quality-artifacts/gomodcache'}:/go/pkg/mod",
              "-v", f"{ROOT / '.quality-artifacts/gocache'}:/root/.cache/go-build", "-w", "/workspace"]
    for key, value in environment.items():
        docker.extend(("-e", f"{key}={value}"))
    shell = r'''
set -eu
apt-get update -qq
apt-get install -y -qq postgresql-client >/dev/null
go build -o /tmp/fusion-main .
MIGRATION_DATABASE_URL="$MIGRATION_DATABASE_URL" /tmp/fusion-main r1-install
psql -U p014 -d "$R1_CLEAN_DB" -v ON_ERROR_STOP=1 -f /workspace/internal/db/v1candidate/roles.sql
DATABASE_URL="$DATABASE_URL" /tmp/fusion-main r1-schema-check
MIGRATION_DATABASE_URL="$MIGRATION_DATABASE_URL" ADMIN_LOGIN="$ADMIN_LOGIN" ADMIN_PASSWORD="$ADMIN_PASSWORD" /tmp/fusion-main r1-owner-init
if MIGRATION_DATABASE_URL="$MIGRATION_DATABASE_URL" /tmp/fusion-main r1-install >/dev/null 2>&1; then echo installer-accepted-nonempty-schema >&2; exit 1; fi
DATABASE_URL="$DATABASE_URL" /tmp/fusion-main r1-schema-check
test "$(psql "$DATABASE_URL" -Atqc "SELECT has_schema_privilege(current_user,'public','CREATE')")" = f
test "$(psql "$DATABASE_URL" -Atqc "SELECT has_table_privilege(current_user,'schema_fingerprint','UPDATE')")" = f
test "$(psql "$DATABASE_URL" -Atqc "SELECT count(*) FROM admin_users WHERE login='release-owner'")" = 1
test "$(psql "$BACKUP_DATABASE_URL" -Atqc "SELECT has_table_privilege(current_user,'users','SELECT') AND NOT has_table_privilege(current_user,'users','INSERT')")" = t
owner_state_before=$(psql "$DATABASE_URL" -Atqc "SELECT password_hash||':'||(SELECT count(*) FROM admin_audit WHERE action='owner_bootstrap') FROM admin_users WHERE login='release-owner'")
MIGRATION_DATABASE_URL="$MIGRATION_DATABASE_URL" ADMIN_LOGIN="$ADMIN_LOGIN" ADMIN_PASSWORD="$ADMIN_PASSWORD" /tmp/fusion-main r1-owner-init
owner_state_after=$(psql "$DATABASE_URL" -Atqc "SELECT password_hash||':'||(SELECT count(*) FROM admin_audit WHERE action='owner_bootstrap') FROM admin_users WHERE login='release-owner'")
test "$owner_state_before" = "$owner_state_after"
pg_dump --format=custom --no-owner --dbname "$BACKUP_DATABASE_URL" --file /tmp/r1-clean.pgdump
pg_restore --exit-on-error --no-owner --dbname "$RESTORE_MIGRATION_DATABASE_URL" /tmp/r1-clean.pgdump
psql -U p014 -d "$R1_RESTORE_DB" -v ON_ERROR_STOP=1 -f /workspace/internal/db/v1candidate/roles.sql
DATABASE_URL="$RESTORE_DATABASE_URL" /tmp/fusion-main r1-schema-check
test "$(psql "$RESTORE_DATABASE_URL" -Atqc "SELECT count(*) FROM admin_users WHERE login='release-owner'")" = 1
echo 'PASS: fresh R1 install, schema-check as restricted runtime, owner init and replay fences, runtime DDL denied, backup SELECT-only, PostgreSQL dump/restore into a new isolated DB.'
'''
    docker.append(GO_IMAGE)
    docker.extend(("sh", "-ec", shell))
    result = subprocess.run(docker, cwd=ROOT, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    # Suppress command output that could include private inputs; only print
    # invariant success/failure and a redacted diagnostic tail.
    if result.returncode:
        detail = result.stdout[-1600:].replace(op_password, "[redacted]").replace(app_password, "[redacted]").replace(backup_password, "[redacted]").replace(admin_password, "[redacted]")
        print(detail, file=sys.stderr)
        return result.returncode
    print(result.stdout.strip().splitlines()[-1])
    print(f"isolated_databases={database},{restored}; operator/runtime/backup roles are distinct")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
