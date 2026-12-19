#!/usr/bin/env python3
"""Project-only test resource lifecycle and ID-filtered BuildKit GC.

No system/image/builder-wide prune, no volumes, no daemon reconfiguration,
no manual access to Docker/containerd storage. Run every new test stage through
this wrapper; finish releases its image pins only after dependent checks end.
"""
import argparse
import contextlib
import decimal
import fcntl
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import sys
import time
import uuid

ROOT = Path(__file__).resolve().parents[2]
STATE = ROOT / '.fusion-test-space'
POLICY = json.loads(Path(__file__).with_name('disk-policy.json').read_text())
PROJECT = POLICY['project_label']
SAFE_ID = re.compile(r'^[a-z0-9]{12,64}$')
SAFE_STAGE = re.compile(r'^[A-Za-z0-9][A-Za-z0-9_.-]{0,47}$')
SAFE_IMAGE = re.compile(r'^fusion-[a-z0-9][a-z0-9_.-]*:[a-z0-9][a-z0-9_.-]*$')


class Refused(Exception):
    pass


def check(condition, reason):
    if not condition:
        raise Refused(reason)


def docker(*args, check_result=True):
    env = dict(os.environ)
    for key in ['DOCKER_HOST', 'DOCKER_CONTEXT', 'DOCKER_TLS', 'DOCKER_TLS_VERIFY', 'DOCKER_CERT_PATH']:
        env.pop(key, None)
    result = subprocess.run(['docker', '--host=unix:///var/run/docker.sock', *args], env=env,
                            stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=60)
    check(not check_result or result.returncode == 0, 'docker_query_or_scoped_action_failed')
    return result


def json_lines(raw):
    return [json.loads(line) for line in raw.splitlines() if line.strip()]


def cache_records():
    return json_lines(docker('buildx', 'du', '--builder', POLICY['builder'], '--format', 'json').stdout)


def history():
    return json_lines(docker('buildx', 'history', 'ls', '--builder', POLICY['builder'], '--format', 'json').stdout)


def no_active_builds(rows):
    # Unknown statuses fail closed. Failed/canceled builds are completed, too.
    return all(row.get('status') in ['Completed', 'Failed', 'Canceled', 'Cancelled', 'Error'] for row in rows)


def free_bytes():
    paths = [ROOT, *map(Path, POLICY['storage_filesystem_paths'])]
    return min(os.statvfs(path).f_bavail * os.statvfs(path).f_frsize for path in paths)


def bytes_size(value):
    if isinstance(value, int):
        return max(0, value)
    match = re.fullmatch(r'([0-9.]+)\s*(B|kB|MB|GB|TB|KiB|MiB|GiB)', str(value))
    check(match is not None, 'unknown_cache_size_format')
    factor = {'B': 1, 'kB': 1000, 'MB': 10**6, 'GB': 10**9, 'TB': 10**12, 'KiB': 1024, 'MiB': 1024**2, 'GiB': 1024**3}[match[2]]
    return int(decimal.Decimal(match[1]) * factor)


@contextlib.contextmanager
def registry():
    STATE.mkdir(mode=0o700, exist_ok=True)
    info = STATE.lstat()
    check(stat.S_ISDIR(info.st_mode) and info.st_uid == os.geteuid() and not info.st_mode & 0o077, 'unsafe_state_directory')
    fd = os.open(STATE / 'lock', os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW, 0o600)
    try:
        try:
            fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise Refused('another_project_stage_or_cleanup_is_active')
        path = STATE / 'registry.json'
        if path.exists():
            check(not path.is_symlink() and path.stat().st_size <= 4*1024**2, 'unsafe_registry')
            state = json.loads(path.read_text())
        else:
            state = {'schema_version': 1, 'project': PROJECT, 'images': {}, 'cache': {}, 'stages': {}}
        identity = json.loads(docker('info', '--format', '{{json .ID}}').stdout)
        check(state.get('project') == PROJECT and state.get('daemon_id', identity) == identity, 'registry_daemon_or_project_mismatch')
        state['daemon_id'] = identity
        try:
            yield state
        finally:
            temporary = STATE / ('registry-' + uuid.uuid4().hex + '.json')
            with temporary.open('x') as stream:
                os.chmod(temporary, 0o600)
                json.dump(state, stream, indent=2)
                stream.write('\n')
            os.replace(temporary, path)
    finally:
        os.close(fd)


def image_owned(value, record, stage):
    labels = value.get('Config', {}).get('Labels') or {}
    tags = value.get('RepoTags') or []
    return (value.get('Id') == record.get('id') and labels.get('fusion.package') == stage
            and labels.get('fusion.project') == PROJECT
            and bool(tags) and all(SAFE_IMAGE.fullmatch(tag) for tag in tags)
            and not any(tag in POLICY['protected_images'] for tag in tags))


