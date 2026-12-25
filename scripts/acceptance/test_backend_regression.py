import json
import unittest
from backend_regression import required_tests, verify


class RegressionReceipts(unittest.TestCase):
    def test_current_manifest_has_unique_selection(self):
        self.assertEqual(len(required_tests()), 54)

    def test_complete_receipts_allow_subtests(self):
        raw = '\n'.join(json.dumps(e) for e in [
            {'Action': 'pass', 'Test': 'TestA/sub'},
            {'Action': 'pass', 'Test': 'TestA'}, {'Action': 'pass'}])
        self.assertEqual(verify(raw, ['TestA'])['status'], 'PASS')

    def test_package_pass_does_not_replace_missing_test(self):
        with self.assertRaises(ValueError):
            verify('{"Action":"pass"}', ['TestA'])

    def test_skip_or_failure_denied_even_with_pass_receipt(self):
        for action in ['fail', 'skip']:
            with self.subTest(action=action), self.assertRaises(ValueError):
                verify(json.dumps({'Action': 'pass', 'Test': 'TestA'}) + '\n' +
                       json.dumps({'Action': action, 'Test': 'TestA/sub'}), ['TestA'])
