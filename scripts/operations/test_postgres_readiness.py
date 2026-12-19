import unittest
from unittest import mock
import fusion_backup as backup

class PostgresReadinessTest(unittest.TestCase):
    def setUp(self):
        self.compose=mock.Mock()
        self.compose.database='target_not_created'
        self.compose.config={'services':{'db':{'environment':{'POSTGRES_DB':'bootstrap'}}}}
    def test_pg_forces_final_tcp_without_password_arguments(self):
        self.compose.exec.return_value=b'ok'
        self.assertEqual(backup.pg(self.compose,'psql',['-Atqc','SELECT 1']),b'ok')
        args=self.compose.exec.call_args.args[1]
        self.assertIn('-h 127.0.0.1',args[2]);self.assertIn('PGPASSWORD="$POSTGRES_PASSWORD"',args[2])
        self.assertEqual(args[5],'target_not_created')
    def test_wait_retries_error_and_false_sql_until_final_success(self):
        with mock.patch.object(backup,'pg',side_effect=[backup.Failure('private-child-output'),b'0',b'1\n']) as pg, mock.patch.object(backup.time,'sleep'):
            backup.wait_pg_tcp_sql(self.compose,timeout=2)
        self.assertEqual(pg.call_count,3)
        for call in pg.call_args_list:
            self.assertEqual(call.kwargs['database'],'bootstrap');self.assertGreater(call.kwargs['timeout'],0);self.assertLessEqual(call.kwargs['timeout'],2)
    def test_timeout_is_finite_sanitized_and_never_restores(self):
        with mock.patch.object(backup,'pg',side_effect=backup.Failure('private-token-child-output')) as pg, mock.patch.object(backup.time,'monotonic',side_effect=[0,0,0.2,0.3,0.5]), mock.patch.object(backup.time,'sleep'):
            with self.assertRaisesRegex(backup.Failure,'final TCP/SQL readiness') as result:backup.wait_pg_tcp_sql(self.compose,timeout=0.5)
        self.assertNotIn('private-token',str(result.exception));self.assertLessEqual(pg.call_count,2)
    def test_invalid_deadlines_fail_before_probe(self):
        for timeout in [0,-1,float('nan'),float('inf'),True,'90']:
            with self.subTest(timeout=str(timeout)), mock.patch.object(backup,'pg') as pg:
                with self.assertRaises(backup.Failure):backup.wait_pg_tcp_sql(self.compose,timeout=timeout)
                pg.assert_not_called()

if __name__=='__main__':unittest.main()
