#!/usr/bin/env python3
"""The official Compose entry point for the R1 snapshot tools."""
import argparse
import contextlib
import datetime as dt
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import signal
import stat
import subprocess
import sys
import tarfile
import tempfile
import time
from urllib.parse import quote
import uuid

import psycopg2
from psycopg2 import sql
import redis

from fusion_backup import Failure, digest, file_output, locked, private_write, prune, run
from online_backup_capture import ACK, command_file, header_from, inspect_media, pipe_read, remaining, require
import r1_snapshot_restore_check as snapshot_v1

FORMAT = "fusion-r1-full-backup-v2"
FILES = {"database.dump", "media.tar", "roles.json", "redis.rdb", "config.env"}
ROLE_MODEL = {"fusion_migration_login": "fusion_migration", "fusion_runtime_login": "fusion_runtime",
              "groups": ["fusion_migration", "fusion_runtime", "fusion_backup"]}
BACKUPS = Path("/backups")
UPLOADS = Path("/app/data/uploads")
CONFIG = Path("/run/fusion/config.env")
IDENTITY = Path("/recovery/identity.key")
DATABASE = "remnawave"
TIMEOUT = 3600
PROJECT = os.environ.get("BACKUP_PROJECT", "")
MAX_BYTES = int(os.environ.get("BACKUP_MAX_MIB", "1024")) * 1024**2
TAG = re.compile(r"[0-9a-f]{64}")
TG_LIMIT = 20_000_000


def pg_env():
    return dict(os.environ, PGHOST="db", PGUSER="postgres", PGCONNECT_TIMEOUT="5",
                PGPASSWORD=os.environ["POSTGRES_PASSWORD"], PGAPPNAME="fusion-backup")


def connection(database):
    conn = psycopg2.connect(host="db", user="postgres", password=os.environ["POSTGRES_PASSWORD"],
                            dbname=database, connect_timeout=5, application_name="fusion-backup",
                            options="-c statement_timeout=3600000 -c lock_timeout=15000")
    conn.autocommit = True
    return contextlib.closing(conn)


def app(command, database):
    env = dict(os.environ)
    env.pop("R1_INIT_LOCK_DATABASE", None)
    for var, user, password, role in (
        ("POSTGRES_ADMIN_DATABASE_URL", "postgres", "POSTGRES_PASSWORD", ""),
        ("MIGRATION_DATABASE_URL", "fusion_migration_login", "MIGRATION_PASSWORD", "&options=-c%20role%3Dfusion_migration"),
        ("DATABASE_URL", "fusion_runtime_login", "RUNTIME_PASSWORD", ""),
    ):
        env[var] = f"postgres://{user}:{quote(env.get(password, ''), safe='')}@db:5432/{database}?sslmode=disable&connect_timeout=5{role}"
    if command == "r1-schema-check":
        env["DATABASE_URL"] = env["POSTGRES_ADMIN_DATABASE_URL"]
    try:
        return run(["/app/remnawave-fusion", command], env=env, timeout=TIMEOUT)
    except Failure as error:
        raise Failure(f"{command} failed: {error}") from None


@contextlib.contextmanager
def backup_lock():
    with locked(BACKUPS / ".fusion-compose-backup.lock"), connection("postgres") as conn, conn.cursor() as cursor:
        cursor.execute("SELECT pg_try_advisory_lock(7008088)")
        require(cursor.fetchone()[0], "Another database backup is running.")
        yield


def schema(cursor):
    cursor.execute("SELECT schema_version, source_hash, catalog_hash FROM public.schema_fingerprint WHERE singleton")
    row = cursor.fetchone()
    require(row is not None, "Missing R1 schema fingerprint.")
    version, fingerprint, catalog = row
    require(version == 1 and TAG.fullmatch(fingerprint) and TAG.fullmatch(catalog), "Invalid R1 schema fingerprint.")
    return {"version": version, "fingerprint": fingerprint, "catalog": catalog}


