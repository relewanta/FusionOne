#!/usr/bin/env python3
"""Bounded locked capture protocol. An explicit verified adapter is mandatory.

No live Compose adapter, scheduler or default remote is activated here. Adapter
binding must prove the exact current writer/helper image and configuration.
"""
from __future__ import annotations
import datetime as dt
import hashlib
import json
import os
from pathlib import Path, PurePosixPath
import re
import resource
import selectors
import shutil
import subprocess
import sys
import tarfile
import tempfile
import time

import fusion_backup as backup
import online_backup_publication as publication

MARKER = 'FUSION_BACKUP_ONLINE_GC_V1'
ACK = b'FUSION_PG_DUMP_COMPLETE_V1\n'


def require(ok, message):
    if not ok:
        raise backup.Failure(message)


def remaining(deadline):
    left = deadline - time.monotonic()
    require(left > 0, 'Online capture deadline exhausted.')
    return left


def pipe_read(stream, size, deadline):
    with selectors.DefaultSelector() as selected:
        selected.register(stream, selectors.EVENT_READ)
        require(selected.select(remaining(deadline)), 'Online helper stream timed out.')
        return os.read(stream.fileno(), size)


def header_from(stream, deadline, clock):
    line = bytearray()
    while not line.endswith(b'\n'):
        require(len(line) < 4096, 'Online helper header exceeds limit.')
        value = pipe_read(stream, 1, deadline)
        require(value, 'Online helper ended before snapshot header.')
        line.extend(value)
    try:
        value = json.loads(line)
        require(isinstance(value, dict) and set(value) == {'format', 'snapshot_id', 'snapshot_at_utc', 'media_objects'}, 'Exact online header required.')
        stamp = dt.datetime.fromisoformat(value['snapshot_at_utc'].replace('Z', '+00:00'))
        require(stamp.utcoffset() == dt.timedelta(0), 'Snapshot timestamp must be UTC.')
        timestamp = stamp.timestamp()
        require(0 < timestamp <= clock(), 'Snapshot clock is invalid or in the future.')
        require(value['format'] == MARKER and re.fullmatch(r'[A-F0-9-]+', value['snapshot_id']), 'Verified online protocol/token required.')
        count = value['media_objects']
        require(isinstance(count, int) and not isinstance(count, bool) and count >= 0, 'Invalid snapshot media count.')
    except (ValueError, TypeError, AttributeError, KeyError):
        raise backup.Failure('Invalid online snapshot header.') from None
    return value, timestamp


def safe_media_key(key):
    if not isinstance(key, str) or '\\' in key:
        return False
    backend, separator, original = key.partition('/')
    path = PurePosixPath(original)
    return separator and backend in {'local'} and original not in {'', '.'} and not path.is_absolute() and '..' not in path.parts and path.as_posix() == original


def inspect_media(path, expected_count):
    """Read/hash all objects without extraction; reject an incomplete index."""
    objects, index = {}, None
    with tarfile.open(path, 'r|') as archive:
        for item in archive:
            require(item.isfile() and item.size >= 0, 'Invalid media archive member.')
            if item.name == 'MEDIA-INDEX.json':
                require(index is None and item.size <= 16 * 1024**2, 'Invalid media index.')
                try:
                    index = json.loads(archive.extractfile(item).read())
                except (ValueError, TypeError):
                    raise backup.Failure('Invalid media index JSON.') from None
                continue
            require(index is None and item.name.startswith('objects/'), 'Invalid media archive order.')
            key = item.name[len('objects/'):]
            require(safe_media_key(key) and key not in objects and len(objects) < expected_count, 'Invalid/duplicate media namespace.')
            digest = hashlib.sha256()
            source = archive.extractfile(item)
            size = 0
            for chunk in iter(lambda: source.read(65536), b''):
                size += len(chunk)
                digest.update(chunk)
            require(size == item.size, 'Truncated media object.')
            objects[key] = (size, digest.hexdigest())
    require(isinstance(index, list) and len(index) == expected_count == len(objects), 'Incomplete media index.')
    seen = set()
    for item in index:
        require(isinstance(item, dict) and set(item) == {'key', 'size', 'mime', 'sha256'}, 'Invalid media index item.')
        key = item['key']
        require(isinstance(key, str) and safe_media_key(key) and key not in seen and isinstance(item['size'], int) and not isinstance(item['size'], bool) and isinstance(item['mime'], str) and isinstance(item['sha256'], str) and re.fullmatch(r'[a-f0-9]{64}', item['sha256']), 'Invalid media index fields.')
        require(objects.get(key) == (item['size'], item['sha256']), 'Media checksum/size mismatch.')
        seen.add(key)
    return index


