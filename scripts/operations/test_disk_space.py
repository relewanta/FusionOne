"""Pure safety tests: never access Docker, registry, network, or user files."""
import importlib.util
from pathlib import Path
import unittest

spec = importlib.util.spec_from_file_location('disk_guard', Path(__file__).with_name('disk_space.py'))
guard = importlib.util.module_from_spec(spec)
spec.loader.exec_module(guard)


class DiskSafetyTests(unittest.TestCase):
    def test_current_owner_disk_targets_and_cache_bound(self):
        self.assertEqual(guard.POLICY['min_free_bytes'], 2*1024**3)
        self.assertEqual(guard.POLICY['warning_free_bytes'], 3*1024**3)
        self.assertEqual(guard.POLICY['target_free_bytes'], 5*1024**3)
        self.assertEqual(guard.POLICY['max_owned_cache_bytes'], 4*1024**3)

    def test_cleanup_target_does_not_replace_approved_admission_minimum(self):
        from unittest.mock import patch
        from types import SimpleNamespace
        gib = 1024**3
        for free, status, reached in [(2*gib-1, 'LOW_SPACE', False), (2*gib, 'PASS', False), (5*gib//2, 'PASS', False), (3*gib, 'PASS', True)]:
            with self.subTest(free=free), patch.dict(guard.POLICY, {'min_free_bytes': 2*gib, 'target_free_bytes': 3*gib}), patch.object(guard, 'free_bytes', return_value=free), patch.object(guard, 'history', return_value=[]), patch.object(guard, 'cache_records', return_value=[]), patch.object(guard, 'docker', return_value=SimpleNamespace(stdout=b'', returncode=0)):
                report = guard.cleanup({'stages': {}, 'images': {}, 'cache': {}})
                self.assertEqual(report['status'], status)
                self.assertEqual(report['target_reached'], reached)
                self.assertEqual(report['deleted'], [])
                self.assertEqual(report['cache_prune_attempts'], [])

    def test_units_are_exact_and_unknown_format_fails_closed(self):
        self.assertEqual(guard.bytes_size('1.415GB'), 1415000000)
        self.assertEqual(guard.bytes_size('1.5GiB'), 1610612736)
        for v in ['unknown', '-1GB', '2 secrets']:
            with self.assertRaises(guard.Refused): guard.bytes_size(v)

    def test_free_space_uses_smallest_workspace_or_storage_filesystem(self):
        from unittest.mock import patch
        values = {str(guard.ROOT): 9, '/var/lib/docker': 7, '/var/lib/containerd': 5}
        def statvfs(path):
            return type('FS', (), {'f_bavail': values[str(path)], 'f_frsize': 1024})()
        with patch.object(guard.os, 'statvfs', side_effect=statvfs):
            self.assertEqual(guard.free_bytes(), 5*1024)

    def test_running_and_unknown_build_status_deny_cleanup(self):
        self.assertTrue(guard.no_active_builds([{'status': 'Completed'}, {'status': 'Failed'}]))
        for status in ['Running', 'InProgress', 'Pending', 'future-status', None]:
            self.assertFalse(guard.no_active_builds([{'status': status}]))

    def test_image_requires_exact_identity_project_stage_and_only_owned_tags(self):
        image = {'Id': 'sha256:fixture', 'Config': {'Labels': {'fusion.project': guard.PROJECT, 'fusion.package': 'P013'}}, 'RepoTags': ['fusion-p013-check:local']}
        record = {'id': 'sha256:fixture', 'stage': 'P013'}
        self.assertTrue(guard.image_owned(image, record, 'P013'))
        for key, val in [('Id', 'sha256:different'), ('RepoTags', ['production:latest']), ('RepoTags', ['fusion-p013-check:local', 'other:keep']), ('RepoTags', [])]:
            altered = dict(image);altered[key] = val
            self.assertFalse(guard.image_owned(altered, record, 'P013'))
        self.assertFalse(guard.image_owned(image, record, 'OTHER'))
        altered = dict(image);altered['Config'] = {'Labels': {'fusion.package': 'P013'}}
        self.assertFalse(guard.image_owned(altered, record, 'P013'))

    def test_release_and_rollback_images_are_pinned_from_project_cleanup(self):
        image = {'Id': 'sha256:release', 'Config': {'Labels': {'fusion.project': guard.PROJECT, 'fusion.package': 'R1-Release'}}, 'RepoTags': ['fusion-r1-release-backend:local']}
        record = {'id': 'sha256:release', 'stage': 'R1-Release'}
        self.assertTrue(guard.image_owned(image, record, 'R1-Release'))
        self.assertFalse(guard.image_gc_eligible('fusion-r1-release-backend:local', image, record, 'R1-Release', set(), []))
        self.assertFalse(guard.image_gc_eligible('fusion-r1-rollback-backend:local', image, record, 'R1-Release', set(), []))
        self.assertTrue(guard.image_gc_eligible('fusion-r1-test-backend:local', {**image, 'RepoTags':['fusion-r1-test-backend:local']}, record, 'R1-Release', set(), []))

    def test_cache_excludes_active_shared_unknown_and_useful_mounts(self):
        ident = 'a'*25
        row = {'ID': ident, 'Reclaimable': True, 'Shared': False, 'Type': 'regular'}
        record = {'id': ident, 'stage': 'P013'}
        stages = {'P013': {'finished': True}}
        self.assertTrue(guard.cache_eligible(row, record, stages))
        for key, val in [('ID', 'b'*25), ('Reclaimable', False), ('Shared', True), ('Type', 'exec.cachemount')]:
            changed = dict(row);changed[key] = val
            self.assertFalse(guard.cache_eligible(changed, record, stages))
        self.assertFalse(guard.cache_eligible(row, record, {}))
        self.assertFalse(guard.cache_eligible(row, record, {'P013': {'finished': False}}))

    def test_stopped_containers_require_proven_project_stage_and_no_mounts(self):
        value = {'Config': {'Labels': {'fusion.project': guard.PROJECT, 'fusion.package': 'P013'}}, 'State': {'Running': False, 'Status': 'exited'}, 'Mounts': [], 'Name': '/fusion-p013-own'}
        stages = {'P013': {'finished': True}}
        self.assertTrue(guard.container_eligible(value, stages))
        for key, val in [('State', {'Running': True, 'Status': 'running'}), ('State', {}), ('Mounts', [{'Type': 'volume'}]), ('Name', '/unrelated'), ('Config', {'Labels': {}})]:
            changed = dict(value);changed[key] = val
            self.assertFalse(guard.container_eligible(changed, stages))
        self.assertFalse(guard.container_eligible(value, {}))

    def test_database_and_redis_service_containers_are_never_gc_targets(self):
        stages = {'P013': {'finished': True}}
        for name, image, role in [('/fusion-p013-postgres', 'fusion-p012-postgres:local', ''), ('/fusion-p013-redis', 'redis:7-alpine', ''), ('/fusion-db-own', 'custom:local', 'database')]:
            value = {'Config': {'Labels': {'fusion.project': guard.PROJECT, 'fusion.package': 'P013', 'fusion.role': role}, 'Image': image}, 'State': {'Running': False, 'Status': 'exited'}, 'Mounts': [], 'Name': name}
            self.assertFalse(guard.container_eligible(value, stages))

    def test_concurrent_or_unattributed_build_never_grants_cache_ownership(self):
        before = {'old'}
        own = [{'ref': 'old', 'status': 'Completed'}, {'ref': 'own', 'status': 'Completed'}]
        self.assertTrue(guard.cache_attribution(before, own, {'own'}))
        self.assertFalse(guard.cache_attribution(before, own, set()))
        self.assertFalse(guard.cache_attribution(before, own + [{'ref': 'other', 'status': 'Completed'}], {'own'}))
        self.assertFalse(guard.cache_attribution(before, [{'ref': 'own', 'status': 'Running'}], {'own'}))

    def test_prune_is_always_exact_id_and_has_inuse_shared_mount_exclusions(self):
        ident = 'a'*25
        args = guard.cache_prune_args(ident)
        for value in ['id='+ident, 'inuse!=true', 'shared!=true', 'type!=exec.cachemount']:
            self.assertIn(value, args)
        self.assertNotIn('--all', args)
        for invalid in ['', '*', 'a,b', 'x; rm', 'ID=other']:
            with self.assertRaises(guard.Refused): guard.cache_prune_args(invalid)

    def test_runtime_only_admission_keeps_build_floor_and_cleanup_target(self):
        from unittest.mock import patch
        mib = 1024**2
        with patch.dict(guard.POLICY, {'min_free_bytes': 2048*mib, 'target_free_bytes': 3072*mib}):
            for free in [512*mib, 1024*mib, 2048*mib-1]:
                report = {'status': 'LOW_SPACE', 'free_after_bytes': free}
                self.assertEqual(guard.stage_admission(report, True)['admission_min_free_bytes'], 512*mib)
                with self.assertRaises(guard.Refused):guard.stage_admission(report, False)
            for report in [{'status':'LOW_SPACE','free_after_bytes':512*mib-1}, {'status':'SKIPPED','free_after_bytes':4096*mib}]:
                with self.assertRaises(guard.Refused):guard.stage_admission(report, True)
            self.assertEqual(guard.POLICY['target_free_bytes'], 3072*mib)
            self.assertEqual(guard.stage_admission({'status':'PASS','free_after_bytes':2048*mib})['admission_min_free_bytes'], 2048*mib)

    def test_runtime_only_refuses_managed_build_before_metadata_access(self):
        from unittest.mock import patch
        with patch.dict(guard.os.environ, {'FUSION_SPACE_RUNTIME_ONLY':'1'}, clear=True):
            with self.assertRaisesRegex(guard.Refused, 'runtime_only_stage_cannot_build'):
                guard.managed_build_args(['build'])

    def test_build_requires_wrapper(self):
        from unittest.mock import patch
        with patch.dict(guard.os.environ, {}, clear=True):
            with self.assertRaises(guard.Refused):guard.managed_build_args(['build'])


if __name__ == '__main__':
    unittest.main()
