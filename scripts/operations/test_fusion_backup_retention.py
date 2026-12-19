from __future__ import annotations

import datetime as dt
import hashlib
import importlib.util
from pathlib import Path
import tempfile
import unittest

SCRIPT = Path(__file__).with_name("fusion_backup_retention.py")
SPEC = importlib.util.spec_from_file_location("fusion_backup_retention", SCRIPT)
retention = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(retention)


class RetentionTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.root = Path(self.temp.name) / "snapshots"
        self.root.mkdir()
        self.baseline = Path(self.temp.name) / "baseline"
        self.now = dt.datetime(2026, 11, 16, 12, tzinfo=dt.timezone.utc)

    def tearDown(self):
        self.temp.cleanup()

    def add(self, stamp: dt.datetime, suffix: str, *, valid=True) -> str:
        name = "fusion-full-" + stamp.strftime("%Y%m%dT%H%M%SZ") + "-" + suffix
        folder = self.root / name
        folder.mkdir()
        data = ("encrypted " + suffix).encode()
        (folder / "backup.tar.age").write_bytes(data)
        (folder / "TYPE").write_bytes(b"fusion-full-backup-v1\n" + b"a" * 32)
        digest = hashlib.sha256(data).hexdigest() if valid else "0" * 64
        (folder / "SHA256SUMS").write_text(digest + "  backup.tar.age\n")
        return name

    def test_keeps_protected_baseline_recent_and_one_per_older_day(self):
        baseline = self.add(self.now - dt.timedelta(days=120), "a" * 12)
        old_same_day = self.add(self.now - dt.timedelta(days=5, hours=12), "b" * 12)
        old_daily_latest = self.add(self.now - dt.timedelta(days=5), "c" * 12)
        expired = self.add(self.now - dt.timedelta(days=40), "d" * 12)
        recent1 = self.add(self.now - dt.timedelta(hours=4), "e" * 12)
        recent2 = self.add(self.now - dt.timedelta(hours=1), "f" * 12)
        self.baseline.write_text(baseline + "\n")
        self.baseline.chmod(0o600)

        kept, removed = retention.rotate(self.root, self.baseline, now=self.now)

        self.assertEqual((kept, removed), (4, 2))
        self.assertTrue((self.root / baseline).exists())
        self.assertTrue((self.root / old_daily_latest).exists())
        self.assertTrue((self.root / recent1).exists())
        self.assertTrue((self.root / recent2).exists())
        self.assertFalse((self.root / old_same_day).exists())
        self.assertFalse((self.root / expired).exists())

    def test_preserves_unknown_and_corrupt_entries_and_fails_closed_on_missing_baseline(self):
        valid = self.add(self.now, "1" * 12)
        corrupt = self.add(self.now - dt.timedelta(days=60), "2" * 12, valid=False)
        foreign = self.add(self.now - dt.timedelta(days=60), "5" * 12)
        (self.root / foreign / "TYPE").write_bytes(b"fusion-full-backup-v1\n" + b"b" * 32)
        unknown = self.root / ("fusion-full-20200101T000000Z-" + "3" * 12)
        self.baseline.write_text(valid + "\n")
        self.baseline.chmod(0o600)
        unknown.mkdir()
        retention.rotate(self.root, self.baseline, now=self.now)
        self.assertTrue((self.root / corrupt).exists())
        self.assertTrue((self.root / foreign).exists())
        self.assertTrue(unknown.exists())

        self.baseline.write_text(valid + "\nfusion-full-20200101T000000Z-" + "4" * 12 + "\n")
        self.baseline.chmod(0o600)
        with self.assertRaises(retention.RetentionError):
            retention.rotate(self.root, self.baseline, now=self.now)
        self.assertTrue((self.root / valid).exists())

    def test_empty_verified_inventory_refuses_to_rotate(self):
        self.baseline.write_text("")
        self.baseline.chmod(0o600)
        with self.assertRaises(retention.RetentionError):
            retention.rotate(self.root, self.baseline, now=self.now)

    def test_byte_budget_drops_oldest_nonbaseline_but_keeps_baseline_and_latest(self):
        baseline = self.add(self.now - dt.timedelta(days=50), "6" * 12)
        old = self.add(self.now - dt.timedelta(days=4), "7" * 12)
        recent = self.add(self.now - dt.timedelta(hours=3), "8" * 12)
        latest = self.add(self.now, "9" * 12)
        self.baseline.write_text(baseline + "\n")
        self.baseline.chmod(0o600)
        newest_pair_bytes = sum((self.root / name / "backup.tar.age").stat().st_size for name in (baseline, latest))

        kept, removed = retention.rotate(self.root, self.baseline, now=self.now, max_bytes=newest_pair_bytes)

        self.assertEqual((kept, removed), (2, 2))
        self.assertTrue((self.root / baseline).exists())
        self.assertTrue((self.root / latest).exists())
        self.assertFalse((self.root / old).exists())
        self.assertFalse((self.root / recent).exists())


if __name__ == "__main__":
    unittest.main()