def image_gc_eligible(name, value, record, stage, used_image_ids, builds):
    return (name not in POLICY.get('pinned_images', [])
            and image_owned(value, record, stage)
            and value.get('Id') not in used_image_ids
            and no_active_builds(builds))


def container_eligible(value, stages):
    labels = value.get('Config', {}).get('Labels') or {}
    return (labels.get('fusion.project') == PROJECT
            and stages.get(labels.get('fusion.package'), {}).get('finished') is True
            and value.get('State', {}).get('Running') is False
            and value.get('State', {}).get('Status') in ['created', 'exited', 'dead']
            and value.get('Mounts') == [] and value.get('Name', '').startswith('/fusion-')
            and labels.get('fusion.role') not in ['postgres', 'redis', 'database', 'cache']
            and not re.search(r'(?:^|[-_/])(postgres|redis|database)(?:[-_/:]|$)', value.get('Name', '') + '/' + value.get('Config', {}).get('Image', ''), re.I))


def cache_attribution(history_before, after_history, metadata_refs):
    new_refs = {r['ref'] for r in after_history} - history_before
    return bool(metadata_refs) and new_refs == metadata_refs and no_active_builds(after_history)


def cache_eligible(row, record, stages):
    return (row.get('ID') == record.get('id') and SAFE_ID.fullmatch(row.get('ID', '')) is not None
            and row.get('Reclaimable') is True and row.get('Shared') is False
            and row.get('Type') not in POLICY['preserve_cache_types']
            and stages.get(record.get('stage'), {}).get('finished') is True)


def cache_prune_args(record_id):
    check(SAFE_ID.fullmatch(record_id) is not None, 'invalid_cache_id')
    return ['buildx', 'prune', '--builder', POLICY['builder'], '--force', '--filter', 'id=' + record_id,
            '--filter', 'inuse!=true', '--filter', 'shared!=true', '--filter', 'type!=exec.cachemount',
            '--max-used-space=1', '--reserved-space=0']


def cleanup(state, force_stage=None):
    before = free_bytes()
    target = max(POLICY['min_free_bytes'], POLICY.get('target_free_bytes', POLICY['min_free_bytes']))
    warning = POLICY.get('warning_free_bytes', POLICY['min_free_bytes'])
    report = {'free_before_bytes': before, 'min_free_bytes': POLICY['min_free_bytes'], 'warning_free_bytes': warning,
              'target_free_bytes': target, 'warning_at_start': before < warning,
              'deleted': [], 'skipped': [], 'cache_prune_attempts': []}
    if not no_active_builds(history()):
        report.update(status='SKIPPED', reason='active_or_unknown_build_status')
        report['free_after_bytes'] = free_bytes()
        report['freed_bytes'] = 0
        return report
    # Never stop a running container, even our own. Exited containers require
    # exact project/stage labels and names; no volume-removal flags are used.
    ids = docker('ps', '-aq', '--filter', 'label=fusion.project=' + PROJECT).stdout.decode().split()
    for ident in ids:
        value = json.loads(docker('inspect', ident).stdout)[0]
        labels = value.get('Config', {}).get('Labels') or {}
        stage = labels.get('fusion.package')
        if not container_eligible(value, state['stages']):
            continue
        if not no_active_builds(history()):
            report['skipped'].append('concurrent_build_detected')
            break
        result = docker('rm', ident, check_result=False)
        if result.returncode == 0:
            report['deleted'].append({'container_id': ident, 'stage': stage})
    container_ids = docker('ps', '-aq', '--no-trunc').stdout.decode().split()
    used = set()
    if container_ids:
        used = set(docker('inspect', '--format', '{{.Image}}', *container_ids).stdout.decode().splitlines())
    for name, record in list(state['images'].items()):
        if not state['stages'].get(record['stage'], {}).get('finished'):
            continue
        result = docker('image', 'inspect', name, check_result=False)
        if result.returncode:
            continue
        value = json.loads(result.stdout)[0]
        if not image_gc_eligible(name, value, record, record['stage'], used, history()):
            report['skipped'].append('image_in_use_protected_changed_or_unowned:' + name)
            continue
        # No force: Engine also guards races with containers. Remove one owned
        # tag, never an arbitrary ID or another alias pointing to the same image.
        result = docker('image', 'rm', name, check_result=False)
        if result.returncode == 0:
            report['deleted'].append({'image': name, 'id': record['id']})
            del state['images'][name]
    rows = {row['ID']: row for row in cache_records()}
    owned_size = sum(bytes_size(rows[key]['Size']) for key in state['cache'] if key in rows)
    pressure = free_bytes() < target or owned_size > POLICY['max_owned_cache_bytes']
    now = time.time()
    for ident, record in sorted(list(state['cache'].items()), key=lambda item: item[1]['observed_at']):
        row = rows.get(ident)
        if row is None:
            del state['cache'][ident]
            continue
        stale = now - record['observed_at'] >= POLICY['cache_keep_seconds']
        if not (pressure or stale or record['stage'] == force_stage) or not cache_eligible(row, record, state['stages']):
            continue
        if not no_active_builds(history()):
            report['skipped'].append('concurrent_build_detected')
            break
        # Eligibility rechecked immediately; BuildKit itself excludes in-use
        # leases. Only this exact, proven record ID can match the filter.
        latest = {r['ID']: r for r in cache_records()}.get(ident)
        if latest is None or not cache_eligible(latest, record, state['stages']):
            continue
        result = docker(*cache_prune_args(ident), check_result=False)
        current = {r['ID']: r for r in cache_records()}
        report['cache_prune_attempts'].append({'id': ident, 'exit_code': result.returncode, 'removed': ident not in current})
        if result.returncode == 0 and ident not in current:
            report['deleted'].append({'cache_id': ident, 'stage': record['stage']})
            del state['cache'][ident]
            owned_size -= bytes_size(row['Size'])
        pressure = free_bytes() < target or owned_size > POLICY['max_owned_cache_bytes']
    after = free_bytes()
    report.update(status='PASS' if after >= POLICY['min_free_bytes'] else 'LOW_SPACE', target_reached=after >= target,
                  warning_after=after < warning, free_after_bytes=after,
                  freed_bytes=max(0, after-before), net_free_change_bytes=after-before,
                  attribution='Observed filesystem delta; cache/image size sums are not reclaimed-byte guarantees',
                  owned_cache_bytes_estimate=owned_size, cache_gc_status=('PARTIAL' if any(not r['removed'] or r['exit_code'] for r in report['cache_prune_attempts']) else 'PASS' if report['cache_prune_attempts'] else 'NOT_NEEDED'), preserved='unknown/shared/in-use/cachemounts/pinned images/all volumes and working data')
    return report


