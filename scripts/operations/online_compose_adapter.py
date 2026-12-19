#!/usr/bin/env python3
"""Strict opt-in Compose capture adapter. Importing it performs no operation."""
import hashlib
import json
from pathlib import Path
import re
from urllib.parse import parse_qs, unquote, urlsplit

import fusion_backup as backup
from online_backup_capture import MARKER, require

from source_inventory import backend_inventory, checked_source

ROLE_QUERY = """SELECT json_build_object(
 'database',current_database(),'schemas',current_schemas(false),
 'backup_member',pg_has_role(current_user,'fusion_backup','MEMBER'),
 'migration_member',pg_has_role(current_user,'fusion_migration','MEMBER'),
 'superuser',r.rolsuper,'bypassrls',r.rolbypassrls,'createdb',r.rolcreatedb,
 'createrole',r.rolcreaterole,'replication',r.rolreplication,
 'schema_create',has_schema_privilege(current_user,'public','CREATE'),
 'all_select',NOT EXISTS(SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relkind IN('r','p') AND NOT has_table_privilege(current_user,c.oid,'SELECT')),
 'all_sequence_select',NOT EXISTS(SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relkind='S' AND NOT has_sequence_privilege(current_user,c.oid,'SELECT')),
 'any_write',EXISTS(SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relkind IN('r','p') AND has_table_privilege(current_user,c.oid,'INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER'))
) FROM pg_roles r WHERE r.rolname=current_user"""


def validate_role_result(value, database):
    expected = {'database', 'schemas', 'backup_member', 'migration_member', 'superuser', 'bypassrls', 'createdb', 'createrole', 'replication', 'schema_create', 'all_select', 'all_sequence_select', 'any_write'}
    require(isinstance(value, dict) and set(value) == expected and value['database'] == database and value['schemas'] == ['public'], 'Backup principal database/search path mismatch.')
    require(value['backup_member'] is True and value['all_select'] is True and value['all_sequence_select'] is True, 'Explicit complete read-only backup role required.')
    require(all(value[key] is False for key in expected - {'database', 'schemas', 'backup_member', 'all_select', 'all_sequence_select'}), 'Backup role must not have write/migration/elevated privileges.')


