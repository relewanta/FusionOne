#!/usr/bin/env python3
"""Explicit online backup command; nothing is installed or enabled by import."""
import argparse
import json
import os
from pathlib import Path
import selectors
import signal
import subprocess
import sys
import time

import fusion_backup as backup
from online_backup_capture import capture_and_publish, require
from online_compose_adapter import ComposeAdapter
from operational_probe import private_bytes
from remnawave_backup_inventory import validate as validate_inventory


def transfer_hook(path, timeout):
    path = Path(path).absolute()
    require(not path.is_symlink() and path.is_file() and path.stat().st_uid == os.geteuid() and path.stat().st_mode & 0o077 == 0 and path.stat().st_mode & 0o100, 'Private owned executable transfer hook required.')
    require(isinstance(timeout, int) and not isinstance(timeout, bool) and 1 <= timeout <= 21600, 'Explicit transfer timeout required.')
    def send(folder, digest):
        # The hook sees ciphertext only. No encryption private key or DB DSN is
        # passed in arguments. Its ACK is a transport receipt, not gate proof.
        process = subprocess.Popen([str(path), str(folder), digest], stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE, start_new_session=True)
        deadline = time.monotonic() + timeout
        buffers = {process.stdout: bytearray(), process.stderr: bytearray()}
        try:
            with selectors.DefaultSelector() as selected:
                for pipe in buffers:
                    selected.register(pipe, selectors.EVENT_READ)
                while selected.get_map():
                    left = deadline - time.monotonic()
                    require(left > 0, 'Encrypted transfer hook timed out.')
                    events = selected.select(left)
                    require(events, 'Encrypted transfer hook timed out.')
                    for key, _ in events:
                        chunk = os.read(key.fileobj.fileno(), 4097 - len(buffers[key.fileobj]))
                        if not chunk:
                            selected.unregister(key.fileobj)
                            continue
                        buffers[key.fileobj].extend(chunk)
                        require(len(buffers[key.fileobj]) <= 4096, 'Encrypted transfer hook output exceeds limit.')
            require(process.wait(timeout=max(0.001, deadline - time.monotonic())) == 0, 'Encrypted transfer hook failed.')
            try:
                return json.loads(buffers[process.stdout])
            except (ValueError, TypeError):
                raise backup.Failure('Invalid encrypted transfer acknowledgement.') from None
        finally:
            if process.poll() is None:
                os.killpg(process.pid, signal.SIGTERM)
                try:
                    process.wait(timeout=2)
                except subprocess.TimeoutExpired:
                    os.killpg(process.pid, signal.SIGKILL)
                    process.wait(timeout=2)
            process.stdout.close()
            process.stderr.close()
    return send


def execute(args, *, adapter_factory=ComposeAdapter):
    # Read private credentials without echoing content or changing global env.
    raw = private_bytes(args.backup_dsn_file)
    dsn = raw.decode().strip()
    require(dsn and '\n' not in dsn and '\r' not in dsn, 'Exact private backup DSN file required.')
    # The independent inventory stays separate; this validates its completeness,
    # never treats it as external proof or conflates it with the Fusion dump.
    inventory = json.loads(private_bytes(args.remnawave_inventory, limit=1024*1024))
    validate_inventory(inventory, fusion_instance=args.project_id, now=time.time())
    base = adapter_factory(args.project_dir, args.candidate, dsn, files=args.compose_file)
    class InventoryBoundAdapter:
        cwd, env = base.cwd, base.env
        helper_command, dump_command = base.helper_command, base.dump_command
        def binding(self):
            return base.binding() | {'independent_remnawave_inventory': inventory, 'independent_remnawave_proof': 'UNVERIFIED'}
    adapter = InventoryBoundAdapter()
    send = transfer_hook(args.transfer_hook, args.transfer_timeout)
    return capture_and_publish(adapter, args.project_dir, args.dest, project_id=args.project_id, recipient=args.recipient, timeout=args.timeout, max_bytes=args.max_bytes, min_free_bytes=args.min_free_bytes, keep=args.keep, transfer=send, status_file=args.status_file)


def parser():
    result = argparse.ArgumentParser(description='Opt-in bounded online Fusion backup; explicit verified bindings required.')
    for name in ('project-dir', 'candidate', 'backup-dsn-file', 'dest', 'remnawave-inventory', 'transfer-hook', 'status-file'):
        result.add_argument('--'+name, type=Path, required=True)
    for name in ('project-id', 'recipient'):
        result.add_argument('--'+name, required=True)
    for name in ('timeout', 'max-bytes', 'min-free-bytes', 'keep', 'transfer-timeout'):
        result.add_argument('--'+name, type=int, required=True)
    result.add_argument('--compose-file', action='append')
    return result


if __name__ == '__main__':
    try:
        execute(parser().parse_args())
    except Exception:
        # DSNs/provider output/configuration stay private even on malformed input.
        print('Online backup failed; no new successful freshness receipt is implied. Check private configuration, verified artifact/roles and transfer hook.', file=sys.stderr)
        sys.exit(1)