def record_image(state, name, stage):
    check(SAFE_IMAGE.fullmatch(name) is not None, 'invalid_test_image_name')
    value = json.loads(docker('image', 'inspect', name).stdout)[0]
    record = {'id': value['Id'], 'stage': stage}
    check(image_owned(value, record, stage), 'image_ownership_not_proven_or_image_protected')
    state['images'][name] = record


def managed_build_args(args):
    """Called by a test controller for `docker build`; no global env/settings edits."""
    check(os.environ.get('FUSION_SPACE_RUNTIME_ONLY') != '1', 'runtime_only_stage_cannot_build')
    directory = os.environ.get('FUSION_SPACE_STAGE_DIR')
    stage = os.environ.get('FUSION_SPACE_STAGE')
    check(directory is not None and stage is not None and SAFE_STAGE.fullmatch(stage), 'test_build_requires_disk_space_wrapper')
    path = Path(directory).resolve()
    check(path.parent == STATE.resolve() and path.is_dir() and not Path(directory).is_symlink(), 'unsafe_stage_metadata_directory')
    metadata = path / (uuid.uuid4().hex + '.json')
    return [args[0], '--metadata-file', str(metadata), '--label', 'fusion.project=' + PROJECT, *args[1:]]


def stage_admission(report, runtime_only=False):
    # Matches p012/p208 prebuilt-runtime preflight: no compiler, PG on tmpfs.
    # Project default stages use the current owner-configured admission floor;
    # runtime-only remains a bounded no-build exception.
    minimum = 512*1024**2 if runtime_only else POLICY['min_free_bytes']
    allowed = report['status'] in (('PASS', 'LOW_SPACE') if runtime_only else ('PASS',))
    check(allowed and report['free_after_bytes'] >= minimum,
          'insufficient_free_space_or_concurrent_build_before_stage')
    return {'admission_kind': 'prebuilt_runtime_no_build' if runtime_only else 'build_default',
            'admission_min_free_bytes': minimum, 'admission_pass': True}