class ComposeAdapter:
    """Use exact checked running containers; never resolve a mutable helper tag.

    Candidate is a trusted local release artifact receipt, not release approval.
    Backup credentials must be separately provisioned; no runtime/admin fallback.
    Missing legacy/canonical role setup leaves this operation closed.
    """
    def __init__(self, project, candidate, backup_dsn, *, files=None, compose_factory=backup.Compose):
        require(isinstance(backup_dsn, str) and backup_dsn, 'Explicit dedicated backup DSN required.')
        parsed = urlsplit(backup_dsn)
        require(parsed.scheme in {'postgres', 'postgresql'} and parsed.hostname and parsed.username and parsed.password and not parsed.fragment and '\0' not in backup_dsn, 'Invalid dedicated backup DSN.')
        require(set(parse_qs(parsed.query)) <= {'sslmode', 'connect_timeout'}, 'Unsupported backup DSN options/search path.')
        self.project = Path(project).resolve()
        self.candidate = json.loads(backup.regular(Path(candidate)).read_bytes())
        self._compose_factory, self._compose_files = compose_factory, files
        self.compose = compose_factory(self.project, files)
        self._compose_sha = hashlib.sha256(json.dumps(self.compose.config, sort_keys=True).encode()).hexdigest()
        runtime = urlsplit(self.compose.config['services']['bot']['environment']['DATABASE_URL'])
        expected_hosts = {'db', self.compose.config['services']['db'].get('container_name')}
        require(parsed.hostname in expected_hosts and parsed.port in {None, 5432} and unquote(parsed.path.lstrip('/')) == self.compose.database, 'Backup DSN must address the same internal database.')
        require(unquote(parsed.username) != unquote(runtime.username or ''), 'Backup and runtime identities must be distinct.')
        self.bot, self.pg = self.compose.container('bot', running=True), self.compose.container('db', running=True)
        self.cwd = str(self.project)
        self.env = dict(self.compose.env, DATABASE_URL=backup_dsn, PGUSER=unquote(parsed.username), PGPASSWORD=unquote(parsed.password), PGCONNECT_TIMEOUT='3')
        self.backup_dsn_sha = hashlib.sha256(backup_dsn.encode()).hexdigest()

    def _inspect(self, container):
        raw = backup.run(['docker', 'inspect', container], cwd=self.cwd, env=self.env)
        values = json.loads(raw)
        require(len(values) == 1 and values[0]['State']['Running'], 'Exact running backup container is unavailable.')
        return values[0]

    def binding(self):
        # Resolve again under capture's operation lock. Cached pre-lock Compose
        # configuration must not silently pair an old runtime with a new .env.
        fresh = self._compose_factory(self.project, self._compose_files)
        require(hashlib.sha256(json.dumps(fresh.config, sort_keys=True).encode()).hexdigest() == self._compose_sha and fresh.container('bot', running=True) == self.bot and fresh.container('db', running=True) == self.pg, 'Compose source or container identity changed before/inside capture lock.')
        inputs = self.candidate['source']['build_input_sha256']
        require(isinstance(inputs, dict) and backend_inventory(self.project) <= set(inputs), 'Complete built backend source inventory required.')
        for name, digest in inputs.items():
            checked_source(self.project, name, digest)
        bot, pg = self._inspect(self.bot), self._inspect(self.pg)
        # Docker's container .Image field is the image/config ID that is also
        # recorded as the candidate's immutable OCI image id here. The separate
        # config_digest is the extracted OCI config-blob digest and must not be
        # compared to Docker's image ID.
        expected = self.candidate['images']['backend']['oci_digest']
        require(re.fullmatch(r'sha256:[a-f0-9]{64}', expected) and bot['Image'] == expected, 'Running backend differs from checked artifact.')
        require(bot['HostConfig']['ReadonlyRootfs'] and not bot['HostConfig']['Privileged'], 'Readonly nonprivileged backup helper runtime required.')
        binary = Path('/app/remnawave-fusion')
        require(not any(binary.is_relative_to(Path(item['Destination'])) for item in bot['Mounts']), 'A mount overrides the checked helper binary.')
        live = dict(item.split('=', 1) for item in bot['Config']['Env'] if '=' in item)
        expected_env = self.compose.config['services']['bot']['environment']
        require(all(live.get(key, '') == str(value or '') for key, value in expected_env.items()), 'Running configuration differs from locked Compose source.')
        require(bot['Id'] == self.bot and pg['Id'] == self.pg, 'Running container identity changed.')
        command = ['docker', 'exec', '--env', 'PGUSER', '--env', 'PGPASSWORD', '--env', 'PGCONNECT_TIMEOUT', self.pg, 'psql', '-w', '-h', '127.0.0.1', '-d', self.compose.database, '-Atq', '-v', 'ON_ERROR_STOP=1', '-c', ROLE_QUERY]
        raw = backup.run(command, cwd=self.cwd, env=self.env, timeout=15)
        require(len(raw) <= 4096, 'Invalid backup principal receipt.')
        validate_role_result(json.loads(raw), self.compose.database)
        config = dict(compose=self.compose.config, backup_dsn_sha256=self.backup_dsn_sha, database_container=self.pg)
        return dict(image_id=expected, source_sha256=hashlib.sha256(json.dumps(inputs, sort_keys=True).encode()).hexdigest(), config_sha256=hashlib.sha256(json.dumps(config, sort_keys=True).encode()).hexdigest())

    def helper_command(self, timeout):
        # grep before invoking a subcommand: historical main ignores unknown CLI
        # arguments and would otherwise start the application/bootstrap.
        backup.run(['docker', 'exec', self.bot, 'sh', '-ec', 'grep -a -q ' + MARKER + ' /app/remnawave-fusion'], cwd=self.cwd, env=self.env, timeout=10)
        return ['docker', 'exec', '-i', '--env', 'DATABASE_URL', self.bot, '/app/remnawave-fusion', 'backup-storage', 'online-export', str(timeout)]

    def dump_command(self, snapshot_id):
        require(re.fullmatch(r'[A-F0-9-]+', snapshot_id), 'Invalid exported snapshot token.')
        return ['docker', 'exec', '--env', 'PGUSER', '--env', 'PGPASSWORD', '--env', 'PGCONNECT_TIMEOUT', self.pg, 'pg_dump', '--no-password', '-h', '127.0.0.1', '-d', self.compose.database, '--format=custom', '--snapshot=' + snapshot_id]