def capture_postgres(stage):
    app("r1-schema-check", DATABASE)
    env = dict(os.environ, DATABASE_URL=f"postgres://postgres:{quote(os.environ['POSTGRES_PASSWORD'], safe='')}@db/{DATABASE}?sslmode=disable")
    deadline = time.monotonic() + TIMEOUT
    with subprocess.Popen(["/app/remnawave-fusion", "backup-storage", "online-export", str(TIMEOUT)],
                          env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL) as helper:
        try:
            header, _ = header_from(helper.stdout, deadline, time.time)
            snapshot_id = header["snapshot_id"]
            with connection(DATABASE) as conn, conn.cursor() as cursor:
                cursor.execute("BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY")
                cursor.execute("SET TRANSACTION SNAPSHOT %s", (snapshot_id,))
                fingerprint = schema(cursor)
            command_file(["pg_dump", "--format=custom", "--compress=6", "--lock-wait-timeout=15s",
                          "--snapshot", snapshot_id, "--dbname", DATABASE], stage / "database.dump",
                         env=pg_env(), cwd=stage, limit=MAX_BYTES, deadline=deadline)
            helper.stdin.write(ACK)
            helper.stdin.close()
            budget = MAX_BYTES - (stage / "database.dump").stat().st_size
            with (stage / "media.tar").open("xb") as output:
                while chunk := pipe_read(helper.stdout, 65536, deadline):
                    budget -= len(chunk)
                    require(budget >= 0, "Database and media exceed BACKUP_MAX_MIB.")
                    output.write(chunk)
            require(helper.wait(timeout=remaining(deadline)) == 0, "Consistent media capture failed.")
            inspect_media(stage / "media.tar", header["media_objects"])
            return header["snapshot_at_utc"], fingerprint
        finally:
            if helper.poll() is None:
                helper.kill()


def redis_client(**kwargs):
    return redis.Redis(socket_timeout=15, socket_connect_timeout=5, **kwargs)


@contextlib.contextmanager
def offline_redis(rdb):
    # Load into a private socket with no TCP listener. Redis validates the RDB,
    # including its own checksum, before reporting ready.
    with tempfile.TemporaryDirectory(prefix="fusion-redis-") as temp:
        path = Path(temp)
        shutil.copyfile(rdb, path / "dump.rdb")
        sock = str(path / "redis.sock")
        with subprocess.Popen(["redis-server", "--port", "0", "--unixsocket", sock, "--unixsocketperm", "600",
                               "--dir", temp, "--appendonly", "no", "--save", "",
                               "--maxmemory", "96mb", "--maxmemory-policy", "noeviction"],
                              stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) as server:
            try:
                client = redis_client(unix_socket_path=sock)
                with client:
                    for _ in range(120):
                        require(server.poll() is None, "Redis rejected the snapshot.")
                        try:
                            if client.ping():
                                break
                        except redis.ConnectionError:
                            time.sleep(0.25)
                    else:
                        raise Failure("Redis snapshot load timed out.")
                    yield client, path / "dump.rdb"
            finally:
                server.terminate()
                try:
                    server.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    server.kill()


def durable_redis_key(key):
    return (key.startswith(b"asynq:{r1-mailing}:") or key == b"asynq:queues"
            or re.fullmatch(rb"r1:telegram:update:\d+:\d+:done", key))


def capture_redis(stage):
    raw = stage.parent / "raw.rdb"
    run(["redis-cli", "-h", "redis", "--rdb", raw], timeout=120)
    with offline_redis(raw) as (client, file):
        # The private snapshot contains all logical DBs. R1 only uses DB 0.
        for db in client.info("keyspace"):
            index = int(db.removeprefix("db"))
            if index:
                with redis_client(unix_socket_path=client.connection_pool.connection_kwargs["path"], db=index) as extra:
                    extra.flushdb()
        for key in list(client.scan_iter()):
            if not durable_redis_key(key):
                client.unlink(key)
        if client.sismember("asynq:queues", "r1-mailing"):
            client.delete("asynq:queues")
            client.sadd("asynq:queues", "r1-mailing")
        else:
            client.delete("asynq:queues")
        client.save()
        shutil.copyfile(file, stage / "redis.rdb")
    raw.unlink()


def verify_dump(stage):
    run(["pg_restore", "--list", stage / "database.dump"], timeout=60)


