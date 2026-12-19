#!/usr/bin/env python3
"""Opt-in private local host/backup telemetry. No production activation or defaults."""
import argparse
import hmac
import http.client
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import math
import os
from pathlib import Path
import stat
import time
from urllib.parse import urlsplit

FORMAT = 'fusion-backup-status-v1'


def private_bytes(path, limit=4096):
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, 'rb') as stream:
        info = os.fstat(stream.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_uid != os.geteuid() or info.st_mode & 0o077:
            raise ValueError('private regular source required')
        raw = stream.read(limit + 1)
        if len(raw) > limit:
            raise ValueError('source too large')
        return raw


def positive(value):
    return not isinstance(value, bool) and isinstance(value, (int, float)) and math.isfinite(value) and value > 0


def backup_measurements(path, project_id, now):
    raw = json.loads(private_bytes(path))
    if isinstance(raw, dict) and raw.get('format') == 'fusion-online-backup-status-v1':
        from online_backup_publication import validate_status
        import fusion_backup
        try:
            result = validate_status(raw, project_id, now)
        except fusion_backup.Failure as exc:
            raise ValueError('invalid online backup receipt') from exc
        return {'fusion_backup_age_seconds': result['snapshot_age_seconds'],
                'fusion_backup_snapshot_to_offhost_seconds': result['snapshot_to_offhost_seconds'],
                'fusion_backup_transfer_seconds': result['transfer_seconds']}
    if set(raw) != {'format', 'project_id', 'completed_at', 'remote_ack'} or raw['format'] != FORMAT or raw['project_id'] != project_id or raw['remote_ack'] is not True:
        raise ValueError('acknowledged backup source required')
    completed = raw['completed_at']
    if not positive(completed) or completed > now:
        raise ValueError('invalid backup clock')
    return {'fusion_backup_age_seconds': now - completed}


def backup_age(path, project_id, now):
    return backup_measurements(path, project_id, now)['fusion_backup_age_seconds']


def http_success(url):
    parsed = urlsplit(url)
    if parsed.scheme != 'http' or parsed.hostname != '127.0.0.1' or parsed.username or parsed.password or parsed.query or parsed.fragment or parsed.path not in ('/healthz', '/readyz') or not parsed.port:
        raise ValueError('explicit loopback health endpoint required')
    client = http.client.HTTPConnection('127.0.0.1', parsed.port, timeout=1)
    try:
        client.request('GET', parsed.path)
        response = client.getresponse()
        # No redirects, proxy, body, credentials or third-party requests.
        return int(response.status == 200)
    except (OSError, http.client.HTTPException):
        return 0
    finally:
        client.close()


def sample(*, backup_status=None, project_id=None, backup_max_age=None,
           disk_path=None, disk_reserve=None, http_url=None, now=None):
    now = time.time() if now is None else now
    values = {}
    if backup_status and project_id and positive(backup_max_age) and positive(now):
        try:
            values.update(backup_measurements(backup_status, project_id, now))
            values['fusion_backup_max_age_seconds'] = backup_max_age
        except (OSError, ValueError, TypeError):
            pass  # Required-source absence is alerted by the active monitoring rules.
    if disk_path and positive(disk_reserve):
        try:
            fs = os.statvfs(disk_path)
            values.update(fusion_disk_available_bytes=fs.f_bavail * fs.f_frsize, fusion_disk_reserve_bytes=disk_reserve)
        except (OSError, ValueError):
            pass
    if http_url:
        try:
            values['fusion_http_probe_success'] = http_success(http_url)
        except (ValueError, TypeError):
            pass
    return ''.join(f'{key} {value}\n' for key, value in sorted(values.items()))


def handler(token, options):
    if not isinstance(token, bytes) or len(token) < 32 or len(token) > 4096 or any(c in token for c in (b'\r', b'\n')):
        raise ValueError('dedicated private token required')

    class MetricsHandler(BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass

        def do_GET(self):
            if self.path != '/metrics':
                self.send_error(404)
                return
            supplied = self.headers.get('Authorization', '').encode('utf-8')
            if not hmac.compare_digest(supplied, b'Bearer ' + token):
                self.send_error(401)
                return
            raw = sample(**options).encode('ascii')
            self.send_response(200)
            self.send_header('Content-Type', 'text/plain; version=0.0.4; charset=utf-8')
            self.send_header('Cache-Control', 'no-store')
            self.send_header('Content-Length', str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

    return MetricsHandler


class BoundedServer(HTTPServer):
    def get_request(self):
        connection, address = super().get_request()
        connection.settimeout(2)
        return connection, address


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=['sample', 'serve'])
    parser.add_argument('--backup-status')
    parser.add_argument('--project-id')
    parser.add_argument('--backup-max-age', type=float)
    parser.add_argument('--disk-path')
    parser.add_argument('--disk-reserve', type=int)
    parser.add_argument('--http-url')
    parser.add_argument('--port', type=int)
    parser.add_argument('--token-file')
    args = parser.parse_args()
    options = {key: getattr(args, key) for key in ('backup_status', 'project_id', 'backup_max_age', 'disk_path', 'disk_reserve', 'http_url')}
    if args.action == 'sample':
        print(sample(**options), end='')
    else:
        if not args.port or not 1 <= args.port <= 65535 or not args.token_file:
            parser.error('serve requires explicit port and private token file')
        try:
            metrics = handler(private_bytes(args.token_file).strip(), options)
        except (OSError, ValueError):
            parser.error('private token source unavailable')
        with BoundedServer(('127.0.0.1', args.port), metrics) as server:
            server.serve_forever()


if __name__ == '__main__':
    main()
