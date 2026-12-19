from __future__ import annotations

import datetime as dt
import hashlib
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest import mock

import fusion_online_backup_push as push
import fusion_online_backup_retention as retention


PROJECT = "a" * 32
HOST = "backup@example.test"


def bundle(root: Path, stamp: dt.datetime, payload: bytes, *, project: str = PROJECT, complete: bool = True):
    name = "fusion-online-" + stamp.strftime("%Y%m%dT%H%M%S%fZ") + "-" + hashlib.sha256(payload).hexdigest()[:12]
    folder = root / name
    folder.mkdir(mode=0o700)
    (folder / "TYPE").write_text(retention.FORMAT + "\n" + project)
    artifact = folder / "backup.tar.age"
    artifact.write_bytes(payload)
    digest = hashlib.sha256(payload).hexdigest()
    (folder / "SHA256SUMS").write_text(f"{digest}  backup.tar.age\n")
    if not complete:
        (folder / "extra").write_text("not-managed")
    for path in folder.iterdir():
        path.chmod(0o600)
    return folder


class OnlineRetentionTest(unittest.TestCase):
    def test_retention_keeps_recent_daily_history_and_latest(self):
        now = dt.datetime(2026, 11, 25, 12, tzinfo=dt.timezone.utc)
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            root.chmod(0o700)
            old = bundle(root, now - dt.timedelta(days=40), b"old")
            day_one = bundle(root, now - dt.timedelta(days=20, hours=2), b"day-one")
            day_one_older = bundle(root, now - dt.timedelta(days=20, hours=4), b"day-one-older")
            recent = bundle(root, now - dt.timedelta(hours=1), b"recent")
            latest = bundle(root, now, b"latest")
            other_project = bundle(root, now - dt.timedelta(days=50), b"other", project="b" * 32)

            kept, deleted = retention.rotate(root, PROJECT, now=now)

            self.assertEqual((kept, deleted), (3, 2))
            self.assertFalse(old.exists())
            self.assertFalse(day_one_older.exists())
            self.assertTrue(day_one.exists())
            self.assertTrue(recent.exists())
            self.assertTrue(latest.exists())
            self.assertTrue(other_project.exists())

    def test_no_verified_bundle_means_no_deletion(self):
        now = dt.datetime(2026, 11, 25, 12, tzinfo=dt.timezone.utc)
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            root.chmod(0o700)
            incomplete = bundle(root, now - dt.timedelta(days=45), b"partial", complete=False)
            with self.assertRaises(retention.RetentionError):
                retention.rotate(root, PROJECT, now=now)
            self.assertTrue(incomplete.exists())


class OnlinePushTest(unittest.TestCase):
    def _artifact(self, root: Path):
        now = dt.datetime(2026, 11, 25, 12, 34, 56, 123456, tzinfo=dt.timezone.utc)
        folder = bundle(root, now, b"ciphertext-only")
        for item in folder.iterdir():
            item.chmod(0o600)
        root.chmod(0o700)
        return folder, hashlib.sha256(b"ciphertext-only").hexdigest()

    def test_publish_returns_receipt_only_after_remote_ack(self):
        with tempfile.TemporaryDirectory() as temporary:
            folder, digest = self._artifact(Path(temporary))
            calls = []

            def fake_ssh(host, command, *, check=True):
                self.assertEqual(host, HOST)
                calls.append(command)
                if command.startswith("df "):
                    return mock.Mock(stdout=str(8 * 1024**3))
                return mock.Mock(stdout="")

            def fake_run(args, *, timeout=45, check=True):
                calls.append(args)
                return mock.Mock(returncode=0, stdout="")

            with mock.patch.object(push, "ssh", side_effect=fake_ssh), mock.patch.object(push, "run", side_effect=fake_run):
                receipt = push.publish(folder, digest, host=HOST, now=lambda: 1_800_000_000)

            self.assertEqual(receipt, {"sha256": digest, "acknowledged_at": 1_800_000_000})
            self.assertTrue(any("sha256sum" in command for command in calls if isinstance(command, str)))
            self.assertTrue(any("python3" in command for command in calls if isinstance(command, str)))

    def test_low_remote_reserve_cannot_return_success_or_start_transfer(self):
        with tempfile.TemporaryDirectory() as temporary:
            folder, digest = self._artifact(Path(temporary))
            calls = []

            def fake_ssh(host, command, *, check=True):
                self.assertEqual(host, HOST)
                calls.append(command)
                return mock.Mock(stdout="1")

            with mock.patch.object(push, "ssh", side_effect=fake_ssh), mock.patch.object(push, "run") as transfer:
                with self.assertRaises(push.PushError):
                    push.publish(folder, digest, host=HOST)
                transfer.assert_not_called()
            self.assertEqual(len(calls), 1)

    def test_incomplete_or_wrong_digest_bundle_is_rejected(self):
        with tempfile.TemporaryDirectory() as temporary:
            folder, digest = self._artifact(Path(temporary))
            with mock.patch.object(push, "ssh") as remote:
                with self.assertRaises(push.PushError):
                    push.publish(folder, "0" * 64, host=HOST)
                remote.assert_not_called()


if __name__ == "__main__":
    unittest.main()
