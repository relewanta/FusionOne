import contextlib
import http.client
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
from pathlib import Path
import tempfile
import threading
import unittest

import fusion_backup as backup
import operational_probe as probe

ROOT = Path(__file__).resolve().parents[2]


class OperationalProbeTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory(prefix='p121-')
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.receipt = self.root / 'status.json'
        self.project = 'a' * 32

    @contextlib.contextmanager
    def server(self, handler):
        server = HTTPServer(('127.0.0.1', 0), handler)
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            yield server.server_port
        finally:
            server.shutdown()
            thread.join(3)
            server.server_close()
            self.assertFalse(thread.is_alive())

    def options(self, **overrides):
        return dict(backup_status=self.receipt, project_id=self.project, backup_max_age=100, now=1000) | overrides

    def write(self, at=900, remote=True):
        backup.write_backup_status(self.receipt, self.project, at, remote_ack=remote)

    def test_ack_receipt_exact_boundary_refresh_and_no_project_path_labels(self):
        self.write()
        self.assertEqual(self.receipt.stat().st_mode & 0o777, 0o600)
        text = probe.sample(**self.options())
        self.assertIn('fusion_backup_age_seconds 100\n', text)
        self.assertIn('fusion_backup_max_age_seconds 100\n', text)
        for secret in (self.project, str(self.root), 'remote_ack', '{'):
            self.assertNotIn(secret, text)
        age = float(probe.sample(**self.options(now=1000.001)).splitlines()[0].split()[1])
        self.assertAlmostEqual(age, 100.001)
        self.assertGreater(age, 100, 'threshold crossing survives float serialization')
        self.write(at=1000)
        self.assertIn('fusion_backup_age_seconds 0\n', probe.sample(**self.options()))
        with self.assertRaises(backup.Failure):
            self.write(at=999)
        self.assertIn('fusion_backup_age_seconds 0\n', probe.sample(**self.options()))

    def test_missing_local_only_future_mismatched_and_malformed_are_unknown(self):
        self.assertEqual(probe.sample(**self.options()), '')
        self.write(remote=False)
        self.assertEqual(probe.sample(**self.options()), '')
        self.write(at=1001)
        self.assertEqual(probe.sample(**self.options()), '')
        self.assertEqual(probe.sample(**self.options(now=1002, project_id='b' * 32)), '')
        for value in ('[]', 'null', '{"completed_at": 900}', 'x', 'NaN'):
            self.receipt.write_text(value)
            self.assertEqual(probe.sample(**self.options()), '')

    def test_foreign_insecure_symlink_and_oversized_receipts_are_not_overwritten(self):
        self.write()
        original = self.receipt.read_bytes()
        with self.assertRaises(backup.Failure):
            backup.write_backup_status(self.receipt, 'b' * 32, 1000, remote_ack=True)
        self.assertEqual(self.receipt.read_bytes(), original)
        self.receipt.chmod(0o644)
        self.assertEqual(probe.sample(**self.options()), '')
        with self.assertRaises(backup.Failure):
            self.write(at=1000)
        self.receipt.chmod(0o600)
        self.receipt.unlink()
        target = self.root / 'private-other'
        target.write_bytes(original)
        self.receipt.symlink_to(target)
        self.assertEqual(probe.sample(**self.options()), '')
        with self.assertRaises(backup.Failure):
            self.write(at=1000)
        self.assertEqual(target.read_bytes(), original)
        self.receipt.unlink()
        self.receipt.write_bytes(b'x' * 4097)
        self.receipt.chmod(0o600)
        self.assertEqual(probe.sample(**self.options()), '')
        with self.assertRaises(backup.Failure):
            self.write(at=1000)

    def test_invalid_or_missing_budgets_and_no_configuration_emit_no_fake_health(self):
        self.write()
        self.assertEqual(probe.sample(), '')
        for budget in (None, 0, -1, float('inf'), float('nan'), True):
            self.assertEqual(probe.sample(**self.options(backup_max_age=budget)), '')
            self.assertEqual(probe.sample(disk_path=self.root, disk_reserve=budget), '')

    def test_actual_filesystem_measurement_preserves_bytes_without_rounding(self):
        fs = os.statvfs(self.root)
        text = probe.sample(disk_path=self.root, disk_reserve=3221225473)
        actual = int(next(line.split()[1] for line in text.splitlines() if line.startswith('fusion_disk_available_bytes ')))
        self.assertLessEqual(abs(actual - fs.f_bavail * fs.f_frsize), 4 * 1024 * 1024)
        self.assertIn('fusion_disk_reserve_bytes 3221225473\n', text)
        self.assertEqual(probe.sample(disk_path=self.root / 'missing', disk_reserve=1), '')

    def test_real_loopback_http_success_failure_redirect_and_invalid_configuration(self):
        seen = []
        class Endpoint(BaseHTTPRequestHandler):
            def log_message(self, *_): pass
            def do_GET(self):
                seen.append(self.path)
                self.send_response(200 if self.path == '/healthz' else 302)
                self.send_header('Location', 'http://192.0.2.1/forbidden')
                self.end_headers()
        with self.server(Endpoint) as port:
            url = f'http://127.0.0.1:{port}'
            self.assertEqual(probe.sample(http_url=url + '/healthz'), 'fusion_http_probe_success 1\n')
            self.assertEqual(probe.sample(http_url=url + '/readyz'), 'fusion_http_probe_success 0\n')
            for invalid in ('http://example.invalid/healthz', url + '/private', url + '/healthz?secret=test', url.replace('http:', 'https:') + '/healthz'):
                self.assertEqual(probe.sample(http_url=invalid), '')
            self.assertEqual(seen, ['/healthz', '/readyz'])
        self.assertEqual(probe.sample(http_url=url + '/healthz'), 'fusion_http_probe_success 0\n')

    def test_actual_private_exporter_auth_sources_and_no_logging_of_token(self):
        self.write()
        token = b'synthetic-private-p121-token-0123456789'
        with self.server(probe.handler(token, self.options())) as port:
            def get(path, auth=None):
                client = http.client.HTTPConnection('127.0.0.1', port, timeout=2)
                headers = {} if auth is None else {'Authorization': auth}
                client.request('GET', path, headers=headers)
                response = client.getresponse()
                raw = response.read().decode()
                client.close()
                return response, raw
            self.assertEqual(get('/metrics')[0].status, 401)
            self.assertEqual(get('/metrics', 'Bearer wrong')[0].status, 401)
            self.assertEqual(get('/metrics', token.decode())[0].status, 401)
            self.assertEqual(get('/other', 'Bearer ' + token.decode())[0].status, 404)
            response, raw = get('/metrics', 'Bearer ' + token.decode())
            self.assertEqual(response.status, 200)
            self.assertEqual(response.getheader('Cache-Control'), 'no-store')
            self.assertIn('fusion_backup_age_seconds 100\n', raw)
            self.assertNotIn(token.decode(), raw)
            self.receipt.unlink()
            response, raw = get('/metrics', 'Bearer ' + token.decode())
            self.assertEqual(response.status, 200)
            self.assertEqual(raw, '', 'unknown source remains absent for alerting')

    def test_exporter_refuses_missing_short_and_control_tokens(self):
        for value in (None, b'', b'a' * 31, b'a' * 32 + b'\n', b'a' * 4097):
            with self.assertRaises(ValueError):
                probe.handler(value, {})

    def test_ack_writer_failure_preserves_previous_success_and_temp_cleanup(self):
        self.write()
        before = self.receipt.read_bytes()
        # Failure before atomic replacement cannot refresh a successful receipt.
        with self.assertRaises(backup.Failure):
            self.write(at=float('nan'))
        self.assertEqual(self.receipt.read_bytes(), before)
        self.assertEqual(list(self.root.glob('.fusion-status-*')), [])


if __name__ == '__main__':
    unittest.main()
