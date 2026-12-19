import datetime as dt
import hashlib
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile
import unittest
from unittest import mock

import fusion_backup as backup
import online_backup_capture as capture
import online_backup_publication as publication

ROOT = Path(__file__).resolve().parents[2]


class FixtureAdapter:
    def __init__(self, root, project):
        self.cwd, self.env = str(root), dict(os.environ)
        self.project = project
        self.clock = None
        self.drift = None
        self.bad_hash = False
        self.bad_ack = False
        self.version = 0
        self.produced = False
        self.token = None
        self.header_format = capture.MARKER
        self.dump_bytes = 32

    def binding(self):
        return dict(image_id='sha256:' + 'a' * 64, source_sha256='b' * 64, config_sha256=hashlib.sha256(str(self.version).encode()).hexdigest())

    def helper_command(self, timeout):
        content = b'immutable synthetic media'
        digest = '0' * 64 if self.bad_hash else hashlib.sha256(content).hexdigest()
        stream = io.BytesIO()
        with tarfile.open(fileobj=stream, mode='w') as archive:
            obj = tarfile.TarInfo('objects/local/support/one')
            obj.size = len(content)
            archive.addfile(obj, io.BytesIO(content))
            raw = json.dumps([dict(key='local/support/one', size=len(content), mime='image/png', sha256=digest)]).encode()
            index = tarfile.TarInfo('MEDIA-INDEX.json')
            index.size = len(raw)
            archive.addfile(index, io.BytesIO(raw))
        media = Path(self.cwd) / 'fixture-media.tar'
        media.write_bytes(stream.getvalue())
        header = dict(format=self.header_format, snapshot_id='00000003-00000001-1', snapshot_at_utc=dt.datetime.now(dt.timezone.utc).isoformat(), media_objects=1)
        code = "import sys,json,pathlib;print(sys.argv[1],flush=True);ack=sys.stdin.buffer.readline();sys.exit(3) if ack!=b'FUSION_PG_DUMP_COMPLETE_V1\\n' else None;sys.stdout.buffer.write(pathlib.Path(sys.argv[2]).read_bytes())"
        return [sys.executable, '-c', code, json.dumps(header), str(media)]

    def dump_command(self, snapshot_id):
        self.token = snapshot_id
        if self.drift == 'config':
            (self.project / '.env').write_text('SYNTHETIC_SECRET=changed\n')
        if self.drift == 'artifact':
            self.version += 1
        return [sys.executable, '-c', 'import sys;sys.stdout.buffer.write(b"d"*int(sys.argv[1]))', str(self.dump_bytes)]


class OnlineCaptureTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix='p158-')
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.project = self.root / 'project'
        self.project.mkdir(mode=0o700)
        (self.project / '.env').write_text('SYNTHETIC_SECRET=private\n')
        (self.project / 'main.go').write_text('package main\n')
        self.dest = self.root / 'backups'
        self.adapter = FixtureAdapter(self.root, self.project)
        self.status = self.root / 'status'
        self.identity = self.root / 'identity'
        subprocess.run(['age-keygen', '-o', self.identity], stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=True)
        self.recipient = subprocess.check_output(['age-keygen', '-y', self.identity], text=True).strip()

    def options(self, **overrides):
        return dict(project_id='a' * 32, recipient=self.recipient, timeout=5, max_bytes=1024**2, min_free_bytes=1024**2, keep=2, transfer=self.transfer, status_file=self.status) | overrides

    def transfer(self, folder, digest):
        return dict(sha256=digest, acknowledged_at=__import__('time').time())

    def run_capture(self, **overrides):
        return capture.capture_and_publish(self.adapter, self.project, self.dest, **self.options(**overrides))

    def test_locked_protocol_capture_real_age_roundtrip_and_bound_manifest(self):
        final, receipt = self.run_capture()
        raw = subprocess.check_output(['age', '-d', '-i', self.identity, final / 'backup.tar.age'])
        with tarfile.open(fileobj=io.BytesIO(raw), mode='r:') as archive:
            self.assertEqual(set(archive.getnames()), {'database.dump', 'media.tar', 'project.tar.gz', 'manifest.json'})
            manifest = json.load(archive.extractfile('manifest.json'))
            self.assertEqual(manifest['snapshot_id'], self.adapter.token)
            self.assertEqual(manifest['binding'], self.adapter.binding())
            self.assertFalse(manifest['separate_remnawave_backup'])
            for name, value in manifest['files'].items():
                data = archive.extractfile(name).read()
                self.assertEqual(hashlib.sha256(data).hexdigest(), value['sha256'])
                self.assertEqual(len(data), value['bytes'])
        self.assertGreaterEqual(receipt['completed_at'], receipt['snapshot_at'])
        self.assertFalse(list(self.dest.glob('.fusion-online-capture-*')))

    def test_config_artifact_drift_bad_media_and_old_protocol_fail_without_receipt(self):
        for case in ('config', 'artifact', 'media', 'old'):
            with self.subTest(case=case):
                self.adapter.drift = case if case in ('config', 'artifact') else None
                self.adapter.bad_hash = case == 'media'
                self.adapter.header_format = 'OLD_BINARY' if case == 'old' else capture.MARKER
                with self.assertRaises(backup.Failure):
                    self.run_capture()
                self.assertFalse(self.status.exists())
                self.assertFalse(list(self.dest.glob('fusion-online-*')))

    def test_operation_lock_and_native_dump_file_budget_are_enforced(self):
        with backup.locked(self.project / '.fusion-operation.lock'):
            with self.assertRaises(backup.Failure):
                self.run_capture()
        self.adapter.dump_bytes = 2 * 1024**2
        with self.assertRaises(backup.Failure):
            self.run_capture()
        self.assertFalse(self.status.exists())
        with self.assertRaises(backup.Failure):
            self.run_capture(min_free_bytes=10**30)

    def test_capture_budget_invalid_header_and_stalled_pipe(self):
        for changes in ({'timeout': 0}, {'timeout': True}, {'max_bytes': 0}, {'min_free_bytes': -1}):
            with self.assertRaises(backup.Failure):
                self.run_capture(**changes)
        with mock.patch.object(self.adapter, 'helper_command', return_value=[sys.executable, '-c', 'import time;time.sleep(5)']):
            with self.assertRaises(backup.Failure):
                self.run_capture(timeout=1)
        self.assertFalse(self.status.exists())

    def test_header_clock_is_sampled_after_consuming_header_and_true_future_is_denied(self):
        header = dict(format=capture.MARKER, snapshot_id='00000003-00000001-1', snapshot_at_utc='1970-01-01T00:03:20Z', media_objects=0)
        for future in (False, True):
            value = dict(header)
            if future:
                value['snapshot_at_utc'] = '1970-01-01T00:03:21Z'
            reader, writer = os.pipe()
            os.write(writer, (json.dumps(value) + '\n').encode())
            os.close(writer)
            observed = [100]
            real_read = capture.pipe_read
            def read_then_advance(*args):
                result = real_read(*args)
                if result == b'\n':
                    observed[0] = 200
                return result
            with os.fdopen(reader, 'rb') as stream, mock.patch.object(capture, 'pipe_read', side_effect=read_then_advance):
                if future:
                    with self.assertRaises(backup.Failure):
                        capture.header_from(stream, __import__('time').monotonic() + 1, lambda: observed[0])
                else:
                    _, timestamp = capture.header_from(stream, __import__('time').monotonic() + 1, lambda: observed[0])
                    self.assertEqual(timestamp, 200)

    def test_media_index_namespace_paths_and_duplicate_entries_are_denied(self):
        for key in ('../escape', 'local/../escape', 'removed//x', '/local/x', 'other/x', 'local/x\\y'):
            self.assertFalse(capture.safe_media_key(key))
        self.assertTrue(capture.safe_media_key('local/support/one'))
        for kind in (tarfile.SYMTYPE, tarfile.LNKTYPE, tarfile.REGTYPE):
            bad = self.root / 'bad-media.tar'
            with tarfile.open(bad, 'w') as archive:
                item = tarfile.TarInfo('objects/local/support/one')
                item.type = kind
                item.linkname = '/outside'
                archive.addfile(item)
                if kind == tarfile.REGTYPE:
                    archive.addfile(item)  # duplicate key, rejected before index
            with self.assertRaises(backup.Failure):
                capture.inspect_media(bad, 2)
        reader, writer = os.pipe()
        os.write(writer, b'{}\n')
        os.close(writer)
        with os.fdopen(reader, 'rb') as stream, self.assertRaises(backup.Failure):
            capture.header_from(stream, __import__('time').monotonic() + 1, lambda: 1)


if __name__ == '__main__':
    unittest.main()
