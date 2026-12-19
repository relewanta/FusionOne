import hashlib
import io
import json
import os
from pathlib import Path
import subprocess
import tarfile
import tempfile
import time
import unittest
import uuid

import r1_snapshot_restore_check as check


def gzip_tar(files):
    output = io.BytesIO()
    with tarfile.open(fileobj=output, mode="w:gz") as archive:
        for name, raw in files.items():
            info = tarfile.TarInfo(name)
            info.size = len(raw)
            archive.addfile(info, io.BytesIO(raw))
    return output.getvalue()


def payload_files():
    uploads = gzip_tar({"upload.bin": b"fixture"})
    project = gzip_tar({"deploy/r1/compose.yaml": b"compose", "deploy/r1/state.compose.yaml": b"state"})
    files = {
        "database.dump": b"PGDMP" + b"fixture",
        "roles.sql": b"CREATE ROLE fusion_runtime;\n",
        "uploads.tar.gz": uploads,
        "redis.rdb": b"REDIS0009fixture",
        "project.tar.gz": project,
        "operator-profile.env": b"PROFILE=value\n",
        "operator-runtime.env": b"RUNTIME=value\n",
        "operator-migration.env": b"MIGRATION=value\n",
        "operator-postgres-bootstrap.pass": b"fixture-password\n",
    }
    manifest = {
        "format": check.FORMAT,
        "database": "fusion",
        "postgres_image_id": "sha256:" + "a" * 64,
        "redis_image_id": "sha256:" + "b" * 64,
        "files": {
            name: {"bytes": len(raw), "sha256": hashlib.sha256(raw).hexdigest()}
            for name, raw in files.items()
        },
    }
    return files, manifest


