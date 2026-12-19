#!/usr/bin/env python3
"""Create the one-shot P007 restore snapshot in its fixed disposable target.

The source is read-only. The target must still be empty; this script never
drops, truncates, or overwrites a database.
"""

import subprocess

SOURCE = "fusion_p007"
TARGET = "fusion_p007_restore"
ADMIN = "postgres://p014:p014-local-only@postgres:5432/{}?sslmode=disable&connect_timeout=3"


def run(args):
    result = subprocess.run(args, text=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    if result.returncode:
        raise RuntimeError(f"command failed: {args[0]} {result.stderr[-1000:]}")
    return result.stdout.strip()


def scalar(query, database):
    return run(["psql", ADMIN.format(database), "-v", "ON_ERROR_STOP=1", "-Atqc", query])


def main():
    source_state = scalar(
        "SELECT (SELECT count(*) FROM schema_fingerprint WHERE singleton AND source_hash ~ '^[0-9a-f]{64}$')::text||':'||"
        "(SELECT count(*) FROM vpn_write_attempts WHERE id='10000000-0000-0000-0000-000000000072' AND phase='unknown')::text||':'||"
        "(SELECT recovery_hold::text FROM security_recovery_state WHERE singleton)||':'||"
        "(SELECT pg_get_userbyid(relowner) FROM pg_class WHERE oid='public.orders'::regclass)", SOURCE)
    if source_state != "1:1:true:fusion_migration":
        raise SystemExit("source P007 candidate does not contain the required owned recovery snapshot")
    count = scalar(
        "SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace "
        "WHERE n.nspname='public' AND c.relkind IN ('r','v','m','S','p')", TARGET)
    if count != "0":
        restored_state = scalar(
            "SELECT (SELECT count(*) FROM schema_fingerprint WHERE singleton AND source_hash ~ '^[0-9a-f]{64}$')::text||':'||"
            "(SELECT count(*) FROM vpn_write_attempts WHERE id='10000000-0000-0000-0000-000000000072' AND phase='unknown')::text||':'||"
            "(SELECT recovery_hold::text FROM security_recovery_state WHERE singleton)||':'||"
            "(SELECT pg_get_userbyid(relowner) FROM pg_class WHERE oid='public.orders'::regclass)", TARGET)
        if restored_state != "1:1:true:fusion_migration":
            raise SystemExit("refusing to modify a non-empty fixed scratch target that does not match the P007 restore invariant")
        print("PASS: existing P007 restore target already matches the protected recovery snapshot; no restore mutation performed.")
        return
    # Extensions require database-owner/admin privilege. Install the trusted
    # extension before pg_restore so the migration role never receives CREATE
    # DATABASE or superuser privileges.
    run(["psql", ADMIN.format(TARGET), "-v", "ON_ERROR_STOP=1", "-c",
         "CREATE EXTENSION IF NOT EXISTS btree_gist WITH SCHEMA public"])
    run(["psql", ADMIN.format(TARGET), "-v", "ON_ERROR_STOP=1", "-c",
         "ALTER SCHEMA public OWNER TO fusion_migration"])
    run(["pg_dump", "--format=custom", "--no-owner", "--dbname", ADMIN.format(SOURCE), "--file", "/tmp/p007-candidate.dump"])
    run(["pg_restore", "--exit-on-error", "--no-owner", "--no-comments", "--role=fusion_migration", "--dbname", ADMIN.format(TARGET), "/tmp/p007-candidate.dump"])
    print("PASS: read-only P007 candidate snapshot restored to previously empty fixed scratch target; no database was dropped or overwritten.")


if __name__ == "__main__":
    main()
