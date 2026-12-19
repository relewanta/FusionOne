#!/usr/bin/env python3
"""Restore-check an R1 snapshot from a decrypted tar stream in isolated Docker containers.

The age private identity stays with the operator. Pipe `age -d ...` into this
program over SSH; plaintext is held under /dev/shm and never written to logs.
Only uniquely named containers/volumes created by this invocation are removed.
"""

from __future__ import annotations

import hashlib
import json
import os
from pathlib import Path, PurePosixPath
import re
import secrets
import shutil
import subprocess
import sys
import tarfile
import tempfile
import time
import uuid


FORMAT = "fusion-r1-full-backup-v1"
MAX_PAYLOAD_BYTES = 800 * 1024 * 1024
REQUIRED = {
    "database.dump",
    "roles.sql",
    "uploads.tar.gz",
    "redis.rdb",
    "project.tar.gz",
    "operator-profile.env",
    "operator-runtime.env",
    "operator-migration.env",
    "operator-postgres-bootstrap.pass",
}
IMAGE_ID = re.compile(r"^sha256:[0-9a-f]{64}$")
DATABASE = re.compile(r"^[A-Za-z0-9_]{1,63}$")
ROLE_LINE = re.compile(r'^(?:CREATE ROLE|ALTER ROLE) (?:"?fusion_bootstrap"?)(?:;| WITH )')


class CheckError(Exception):
    pass


def command(args: list[str], *, stdin=None, stdout=subprocess.PIPE, timeout=60, env=None) -> bytes:
    input_bytes = stdin if isinstance(stdin, bytes) else None
    input_stream = stdin if stdin is not None and not isinstance(stdin, bytes) else None
    try:
        result = subprocess.run(
            args,
            input=input_bytes,
            stdin=input_stream,
            stdout=stdout,
            stderr=subprocess.PIPE,
            timeout=timeout,
            check=False,
            env=env,
        )
    except (OSError, subprocess.TimeoutExpired):
        raise CheckError("isolated restore check command failed") from None
    if result.returncode != 0:
        if len(args) > 4 and args[:3] == ["docker", "exec", "-i"] and args[4] == "psql":
            diagnostic = result.stderr.decode("utf-8", errors="ignore").lower()
            if "already exists" in diagnostic:
                raise CheckError("role already exists")
            if "does not exist" in diagnostic:
                raise CheckError("role prerequisite is missing")
            if "permission denied" in diagnostic or "must be superuser" in diagnostic:
                raise CheckError("role import lacks required privilege")
            if "syntax error" in diagnostic:
                raise CheckError("role import SQL syntax is unsupported")
            raise CheckError("PostgreSQL rejected the role import")
        raise CheckError("isolated restore check command failed")
    return result.stdout or b""


