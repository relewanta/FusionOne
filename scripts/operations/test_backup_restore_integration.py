#!/usr/bin/env python3
"""Real Docker/age/PostgreSQL/Redis restore drill; only unique disposable projects."""
import json
import hashlib
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import uuid

import fusion_backup as backup


def main():
    repo = Path(__file__).resolve().parents[2]
    binary = Path(os.environ["BACKUP_TEST_BINARY"]).resolve()
    canonical = os.environ.get("BACKUP_TEST_CANONICAL") == "1"
    sys.path.insert(0, str(repo / "scripts/operations"))
    from disk_space import managed_build_args
    stage = os.environ["FUSION_SPACE_STAGE"]
    test_id = uuid.uuid4().hex[:10]
    image = "fusion-backup-drill:" + test_id
    root = Path(tempfile.mkdtemp(prefix="fusion-backup-drill-", dir=os.environ.get("BACKUP_TEST_WORKDIR", "/tmp")))
    source, dest, target = root / "source", root / "backups", root / "target"
    clones = [root / "fresh-clone", root / "configured-clone", root / "bad-clone"]
    source.mkdir()
    compose = restored = None
    def call(*args, data=None, expected=0):
        result = subprocess.run([str(a) for a in args], input=data, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        if result.returncode != expected:
            if list(map(str,args[:2])) == ["docker","build"]:
                print(result.stderr.decode(),file=sys.stderr)
            # No secret child output is printed.
            raise AssertionError("test subprocess failed: " + Path(str(args[0])).name + "; code " + str(result.returncode))
        return result.stdout
    def cli(*args, ok=True):
        result = subprocess.run([sys.executable, str(repo / "scripts/operations/fusion_backup.py"), *map(str, args)], stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        assert b"test-only-drill-password" not in result.stdout + result.stderr
        if ok and result.returncode:
            print((result.stdout + result.stderr).decode(), file=sys.stderr)
            raise AssertionError("backup CLI failed")
        if not ok:
            assert result.returncode != 0
        return result
    try:
        backup.ERROR_LOG=root / "test-private-errors.log"
        print("Preparing isolated runtime image and projects", flush=True)
        build = root / "build"
        build.mkdir()
        shutil.copyfile(binary, build / "remnawave-fusion")
        (build / "Dockerfile").write_text("FROM alpine:3.22\nWORKDIR /app\nCOPY remnawave-fusion .\nRUN chmod 755 /app/remnawave-fusion && mkdir -p /app/data/uploads && chown -R 10001:10001 /app/data/uploads\nCMD [\"sh\",\"-ec\",\"trap 'exit 0' TERM; sleep 86400 & wait\"]\n")
        call("docker", "buildx", *managed_build_args(["build", "--pull=false", "--label=fusion.package=" + stage, "-t", image, str(build)]))
        config = {
            "services": {
                "db": {"image": "postgres:15-alpine", "environment": {"POSTGRES_USER": "postgres", "POSTGRES_PASSWORD": "${DB_PASSWORD}", "POSTGRES_DB": "remnawave"}, "volumes": ["pgdata:/var/lib/postgresql/data"], "healthcheck": {"test": ["CMD-SHELL", "pg_isready -h 127.0.0.1 -U postgres -d remnawave"], "interval": "1s", "timeout": "2s", "retries": 30}},
                "redis": {"image": "redis:7-alpine", "command": ["redis-server", "--appendonly", "yes"], "volumes": ["redisdata:/data"], "healthcheck": {"test": ["CMD", "redis-cli", "ping"], "interval": "1s", "timeout": "2s", "retries": 30}},
                "uploads-init": {"image": "alpine:3.22", "user": "0:0", "command": ["sh", "-ec", "mkdir -p /uploads && chown -R 10001:10001 /uploads"], "volumes": ["uploadsdata:/uploads"]},
                "bot": {"image": image, "user": "10001:10001", "env_file": [".env"], "environment": {"DATABASE_URL": "postgres://postgres:${DB_PASSWORD}@db:5432/remnawave?sslmode=disable", "REDIS_URL": "redis:6379"}, "volumes": ["uploadsdata:/app/data/uploads"]},
                "frontend": {"image": "alpine:3.22", "command": ["sh", "-ec", "trap 'exit 0' TERM; sleep 86400 & wait"]},
            },
            "volumes": {"pgdata": {}, "redisdata": {}, "uploadsdata": {}},
        }
        for name, service in config["services"].items():
            service["mem_limit"] = "384m" if name == "db" else "256m"
            service["cpus"] = 1
            service["pids_limit"] = 128
        (source / "docker-compose.yml").write_text(json.dumps(config))
        (source / ".env").write_text("COMPOSE_PROJECT_NAME=fusion-drill-" + test_id + "\nDB_PASSWORD=test-only-drill-password\nJWT_USER_SECRET=test-user-key-kept\nJWT_ADMIN_SECRET=test-admin-key-kept\n")
        (source / "main.go").write_text("package main // source snapshot marker\n")
        (source / "ru.json").write_text("{}")
        shutil.copytree(repo / "internal/db/migrations", source / "internal/db/migrations")
        scripts = source / "scripts/operations"
        scripts.mkdir(parents=True)
        for name in ("fusion_backup.py", "backup.sh", "restore.sh"):
            shutil.copyfile(repo / "scripts/operations" / name, scripts / name)
        compose = backup.Compose(source)
        compose.call("run", "--rm", "--no-deps", "-T", "uploads-init")
        compose.call("up", "-d", "--wait", "--wait-timeout", "90", "db", "redis", "bot", "frontend")
        backup.wait_pg_tcp_sql(compose)
        if canonical:
            shutil.copytree(repo / "internal/db/v1candidate", source / "internal/db/v1candidate")
            compose.helper("bot", ["sh", "-ec", 'MIGRATION_DATABASE_URL="$DATABASE_URL" exec /app/remnawave-fusion r1-install'])
            versions = []
        else:
            sql = b"\n".join(file.read_bytes() for file in sorted((repo / "internal/db/migrations").glob("*.sql")))
            backup.pg(compose, "psql", ["-v", "ON_ERROR_STOP=1"], data=sql)
            versions=[file.name for file in sorted((repo / "internal/db/migrations").glob("*.sql"))]
            tracking="CREATE TABLE schema_migrations(version TEXT PRIMARY KEY,applied_at TIMESTAMPTZ DEFAULT NOW());\n"+"\n".join("INSERT INTO schema_migrations(version) VALUES('"+name+"');" for name in versions)
            backup.pg(compose,"psql",["-v","ON_ERROR_STOP=1"],data=tracking.encode())
        seed = b"""
        CREATE ROLE backup_runtime LOGIN PASSWORD 'test-only-runtime-role';
        GRANT SELECT ON users TO backup_runtime;
        INSERT INTO users(id,telegram_id,email,web_token,expire_at,is_active) VALUES('11111111-1111-4111-8111-111111111111',999123,'backup-test@example.test','saved-web-token',NOW()+INTERVAL '30 days',true);
        INSERT INTO settings(key,value) VALUES('backup_test_setting','saved-value') ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value;
        INSERT INTO payments(transaction_id,user_id,amount,status) VALUES('backup-paid','11111111-1111-4111-8111-111111111111',199,'paid');
        INSERT INTO files(id,original_filename,mime_type,size,storage_backend,storage_key) VALUES('support-file','photo.jpg','image/jpeg',12,'local','support/photo.jpg');
        INSERT INTO guide_images(id,request_hash,storage_backend,storage_key,mime_type,size,original_size,width,height) VALUES('22222222-2222-4222-8222-222222222222',repeat('a',64),'local','guide-images/screenshot.jpg','image/jpeg',15,15,540,9109);
        """
        if canonical:
            first = hashlib.sha256(b"support-data").hexdigest()
            second = hashlib.sha256(b"guide-long-shot").hexdigest()
            seed = ("CREATE ROLE backup_runtime LOGIN PASSWORD 'test-only-runtime-role'; GRANT SELECT ON users TO backup_runtime;"
                    "INSERT INTO users(id,verified_email,telegram_id,access_state,revision) VALUES('11111111-1111-4111-8111-111111111111','backup-test@example.test',999123,'enabled',1);"
                    "INSERT INTO files(id,user_id,object_ref,state,size_bytes,content_hash) VALUES"
                    "('22222222-2222-4222-8222-222222222222','11111111-1111-4111-8111-111111111111','support/photo.jpg','attached',12,'"+first+"'),"
                    "('33333333-3333-4333-8333-333333333333','11111111-1111-4111-8111-111111111111','guide-images/screenshot.jpg','attached',15,'"+second+"');"
                    "UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=clock_timestamp()-interval '1 minute';"
                    "UPDATE sales_policy SET mode='paused',revision=revision+1;").encode()
        backup.pg(compose, "psql", ["-v", "ON_ERROR_STOP=1"], data=seed)
        def verify_rows(instance):
            if canonical:
                assert backup.pg(instance, "psql", ["-Atqc", "SELECT access_state||'|'||verified_email FROM users WHERE telegram_id=999123"]).strip() == b"enabled|backup-test@example.test"
                assert backup.pg(instance, "psql", ["-Atqc", "SELECT count(*) FROM files WHERE state='attached'"]).strip() == b"2"
                assert backup.pg(instance, "psql", ["-Atqc", "SELECT recovery_hold AND restore_completed_at IS NULL FROM security_recovery_state WHERE singleton"]).strip() == b"t"
                assert backup.pg(instance, "psql", ["-Atqc", "SELECT count(*) FROM sales_policy WHERE mode<>'recovery_hold'"]).strip() == b"0"
            else:
                assert b"saved-value" in backup.pg(instance, "psql", ["-Atqc", "SELECT value FROM settings WHERE key='backup_test_setting'"])

        compose.exec("bot", ["sh", "-ec", "mkdir -p /app/data/uploads/support /app/data/uploads/guide-images; printf 'support-data' > /app/data/uploads/support/photo.jpg; printf 'guide-long-shot' > /app/data/uploads/guide-images/screenshot.jpg"])
        compose.exec("redis", ["redis-cli", "SET", "session:test", "preserved-session", "EX", "3600"])
        compose.exec("redis", ["redis-cli", "HSET", "asynq:test:job", "state", "pending", "payload", "preserved-job"])
        key = root / "recovery.key"
        call("age-keygen", "-o", key)
        recipient = call("age-keygen", "-y", key).decode().strip()
        extra = root / "Caddyfile"
        extra.write_text("example.test { reverse_proxy 127.0.0.1:8080 }")
        print("Creating encrypted full backup", flush=True)
        cli("create", "--project-dir", source, "--dest", dest, "--recipient", recipient, "--extra", extra, "--keep", "1")
        archive = next(dest.glob("fusion-full-*/backup.tar.age"))
        assert b"test-user-key-kept" not in archive.read_bytes()
        assert compose.call("ps", "-q", "bot").strip()
        assert compose.call("ps", "-q", "frontend").strip()
        cli("verify", archive, "--identity", key)
        if canonical:
            backup.pg(compose, "psql", ["-v", "ON_ERROR_STOP=1", "-c", "UPDATE users SET access_state='banned',disabled_reason='post_snapshot_fixture' WHERE telegram_id=999123"])
        print("Restoring into fresh volumes and verifying database/files/queue", flush=True)
        cli("restore", archive, "--identity", key, "--target", target, "--skip-build")
        restored = backup.Compose(target)
        assert not restored.call("ps", "-q", "bot").strip(), "workers must remain stopped"
        verify_rows(restored)
        if not canonical:
            assert b"999123|backup-test@example.test|saved-web-token" in backup.pg(restored, "psql", ["-Atqc", "SELECT telegram_id,email,web_token FROM users WHERE id='11111111-1111-4111-8111-111111111111'"])
            assert b"paid" in backup.pg(restored, "psql", ["-Atqc", "SELECT status FROM payments WHERE transaction_id='backup-paid'"])
            assert int(backup.pg(restored,"psql",["-Atqc","SELECT COUNT(*) FROM schema_migrations"]).strip())==len(versions)
        assert backup.pg(restored, "psql", ["-Atqc", "SELECT has_table_privilege('backup_runtime','users','SELECT')"]).strip() == b"t"
        assert restored.exec("redis", ["redis-cli", "--raw", "GET", "session:test"]).strip() == b"preserved-session"
        assert restored.exec("redis", ["redis-cli", "--raw", "HGET", "asynq:test:job", "payload"]).strip() == b"preserved-job"
        assert int(restored.exec("redis", ["redis-cli", "--raw", "TTL", "session:test"]).strip()) > 0
        for name, value in (("support/photo.jpg", b"support-data"), ("guide-images/screenshot.jpg", b"guide-long-shot")):
            assert restored.helper("bot", ["cat", "/app/data/uploads/" + name]).strip() == value
        assert restored.helper("bot", ["stat", "-c", "%u", "/app/data/uploads/support/photo.jpg"]).strip() == b"10001"
        assert "JWT_USER_SECRET=test-user-key-kept" in (target / ".env").read_text()
        assert (target / "ru.json").stat().st_mode & 0o777 == 0o644
        assert (target / "scripts/operations/fusion_backup.py").is_file()
        assert next((target / "restored-extras").iterdir()).read_text() == extra.read_text()
        cli("restore", archive, "--identity", key, "--target", target, "--skip-build", ok=False)
        print("Restoring data into existing clones, preserving code/Git/env and rejecting occupied targets", flush=True)
        for index, clone in enumerate(clones):
            shutil.copytree(source, clone, ignore=shutil.ignore_patterns(".env", ".fusion-operation.lock", ".fusion-backup-project-id"))
            call("git", "init", "-q", clone)
            marker = "package main // newer clone source must survive\n"
            (clone / "main.go").write_text(marker)
            (clone / "internal/db/migrations/999_future.sql").write_text("SELECT 1;\n")
            git_config = (clone / ".git/config").read_bytes()
            env_original = None
            if index:
                env_original = (source / ".env").read_text().replace("COMPOSE_PROJECT_NAME=fusion-drill-" + test_id, "COMPOSE_PROJECT_NAME=fusion-clone-" + test_id)
                env_original += "CUSTOM_LOCAL_SETTING=clone-value\n"
                env_original = env_original.replace("test-only-drill-password", "different-bootstrap-password")
                if index == 2:
                    env_original = env_original.replace("test-admin-key-kept", "different-admin-key")
                (clone / ".env").write_text(env_original)
            outcome = cli("restore", archive, "--identity", key, "--target", clone, "--data-only", "--skip-build", ok=index != 2)
            assert (clone / "main.go").read_text() == marker
            assert (clone / ".git/config").read_bytes() == git_config
            assert (clone / "internal/db/migrations/999_future.sql").read_text() == "SELECT 1;\n"
            if index == 2:
                assert b"JWT_ADMIN_SECRET" in outcome.stderr
                assert (clone / ".env").read_text() == env_original
                assert not list(clone.glob('.env.before-restore-*'))
                continue
            instance = backup.Compose(clone)
            assert not instance.call("ps", "-q", "bot").strip()
            verify_rows(instance)
            assert instance.exec("redis", ["redis-cli", "--raw", "GET", "session:test"]).strip() == b"preserved-session"
            for name, value in (("support/photo.jpg", b"support-data"), ("guide-images/screenshot.jpg", b"guide-long-shot")):
                assert instance.helper("bot", ["cat", "/app/data/uploads/" + name]).strip() == value
            assert next((clone / "restored-extras").glob("restore-*/*")).read_text() == extra.read_text()
            if index:
                assert "CUSTOM_LOCAL_SETTING=clone-value" in (clone / ".env").read_text()
                assert next(clone.glob('.env.before-restore-*')).read_text() == env_original
            env_before_retry = (clone / ".env").read_bytes()
            cli("restore", archive, "--identity", key, "--target", clone, "--data-only", "--skip-build", ok=False)
            assert (clone / ".env").read_bytes() == env_before_retry
        # Authenticated decryption still catches changes if an attacker rewrites the public checksum.
        broken = root / "broken"
        broken.mkdir()
        data = bytearray(archive.read_bytes());data[-20] ^= 1
        (broken / "backup.tar.age").write_bytes(data)
        (broken / "SHA256SUMS").write_text(backup.digest(broken / "backup.tar.age") + "  backup.tar.age\n")
        cli("restore", broken / "backup.tar.age", "--identity", key, "--target", root / "must-not-exist", "--skip-build", ok=False)
        assert not (root / "must-not-exist").exists()
        # Failure after quiescing the application must restart it and retain earlier complete backups.
        compose.helper("bot", ["sh", "-ec", "ln -s /etc/passwd /app/data/uploads/invalid-link"])
        cli("create", "--project-dir", source, "--dest", dest, "--recipient", recipient, ok=False)
        assert compose.call("ps", "-q", "bot").strip()
        assert compose.call("ps", "-q", "frontend").strip()
        assert archive.exists()
        compose.helper("bot", ["rm", "/app/data/uploads/invalid-link"])
        cli("create", "--project-dir", source, "--dest", dest, "--recipient", recipient, "--keep", "1", "--leave-stopped")
        assert len(list(dest.glob("fusion-full-*/backup.tar.age"))) == 1
        assert not compose.call("ps", "-q", "bot").strip()
        assert not compose.call("ps", "-q", "frontend").strip()
        assert not archive.exists(), "retention removes only old complete owned backups"
        # Back up an already stopped application without stopping its db/redis or starting workers.
        cli("create","--project-dir",source,"--dest",dest,"--recipient",recipient,"--keep","1")
        assert not compose.call("ps","-q","bot").strip()
        assert compose.call("ps","-q","db").strip() and compose.call("ps","-q","redis").strip()
        print("Profile=" + ("canonical" if canonical else "legacy") + "; binary_sha256=" + hashlib.sha256(binary.read_bytes()).hexdigest() + "; fixture_only_not_release_gate", flush=True)
        print("PASS: encrypted full restore and data-only into fresh/configured clones; code/Git/newer migrations preserved, env recovery/private copy/bootstrap password, occupied-target and MFA-secret mismatch denial; all original database/files/Redis/corruption/retention checks.", flush=True)
    finally:
        instances = [restored, compose]
        for clone in clones:
            if (clone / ".env").is_file():
                try:
                    instances.append(backup.Compose(clone))
                except Exception:
                    pass
        for instance in instances:
            if instance:
                try:
                    instance.call("down", "-v", "--remove-orphans")
                except Exception:
                    pass
        subprocess.run(["docker", "image", "rm", image], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        if os.getenv("BACKUP_TEST_KEEP") != "1":
            shutil.rmtree(root)


if __name__ == "__main__":
    main()