def source_fingerprint(path, deadline):
    backup.validate_tar(path)
    result = {}
    with tarfile.open(path, 'r:*') as archive:
        for item in archive:
            if not item.isfile():
                continue
            digest = hashlib.sha256()
            source = archive.extractfile(item)
            for chunk in iter(lambda: source.read(65536), b''):
                remaining(deadline)
                digest.update(chunk)
            result[item.name] = digest.hexdigest()
    return result


def source_archive(project, target, *, limit, deadline):
    # The compression stage also needs a hard file limit; checking its output
    # only afterwards could fill the disk before admission can reject it.
    def scoped_limit():
        resource.setrlimit(resource.RLIMIT_FSIZE, (limit, limit))
    code = "import runpy,sys;from pathlib import Path;runpy.run_path(sys.argv[1],run_name='online_source_capture')['source_archive'](Path(sys.argv[2]),Path(sys.argv[3]))"
    with target.with_suffix('.stderr').open('xb') as errors:
        os.chmod(errors.name, 0o600)
        result = subprocess.run([sys.executable, '-c', code, backup.__file__, str(project), str(target)], stdout=subprocess.DEVNULL, stderr=errors, timeout=remaining(deadline), preexec_fn=scoped_limit, check=False)
    require(result.returncode == 0 and 0 < target.stat().st_size <= limit, 'Source/config capture failed or exceeded its budget.')
    os.chmod(target, 0o600)
    target.with_suffix('.stderr').unlink()


def command_file(command, target, *, env, cwd, limit, deadline):
    # Scope the file-size limit to this child. No server/global resource setting.
    def scoped_limit():
        resource.setrlimit(resource.RLIMIT_FSIZE, (limit, limit))
    with target.open('xb') as output, target.with_suffix('.stderr').open('xb') as errors:
        os.chmod(target, 0o600)
        os.chmod(errors.name, 0o600)
        result = subprocess.run(command, cwd=cwd, env=env, stdout=output, stderr=errors, timeout=remaining(deadline), preexec_fn=scoped_limit, check=False)
    require(result.returncode == 0 and 0 < target.stat().st_size <= limit, 'Native snapshot dump failed or exceeded its budget.')
    # Keep diagnostics private in the staging directory, not the payload.
    target.with_suffix('.stderr').unlink()