def extract_stream(stream, target: Path) -> dict:
    total = 0
    seen: set[str] = set()
    try:
        archive = tarfile.open(fileobj=stream, mode="r|")
        for member in archive:
            name = member.name
            if (not member.isfile() or PurePosixPath(name).name != name or name in seen
                    or name in {"", "."} or member.size < 0):
                raise CheckError("snapshot archive has an unsafe structure")
            if len(seen) >= 16 or total + member.size > MAX_PAYLOAD_BYTES:
                raise CheckError("snapshot archive exceeds the bounded restore-check space")
            source = archive.extractfile(member)
            if source is None:
                raise CheckError("snapshot archive is incomplete")
            out = target / name
            with source, out.open("xb") as dest:
                shutil.copyfileobj(source, dest, length=1024 * 1024)
            os.chmod(out, 0o600)
            if out.stat().st_size != member.size:
                raise CheckError("snapshot archive is truncated")
            total += member.size
            seen.add(name)
    except (tarfile.TarError, OSError):
        raise CheckError("snapshot archive could not be read safely") from None
    if "manifest.json" not in seen:
        raise CheckError("R1 manifest is missing")
    manifest_path = target / "manifest.json"
    if manifest_path.stat().st_size > 1024 * 1024:
        raise CheckError("R1 manifest is too large")
    try:
        manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
    except (OSError, UnicodeDecodeError, json.JSONDecodeError):
        raise CheckError("R1 manifest is invalid") from None
    if not isinstance(manifest, dict) or manifest.get("format") != FORMAT or not isinstance(manifest.get("files"), dict):
        raise CheckError("snapshot is not the supported R1 format")
    files = manifest["files"]
    if set(files) != REQUIRED or seen != REQUIRED | {"manifest.json"}:
        raise CheckError("R1 snapshot is incomplete or has unexpected members")
    for name, metadata in files.items():
        if (not isinstance(metadata, dict) or type(metadata.get("bytes")) is not int
                or metadata["bytes"] < 0 or not re.fullmatch(r"[0-9a-f]{64}", metadata.get("sha256", ""))):
            raise CheckError("R1 file manifest is malformed")
        path = target / name
        if path.stat().st_size != metadata["bytes"]:
            raise CheckError("R1 snapshot file size does not match its manifest")
        hasher = hashlib.sha256()
        with path.open("rb") as source:
            for block in iter(lambda: source.read(1024 * 1024), b""):
                hasher.update(block)
        digest = hasher.hexdigest()
        if digest != metadata["sha256"]:
            raise CheckError("R1 snapshot file hash does not match its manifest")
    if not IMAGE_ID.fullmatch(manifest.get("postgres_image_id", "")) or not IMAGE_ID.fullmatch(manifest.get("redis_image_id", "")):
        raise CheckError("R1 data-service image identities are missing")
    database = manifest.get("database", "")
    if not DATABASE.fullmatch(database):
        raise CheckError("R1 database identity is invalid")
    for name, signature in (("database.dump", b"PGDMP"), ("redis.rdb", b"REDIS")):
        with (target / name).open("rb") as source:
            if source.read(len(signature)) != signature:
                raise CheckError(f"Invalid native snapshot header: {name}")
    validate_gzip_tar(target / "uploads.tar.gz", require_content=False)
    project_members = validate_gzip_tar(target / "project.tar.gz", require_content=False)
    if not {"deploy/r1/compose.yaml", "deploy/r1/state.compose.yaml"} <= project_members:
        raise CheckError("R1 deployment files are missing from the source snapshot")
    for name in REQUIRED:
        if name.startswith("operator-") and (target / name).stat().st_mode & 0o077:
            raise CheckError("operator configuration is not private")
    return manifest


def validate_gzip_tar(path: Path, *, require_content: bool) -> set[str]:
    names: set[str] = set()
    total = 0
    try:
        with tarfile.open(path, "r:gz") as archive:
            for member in archive:
                if len(names) >= 100_000:
                    raise CheckError("nested R1 archive exceeds the file-count limit")
                name = member.name
                parsed = PurePosixPath(name)
                if (not name or parsed.is_absolute() or ".." in parsed.parts or "\\" in name
                        or name in names or not (member.isfile() or member.isdir())):
                    raise CheckError("nested R1 archive has an unsafe structure")
                total += member.size
                if member.size < 0 or total > MAX_PAYLOAD_BYTES:
                    raise CheckError("nested R1 archive exceeds the bounded restore-check space")
                names.add(name)
    except (tarfile.TarError, OSError):
        raise CheckError("nested R1 archive is invalid") from None
    if require_content and not names:
        raise CheckError("nested R1 archive is empty")
    return names


def extract_uploads(path: Path, target: Path) -> int:
    total = 0
    target.mkdir(mode=0o700)
    try:
        with tarfile.open(path, "r:gz") as archive:
            for member in archive:
                parsed = PurePosixPath(member.name)
                if not member.isfile() and not member.isdir():
                    raise CheckError("upload archive contains an unsupported entry")
                if parsed.is_absolute() or ".." in parsed.parts or "\\" in member.name:
                    raise CheckError("upload archive has an unsafe path")
                total += member.size
                if total > MAX_PAYLOAD_BYTES:
                    raise CheckError("upload archive exceeds the bounded restore-check space")
                output = target.joinpath(*parsed.parts)
                if member.isdir():
                    output.mkdir(mode=0o700, parents=True, exist_ok=True)
                    continue
                output.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
                source = archive.extractfile(member)
                if source is None:
                    raise CheckError("upload archive is incomplete")
                with source, output.open("xb") as dest:
                    shutil.copyfileobj(source, dest, length=1024 * 1024)
                os.chmod(output, 0o600)
                if output.stat().st_size != member.size:
                    raise CheckError("upload archive is truncated")
    except (tarfile.TarError, OSError):
        raise CheckError("upload archive could not be restored safely") from None
    return total


