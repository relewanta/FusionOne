#!/usr/bin/env python3
"""Disposable PostgreSQL controller for the explicit R1 restore matrix tests.

This process is intentionally opt-in and accepts only ephemeral `device_<uuid>`
databases on the repository's fixed P014 integration container.
"""

import json
import os
import re
import subprocess
import sys
import time
from pathlib import Path
from urllib.parse import urlparse


REQUEST = Path("/tmp/fusion-r1-matrix-request.json")
READY_DIR = Path("/tmp")
PRIMARY_SNAPSHOT = Path("/tmp/fusion-r1-matrix-primary.dump")
LEGACY_SNAPSHOT = Path("/tmp/fusion-r1-matrix-legacy.dump")
DATABASE_URL = os.environ.get("INTEGRATION_DATABASE_URL", "")


def run(args):
    result = subprocess.run(args, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, text=True)
    if result.returncode:
        detail = re.sub(r"postgres://[^@\s]+@", "postgres://[redacted]@", result.stderr or "")
        raise RuntimeError("PostgreSQL restore controller command failed: " + detail[-600:])


def write_ready(phase, result):
    ready = READY_DIR / f"fusion-r1-matrix-{phase}.ready"
    temporary = READY_DIR / f".{ready.name}.{os.getpid()}.tmp"
    temporary.write_text(result)
    os.chmod(temporary, 0o600)
    os.replace(temporary, ready)


def main():
    parsed = urlparse(DATABASE_URL)
    if (
        os.environ.get("R1_DUMP_RESTORE_MATRIX") != "owned-disposable-only"
        or parsed.hostname != "postgres"
        or parsed.path != "/fusion_p014"
        or parsed.username != "p014"
    ):
        raise SystemExit("restore matrix controller requires the fixed disposable P014 integration DSN")

    while True:
        if REQUEST.exists():
            try:
                payload = json.loads(REQUEST.read_text())
                database = payload.get("candidate_database", "")
                primary_schema = payload.get("primary_schema", "")
                legacy_database = payload.get("legacy_database", "")
                schema = payload.get("legacy_schema", "")
                phase = payload.get("phase", "")
                if (
                    not re.fullmatch(r"device_[a-f0-9]{32}", database)
                    or primary_schema != "public"
                    or legacy_database != "fusion_p014"
                    or not re.fullmatch(r"consent_test_[a-f0-9]{32}", schema)
                ):
                    raise ValueError(
                        "request is outside the disposable schema allowlist: "
                        f"database={database!r} schema={primary_schema!r} "
                        f"legacy_database={legacy_database!r} legacy_schema={schema!r} phase={phase!r}"
                    )
                target = parsed._replace(path="/" + database).geturl()
                legacy_target = parsed._replace(path="/" + legacy_database).geturl()
                if phase == "snapshot":
                    run(["pg_dump", "--format=custom", "--no-owner", f"--schema={primary_schema}", "--dbname", target, "--file", str(PRIMARY_SNAPSHOT)])
                    run(["pg_dump", "--format=custom", "--no-owner", f"--schema={schema}", "--dbname", legacy_target, "--file", str(LEGACY_SNAPSHOT)])
                elif phase in {"restore", "restore_again"}:
                    if not PRIMARY_SNAPSHOT.is_file() or not LEGACY_SNAPSHOT.is_file():
                        raise RuntimeError("owned snapshot is missing")
                    run([
                        "psql", "--dbname", target, "--set", "ON_ERROR_STOP=1", "--command",
                        f'DROP SCHEMA "{primary_schema}" CASCADE; CREATE SCHEMA "{primary_schema}"; '
                        "CREATE EXTENSION IF NOT EXISTS btree_gist; "
                        "CREATE EXTENSION IF NOT EXISTS pgcrypto WITH SCHEMA public;",
                    ])
                    run(["pg_restore", "--exit-on-error", "--no-owner", "--dbname", target, f"--schema={primary_schema}", str(PRIMARY_SNAPSHOT)])
                    run(["psql", "--dbname", legacy_target, "--set", "ON_ERROR_STOP=1", "--command", f'DROP SCHEMA "{schema}" CASCADE; CREATE SCHEMA "{schema}";'])
                    run(["pg_restore", "--exit-on-error", "--no-owner", "--dbname", legacy_target, f"--schema={schema}", str(LEGACY_SNAPSHOT)])
                else:
                    raise ValueError("unsupported matrix phase")
                write_ready(phase, "PASS")
                REQUEST.unlink(missing_ok=True)
            except Exception:
                if REQUEST.exists():
                    REQUEST.unlink(missing_ok=True)
                phase = "unknown"
                try:
                    phase = payload.get("phase", "unknown")
                except Exception:
                    pass
                write_ready(phase, "FAIL")
                print("owned disposable restore matrix failed: " + str(sys.exc_info()[1]), file=sys.stderr)
                return 1
        time.sleep(0.05)


if __name__ == "__main__":
    raise SystemExit(main())