def publish(stage, recipient, keep):
    stamp = dt.datetime.now(dt.timezone.utc).strftime("%Y%m%dT%H%M%SZ")
    # Keep only ciphertext in the backup directory, including during encryption.
    with tempfile.TemporaryDirectory(prefix=".r1-encrypt-", dir=BACKUPS) as temp:
        folder = Path(temp) / "complete"
        folder.mkdir(mode=0o700)
        plain = stage.parent / "backup.tar"
        with tarfile.open(plain, "w") as archive:
            for file in sorted(stage.iterdir()):
                archive.add(file, arcname=file.name, recursive=False)
        # Age 1.4 defaults to hybrid recipients and refuses to mix them with
        # classic X25519 recipients, which are still used by older R1 keys.
        hybrid = "true" if recipient.startswith("age1pq1") else "false"
        identity = run(["age-keygen", f"-pq={hybrid}"], timeout=15)
        verifier = run(["age-keygen", "-y"], data=identity, timeout=15).decode().strip()
        encrypted = folder / "backup.tar.age"
        run(["age", "-r", recipient, "-r", verifier, "-o", encrypted, plain], timeout=TIMEOUT)
        plain_hash = digest(plain)
        with subprocess.Popen(["age", "-d", "-i", "-", encrypted], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                              stderr=subprocess.DEVNULL) as check:
            try:
                check.stdin.write(identity)
                check.stdin.close()
                result = hashlib.sha256()
                deadline = time.monotonic() + TIMEOUT
                while chunk := pipe_read(check.stdout, 1024**2, deadline):
                    result.update(chunk)
                require(check.wait(timeout=remaining(deadline)) == 0 and result.hexdigest() == plain_hash,
                        "Encrypted archive failed round-trip verification.")
            finally:
                if check.poll() is None:
                    check.kill()
        private_write(folder / "TYPE", f"{FORMAT}\n{PROJECT}".encode())
        private_write(folder / "SHA256SUMS", f"{digest(encrypted)}  backup.tar.age\n".encode())
        for file in folder.iterdir():
            with file.open("rb") as stream:
                os.fsync(stream.fileno())
        sync_directory(folder)
        final = BACKUPS / f"fusion-full-{stamp}-{uuid.uuid4().hex[:12]}"
        folder.rename(final)
        sync_directory(BACKUPS)
    prune(BACKUPS, keep, PROJECT, FORMAT, newest=final)
    print(f"Backup verified and published: {final / encrypted.name}", flush=True)
    telegram(final / encrypted.name)


