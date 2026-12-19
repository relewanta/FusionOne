import argparse
import hashlib
import io
import os
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest import mock

import fusion_backup as backup


class BackupSafetyTest(unittest.TestCase):
    def test_upload_backup_uses_pinned_networkless_read_only_volume_helper(self):
        compose = backup.Compose.__new__(backup.Compose)
        compose.project = Path("/tmp/fusion-backup-test")
        compose.env = {"PATH": "/usr/bin"}
        compose.container = mock.Mock(return_value="container-id")
        with mock.patch.object(backup, "run", side_effect=[backup.BACKUP_VOLUME_HELPER_IMAGE_ID.encode(), b""]) as run:
            compose.read_only_volume_helper("bot", ["tar", "-C", "/app/data/uploads", "-czf", "-", "."], stdout=object())
        self.assertEqual(run.call_count, 2)
        args = run.call_args_list[1].args[0]
        self.assertIn("--network", args)
        self.assertEqual(args[args.index("--network") + 1], "none")
        self.assertIn("--read-only", args)
        self.assertIn("--cap-drop=ALL", args)
        self.assertEqual(args[args.index("--user") + 1], "10001:10001")
        self.assertIn("container-id:ro", args)
        self.assertEqual(args[args.index("--entrypoint") + 1], "tar")
        self.assertEqual(args[args.index("--entrypoint") + 2], backup.BACKUP_VOLUME_HELPER_IMAGE)
        self.assertEqual(run.call_args_list[1].kwargs["env"], compose.env)

    def test_resume_recreates_required_upload_initializer_before_services(self):
        compose = backup.Compose.__new__(backup.Compose)
        calls = []
        compose.call = lambda *args: calls.append(args)
        compose.container = lambda service: service + "-container"
        state = b'{"Running":true,"Health":{"Status":"healthy"}}'
        with mock.patch.object(backup, "run", return_value=state):
            compose.resume(["bot", "frontend"])
        self.assertEqual(calls, [("up", "--no-deps", "uploads-init"), ("start", "bot", "frontend")])

    def test_upload_backup_helper_rejects_non_readonly_operation(self):
        compose = backup.Compose.__new__(backup.Compose)
        compose.container = mock.Mock()
        with self.assertRaises(backup.Failure):
            compose.read_only_volume_helper("db", ["sh", "-c", "anything"])
        compose.container.assert_not_called()

    def test_upload_backup_helper_rejects_unpinned_local_image(self):
        compose = backup.Compose.__new__(backup.Compose)
        compose.project = Path("/tmp/fusion-backup-test")
        compose.env = {}
        compose.container = mock.Mock()
        with mock.patch.object(backup, "run", return_value=b"sha256:unexpected"):
            with self.assertRaises(backup.Failure):
                compose.read_only_volume_helper("bot", ["tar", "-czf", "-", "."])
        compose.container.assert_not_called()

    def test_canonical_restore_fences_epoch_before_any_start(self):
        compose = mock.Mock()
        prior = b"11111111-1111-4111-8111-111111111111"
        with mock.patch.object(backup, "pg", side_effect=[b"t", prior, b"t"]) as pg:
            self.assertTrue(backup.prepare_restored_policy(compose))
        self.assertEqual(compose.helper.call_count, 2)
        self.assertEqual(compose.helper.call_args.args, ("bot", ["/app/remnawave-fusion", "backup-storage", "prepare-restore"]))
        self.assertIn(prior.decode(), pg.call_args.args[2][-1])
        compose.call.assert_not_called()

    def test_restore_policy_rejects_bad_epoch_missing_capability_and_unchanged_state(self):
        for outputs, fail_helper in [([b"unknown"], False), ([b"t", b"not-uuid"], False), ([b"t", b"11111111-1111-4111-8111-111111111111"], True), ([b"t", b"11111111-1111-4111-8111-111111111111", b"f"], False)]:
            with self.subTest(outputs=outputs, fail_helper=fail_helper):
                compose = mock.Mock()
                if fail_helper:
                    compose.helper.side_effect = backup.Failure("fixture missing capability")
                with mock.patch.object(backup, "pg", side_effect=outputs):
                    with self.assertRaises(backup.Failure):
                        backup.prepare_restored_policy(compose)
                compose.call.assert_not_called()

    def test_legacy_restore_policy_preserves_legacy_path(self):
        compose = mock.Mock()
        with mock.patch.object(backup, "pg", return_value=b"f"):
            self.assertFalse(backup.prepare_restored_policy(compose))
        compose.helper.assert_not_called()

    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)

    def test_source_includes_runtime_config_code_and_override_but_excludes_keys_and_outputs(self):
        project = self.root / "project"
        project.mkdir()
        for name, data in {
            ".env": b"JWT_USER_SECRET=test-runtime-secret\n",
            ".env.example": b"example",
            "docker-compose.override.yml": b"services: {}",
            "main.go": b"package main",
            "ru.json": b"{}",
            "scripts/operations/fusion_backup.py": Path(backup.__file__).read_bytes(),
            "identity.txt": b"# generated recovery key\nAGE-SECRET-KEY-TESTKEY123\n",
            ".fusion-restore-env-partial": b"JWT_USER_SECRET=private-partial\n",
            "data/uploads/private.jpg": b"do-not-archive-twice",
            "frontend/node_modules/dependency.js": b"dependency",
            "frontend/dist/index.html": b"compiled",
            ".quality-artifacts/logs/acceptance.jsonl": b"preserved-outside-the-archive",
            ".fusion-test-space/cache/nested-artifact": b"test-only-build-data",
            "old.zip": b"old-source",
        }.items():
            file = project / name
            file.parent.mkdir(parents=True, exist_ok=True)
            file.write_bytes(data)
        (project / "link").symlink_to(project / ".env")
        archive = self.root / "source.tar.gz"
        backup.source_archive(project, archive)
        names = backup.validate_tar(archive)
        self.assertEqual(names, {".env", ".env.example", "docker-compose.override.yml", "main.go", "ru.json", "scripts/operations/fusion_backup.py"})
        # Host-local caches and test evidence stay on the host but are not duplicated
        # inside the encrypted source snapshot and its temporary staging area.
        self.assertTrue((project / ".quality-artifacts/logs/acceptance.jsonl").is_file())
        restored = self.root / "restored"
        backup.extract_regular(archive, restored, source_code=True)
        self.assertEqual((restored / ".env").stat().st_mode & 0o777, 0o600)
        self.assertEqual((restored / "ru.json").stat().st_mode & 0o777, 0o644)
        self.assertTrue((restored / "scripts/operations/fusion_backup.py").is_file())

    def test_r1_source_snapshot_excludes_root_legacy_env_and_local_quality_tree(self):
        project = self.root / "r1-project"
        project.mkdir()
        (project / ".env").write_text("LEGACY_SECRET=must-not-enter-r1-snapshot\n")
        (project / "main.go").write_text("package main\n")
        evidence = project / ".quality-artifacts/logs/result.txt"
        evidence.parent.mkdir(parents=True)
        evidence.write_text("keep-local-evidence")
        archive = self.root / "r1-source.tar.gz"
        backup.source_archive(project, archive, include_project_env=False)
        self.assertEqual(backup.validate_tar(archive), {"main.go"})
        self.assertTrue(evidence.is_file())

    def test_archive_paths_links_special_files_and_duplicate_members_are_rejected(self):
        for name, kind in [("../escape", tarfile.REGTYPE), ("/escape", tarfile.REGTYPE), ("safe", tarfile.SYMTYPE), ("safe", tarfile.LNKTYPE), ("safe", tarfile.CHRTYPE), ("a\\b", tarfile.REGTYPE)]:
            archive = self.root / "unsafe.tar"
            with tarfile.open(archive, "w") as writer:
                header = tarfile.TarInfo(name)
                header.type = kind
                writer.addfile(header)
            with self.assertRaises(backup.Failure):
                backup.validate_tar(archive)
        with tarfile.open(archive, "w") as writer:
            writer.addfile(tarfile.TarInfo("repeat"))
            writer.addfile(tarfile.TarInfo("repeat"))
        with self.assertRaises(backup.Failure):
            backup.validate_tar(archive)
        self.assertFalse((self.root / "escape").exists())

    def test_pruning_keeps_latest_and_does_not_touch_unrelated_partial_or_symlink(self):
        for stamp in ["20260101T000000Z", "20260102T000000Z", "20260103T000000Z"]:
            folder = self.root / ("fusion-full-" + stamp + "-abcdef123456")
            folder.mkdir()
            (folder / "TYPE").write_text(backup.FORMAT)
            (folder / "backup.tar.age").write_bytes(b"ciphertext")
            (folder / "SHA256SUMS").write_text("checksum")
        unrelated = self.root / "important"
        unrelated.mkdir()
        partial = self.root / "fusion-full-20260104T000000Z-abcdef123456"
        partial.mkdir()
        (partial / "TYPE").write_text(backup.FORMAT)
        link = self.root / "fusion-full-20260105T000000Z-abcdef123456"
        link.symlink_to(unrelated, target_is_directory=True)
        backup.prune(self.root, 1)
        self.assertTrue(unrelated.exists())
        self.assertTrue(partial.exists())
        self.assertTrue(link.is_symlink())
        self.assertFalse((self.root / "fusion-full-20260101T000000Z-abcdef123456").exists())
        self.assertTrue((self.root / "fusion-full-20260103T000000Z-abcdef123456").exists())

    def test_single_backup_lock_and_existing_restore_directory(self):
        with backup.locked(self.root / "lock"):
            with self.assertRaises(backup.Failure):
                with backup.locked(self.root / "lock"):
                    self.fail("second lock acquired")
        with self.assertRaises(backup.Failure):
            backup.restore(argparse.Namespace(target=str(self.root)))

    def test_empty_archive_reports_missing_variable(self):
        with self.assertRaisesRegex(backup.Failure, "BACKUP_FILE"):
            with backup.unpack("", str(self.root / "missing.key")):
                self.fail("empty archive accepted")

    def test_retention_does_not_remove_another_fusion_projects_backups(self):
        for stamp,project in [("20260101T000000Z","own"),("20260102T000000Z","foreign"),("20260103T000000Z","own")]:
            folder=self.root/("fusion-full-"+stamp+"-abcdef123456")
            folder.mkdir()
            (folder/"TYPE").write_text(backup.FORMAT+"\n"+project)
            (folder/"backup.tar.age").write_bytes(b"encrypted")
            (folder/"SHA256SUMS").write_text("checksum")
        backup.prune(self.root,1,"own")
        self.assertFalse((self.root/"fusion-full-20260101T000000Z-abcdef123456").exists())
        self.assertTrue((self.root/"fusion-full-20260102T000000Z-abcdef123456").exists())
        self.assertTrue((self.root/"fusion-full-20260103T000000Z-abcdef123456").exists())


class ExistingCloneRestoreTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.target = self.root / "clone"
        self.saved = self.root / "saved"
        self.payload = self.root / "payload"
        self.payload.mkdir()
        self.env = "DB_PASSWORD=private-test-password\nJWT_ADMIN_SECRET=saved-admin\nJWT_USER_SECRET=saved-user\n"
        for project in (self.target, self.saved):
            (project / "internal/db/migrations").mkdir(parents=True)
            (project / "internal/db/migrations/001.sql").write_text("CREATE TABLE example(id int);")
            (project / "docker-compose.yml").write_text("services: {}")
            (project / "main.go").write_text("saved source" if project == self.saved else "new clone source")
        (self.saved / ".env").write_text("COMPOSE_PROJECT_NAME=original\n" + self.env)
        (self.saved / ".fusion-backup-project-id").write_text("a" * 32)
        (self.target / ".git").mkdir()
        (self.target / ".git/config").write_text("repository must survive")
        backup.source_archive(self.saved, self.payload / "project.tar.gz")
        self.manifest = {"compose_files": ["docker-compose.yml"]}
        self.args = argparse.Namespace(env_file=None)

        class FakeCompose:
            def __init__(inner, project, files=None, *, env_file=None):
                inner.project = Path(project)
                inner.files = files or ["docker-compose.yml"]
                # Assert service env_file can be read even when the original clone has none.
                if not (inner.project / ".env").is_file():
                    raise AssertionError("Compose service .env is missing")
                text = Path(env_file or inner.project / ".env").read_text()
                env = dict(line.split("=", 1) for line in text.splitlines() if "=" in line)
                inner.config = {"services": {"bot": {"environment": env}, "db": {}}}
                inner.database = env.get("TEST_DATABASE", "remnawave")
                inner.volumes = {"db": env.get("COMPOSE_PROJECT_NAME", inner.project.name) + "_pgdata"}

            def call(inner, *args):
                return b""

        compose = mock.patch.object(backup, "Compose", FakeCompose)
        compose.start()
        self.addCleanup(compose.stop)
        self.run = mock.patch.object(backup, "run", return_value=b"").start()
        self.addCleanup(mock.patch.stopall)

    def prepare(self):
        return backup.prepare_existing_restore(self.target, self.payload, self.manifest, self.args)

    def assert_source_unchanged(self):
        self.assertEqual((self.target / "main.go").read_text(), "new clone source")
        self.assertEqual((self.target / ".git/config").read_text(), "repository must survive")

    def test_fresh_clone_recovers_env_and_preserves_code_and_git(self):
        result = self.prepare()
        self.assert_source_unchanged()
        self.assertEqual(result.files, ["docker-compose.yml"])
        env = (self.target / ".env").read_text()
        self.assertIn("JWT_ADMIN_SECRET=saved-admin", env)
        self.assertIn("COMPOSE_PROJECT_NAME=fusion-restored-", env)
        self.assertNotIn("COMPOSE_PROJECT_NAME=original", env)
        self.assertEqual((self.target / ".env").stat().st_mode & 0o777, 0o600)
        self.assertEqual((self.target / ".fusion-backup-project-id").read_text(), "a" * 32)
        self.assertEqual(list(self.target.glob('.env.before-restore-*')), [])

    def test_existing_config_is_preserved_with_private_copy(self):
        original = self.env + "CUSTOM_LOCAL_SETTING=keep-me\nCOMPOSE_PROJECT_NAME=clone-first\n"
        (self.target / ".env").write_text(original)
        self.prepare()
        self.assert_source_unchanged()
        self.assertIn("CUSTOM_LOCAL_SETTING=keep-me", (self.target / ".env").read_text())
        previous = list(self.target.glob('.env.before-restore-*'))
        self.assertEqual(len(previous), 1)
        self.assertEqual(previous[0].read_text(), original)
        self.assertEqual(previous[0].stat().st_mode & 0o777, 0o600)

    def test_mismatching_secret_refuses_without_changing_config(self):
        original = self.env.replace("saved-admin", "different-admin")
        (self.target / ".env").write_text(original)
        with self.assertRaisesRegex(backup.Failure, "JWT_ADMIN_SECRET"):
            self.prepare()
        self.assertEqual((self.target / ".env").read_text(), original)
        self.assertEqual(list(self.target.glob('.env.before-restore-*')), [])
        self.assert_source_unchanged()

    def test_existing_containers_and_volumes_are_not_replaced(self):
        for kind in ("container", "volume"):
            with self.subTest(kind=kind):
                def occupied(args, **kwargs):
                    if kind == "container" and "--filter" in args:
                        return b"container-id"
                    if kind == "volume" and args[:3] == ["docker", "volume", "ls"]:
                        return b"clone_pgdata\n"
                    return b""
                self.run.side_effect = occupied
                with self.assertRaises(backup.Failure):
                    self.prepare()
                self.assertFalse((self.target / ".env").exists())
                self.assert_source_unchanged()
                if (self.root / "saved-project").exists():
                    import shutil
                    shutil.rmtree(self.root / "saved-project")
                (self.root / "existing-runtime.env").unlink(missing_ok=True)

    def test_missing_or_changed_applied_migration_is_rejected(self):
        (self.target / "internal/db/migrations/001.sql").write_text("changed SQL")
        with self.assertRaisesRegex(backup.Failure, "миграция"):
            self.prepare()
        self.assertFalse((self.target / ".env").exists())
        self.assert_source_unchanged()

    def test_existing_env_and_external_override_are_not_silently_combined(self):
        (self.target / ".env").write_text(self.env)
        self.args.env_file = str(self.root / "different.env")
        with self.assertRaisesRegex(backup.Failure, "--env-file"):
            self.prepare()
        self.assertEqual((self.target / ".env").read_text(), self.env)

    def test_symlinked_config_is_rejected(self):
        (self.target / ".env").symlink_to(self.saved / ".env")
        with self.assertRaisesRegex(backup.Failure, "симлинками"):
            self.prepare()
        self.assert_source_unchanged()

    def test_mismatched_database_name_removes_only_provisional_env(self):
        self.args.env_file = str(self.root / "external.env")
        Path(self.args.env_file).write_text(self.env + "TEST_DATABASE=different_database\n")
        with self.assertRaisesRegex(backup.Failure, "Имя БД"):
            self.prepare()
        self.assertFalse((self.target / ".env").exists())
        self.assertTrue(Path(self.args.env_file).is_file())

    def test_local_env_edit_during_preflight_is_preserved(self):
        (self.target / ".env").write_text(self.env)
        reads = 0
        edited = self.env + "CONCURRENT_LOCAL_EDIT=preserve\n"
        def change_env(args, **kwargs):
            nonlocal reads
            if args[:3] == ["docker", "volume", "ls"]:
                reads += 1
                if reads == 2:
                    (self.target / ".env").write_text(edited)
            return b""
        self.run.side_effect = change_env
        with self.assertRaisesRegex(backup.Failure, "изменился"):
            self.prepare()
        self.assertEqual((self.target / ".env").read_text(), edited)
        self.assertEqual(list(self.target.glob('.env.before-restore-*')), [])

    def test_existing_extras_file_is_not_overwritten(self):
        (self.target / "restored-extras").write_bytes(b'user content')
        with self.assertRaisesRegex(backup.Failure, "restored-extras"):
            self.prepare()
        self.assertEqual((self.target / "restored-extras").read_bytes(), b'user content')
        self.assertFalse((self.target / ".env").exists())

    def test_external_env_for_fresh_clone_is_imported_without_modifying_source(self):
        self.args.env_file = str(self.root / "external.env")
        text = self.env + "CUSTOM_INFRA=external-settings\n"
        Path(self.args.env_file).write_text(text)
        self.prepare()
        self.assertIn("CUSTOM_INFRA=external-settings", (self.target / ".env").read_text())
        self.assertEqual(Path(self.args.env_file).read_text(), text)
        self.assert_source_unchanged()


if __name__ == "__main__":
    unittest.main()
