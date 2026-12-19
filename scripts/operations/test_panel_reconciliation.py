import unittest
from panel_reconciliation import reconcile_owned


class PanelReconciliationTest(unittest.TestCase):
    def test_independent_panel_users_do_not_cause_mismatch(self):
        result = reconcile_owned(['owned-a'], ['owned-a', 'independent-b'], inventory_complete=True)
        self.assertEqual(result, {'linked_count': 1, 'missing_links': 0, 'ambiguous_links': 0, 'independent_panel_users': 1, 'result': 'MATCHED'})

    def test_missing_or_ambiguous_owned_link_is_not_matched(self):
        self.assertEqual(reconcile_owned(['a', 'b'], ['a', 'other'], inventory_complete=True)['result'], 'MISMATCH')
        self.assertEqual(reconcile_owned(['a'], ['a', 'a'], inventory_complete=True)['result'], 'MISMATCH')
        self.assertEqual(reconcile_owned(['a', 'a'], ['a'], inventory_complete=True)['result'], 'MISMATCH')

    def test_empty_links_are_not_evidence_and_incomplete_inventory_fails(self):
        result = reconcile_owned([], ['manual'], inventory_complete=True)
        self.assertEqual(result['result'], 'UNVERIFIED_NO_LINKS')
        self.assertEqual(result['independent_panel_users'], 1)
        with self.assertRaises(ValueError):
            reconcile_owned([], [], inventory_complete=False)
        with self.assertRaises(ValueError):
            reconcile_owned([''], ['a'], inventory_complete=True)


if __name__ == '__main__':
    unittest.main()
