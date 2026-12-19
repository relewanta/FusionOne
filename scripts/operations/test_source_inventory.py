import hashlib
from pathlib import Path
import tempfile
import unittest

from source_inventory import backend_inventory, checked_source


class SourceInventory(unittest.TestCase):
    def test_inventory_includes_production_sources_and_excludes_tests(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            (root / 'internal').mkdir()
            (root / 'internal/one.go').write_text('package internal\n')
            (root / 'internal/one_test.go').write_text('package internal\n')
            self.assertEqual(backend_inventory(root), {
                'Dockerfile', 'go.mod', 'go.sum', 'main.go', 'ru.json', 'internal/one.go'
            })

    def test_source_binding_rejects_tamper_secrets_and_escape(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            source = root / 'main.go'
            source.write_text('checked source')
            expected = hashlib.sha256(source.read_bytes()).hexdigest()
            checked_source(root, 'main.go', expected)
            source.write_text('changed source')
            for name in ['main.go', '../outside', '/etc/passwd', '.env']:
                with self.subTest(name=name), self.assertRaises(ValueError):
                    checked_source(root, name, expected)
