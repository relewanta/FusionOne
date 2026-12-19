#!/usr/bin/env python3
"""Private online snapshot publication primitives; no scheduler or live binding.

The caller must supply a source/config-locked capture and an explicit transfer
adapter. A successful local copy is never an offhost acknowledgement. See D065.
"""
from __future__ import annotations
import datetime as dt
import json
import math
import os
from pathlib import Path
import re
import shutil
import tarfile
import tempfile
import time
import uuid

import fusion_backup as backup

FORMAT = 'fusion-online-backup-v1'
STATUS_FORMAT = 'fusion-online-backup-status-v1'
NAME = re.compile(r'fusion-online-[0-9]{8}T[0-9]{12}Z-[a-f0-9]{12}$')
HEX = re.compile(r'[a-f0-9]{64}$')


def ordered_times(snapshot_at, captured_at, transfer_started_at, completed_at, now):
    values = (snapshot_at, captured_at, transfer_started_at, completed_at, now)
    if any(isinstance(v, bool) or not isinstance(v, (int, float)) or not math.isfinite(v) or v <= 0 for v in values) or list(values) != sorted(values):
        raise backup.Failure('Invalid online snapshot/transfer clock.')


def validate_status(raw, project_id, now):
    keys = {'format', 'project_id', 'snapshot_at', 'captured_at', 'transfer_started_at', 'completed_at', 'remote_ack', 'artifact_sha256'}
    if not isinstance(project_id, str) or not re.fullmatch(r'[a-f0-9]{32}', project_id) or not isinstance(raw, dict) or set(raw) != keys or raw['format'] != STATUS_FORMAT or raw['project_id'] != project_id or raw['remote_ack'] is not True or not HEX.fullmatch(str(raw['artifact_sha256'])):
        raise backup.Failure('An exact acknowledged online snapshot receipt is required.')
    ordered_times(*(raw[k] for k in ('snapshot_at', 'captured_at', 'transfer_started_at', 'completed_at')), now)
    return {'snapshot_age_seconds': now - raw['snapshot_at'],
            'snapshot_to_offhost_seconds': raw['completed_at'] - raw['snapshot_at'],
            'transfer_seconds': raw['completed_at'] - raw['transfer_started_at']}


def validate_replacement(path, record, *, now):
    """Atomic private receipt; neither failed transfer nor older copy refreshes it."""
    path = Path(path)
    project_id = record.get('project_id')
    if not isinstance(project_id, str) or not re.fullmatch(r'[a-f0-9]{32}', project_id):
        raise backup.Failure('Invalid online backup project identity.')
    validate_status(record, project_id, now)
    if path.exists() or path.is_symlink():
        # Reuse the private, bounded, NOFOLLOW reader; no secret content is logged.
        from operational_probe import private_bytes
        try:
            old = json.loads(private_bytes(path))
            validate_status(old, project_id, now)
        except (OSError, ValueError, backup.Failure):
            raise backup.Failure('Cannot replace a foreign or invalid online receipt.') from None
        if record['completed_at'] < old['completed_at'] or record['snapshot_at'] < old['snapshot_at']:
            raise backup.Failure('Online snapshot receipt cannot move backwards.')


def write_status(path, record, *, now):
    path = Path(path)
    validate_replacement(path, record, now=now)
    fd, name = tempfile.mkstemp(prefix='.fusion-online-status-', dir=path.parent)
    try:
        with os.fdopen(fd, 'wb') as stream:
            stream.write((json.dumps(record, sort_keys=True) + '\n').encode())
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(name, path)
    finally:
        if os.path.exists(name):
            os.unlink(name)


def prune(dest, keep, project_id):
    """Only complete encrypted online bundles from the exact project are eligible."""
    if isinstance(keep, bool) or not isinstance(keep, int) or keep < 0:
        raise backup.Failure('Explicit nonnegative online retention is required.')
    if keep == 0:
        return
    candidates = []
    for folder in Path(dest).iterdir():
        if folder.is_symlink() or not folder.is_dir() or not NAME.fullmatch(folder.name):
            continue
        files = list(folder.iterdir())
        if {p.name for p in files} != {'TYPE', 'backup.tar.age', 'SHA256SUMS'} or any(p.is_symlink() or not p.is_file() for p in files):
            continue
        if (folder / 'TYPE').read_text() != FORMAT + '\n' + project_id:
            continue
        if (folder / 'SHA256SUMS').read_text() != backup.digest(folder / 'backup.tar.age') + '  backup.tar.age\n':
            continue
        candidates.append(folder)
    for folder in sorted(candidates, key=lambda p: p.name, reverse=True)[keep:]:
        shutil.rmtree(folder)


