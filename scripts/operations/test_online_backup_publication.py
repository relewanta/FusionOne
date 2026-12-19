import io
import json
import math
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile
import unittest
from unittest import mock

import fusion_backup as backup
import online_backup_publication as online
import operational_probe as probe

ROOT = Path(__file__).resolve().parents[2]


class OnlinePublicationTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory(prefix='p157-')
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.payload = self.root / 'capture'
        self.payload.mkdir(mode=0o700)
        self.dest = self.root / 'backups'
        self.status = self.root / 'status.json'
        self.project = 'a' * 32
        self.identity = self.root / 'identity'
        result = subprocess.run(['age-keygen', '-o', str(self.identity)], stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=True)
        self.recipient = subprocess.check_output(['age-keygen', '-y', str(self.identity)], text=True).strip()
        self.manifest = dict(format=online.FORMAT, snapshot_at=100, files={})
        for name, data in {'database.dump': b'local synthetic dump contract', 'media.tar': b'local synthetic media contract', 'project.tar.gz': b'secret configuration only inside encryption'}.items():
            file = self.payload / name
            file.write_bytes(data)
            self.manifest['files'][name] = dict(sha256=backup.digest(file), bytes=len(data))
        self.save_manifest()
        self.now = 200.0

    def save_manifest(self):
        (self.payload / 'manifest.json').write_text(json.dumps(self.manifest))

    def options(self, **changes):
        return dict(project_id=self.project, recipient=self.recipient, snapshot_at=100, captured_at=110, keep=2, transfer=self.transfer, status_file=self.status, clock=lambda: self.now) | changes

    def transfer(self, folder, digest):
        target = self.root / ('simulated-remote-' + folder.name)
        shutil.copytree(folder, target)
        self.assertEqual(backup.digest(target / 'backup.tar.age'), digest)
        return dict(sha256=digest, acknowledged_at=self.now)

    def publish(self, **changes):
        return online.encrypt_publish(self.payload, self.dest, **self.options(**changes))

    def test_real_age_ciphertext_local_transfer_simulation_decrypt_and_snapshot_age(self):
        final, record = self.publish()
        self.assertEqual({p.name for p in final.iterdir()}, {'TYPE', 'backup.tar.age', 'SHA256SUMS'})
        self.assertEqual(self.status.stat().st_mode & 0o777, 0o600)
        self.assertNotIn(b'secret configuration', (final / 'backup.tar.age').read_bytes())
        raw = subprocess.check_output(['age', '-d', '-i', str(self.identity), str(final / 'backup.tar.age')])
        with tarfile.open(fileobj=io.BytesIO(raw), mode='r:') as archive:
            self.assertEqual(set(archive.getnames()), {'database.dump', 'media.tar', 'project.tar.gz', 'manifest.json'})
            self.assertEqual(archive.extractfile('project.tar.gz').read(), (self.payload / 'project.tar.gz').read_bytes())
        self.assertEqual(online.validate_status(record, self.project, 210), {'snapshot_age_seconds': 110, 'snapshot_to_offhost_seconds': 100, 'transfer_seconds': 0})
        metrics = probe.sample(backup_status=self.status, project_id=self.project, backup_max_age=110, now=210)
        self.assertIn('fusion_backup_age_seconds 110\n', metrics)
        self.assertIn('fusion_backup_snapshot_to_offhost_seconds 100.0\n', metrics)
        self.assertGreater(probe.backup_age(self.status, self.project, 210.001), 110)
        self.assertFalse(list(self.dest.glob('.fusion-online-stage-*')))
        for value in (self.project, str(self.identity), str(final), 'artifact_sha256'):
            self.assertNotIn(value, metrics)

    def test_transfer_failure_wrong_ack_and_prune_failure_do_not_refresh_or_prune(self):
        self.publish()
        old = self.status.read_bytes()
        self.now = 210
        for adapter in (lambda *_: (_ for _ in ()).throw(backup.Failure('transfer unavailable')), lambda *_: {'sha256': 'f' * 64, 'acknowledged_at': self.now}, lambda *_: None):
            with mock.patch.object(online, 'prune') as prune:
                with self.assertRaises(backup.Failure):
                    self.publish(transfer=adapter)
                prune.assert_not_called()
            self.assertEqual(self.status.read_bytes(), old)
        with mock.patch.object(online, 'prune', side_effect=backup.Failure('retention unavailable')):
            with self.assertRaises(backup.Failure):
                self.publish()
        self.assertEqual(self.status.read_bytes(), old)

    def test_key_failure_bad_capture_and_missing_binding_publish_nothing(self):
        for changes in ({'recipient': 'invalid-age-key'}, {'transfer': None}, {'keep': -1}, {'keep': True}):
            with self.assertRaises(backup.Failure):
                self.publish(**changes)
            self.assertFalse(self.status.exists())
            self.assertFalse(list(self.dest.glob('fusion-online-*')) if self.dest.exists() else [])
        (self.payload / 'media.tar').write_bytes(b'changed')
        with self.assertRaises(backup.Failure):
            self.publish()
        self.assertFalse(self.status.exists())

    def test_exact_clock_boundaries_nonfinite_inverted_and_delayed_copy_stays_old(self):
        final, good = self.publish()
        for key in ('snapshot_at', 'captured_at', 'transfer_started_at', 'completed_at'):
            for value in (0, -1, True, math.inf, math.nan, '100'):
                with self.assertRaises(backup.Failure):
                    online.validate_status(good | {key: value}, self.project, 200)
        for change in ({'snapshot_at': 111}, {'captured_at': 201}, {'transfer_started_at': 201}, {'completed_at': 201}, {'remote_ack': False}):
            with self.assertRaises(backup.Failure):
                online.validate_status(good | change, self.project, 200)
        self.now = 10000
        _, delayed = self.publish()
        self.assertEqual(online.validate_status(delayed, self.project, self.now)['snapshot_age_seconds'], 9900)
        self.assertEqual(probe.backup_age(self.status, self.project, self.now), 9900)

    def test_retention_preserves_foreign_partial_corrupt_and_symlinks(self):
        first, _ = self.publish()
        self.now += 0.000001
        second, _ = self.publish()
        self.now += 0.000001
        third, _ = self.publish()
        self.assertFalse(first.exists())
        self.assertTrue(second.exists() and third.exists())
        foreign = self.dest / 'fusion-online-20000101T000000000000Z-abcdef123456'
        shutil.copytree(third, foreign)
        (foreign / 'TYPE').write_text(online.FORMAT + '\n' + 'b' * 32)
        partial = self.dest / 'fusion-online-20000101T000000000000Z-bbcdef123456'
        partial.mkdir()
        link = self.dest / 'fusion-online-20000101T000000000000Z-cbcdef123456'
        link.symlink_to(second, target_is_directory=True)
        corrupt = self.dest / 'fusion-online-20000101T000000000000Z-dbcdef123456'
        shutil.copytree(third, corrupt)
        (corrupt / 'SHA256SUMS').write_text('wrong')
        online.prune(self.dest, 1, self.project)
        self.assertTrue(third.exists())
        self.assertTrue(all(p.exists() for p in (foreign, partial, corrupt)))
        self.assertTrue(link.is_symlink(), "a dangling unrelated symlink is preserved")

    def test_foreign_unsafe_and_backwards_receipt_deny_before_retention(self):
        self.publish()
        original = self.status.read_bytes()
        self.now = 210
        self.manifest['snapshot_at'] = 99
        self.save_manifest()
        with mock.patch.object(online, 'prune') as prune:
            with self.assertRaises(backup.Failure):
                self.publish(snapshot_at=99)
            prune.assert_not_called()
        self.assertEqual(self.status.read_bytes(), original)
        self.manifest['snapshot_at'] = 100
        self.save_manifest()
        self.status.chmod(0o644)
        self.assertEqual(probe.sample(backup_status=self.status, project_id=self.project, backup_max_age=10, now=210), '')
        with self.assertRaises(backup.Failure):
            self.publish()
        self.status.chmod(0o600)
        self.status.unlink()
        target = self.root / 'other'
        target.write_bytes(original)
        target.chmod(0o600)
        self.status.symlink_to(target)
        with self.assertRaises(backup.Failure):
            self.publish()
        self.assertEqual(target.read_bytes(), original)


if __name__ == '__main__':
    unittest.main()