def docker_restore_check(root: Path, manifest: dict) -> tuple[str, str]:
    pg_image = manifest["postgres_image_id"]
    redis_image = manifest["redis_image_id"]
    command(["docker", "image", "inspect", pg_image], timeout=15)
    command(["docker", "image", "inspect", redis_image], timeout=15)

    suffix = uuid.uuid4().hex[:12]
    pg_name, redis_name = "r1-restore-check-pg-" + suffix, "r1-restore-check-redis-" + suffix
    pg_volume, redis_volume = pg_name + "-data", redis_name + "-data"
    created: list[str] = []
    password = secrets.token_urlsafe(32)
    phase = "image availability"
    try:
        created.append("volume:" + pg_volume)
        command(["docker", "volume", "create", pg_volume], timeout=15)
        created.append("volume:" + redis_volume)
        command(["docker", "volume", "create", redis_volume], timeout=15)
        phase = "isolated PostgreSQL start"
        created.append("container:" + pg_name)
        command([
            "docker", "run", "--detach", "--name", pg_name, "--network", "none",
            "--restart", "no", "--read-only", "--cap-drop", "ALL",
            "--cap-add", "CHOWN", "--cap-add", "SETGID", "--cap-add", "SETUID",
            "--cap-add", "DAC_OVERRIDE", "--security-opt", "no-new-privileges:true",
            "--memory", "256m", "--memory-swap", "256m", "--cpus", "0.25", "--pids-limit", "128",
            "--tmpfs", "/tmp:rw,noexec,nosuid,size=32m,uid=70,gid=70",
            "--tmpfs", "/var/run/postgresql:rw,noexec,nosuid,size=16m,uid=70,gid=70",
            "--mount", f"type=volume,source={pg_volume},target=/var/lib/postgresql/data",
            "--env", "POSTGRES_USER=postgres", "--env", "POSTGRES_PASSWORD=" + password,
            "--env", "POSTGRES_DB=postgres", "--env", "PGDATA=/var/lib/postgresql/data/pgdata",
            pg_image, "postgres", "-c", "shared_buffers=64MB", "-c", "max_wal_size=256MB",
        ], timeout=60)
        deadline = time.monotonic() + 60
        while time.monotonic() < deadline:
            result = subprocess.run(["docker", "exec", pg_name, "pg_isready", "-U", "postgres"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            if result.returncode == 0:
                break
            time.sleep(1)
        else:
            raise CheckError("isolated PostgreSQL restore did not become ready")

        phase = "PostgreSQL roles restore"
        command(["docker", "exec", pg_name, "psql", "-X", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "postgres", "-c", "CREATE ROLE fusion_bootstrap WITH SUPERUSER LOGIN"], timeout=30)
        roles = (root / "roles.sql").read_text(encoding="utf-8")
        filtered = "\n".join(line for line in roles.splitlines() if not ROLE_LINE.match(line)) + "\n"
        command(["docker", "exec", "-i", pg_name, "psql", "-X", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "postgres"], stdin=filtered.encode(), timeout=60)
        database = manifest["database"]
        phase = "PostgreSQL database create"
        command(["docker", "exec", pg_name, "createdb", "-U", "postgres", database], timeout=30)
        phase = "PostgreSQL snapshot restore"
        with (root / "database.dump").open("rb") as dump:
            command(["docker", "exec", "-i", pg_name, "pg_restore", "--username", "postgres", "--exit-on-error", "--single-transaction", "--no-owner", "--dbname", database], stdin=dump, timeout=180)
        phase = "PostgreSQL recovery state check"
        sql = (
            "SELECT recovery_hold,restore_epoch::text,revision,restore_completed_at IS NOT NULL FROM security_recovery_state WHERE singleton;"
            "SELECT count(*)=4 AND bool_and(mode='recovery_hold') FROM sales_policy;"
        )
        state = command(["docker", "exec", "-i", pg_name, "psql", "-X", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", database, "-At", "-F", "|"], stdin=sql.encode(), timeout=30).decode().splitlines()
        if len(state) != 2 or not state[0].startswith("t|") or not state[1].strip() == "t":
            raise CheckError("restored PostgreSQL recovery fences do not match the closed snapshot")
        fields = state[0].split("|")
        try:
            valid_epoch = str(uuid.UUID(fields[1])) == fields[1] if len(fields) == 4 else False
        except ValueError:
            valid_epoch = False
        if not valid_epoch or fields[3] != "f":
            raise CheckError("restored PostgreSQL recovery state is incomplete")

        phase = "isolated Redis start"
        created.append("container:" + redis_name)
        command(["docker", "run", "--detach", "--name", redis_name, "--network", "none", "--restart", "no",
                 "--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges:true",
                 "--memory", "96m", "--memory-swap", "96m", "--cpus", "0.08", "--pids-limit", "64",
                 "--tmpfs", "/tmp:rw,noexec,nosuid,size=8m", "--mount", f"type=volume,source={redis_volume},target=/data",
                 "--entrypoint", "sh", redis_image, "-c", "sleep 3600"], timeout=60)
        phase = "Redis snapshot load"
        command(["docker", "cp", str(root / "redis.rdb"), redis_name + ":/data/dump.rdb"], timeout=30)
        command(["docker", "exec", "--detach", redis_name, "redis-server", "--bind", "127.0.0.1", "--port", "6379",
                 "--dir", "/data", "--dbfilename", "dump.rdb", "--appendonly", "no", "--save", "", "--daemonize", "yes"], timeout=30)
        deadline = time.monotonic() + 30
        while time.monotonic() < deadline:
            result = subprocess.run(["docker", "exec", redis_name, "redis-cli", "PING"], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
            if result.returncode == 0 and result.stdout.strip() == b"PONG":
                break
            time.sleep(1)
        else:
            raise CheckError("isolated Redis snapshot did not load")
        command(["docker", "exec", redis_name, "redis-cli", "DBSIZE"], timeout=15)
        return fields[1], fields[2]
    except CheckError as error:
        reason = str(error) if str(error) != "isolated restore check command failed" else "operation rejected"
        raise CheckError(phase + " failed: " + reason) from None
    finally:
        for item in reversed(created):
            kind, name = item.split(":", 1)
            try:
                if kind == "container":
                    subprocess.run(["docker", "rm", "--force", name], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=30)
                else:
                    subprocess.run(["docker", "volume", "rm", name], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=30)
            except (OSError, subprocess.TimeoutExpired):
                pass


def main() -> int:
    os.umask(0o077)
    try:
        if not sys.stdin.buffer.isatty():
            base = Path("/dev/shm")
            if shutil.disk_usage(base).free < MAX_PAYLOAD_BYTES + 32 * 1024 * 1024:
                raise CheckError("not enough private tmpfs space; no restore was started")
            with tempfile.TemporaryDirectory(prefix="r1-snapshot-check-", dir=base) as temporary:
                root = Path(temporary)
                manifest = extract_stream(sys.stdin.buffer, root)
                extract_uploads(root / "uploads.tar.gz", root / "uploads")
                epoch, revision = docker_restore_check(root, manifest)
                print("PASS_R1_SNAPSHOT_RESTORE_CHECK: manifest, PostgreSQL, Redis and uploads validated; no live data changed")
                print("SNAPSHOT_EPOCH=" + epoch)
                print("SNAPSHOT_REVISION=" + revision)
        else:
            raise CheckError("pipe the decrypted R1 tar stream to stdin")
    except CheckError as exc:
        print("FAIL_R1_SNAPSHOT_RESTORE_CHECK: " + str(exc), file=sys.stderr)
        return 1
    except (OSError, UnicodeDecodeError, KeyError, TypeError):
        print("FAIL_R1_SNAPSHOT_RESTORE_CHECK: invalid input or local restore environment", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