def run_stage(state, args):
    check(SAFE_STAGE.fullmatch(args.stage), 'invalid_stage')
    initial = cleanup(state)
    runtime_only = getattr(args, 'runtime_only', False)
    try:
        admission = stage_admission(initial, runtime_only)
    except Refused:
        initial['admission_pass'] = False
        emit(initial, args.report)
        raise
    initial.update(admission)
    emit(initial, args.report)
    check(no_active_builds(history()), 'another_build_is_active')
    before = {r['ID'] for r in cache_records()}
    history_before = {r['ref'] for r in history()}
    stage_dir = STATE / ('stage-' + uuid.uuid4().hex)
    stage_dir.mkdir(mode=0o700)
    state['stages'][args.stage] = {'finished': False, 'started_at': time.time()}
    env = dict(os.environ, FUSION_SPACE_STAGE_DIR=str(stage_dir), FUSION_SPACE_STAGE=args.stage,
               FUSION_SPACE_RUNTIME_ONLY='1' if runtime_only else '0')
    command = list(args.command)
    if command and command[0] == '--':
        command.pop(0)
    check(bool(command), 'missing_stage_command')
    code = 1
    try:
        code = subprocess.run(command, cwd=ROOT, env=env).returncode
    finally:
        after_history = history()
        refs = set()
        for p in stage_dir.glob('*.json'):
            check(p.is_file() and not p.is_symlink() and p.stat().st_size < 1024**2, 'unsafe_build_metadata')
            value = json.loads(p.read_text())
            if value.get('buildx.build.ref'):
                refs.add(value['buildx.build.ref'])
        # If any other build appeared, ownership of cache delta is ambiguous.
        # Keep everything unknown instead of attributing by a name substring.
        check(not runtime_only or (not refs and {r['ref'] for r in after_history} == history_before),
              'runtime_only_stage_build_history_changed')
        attributable = cache_attribution(history_before, after_history, refs)
        if attributable:
            for row in cache_records():
                if row['ID'] not in before and row['Type'] not in POLICY['preserve_cache_types'] and SAFE_ID.fullmatch(row['ID']):
                    state['cache'][row['ID']] = {'id': row['ID'], 'stage': args.stage, 'observed_at': time.time(), 'build_refs': sorted(refs)}
        for name in args.image:
            result = docker('image', 'inspect', name, check_result=False)
            if result.returncode == 0:
                record_image(state, name, args.stage)
        if args.release and code == 0:
            state['stages'][args.stage]['finished'] = True
        report = cleanup(state)
        report.update(admission)
        report.update(stage=args.stage, stage_free_before_bytes=initial['free_after_bytes'], command_exit_code=code, cache_ownership_attributed=attributable,
                      new_cache_records_tracked=sum(r['stage'] == args.stage for r in state['cache'].values()))
        emit(report, args.report)
        state['stages'][args.stage]['last_exit_code'] = code
    return code


def emit(report, path=None):
    if path:
        path.parent.mkdir(parents=True, exist_ok=True)
        with path.open('a') as stream:
            stream.write(json.dumps(report) + '\n')
    before = report.get('stage_free_before_bytes', report['free_before_bytes'])/1024**3
    after = report['free_after_bytes']/1024**3
    status = report['status'] + ('_MINIMUM_ONLY_TARGET_UNMET' if report['status'] == 'PASS' and report.get('target_reached') is False else '')
    print(f'Disk {status}: {before:.2f} → {after:.2f} GiB; deleted {len(report["deleted"])} resources; freed {report["freed_bytes"]/1024**2:.1f} MiB', flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--report', type=Path)
    sub = parser.add_subparsers(dest='action', required=True)
    run = sub.add_parser('run');run.add_argument('--stage', required=True);run.add_argument('--image', action='append', default=[]);run.add_argument('--release', action='store_true');run.add_argument('--runtime-only', action='store_true', help='prebuilt runtime/static checks only;512MiB floor; managed builds refused');run.add_argument('command', nargs=argparse.REMAINDER)
    finish = sub.add_parser('finish');finish.add_argument('--stage', required=True);finish.add_argument('--discard-stage-cache', action='store_true')
    sub.add_parser('check')
    args = parser.parse_args()
    try:
        with registry() as state:
            if args.action == 'run':
                return run_stage(state, args)
            if args.action == 'finish':
                check(args.stage in state['stages'], 'unknown_stage')
                state['stages'][args.stage]['finished'] = True
            emit(cleanup(state, args.stage if args.action == 'finish' and args.discard_stage_cache else None), args.report)
            return 0
    except Refused as error:
        print('Disk guard BLOCKED:', str(error), file=sys.stderr)
        return 2
    except Exception:
        # Do not dump Docker config, commands, metadata, env or exception bodies.
        print('Disk guard BLOCKED: unexpected control/inspection failure; no broad fallback cleanup', file=sys.stderr)
        return 2


if __name__ == '__main__':
    raise SystemExit(main())
