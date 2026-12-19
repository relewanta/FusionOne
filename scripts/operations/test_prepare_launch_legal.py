import hashlib
import unittest
from pathlib import Path

import prepare_launch_legal as prepare

DRAFT = Path(__file__).resolve().parents[2] / "internal/db/v1candidate/testdata/legal"


class PrepareLegalTest(unittest.TestCase):
    def test_canonical_json_escapes_html_and_separators(self):
        value = {"sample": "<&>\u2028\u2029"}
        self.assertEqual(prepare.go_json(value), b'{"sample":"\\u003c\\u0026\\u003e\\u2028\\u2029"}')

    def test_approved_manifest_and_each_document_are_bound(self):
        raw = (DRAFT / "edition.json").read_bytes()
        manifest = hashlib.sha256(raw).hexdigest()
        bundle, version = prepare.prepare(DRAFT, "fixture_approval", manifest)
        self.assertEqual(bundle["seller"]["approval_ref"], "fixture_approval")
        self.assertEqual(version, hashlib.sha256(prepare.go_json(bundle)).hexdigest())
        with self.assertRaises(ValueError):
            prepare.prepare(DRAFT, "fixture_approval", "0" * 64)
        with self.assertRaises(ValueError):
            prepare.prepare(DRAFT, "not an approval", manifest)


if __name__ == "__main__":
    unittest.main()
