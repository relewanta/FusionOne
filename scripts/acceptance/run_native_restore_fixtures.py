#!/usr/bin/env python3
"""Disposable P164/P165 PostgreSQL snapshot controller for candidate tests.

Only catalog_<uuid> source databases on the pinned integration PostgreSQL are
accepted. Targets are newly created once and are never dropped or overwritten.
All dump files and requests live in the isolated Go test container's /tmp.
"""

import json
import os
from pathlib import Path
import re
import subprocess
import time
from urllib.parse import urlparse, urlunparse


DSN = os.environ.get("INTEGRATION_DATABASE_URL", "")
parsed = urlparse(DSN)
P164_REQ = Path("/tmp/p164-request.json")
P165_REQ = Path("/tmp/p165-request.json")


def run(args):
    result = subprocess.run(args, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
    if result.returncode:
        raise RuntimeError((result.stderr or "postgres command failed")[-1000:])
    return result.stdout.strip()


def database_url(name):
    return urlunparse(parsed._replace(path="/" + name))


def exists(name):
    return run(["psql", "--dbname", DSN, "-Atqc", "SELECT 1 FROM pg_database WHERE datname='" + name + "'"]) == "1"


def create_clone(source, target, dump_path):
    if not exists(target):
        run(["pg_dump", "--format=custom", "--no-owner", "--dbname", database_url(source), "--file", str(dump_path)])
        run(["createdb", "--maintenance-db", DSN, "--owner", parsed.username or "p014", target])
        run(["pg_restore", "--exit-on-error", "--no-owner", "--dbname", database_url(target), str(dump_path)])
    return target


def p164(payload):
    phase, source = payload.get("phase"), payload.get("database", "")
    if not re.fullmatch(r"catalog_[a-f0-9-]{32,36}", source):
        raise ValueError("P164 source is outside the catalog scratch allowlist")
    dump = Path("/tmp/p164-snapshot.dump")
    target = source + "_p164"
    if phase == "snapshot":
        run(["pg_dump", "--format=custom", "--no-owner", "--dbname", database_url(source), "--file", str(dump)])
        ack = "snapshot-saved"
    elif phase == "restore":
        if not dump.is_file():
            raise RuntimeError("P164 snapshot was not captured")
        if not exists(target):
            run(["createdb", "--maintenance-db", DSN, "--owner", parsed.username or "p014", target])
            run(["pg_restore", "--exit-on-error", "--no-owner", "--dbname", database_url(target), str(dump)])
        ack = target
    else:
        raise ValueError("unsupported P164 phase")
    Path("/tmp/p164-" + phase + ".ack").write_text(ack)


def p165(payload):
    phase, source = payload.get("phase"), payload.get("database", "")
    if not re.fullmatch(r"catalog_[a-f0-9-]{32,36}", source):
        raise ValueError("P165 source is outside the catalog scratch allowlist")
    snapshot = Path("/tmp/p165-snapshot.dump")
    target = source + ("_p165_s" if phase == "survived" else "_p165_l")
    if phase == "snapshot":
        run(["pg_dump", "--format=custom", "--no-owner", "--dbname", database_url(source), "--file", str(snapshot)])
        # Test fixture's independent node reports the deliberately selected
        # 2GB baseline at this phase; no real panel/node data is involved.
        ack = {"database": "snapshot-saved", "counter": 2_000_000_000}
    elif phase == "survived":
        if not snapshot.is_file():
            raise RuntimeError("P165 snapshot was not captured")
        if not exists(target):
            run(["createdb", "--maintenance-db", DSN, "--owner", parsed.username or "p014", target])
            run(["pg_restore", "--exit-on-error", "--no-owner", "--dbname", database_url(target), str(snapshot)])
        counter = run(["psql", "--dbname", database_url(source), "-Atqc", "SELECT COALESCE(MAX(raw_lifetime),0) FROM traffic_observations"])
        ack = {"database": target, "counter": int(counter)}
    elif phase == "lost":
        if not snapshot.is_file():
            raise RuntimeError("P165 snapshot was not captured")
        if not exists(target):
            run(["createdb", "--maintenance-db", DSN, "--owner", parsed.username or "p014", target])
            run(["pg_restore", "--exit-on-error", "--no-owner", "--dbname", database_url(target), str(snapshot)])
        # At this boundary the independent remote counter was deliberately
        # advanced to 2GB by the test fixture immediately after the snapshot.
        ack = {"database": target, "counter": 2_000_000_000}
    else:
        raise ValueError("unsupported P165 phase")
    Path("/tmp/p165-" + phase + ".ack").write_text(json.dumps(ack))


def main():
    if (os.environ.get("FUSION_P164_NATIVE_DUMP") != "owned-disposable"
            or os.environ.get("FUSION_P165_NATIVE_DUMP") != "owned-disposable"
            or parsed.hostname != "postgres" or parsed.path != "/fusion_p014"
            or parsed.username != "p014"):
        raise SystemExit("native restore fixtures require the pinned disposable P014 PostgreSQL")
    while True:
        for request, handler in ((P164_REQ, p164), (P165_REQ, p165)):
            if not request.exists():
                continue
            payload = json.loads(request.read_text())
            phase = payload.get("phase", "unknown")
            try:
                handler(payload)
            except Exception as exc:
                Path(f"/tmp/p{request.name[1:4]}-{phase}.ack").write_text("FIXTURE_ERROR: " + str(exc))
            finally:
                request.unlink(missing_ok=True)
        time.sleep(0.05)


if __name__ == "__main__":
    main()
