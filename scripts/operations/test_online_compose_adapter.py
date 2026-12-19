import copy
import hashlib
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest import mock

import fusion_backup as backup
import online_compose_adapter as adapter

ROOT = Path(__file__).resolve().parents[2]


def role(database='fixture'):
    return dict(database=database, schemas=['public'], backup_member=True, migration_member=False, superuser=False, bypassrls=False, createdb=False, createrole=False, replication=False, schema_create=False, all_select=True, all_sequence_select=True, any_write=False)


class ComposeAdapterTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix='p160-')
        self.addCleanup(temporary.cleanup)
        self.project = Path(temporary.name)
        for name in ('Dockerfile', '.dockerignore', 'go.mod', 'go.sum', 'main.go', 'ru.json'):
            (self.project / name).write_text('fixture')
        self.inputs = {name: hashlib.sha256((self.project / name).read_bytes()).hexdigest() for name in adapter.backend_inventory(self.project)}
        self.candidate = self.project / 'candidate.json'
        self.candidate.write_text(json.dumps(dict(source=dict(build_input_sha256=self.inputs), images=dict(backend=dict(oci_digest='sha256:'+'a'*64, config_digest='sha256:'+'b'*64)))))
        config = dict(services=dict(bot=dict(environment={'DATABASE_URL': 'postgres://runtime:runtime-pass@db/fixture', 'FIXTURE': 'yes'}), db={}))
        class Compose:
            def __init__(self, *args):
                self.config = config
                self.database = 'fixture'
                self.env = dict(os.environ)
            def container(self, service, **kwargs):
                return {'bot': 'bot-id', 'db': 'db-id'}[service]
        self.compose = Compose
        self.value = adapter.ComposeAdapter(self.project, self.candidate, 'postgres://backup-reader:private-backup-pass@db/fixture?sslmode=disable', compose_factory=Compose)
        self.bot = dict(Id='bot-id', Image='sha256:'+'a'*64, State=dict(Running=True), HostConfig=dict(ReadonlyRootfs=True, Privileged=False), Mounts=[dict(Destination='/app/data/uploads')], Config=dict(Env=[key+'='+value for key, value in config['services']['bot']['environment'].items()]))
        self.pg = dict(Id='db-id', State=dict(Running=True))

    def test_exact_binding_private_credentials_and_immutable_running_target(self):
        with mock.patch.object(self.value, '_inspect', side_effect=lambda container: self.bot if container == 'bot-id' else self.pg), mock.patch.object(backup, 'run', return_value=json.dumps(role()).encode()) as run:
            value = self.value.binding()
            self.assertEqual(value['image_id'], self.bot['Image'])
            command = self.value.helper_command(60)
            self.assertIn('bot-id', command)
            self.assertNotIn('run', command)
            self.assertNotIn('private-backup-pass', repr(command))
            dump = self.value.dump_command('00000003-00000001-1')
            self.assertIn('db-id', dump)
            self.assertNotIn('private-backup-pass', repr(dump))
            self.assertEqual(self.value.env['PGPASSWORD'], 'private-backup-pass')
            self.assertTrue(any('grep' in str(call.args[0]) for call in run.call_args_list))

    def test_unknown_missing_runtime_role_dsn_and_search_path_are_denied(self):
        for dsn in ('', 'postgres://runtime:p@db/fixture', 'postgres://backup:p@other/fixture', 'postgres://backup:p@db/other', 'postgres://backup:p@db/fixture?options=-csearch_path=other'):
            with self.subTest(dsn=dsn), self.assertRaises(backup.Failure):
                adapter.ComposeAdapter(self.project, self.candidate, dsn, compose_factory=self.compose)
        for key in role():
            bad = role()
            if key == 'database': bad[key] = 'other'
            elif key == 'schemas': bad[key] = ['shadow', 'public']
            else: bad[key] = not bad[key]
            with self.subTest(key=key), self.assertRaises(backup.Failure):
                adapter.validate_role_result(bad, 'fixture')
        with self.assertRaises(backup.Failure):
            adapter.validate_role_result({}, 'fixture')

    def test_configuration_changed_between_constructor_and_locked_binding_denies(self):
        self.value.compose.config['services']['bot']['environment']['FIXTURE'] = 'changed-before-lock'
        with mock.patch.object(backup, 'run') as run, self.assertRaises(backup.Failure):
            self.value.binding()
        run.assert_not_called()

    def test_source_addition_image_mount_configuration_and_runtime_drift_deny(self):
        variants = []
        for changes in ({'Image': 'sha256:'+'b'*64}, {'HostConfig': dict(ReadonlyRootfs=False, Privileged=False)}, {'Mounts': [dict(Destination='/app')]}, {'Config': dict(Env=['DATABASE_URL=changed'])}, {'Id': 'replaced'}):
            variants.append(self.bot | changes)
        for value in variants:
            with mock.patch.object(self.value, '_inspect', side_effect=lambda container: value if container == 'bot-id' else self.pg), mock.patch.object(backup, 'run', return_value=json.dumps(role()).encode()), self.assertRaises(backup.Failure):
                self.value.binding()
        target = self.project / 'internal' / 'new.go'
        target.parent.mkdir()
        target.write_text('package internal')
        with self.assertRaises(backup.Failure):
            self.value.binding()


if __name__ == '__main__':
    unittest.main()