def sync_directory(path):
    fd = os.open(path, os.O_RDONLY | os.O_DIRECTORY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def telegram(path):
    token = os.environ.get("BACKUP_TELEGRAM_BOT_TOKEN", "")
    chat = os.environ.get("BACKUP_TELEGRAM_CHAT_ID", "")
    if not token and not chat:
        return
    if not re.fullmatch(r"[0-9]+:[A-Za-z0-9_-]+", token) or not re.fullmatch(r"-?\d+", chat):
        print("Telegram backup delivery requires a bot token and numeric chat ID.", file=sys.stderr)
        return
    if path.stat().st_size > TG_LIMIT:
        print("Telegram delivery skipped: archive exceeds getFile's 20 MB limit.", file=sys.stderr)
        return
    # Keep the bot token out of the argv and report no remote response bodies.
    request = f'url = "https://api.telegram.org/bot{token}/sendDocument"\n'.encode()
    try:
        response = run(["curl", "--disable", "--config", "-", "--silent", "--fail", "--max-time", "120",
                        "--proto", "=https", "--form-string", f"chat_id={chat}",
                        "--form", f"document=@{path};filename={path.parent.name}.tar.age"], data=request, timeout=125)
        require(json.loads(response).get("ok") is True, "Telegram rejected backup.")
    except (Failure, ValueError, AttributeError):
        print("Telegram delivery failed; the verified local archive is available.", file=sys.stderr)
        return
    print("Encrypted backup delivered to Telegram.", flush=True)


def create():
    recipient = os.environ.get("BACKUP_AGE_RECIPIENT", "")
    require(recipient.startswith("age1"), "Set BACKUP_AGE_RECIPIENT to a public age recipient.")
    run(["age", "-r", recipient], data=b"Fusion backup recipient check", timeout=15)
    keep = int(os.environ.get("BACKUP_KEEP", "14"))
    require(keep >= 1, "BACKUP_KEEP must be at least one.")
    config = CONFIG.stat()
    require(stat.S_ISREG(config.st_mode) and not config.st_mode & 0o077 and config.st_size <= 1024**2,
            "The backed-up .env must be a private regular file (0600).")
    with backup_lock(), tempfile.TemporaryDirectory(prefix="fusion-backup-") as temp:
        stage = Path(temp) / "payload"
        stage.mkdir()
        # The staging area and destination can be distinct filesystems.
        require(shutil.disk_usage(stage).free >= 2 * MAX_BYTES + 128 * 1024**2
                and shutil.disk_usage(BACKUPS).free >= MAX_BYTES + 128 * 1024**2,
                "Insufficient free space for BACKUP_MAX_MIB and staging.")
        env = CONFIG.read_bytes()
        capture_redis(stage)
        snapshot_at, fingerprint = capture_postgres(stage)
        verify_dump(stage)
        require(CONFIG.read_bytes() == env, ".env changed during capture.")
        private_write(stage / "config.env", env)
        private_write(stage / "roles.json", json.dumps(ROLE_MODEL).encode())
        files = {file.name: {"bytes": file.stat().st_size, "sha256": digest(file)} for file in stage.iterdir()}
        manifest = {"format": FORMAT, "snapshot_at": snapshot_at, "application_revision": os.environ["FUSION_RELEASE_REVISION"],
                    "backend_image": os.environ["BACKUP_BACKEND_IMAGE"], "frontend_image": os.environ["BACKUP_FRONTEND_IMAGE"],
                    "postgres_major": 15, "schema": fingerprint, "files": files}
        private_write(stage / "manifest.json", json.dumps(manifest, indent=2).encode())
        require(sum(p.stat().st_size for p in stage.iterdir()) <= MAX_BYTES, "Snapshot exceeds BACKUP_MAX_MIB.")
        publish(stage, recipient, keep)


def unpack(archive, stage):
    require(archive.is_file() and not archive.is_symlink()
            and archive.stat().st_size <= MAX_BYTES + MAX_BYTES // 4096 + 65536,
            "Archive is missing or exceeds BACKUP_MAX_MIB.")
    require(IDENTITY.is_file() and not IDENTITY.is_symlink() and not IDENTITY.stat().st_mode & 0o077,
            "A private /recovery/identity.key (0600) is required.")
    require(shutil.disk_usage(stage).free >= 2 * archive.stat().st_size + 128 * 1024**2,
            "Insufficient staging space to decrypt and verify the archive.")
    plain = stage.parent / "backup.tar"
    try:
        file_output(plain, lambda out: run(["age", "-d", "-i", IDENTITY, archive], stdout=out, timeout=TIMEOUT))
    except Failure:
        raise Failure("Cannot decrypt archive: wrong identity or damaged ciphertext.") from None
    with tarfile.open(plain, "r:") as tar:
        manifest = tar.getmember("manifest.json")
        require(manifest.isfile() and 0 < manifest.size <= 1024**2, "Invalid archive manifest.")
        meta = json.load(tar.extractfile(manifest))
        require(isinstance(meta, dict), "Invalid archive manifest.")
        if meta.get("format") == snapshot_v1.FORMAT:
            with plain.open("rb") as source:
                meta = snapshot_v1.extract_stream(source, stage)
        else:
            require(meta.get("format") == FORMAT and isinstance(meta.get("files"), dict)
                    and set(meta["files"]) == FILES and meta.get("postgres_major") == 15
                    and isinstance(meta.get("application_revision"), str),
                    "Unsupported or incomplete backup format.")
            require(len(tar.getmembers()) == len(FILES) + 1 and set(tar.getnames()) == FILES | {"manifest.json"},
                    "Unexpected, missing or duplicate archive members.")
            for member in tar:
                require(member.isfile(), "Archive contains a non-file member.")
                if member.name == "manifest.json":
                    continue
                metadata = meta["files"][member.name]
                require(isinstance(metadata, dict) and metadata.get("bytes") == member.size, "Archive length mismatch.")
                dest = stage / member.name
                with tar.extractfile(member) as source, dest.open("xb") as output:
                    shutil.copyfileobj(source, output, length=1024**2)
                require(digest(dest) == metadata.get("sha256"), "Archive checksum mismatch.")
            require(json.loads((stage / "roles.json").read_bytes()) == ROLE_MODEL, "Unsupported database role model.")
    plain.unlink()
    verify_dump(stage)
    return meta


def materialize_media(stage, meta, dest):
    if meta["format"] == snapshot_v1.FORMAT:
        snapshot_v1.extract_uploads(stage / "uploads.tar.gz", dest)
        return
    media = stage / "media.tar"
    dest.mkdir()
    with tarfile.open(media, "r:") as archive:
        index = archive.getmember("MEDIA-INDEX.json")
        require(index.isfile() and index.size <= 16 * 1024**2, "Invalid media manifest.")
        entries = json.load(archive.extractfile(index))
        require(isinstance(entries, list), "Invalid media manifest.")
    checked = inspect_media(media, len(entries))
    with tarfile.open(media, "r:") as archive:
        for entry in checked:
            target = dest / entry["key"].removeprefix("local/")
            target.parent.mkdir(parents=True, exist_ok=True)
            with archive.extractfile("objects/" + entry["key"]) as source, target.open("xb") as output:
                shutil.copyfileobj(source, output, length=1024**2)


def require_empty_target(cursor):
    cursor.execute("""SELECT count(*) FROM pg_namespace WHERE nspname NOT IN
      ('pg_catalog', 'pg_toast', 'public', 'information_schema')""")
    require(cursor.fetchone()[0] == 0, "Restore requires a fresh PostgreSQL cluster.")
    cursor.execute("""SELECT NOT EXISTS(SELECT FROM pg_class WHERE relnamespace = 'public'::regnamespace)
      AND NOT EXISTS(SELECT FROM pg_proc WHERE pronamespace = 'public'::regnamespace)
      AND NOT EXISTS(SELECT FROM pg_type WHERE typnamespace = 'public'::regnamespace)
      AND NOT EXISTS(SELECT FROM pg_extension WHERE extname <> 'plpgsql')""")
    require(cursor.fetchone()[0], "Restore refused: the destination PostgreSQL database is occupied.")


def import_redis(source, target, added):
    require(target.dbsize() == 0, "Restore refused: the destination Redis database is occupied.")
    for key in source.scan_iter():
        if not durable_redis_key(key):
            continue
        if key == b"asynq:queues":
            if source.sismember(key, "r1-mailing"):
                target.sadd(key, "r1-mailing")
                added.append(key)
            continue
        value, expires = source.pipeline().dump(key).pexpiretime(key).execute()
        if value is None or expires == -2:
            continue
        target.restore(key, max(0, expires), value, absttl=expires > 0)
        added.append(key)
    # The official Redis has AOF enabled. Wait for imported data to be on disk
    # before promoting PostgreSQL (Redis 7.2+).
    require(target.execute_command("WAITAOF", 1, 0, 10000)[0] == 1, "Redis AOF did not persist the restore.")


def verify_media_db(cursor, media):
    cursor.execute("""SELECT object_ref,size_bytes,content_hash FROM public.files WHERE state='attached'
      UNION ALL SELECT storage_key,size,'' FROM public.guide_images WHERE purged_at IS NULL AND storage_backend='local'""")
    for key, size, wanted in cursor:
        path = Path(key)
        require(not path.is_absolute() and ".." not in path.parts and path.as_posix() == key, "Unsafe attachment reference.")
        file = media / path
        require(file.is_file() and file.stat().st_size == size and (not wanted or digest(file) == wanted),
                "A database attachment is missing or its bytes differ.")
    cursor.execute("SELECT 1 FROM public.guide_images WHERE purged_at IS NULL AND storage_backend <> 'local' LIMIT 1")
    require(cursor.fetchone() is None, "The snapshot references an unsupported storage backend.")


def restore(archive, stage, meta, media, source):
    stage_db = "fusion_restore_" + uuid.uuid4().hex[:16]
    old_db = "fusion_empty_" + uuid.uuid4().hex[:16]
    archive_hash = digest(archive)
    with connection("postgres") as control, control.cursor() as cursor, redis_client(host="redis") as target:
        cursor.execute("SELECT pg_try_advisory_lock(7008098)")
        require(cursor.fetchone()[0], "Another restore or r1-init is running.")
        cursor.execute("SELECT datname FROM pg_database WHERE NOT datistemplate AND datname NOT IN ('postgres','remnawave')")
        require(cursor.fetchone() is None, "Restore requires a fresh PostgreSQL cluster.")
        with connection(DATABASE) as conn, conn.cursor() as check:
            require_empty_target(check)
        require(not any(UPLOADS.iterdir()) and not target.info("keyspace"),
                "Restore refused: the destination uploads or Redis are occupied.")

        cursor.execute(sql.SQL("CREATE DATABASE {} TEMPLATE template0").format(sql.Identifier(stage_db)))
        promoted = False
        promotion_attempted = False
        written = []
        redis_keys = []
        try:
            app("r1-restore-roles", stage_db)
            # Restore object ACLs against PostgreSQL defaults. Fresh install
            # defaults would give runtime write grants even where the snapshot
            # specifies read-only access. pg_restore reapplies archived defaults
            # after it creates the objects and restores their individual ACLs.
            with connection(stage_db) as conn, conn.cursor() as setup:
                setup.execute("""
                    ALTER DEFAULT PRIVILEGES FOR ROLE fusion_migration IN SCHEMA public
                        REVOKE ALL ON TABLES FROM fusion_runtime, fusion_backup;
                    ALTER DEFAULT PRIVILEGES FOR ROLE fusion_migration IN SCHEMA public
                        REVOKE ALL ON SEQUENCES FROM fusion_runtime, fusion_backup;
                    ALTER DEFAULT PRIVILEGES FOR ROLE fusion_migration
                        GRANT EXECUTE ON FUNCTIONS TO PUBLIC;
                """)
            run(["pg_restore", "--single-transaction", "--exit-on-error", "--no-owner", "--role=fusion_migration",
                 f"--dbname={stage_db}", stage / "database.dump"], env=pg_env(), timeout=TIMEOUT)
            with connection(stage_db) as conn, conn.cursor() as check:
                fingerprint = schema(check)
                require(meta["format"] == snapshot_v1.FORMAT or meta.get("schema") == fingerprint,
                        "Database schema does not match the manifest.")
                check.execute("SELECT 1 FROM public.admin_users WHERE role='admin' LIMIT 1")
                require(check.fetchone() is not None, "Snapshot has no administrator. Bootstrap is refused.")
                verify_media_db(check, media)

            # The canonical hold is established before r1-init checks the
            # catalog and applies its supported closed-sales upgrade.
            try:
                app("r1-restore", stage_db)
                app("r1-init", stage_db)
            except Failure as error:
                raise Failure(f"Incompatible R1 schema or role grants for this application image. {error}") from None
            try:
                app("r1-restore-check-mfa", stage_db)
            except Failure:
                raise Failure("Destination MFA keyring cannot decrypt the restored enrollments.") from None

            for member in media.iterdir():
                dest = UPLOADS / member.name
                require(not dest.exists(), "Destination upload path is already occupied.")
                written.append(dest)
                if member.is_dir():
                    shutil.copytree(member, dest)
                else:
                    shutil.copyfile(member, dest)
            for path in [UPLOADS, *UPLOADS.rglob("*")]:
                path.chmod(0o700 if path.is_dir() else 0o600)
                os.chown(path, 10001, 10001)
                if path.is_file():
                    with path.open("rb") as stream:
                        os.fsync(stream.fileno())
                else:
                    sync_directory(path)
            import_redis(source, target, redis_keys)

            with connection(DATABASE) as conn, conn.cursor() as check:
                require_empty_target(check)
            cursor.execute("BEGIN")
            cursor.execute(sql.SQL("ALTER DATABASE {} RENAME TO {}").format(sql.Identifier(DATABASE), sql.Identifier(old_db)))
            cursor.execute(sql.SQL("ALTER DATABASE {} RENAME TO {}").format(sql.Identifier(stage_db), sql.Identifier(DATABASE)))
            promotion_attempted = True
            cursor.execute("COMMIT")
            promoted = True
        finally:
            # If COMMIT lost its connection, leave data intact and fail closed.
            # A subsequent init can only open a verified, fenced database.
            if not promoted and not promotion_attempted:
                if control.get_transaction_status() != psycopg2.extensions.TRANSACTION_STATUS_IDLE:
                    cursor.execute("ROLLBACK")
                for path in written:
                    if path.is_dir():
                        shutil.rmtree(path)
                    else:
                        path.unlink(missing_ok=True)
                if redis_keys:
                    target.delete(*redis_keys)
                cursor.execute(sql.SQL("DROP DATABASE {}").format(sql.Identifier(stage_db)))
        cursor.execute(sql.SQL("DROP DATABASE {}").format(sql.Identifier(old_db)))
    print(f"Restore verified. Recovery hold active; archive SHA-256: {archive_hash}", flush=True)


def archive_command(action, archive):
    with tempfile.TemporaryDirectory(prefix="fusion-restore-") as temp:
        stage = Path(temp) / "payload"
        stage.mkdir()
        meta = unpack(archive, stage)
        if action == "config":
            require(meta["format"] == FORMAT, "Legacy backup uses split operator env files; see docs/operations.md.")
            sys.stdout.buffer.write((stage / "config.env").read_bytes())
            return
        media = stage.parent / "media"
        materialize_media(stage, meta, media)
        with offline_redis(stage / "redis.rdb") as (source, _):
            if action == "restore":
                with locked(BACKUPS / ".fusion-compose-backup.lock"):
                    restore(archive, stage, meta, media, source)
            else:
                print(f"Archive verified: {meta['format']}, SHA-256 {digest(archive)}", flush=True)


def complete(archive_hash):
    require(TAG.fullmatch(archive_hash), "Expected the verified archive SHA-256 printed by restore.")
    with connection(DATABASE) as conn, conn.cursor() as cursor:
        cursor.execute("SELECT restore_epoch,revision FROM security_recovery_state WHERE singleton AND recovery_hold")
        state = cursor.fetchone()
        require(state is not None, "No recovery hold to complete.")
    os.environ.update(R1_SNAPSHOT_EPOCH=str(state[0]), R1_SNAPSHOT_REVISION=str(state[1]),
                      R1_SNAPSHOT_SHA256=archive_hash, R1_SNAPSHOT_LOSS_ACK="ordinary-snapshot-loss-accepted")
    app("r1-snapshot-complete", DATABASE)
    print("Recovery hold released. Sales remain paused.", flush=True)


def schedule():
    if not os.environ.get("BACKUP_AGE_RECIPIENT"):
        print("Automatic backup awaits BACKUP_AGE_RECIPIENT.", flush=True)
        while True:
            time.sleep(3600)
    while True:
        marker = f"{FORMAT}\n{PROJECT}"
        today = dt.datetime.now(dt.timezone.utc).strftime("%Y%m%d")
        published = any((p / "TYPE").is_file() and (p / "TYPE").read_text() == marker
                        for p in BACKUPS.glob(f"fusion-full-{today}T*"))
        if not published:
            try:
                create()
            except (Failure, OSError, ValueError, psycopg2.Error, redis.RedisError) as error:
                print(f"Scheduled backup failed: {safe_error(error)} Retrying in 15 minutes.", file=sys.stderr, flush=True)
        time.sleep(900)


def safe_error(error):
    if isinstance(error, (Failure, snapshot_v1.CheckError)):
        return str(error)
    return f"{type(error).__name__}. Check disk space, service health and configuration."


def stop(signum, _frame):
    raise SystemExit(128 + signum)


def main():
    os.umask(0o077)
    signal.signal(signal.SIGTERM, stop)
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="action", required=True)
    for action in ("create", "schedule", "config", "verify", "restore"):
        command = commands.add_parser(action)
        if action in ("config", "verify", "restore"):
            command.add_argument("archive", type=Path)
    command = commands.add_parser("complete")
    command.add_argument("sha256")
    command.add_argument("--accept-snapshot-loss", action="store_true", required=True)
    args = parser.parse_args()
    require(64 * 1024**2 <= MAX_BYTES <= 32 * 1024**3, "BACKUP_MAX_MIB must be between 64 and 32768.")
    if args.action in ("create", "schedule", "restore"):
        if (BACKUPS.stat().st_uid == os.geteuid() and stat.S_IMODE(BACKUPS.stat().st_mode) == 0o755
                and not any(BACKUPS.iterdir())):
            BACKUPS.chmod(0o700)
        require(BACKUPS.stat().st_uid == os.geteuid() and not BACKUPS.stat().st_mode & 0o077,
                "Backup directory must belong to container root and have mode 0700.")
    if args.action == "create":
        create()
    elif args.action == "schedule":
        schedule()
    elif args.action == "complete":
        complete(args.sha256)
    else:
        archive_command(args.action, args.archive)


if __name__ == "__main__":
    try:
        main()
    except (Failure, snapshot_v1.CheckError, OSError, ValueError, KeyError, TypeError, tarfile.TarError,
            subprocess.SubprocessError, psycopg2.Error, redis.RedisError) as error:
        print(f"R1 backup/restore failed: {safe_error(error)}", file=sys.stderr, flush=True)
        sys.exit(1)
