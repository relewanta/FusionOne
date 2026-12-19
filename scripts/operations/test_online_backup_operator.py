import copy
import hashlib
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile
import time
import unittest
from unittest import mock

import fusion_backup as backup
import online_backup_operator as operator
import remnawave_backup_inventory as inventory
from test_online_backup_capture import FixtureAdapter

ROOT = Path(__file__).resolve().parents[2]


class OnlineOperatorTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix='p161-')
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.project = self.root / 'project'
        self.project.mkdir(mode=0o700)
        (self.project / '.env').write_text('FIXTURE=private\n')
        (self.project / 'main.go').write_text('package main\n')
        self.identity = self.root / 'identity'
        subprocess.run(['age-keygen', '-o', self.identity], stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=True)
        recipient = subprocess.check_output(['age-keygen', '-y', self.identity], text=True).strip()
        self.dsn = self.root / 'backup-dsn'
        self.dsn.write_text('postgres://fixture-reader:private-fixture@db/fixture')
        self.dsn.chmod(0o600)
        self.inventory = self.root / 'panel-inventory'
        self.value = dict(format=inventory.FORMAT, instance_id='independent-panel-fixture', snapshot_at_utc='2026-01-01T00:00:00Z', artifacts=[], nodes=[dict(id='node-fixture', software_version='explicit-test-version', configuration_artifact='node')])
        for name, kind in [('db', 'database'), ('config', 'configuration'), ('secrets', 'required-secrets'), ('node', 'node-configuration')]:
            source = self.root / (name + '.plain')
            source.write_bytes(('synthetic independent ' + kind).encode())
            encrypted = self.root / (name + '.age')
            subprocess.run(['age', '-r', recipient, '-o', encrypted, source], stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=True)
            self.value['artifacts'].append(dict(id=name, kind=kind, encrypted_reference=encrypted.name, sha256=backup.digest(encrypted), encryption='age-v1 fixture'))
        self.inventory.write_text(json.dumps(self.value))
        self.inventory.chmod(0o600)
        self.hook = self.root / 'transfer-hook'
        code = '#!/usr/bin/python3\nimport json,sys,time,shutil,pathlib\nsource=pathlib.Path(sys.argv[1]);target=source.parent.parent/"simulated-remote"/source.name;target.parent.mkdir(exist_ok=True);shutil.copytree(source,target);print(json.dumps({"sha256":sys.argv[2],"acknowledged_at":time.time()}))\n'
        self.hook.write_text(code)
        self.hook.chmod(0o700)
        self.args = operator.parser().parse_args(['--project-dir', str(self.project), '--candidate', str(self.root/'candidate.json'), '--backup-dsn-file', str(self.dsn), '--dest', str(self.root/'backups'), '--project-id', 'a'*32, '--recipient', recipient, '--timeout', '5', '--max-bytes', str(1024**2), '--min-free-bytes', str(1024**2), '--keep', '2', '--transfer-hook', str(self.hook), '--transfer-timeout', '5', '--status-file', str(self.root/'status'), '--remnawave-inventory', str(self.inventory)])

    def factory(self, *args, **kwargs):
        return FixtureAdapter(self.root, self.project)

    def test_operator_real_age_private_hook_and_independent_inventory_bound_in_ciphertext(self):
        final, receipt = operator.execute(self.args, adapter_factory=self.factory)
        plain = subprocess.check_output(['age', '-d', '-i', self.identity, final/'backup.tar.age'])
        with tarfile.open(fileobj=io.BytesIO(plain), mode='r:') as archive:
            manifest = json.load(archive.extractfile('manifest.json'))
        self.assertEqual(manifest['binding']['independent_remnawave_inventory'], self.value)
        self.assertEqual(manifest['binding']['independent_remnawave_proof'], 'UNVERIFIED')
        self.assertFalse(manifest['separate_remnawave_backup'])
        self.assertTrue(receipt['remote_ack'])
        self.assertNotIn('private-fixture', json.dumps(receipt))
        self.assertTrue((self.root/'simulated-remote'/final.name/'backup.tar.age').is_file())
        result = inventory.check_local_artifacts(self.root, self.value)
        self.assertEqual(result['external_proof'], 'UNVERIFIED')

    def test_inventory_scope_missing_secret_node_future_checksum_and_path_failures(self):
        inventory.validate(self.value, fusion_instance='a'*32, now=time.time())
        variants = []
        wrong = copy.deepcopy(self.value);wrong['instance_id'] = 'a'*32;variants.append(wrong)
        wrong = copy.deepcopy(self.value);wrong['artifacts'] = wrong['artifacts'][:2];variants.append(wrong)
        wrong = copy.deepcopy(self.value);wrong['nodes'] = [];variants.append(wrong)
        wrong = copy.deepcopy(self.value);wrong['nodes'][0]['configuration_artifact'] = 'db';variants.append(wrong)
        wrong = copy.deepcopy(self.value);wrong['snapshot_at_utc'] = '2999-01-01T00:00:00Z';variants.append(wrong)
        wrong = copy.deepcopy(self.value);wrong['artifacts'][0]['sha256'] = '';variants.append(wrong)
        for value in variants:
            with self.assertRaises(backup.Failure):
                inventory.validate(value, fusion_instance='a'*32, now=time.time())
        for path in ('../outside', '/outside', 'missing.age'):
            wrong = copy.deepcopy(self.value);wrong['artifacts'][0]['encrypted_reference'] = path
            with self.assertRaises(backup.Failure):
                inventory.check_local_artifacts(self.root, wrong)
        wrong = copy.deepcopy(self.value);wrong['artifacts'][0]['sha256'] = 'f'*64
        with self.assertRaises(backup.Failure):
            inventory.check_local_artifacts(self.root, wrong)
        blank = json.loads((ROOT/'deploy/backup/remnawave-backup-inventory.example.json').read_text())
        with self.assertRaises(backup.Failure):
            inventory.validate(blank, fusion_instance='a'*32, now=time.time())

    def test_missing_private_bindings_and_failed_hook_never_refresh_receipt(self):
        self.dsn.chmod(0o644)
        with mock.patch.object(operator, 'ComposeAdapter') as factory, self.assertRaises(ValueError):
            operator.execute(self.args, adapter_factory=factory)
        factory.assert_not_called()
        self.dsn.chmod(0o600)
        self.hook.chmod(0o755)
        with self.assertRaises(backup.Failure):
            operator.execute(self.args, adapter_factory=self.factory)
        self.hook.chmod(0o700)
        self.hook.write_text('#!/usr/bin/python3\nraise SystemExit(1)\n')
        with self.assertRaises(backup.Failure):
            operator.execute(self.args, adapter_factory=self.factory)
        self.assertFalse(self.args.status_file.exists())
        self.hook.write_text('#!/usr/bin/python3\nprint("x"*100000)\n')
        with self.assertRaises(backup.Failure):
            operator.execute(self.args, adapter_factory=self.factory)
        self.assertFalse(self.args.status_file.exists())

    def test_final_manifest_budget_is_enforced_before_publication(self):
        def oversized(*args, **kwargs):
            result = self.factory(*args, **kwargs)
            binding = result.binding
            result.binding = lambda: binding() | {'explicit_fixture_metadata': 'x' * (1024**2)}
            return result
        with self.assertRaises(backup.Failure):
            operator.execute(self.args, adapter_factory=oversized)
        self.assertFalse(self.args.status_file.exists())

    def test_stalled_hook_has_bounded_private_process_cleanup(self):
        self.hook.write_text('#!/usr/bin/python3\nimport time;time.sleep(10)\n')
        sender = operator.transfer_hook(self.hook, 1)
        with self.assertRaises(backup.Failure):
            sender(self.root, 'f' * 64)

    def test_scheduler_templates_are_online_opt_in_and_have_no_fixture_defaults(self):
        service = (ROOT/'scripts/operations/fusion-online-backup.service').read_text()
        timer = (ROOT/'scripts/operations/fusion-online-backup.timer').read_text()
        self.assertIn('online_backup_operator.py', service)
        self.assertNotIn('backup.sh', service)
        self.assertIn('OnCalendar=*-*-* 03,15:05:00 UTC', timer)
        self.assertNotIn('RandomizedDelaySec=', timer)
        self.assertIn('UMask=0077', service)
        self.assertIn('--compose-file ${BACKUP_COMPOSE_FILE}', service)
        self.assertIn('--backup-dsn-file', service)
        self.assertIn('--transfer-hook', service)
        fields = [line for line in (ROOT/'scripts/operations/fusion-online-backup.conf.example').read_text().splitlines() if line and not line.startswith('#')]
        self.assertTrue(all(line.endswith('=') for line in fields))
        self.assertIn('BACKUP_COMPOSE_FILE=', fields)


if __name__ == '__main__':
    unittest.main()
