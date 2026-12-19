"""New receipt publication boundary; transport is a local simulator, never rsync."""
import argparse
import json
from pathlib import Path
import shutil
import tempfile
import unittest
from unittest.mock import patch

import fusion_backup as backup

ROOT = Path(__file__).resolve().parents[2]


class ReceiptPublicationTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory(prefix='p122-')
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.project = 'a' * 32
        self.dest = self.root / 'backups'
        self.dest.mkdir()
        self.artifact = self.dest / 'fusion-full-20261027T000000Z-abcdef123456'
        self.artifact.mkdir()
        for name, value in {'TYPE': backup.FORMAT + '\n' + self.project, 'backup.tar.age': 'synthetic-ciphertext-marker', 'SHA256SUMS': 'synthetic-digest-marker'}.items():
            (self.artifact / name).write_text(value)
        self.receipt = self.root / 'receipt.json'
        backup.write_backup_status(self.receipt, self.project, 100, remote_ack=True)
        self.args = argparse.Namespace(remote='synthetic-only:fixture', keep=0, status_file=self.receipt)
        self.before = self.receipt.read_bytes()

    def test_transfer_failure_preserves_previous_receipt_and_avoids_pruning(self):
        def unavailable(*_args, **_kwargs):
            raise backup.Failure('synthetic transport unavailable')
        with patch.object(backup, 'run', side_effect=unavailable), patch.object(backup, 'prune', wraps=backup.prune) as prune:
            with self.assertRaises(backup.Failure):
                backup.publish_backup(self.artifact, self.dest, self.args, self.project)
            prune.assert_not_called()
        self.assertEqual(self.receipt.read_bytes(), self.before)
        self.assertTrue((self.artifact / 'backup.tar.age').exists())

    def test_ack_is_published_only_after_owned_simulated_copy_and_prune(self):
        remote = self.root / 'synthetic-remote'
        def local_transport(command, **kwargs):
            self.assertEqual(command[0], 'rsync')
            self.assertEqual(kwargs['timeout'], 3600)
            self.assertEqual(self.receipt.read_bytes(), self.before)
            shutil.copytree(self.artifact, remote, dirs_exist_ok=True)
            return b''
        real_prune = backup.prune
        def observed_prune(*args):
            self.assertEqual(self.receipt.read_bytes(), self.before)
            self.assertEqual((remote / 'backup.tar.age').read_bytes(), (self.artifact / 'backup.tar.age').read_bytes())
            real_prune(*args)
        with patch.object(backup, 'run', side_effect=local_transport), patch.object(backup, 'prune', side_effect=observed_prune), patch.object(backup.time, 'time', return_value=200):
            backup.publish_backup(self.artifact, self.dest, self.args, self.project)
        receipt = json.loads(self.receipt.read_bytes())
        self.assertEqual(receipt['completed_at'], 200)
        self.assertTrue(receipt['remote_ack'])
        self.assertEqual(self.receipt.stat().st_mode & 0o777, 0o600)

    def test_prune_or_atomic_replace_failure_cannot_advance_success(self):
        self.args.remote = None
        with patch.object(backup, 'prune', side_effect=OSError('synthetic pruning failure')):
            with self.assertRaises(OSError):
                backup.publish_backup(self.artifact, self.dest, self.args, self.project)
        self.assertEqual(self.receipt.read_bytes(), self.before)
        with patch.object(backup.os, 'replace', side_effect=OSError('synthetic rename failure')):
            with self.assertRaises(OSError):
                backup.publish_backup(self.artifact, self.dest, self.args, self.project)
        self.assertEqual(self.receipt.read_bytes(), self.before)
        self.assertEqual(list(self.root.glob('.fusion-status-*')), [])

    def test_malformed_existing_receipt_is_preserved_with_controlled_failure(self):
        for value in ('[]', 'null', '123', '{bad json'):
            with self.subTest(value=value):
                self.receipt.write_text(value)
                with self.assertRaises(backup.Failure):
                    backup.write_backup_status(self.receipt, self.project, 200, remote_ack=True)
                self.assertEqual(self.receipt.read_text(), value)


if __name__ == '__main__':
    unittest.main()