def encrypt_publish(payload, dest, *, project_id, recipient, snapshot_at, captured_at, keep, transfer, status_file, clock=time.time):
    """Encrypt verified capture files; publish receipt only after transfer+retention.

    transfer(folder, encrypted_sha256) must return an explicit acknowledgement:
    {'sha256': ..., 'acknowledged_at': ...}. A local simulator is useful for tests,
    but is not an external durability guarantee. No implicit remote or key exists.
    Caller holds its backup/release/config locks across this whole operation.
    """
    payload, dest = Path(payload), Path(dest)
    if not re.fullmatch(r'[a-f0-9]{32}', str(project_id)) or not recipient or not callable(transfer):
        raise backup.Failure('Explicit project, public recipient and transfer adapter required.')
    if isinstance(keep, bool) or not isinstance(keep, int) or keep < 0:
        raise backup.Failure('Explicit online retention is required.')
    ordered_times(snapshot_at, captured_at, captured_at, captured_at, clock())
    if payload.is_symlink() or not payload.is_dir():
        raise backup.Failure('Regular capture directory required.')
    expected = {'database.dump', 'media.tar', 'project.tar.gz', 'manifest.json'}
    members = {p.name: p for p in payload.iterdir()}
    if set(members) != expected or any(p.is_symlink() or not p.is_file() for p in members.values()):
        raise backup.Failure('Exact regular online capture files required.')
    manifest = json.loads(members['manifest.json'].read_bytes())
    if not isinstance(manifest, dict) or manifest.get('format') != FORMAT or manifest.get('snapshot_at') != snapshot_at or set(manifest.get('files', {})) != expected - {'manifest.json'}:
        raise backup.Failure('Capture manifest does not bind the snapshot.')
    for name, value in manifest['files'].items():
        if value != {'sha256': backup.digest(members[name]), 'bytes': members[name].stat().st_size}:
            raise backup.Failure('Capture bytes do not match the immutable manifest.')
    capture_hashes = {name: backup.digest(path) for name, path in members.items()}
    dest.mkdir(parents=True, exist_ok=True, mode=0o700)
    if dest.is_symlink() or dest.stat().st_uid != os.geteuid() or dest.stat().st_mode & 0o077:
        raise backup.Failure('Private owned backup destination required.')
    # The caller shares this same lock with capture/restore/release; a second
    # local publisher still cannot race retention or overwrite status.
    with backup.locked(dest / '.fusion-online-publication.lock'), tempfile.TemporaryDirectory(prefix='.fusion-online-stage-', dir=dest) as temporary:
        stage = Path(temporary)
        plain = stage / 'backup.tar'
        with tarfile.open(plain, 'w', dereference=False) as archive:
            for name in sorted(members):
                archive.add(members[name], arcname=name, recursive=False)
        # Detect a changed capture before encrypting or publishing anything.
        for name, digest_before in capture_hashes.items():
            if backup.digest(members[name]) != digest_before:
                raise backup.Failure('Capture changed during publication.')
        folder = stage / 'complete'
        folder.mkdir(mode=0o700)
        backup.run(['age', '-r', recipient, '-o', folder / 'backup.tar.age', plain])
        os.chmod(folder / 'backup.tar.age', 0o600)
        digest = backup.digest(folder / 'backup.tar.age')
        backup.private_write(folder / 'TYPE', (FORMAT + '\n' + project_id).encode())
        backup.private_write(folder / 'SHA256SUMS', (digest + '  backup.tar.age\n').encode())
        stamp = dt.datetime.fromtimestamp(clock(), dt.timezone.utc).strftime('%Y%m%dT%H%M%S%fZ')
        final = dest / ('fusion-online-' + stamp + '-' + uuid.uuid4().hex[:12])
        folder.rename(final)
        started = clock()
        ack = transfer(final, digest)
        completed = clock()
        if not isinstance(ack, dict) or set(ack) != {'sha256', 'acknowledged_at'} or ack['sha256'] != digest or isinstance(ack['acknowledged_at'], bool) or not isinstance(ack['acknowledged_at'], (int, float)) or not math.isfinite(ack['acknowledged_at']) or not started <= ack['acknowledged_at'] <= completed:
            raise backup.Failure('Transfer has no matching authoritative acknowledgement.')
        record = dict(format=STATUS_FORMAT, project_id=project_id, snapshot_at=snapshot_at, captured_at=captured_at, transfer_started_at=started, completed_at=completed, remote_ack=True, artifact_sha256=digest)
        validate_status(record, project_id, completed)
        validate_replacement(status_file, record, now=completed)
        prune(dest, keep, project_id)
        write_status(status_file, record, now=completed)
        return final, record