def capture(adapter, project, payload, *, timeout, max_bytes, min_free_bytes, clock=time.time):
    require(isinstance(timeout, int) and not isinstance(timeout, bool) and 1 <= timeout <= 21600, 'Explicit capture timeout required.')
    require(all(isinstance(v, int) and not isinstance(v, bool) and v > 0 for v in (max_bytes, min_free_bytes)), 'Explicit capture disk budgets required.')
    project, payload = Path(project), Path(payload)
    payload.mkdir(mode=0o700)
    require(shutil.disk_usage(payload).free >= 4 * max_bytes + min_free_bytes, 'Insufficient capture/encryption disk reserve.')
    deadline = time.monotonic() + timeout
    before = adapter.binding()
    require(isinstance(before, dict) and re.fullmatch(r'sha256:[a-f0-9]{64}', before.get('image_id', '')) and re.fullmatch(r'[a-f0-9]{64}', before.get('config_sha256', '')) and re.fullmatch(r'[a-f0-9]{64}', before.get('source_sha256', '')), 'Verified current image/source/config binding required.')
    source_archive(project, payload / 'project.tar.gz', limit=max_bytes, deadline=deadline)
    first_source = source_fingerprint(payload / 'project.tar.gz', deadline)
    require((payload / 'project.tar.gz').stat().st_size <= max_bytes, 'Source archive exceeds capture budget.')
    helper = None
    try:
        # Adapter must use this exact bound artifact, inherit bounded resources,
        # and reject old marker before starting the helper command.
        with (payload.parent / 'online-helper.stderr').open('xb') as errors:
            os.chmod(errors.name, 0o600)
            helper = subprocess.Popen(adapter.helper_command(timeout), cwd=adapter.cwd, env=adapter.env, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=errors)
            header, snapshot_at = header_from(helper.stdout, deadline, clock)
            command_file(adapter.dump_command(header['snapshot_id']), payload / 'database.dump', env=adapter.env, cwd=adapter.cwd, limit=max_bytes, deadline=deadline)
            helper.stdin.write(ACK)
            helper.stdin.flush()
            helper.stdin.close()
            with (payload / 'media.tar').open('xb') as output:
                os.chmod(output.name, 0o600)
                total = sum(p.stat().st_size for p in payload.iterdir())
                while True:
                    chunk = pipe_read(helper.stdout, 65536, deadline)
                    if not chunk:
                        break
                    total += len(chunk)
                    require(total <= max_bytes and shutil.disk_usage(payload).free >= min_free_bytes + len(chunk), 'Capture stream exceeds disk budget.')
                    output.write(chunk)
            require(helper.wait(timeout=remaining(deadline)) == 0, 'Online helper did not complete; no backup can be published.')
        index = inspect_media(payload / 'media.tar', header['media_objects'])
        require(adapter.binding() == before, 'Running artifact or configuration changed during capture.')
        after_source = payload.parent / 'source-after.tar.gz'
        source_archive(project, after_source, limit=max_bytes, deadline=deadline)
        require(source_fingerprint(after_source, deadline) == first_source, 'Release/config source changed during capture.')
        after_source.unlink()
        captured_at = clock()
        require(snapshot_at <= captured_at, 'Capture clock moved backwards.')
        files = {p.name: {'sha256': backup.digest(p), 'bytes': p.stat().st_size} for p in payload.iterdir()}
        manifest = dict(format=publication.FORMAT, snapshot_at=snapshot_at, captured_at=captured_at, snapshot_id=header['snapshot_id'], binding=before, files=files, media_index=index, redis='ephemeral; durable work rebuilt from PostgreSQL', separate_remnawave_backup=False)
        manifest_bytes = (json.dumps(manifest, sort_keys=True) + '\n').encode()
        require(sum(value['bytes'] for value in files.values()) + len(manifest_bytes) <= max_bytes, 'Final manifest exceeds capture disk budget.')
        backup.private_write(payload / 'manifest.json', manifest_bytes)
        return manifest
    finally:
        if helper is not None:
            for pipe in (helper.stdin, helper.stdout):
                if pipe is not None:
                    pipe.close()
            if helper.poll() is None:
                helper.terminate()
                try:
                    helper.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    helper.kill()
                    helper.wait(timeout=5)


def capture_and_publish(adapter, project, dest, *, project_id, recipient, timeout, max_bytes, min_free_bytes, keep, transfer, status_file, clock=time.time):
    project, dest = Path(project).resolve(), Path(dest).absolute()
    require(not dest.is_relative_to(project), 'Backups must be outside captured project.')
    require(not dest.is_symlink(), 'Backup destination cannot be a symlink.')
    dest.mkdir(parents=True, exist_ok=True, mode=0o700)
    require(dest.stat().st_uid == os.geteuid() and dest.stat().st_mode & 0o077 == 0, 'Private owned backup destination required.')
    with backup.locked(dest / '.fusion-online-capture.lock'), backup.locked(project / '.fusion-operation.lock'), tempfile.TemporaryDirectory(prefix='.fusion-online-capture-', dir=dest) as temporary:
        payload = Path(temporary) / 'payload'
        manifest = capture(adapter, project, payload, timeout=timeout, max_bytes=max_bytes, min_free_bytes=min_free_bytes, clock=clock)
        return publication.encrypt_publish(payload, dest, project_id=project_id, recipient=recipient, snapshot_at=manifest['snapshot_at'], captured_at=manifest['captured_at'], keep=keep, transfer=transfer, status_file=status_file, clock=clock)