class R1SnapshotRestoreCheckTest(unittest.TestCase):
    def outer_archive(self, *, files=None, manifest=None):
        files, manifest = files or payload_files()[0], manifest or payload_files()[1]
        items = dict(files)
        items["manifest.json"] = json.dumps(manifest).encode()
        output = io.BytesIO()
        with tarfile.open(fileobj=output, mode="w") as archive:
            for name, raw in items.items():
                info = tarfile.TarInfo(name)
                info.size = len(raw)
                archive.addfile(info, io.BytesIO(raw))
        output.seek(0)
        return output

    def test_extracts_and_validates_r1_payload_without_exposing_values(self):
        with tempfile.TemporaryDirectory() as temporary:
            manifest = check.extract_stream(self.outer_archive(), Path(temporary))
            self.assertEqual(manifest["format"], check.FORMAT)
            self.assertEqual(manifest["database"], "fusion")

    def test_rejects_modified_file_hash(self):
        files, manifest = payload_files()
        files["redis.rdb"] = b"REDIS0009tampered"
        with tempfile.TemporaryDirectory() as temporary:
            with self.assertRaises(check.CheckError):
                check.extract_stream(self.outer_archive(files=files, manifest=manifest), Path(temporary))

    def test_rejects_legacy_format(self):
        files, manifest = payload_files()
        manifest["format"] = "fusion-full-backup-v1"
        with tempfile.TemporaryDirectory() as temporary:
            with self.assertRaises(check.CheckError):
                check.extract_stream(self.outer_archive(files=files, manifest=manifest), Path(temporary))

    def test_rejects_missing_r1_operator_config(self):
        files, manifest = payload_files()
        del files["operator-runtime.env"]
        del manifest["files"]["operator-runtime.env"]
        with tempfile.TemporaryDirectory() as temporary:
            with self.assertRaises(check.CheckError):
                check.extract_stream(self.outer_archive(files=files, manifest=manifest), Path(temporary))

    def test_rejects_nested_archive_path_traversal(self):
        with tempfile.TemporaryDirectory() as temporary:
            path = Path(temporary) / "bad.tar.gz"
            path.write_bytes(gzip_tar({"../escape": b"bad"}))
            with self.assertRaises(check.CheckError):
                check.validate_gzip_tar(path, require_content=False)

    def test_extracts_upload_archive_into_private_target(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            archive = root / "uploads.tar.gz"
            archive.write_bytes(gzip_tar({"images/photo.bin": b"fixture"}))
            size = check.extract_uploads(archive, root / "restored")
            restored = root / "restored/images/photo.bin"
            self.assertEqual(restored.read_bytes(), b"fixture")
            self.assertEqual(restored.stat().st_mode & 0o777, 0o600)
            self.assertEqual(size, 7)

    def test_rejects_outer_archive_path_traversal(self):
        files, manifest = payload_files()
        outer = self.outer_archive(files=files, manifest=manifest)
        # A second member with a traversal path must be rejected before restore.
        output = io.BytesIO()
        with tarfile.open(fileobj=output, mode="w") as archive:
            for name, raw in [("../escape", b"bad")]:
                info = tarfile.TarInfo(name)
                info.size = len(raw)
                archive.addfile(info, io.BytesIO(raw))
        output.seek(0)
        with tempfile.TemporaryDirectory() as temporary:
            with self.assertRaises(check.CheckError):
                check.extract_stream(output, Path(temporary))

    @unittest.skipUnless(os.environ.get("RUN_R1_SNAPSHOT_RESTORE_DOCKER") == "1", "set RUN_R1_SNAPSHOT_RESTORE_DOCKER=1 for disposable Docker restore integration")
    def test_isolated_postgres_and_redis_restore_runner(self):
        pg_image = subprocess.check_output(["docker", "inspect", "--format", "{{.Image}}", "fusion-r1-postgres"], text=True).strip()
        redis_image = subprocess.check_output(["docker", "inspect", "--format", "{{.Image}}", "fusion-r1-redis"], text=True).strip()
        suffix = uuid.uuid4().hex[:12]
        source_pg, source_redis = "r1-check-fixture-pg-" + suffix, "r1-check-fixture-redis-" + suffix
        created = []

        def run(args, **kwargs):
            result = subprocess.run(args, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=90, **kwargs)
            if result.returncode:
                raise AssertionError("disposable fixture setup failed")
            return result.stdout

        try:
            run(["docker", "run", "--detach", "--name", source_pg, "--network", "none", "--memory", "256m", "--memory-swap", "256m", "--cpus", "0.25", "--pids-limit", "128", "--env", "POSTGRES_USER=postgres", "--env", "POSTGRES_PASSWORD=fixture-only", "--env", "POSTGRES_DB=postgres", pg_image])
            created.append(source_pg)
            for _ in range(60):
                if subprocess.run(["docker", "exec", source_pg, "pg_isready", "-U", "postgres"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode == 0:
                    break
                time.sleep(1)
            else:
                self.fail("disposable source PostgreSQL did not become ready")
            sql = ("CREATE TABLE security_recovery_state(singleton boolean PRIMARY KEY,recovery_hold boolean NOT NULL,restore_epoch uuid NOT NULL,revision bigint NOT NULL,restore_completed_at timestamptz); "
                   "INSERT INTO security_recovery_state VALUES(true,true,'05b011fd-a901-4d28-9573-7df5973d1d31',1,NULL); "
                   "CREATE TABLE sales_policy(mode text NOT NULL); INSERT INTO sales_policy VALUES('recovery_hold'),('recovery_hold'),('recovery_hold'),('recovery_hold');")
            run(["docker", "exec", "--interactive", source_pg, "psql", "-X", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "postgres"], input=sql.encode())
            with tempfile.TemporaryDirectory(prefix="r1-snapshot-check-fixture-") as temporary:
                root = Path(temporary)
                with (root / "database.dump").open("wb") as output:
                    subprocess.run(["docker", "exec", "--interactive", source_pg, "pg_dump", "-Fc", "-U", "postgres", "-d", "postgres"], stdout=output, stderr=subprocess.DEVNULL, check=True, timeout=60)
                (root / "roles.sql").write_text("", encoding="utf-8")
                run(["docker", "rm", "--force", source_pg])
                created.remove(source_pg)

                run(["docker", "run", "--detach", "--name", source_redis, "--network", "none", "--memory", "96m", "--memory-swap", "96m", "--cpus", "0.08", "--pids-limit", "64", redis_image, "redis-server", "--appendonly", "no", "--save", "60", "1"])
                created.append(source_redis)
                for _ in range(30):
                    if subprocess.run(["docker", "exec", source_redis, "redis-cli", "PING"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode == 0:
                        break
                    time.sleep(1)
                else:
                    self.fail("disposable source Redis did not become ready")
                run(["docker", "exec", source_redis, "redis-cli", "SET", "restore-check-fixture", "ok"])
                run(["docker", "exec", source_redis, "redis-cli", "SAVE"])
                run(["docker", "cp", source_redis + ":/data/dump.rdb", str(root / "redis.rdb")])
                run(["docker", "rm", "--force", source_redis])
                created.remove(source_redis)

                uploads = gzip_tar({"upload.bin": b"fixture"})
                project = gzip_tar({"deploy/r1/compose.yaml": b"compose", "deploy/r1/state.compose.yaml": b"state"})
                files = {
                    "database.dump": (root / "database.dump").read_bytes(), "roles.sql": b"",
                    "uploads.tar.gz": uploads, "redis.rdb": (root / "redis.rdb").read_bytes(),
                    "project.tar.gz": project, "operator-profile.env": b"PROFILE=fixture\n",
                    "operator-runtime.env": b"RUNTIME=fixture\n", "operator-migration.env": b"MIGRATION=fixture\n",
                    "operator-postgres-bootstrap.pass": b"fixture-only\n",
                }
                manifest = {
                    "format": check.FORMAT, "database": "fusion_restore_check",
                    "postgres_image_id": pg_image, "redis_image_id": redis_image,
                    "files": {name: {"bytes": len(raw), "sha256": hashlib.sha256(raw).hexdigest()} for name, raw in files.items()},
                }
                entries = dict(files)
                entries["manifest.json"] = json.dumps(manifest).encode()
                outer = io.BytesIO()
                with tarfile.open(fileobj=outer, mode="w") as archive:
                    for name, raw in entries.items():
                        info = tarfile.TarInfo(name)
                        info.size = len(raw)
                        archive.addfile(info, io.BytesIO(raw))
                result = subprocess.run(["python3", str(Path(check.__file__))], input=outer.getvalue(), stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=240)
                self.assertEqual(result.returncode, 0, "isolated restore check failed")
                self.assertIn(b"PASS_R1_SNAPSHOT_RESTORE_CHECK", result.stdout)
                self.assertIn(b"SNAPSHOT_EPOCH=05b011fd-a901-4d28-9573-7df5973d1d31", result.stdout)
        finally:
            for name in created:
                subprocess.run(["docker", "rm", "--force", name], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


if __name__ == "__main__":
    unittest.main()
