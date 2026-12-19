import importlib.util
import json
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock


MODULE_PATH = Path(__file__).with_name("platega_readonly_probe.py")
SPEC = importlib.util.spec_from_file_location("platega_readonly_probe", MODULE_PATH)
probe = importlib.util.module_from_spec(SPEC)
sys.modules[SPEC.name] = probe
SPEC.loader.exec_module(probe)


class BalanceShapeTests(unittest.TestCase):
    def test_only_currencies_are_returned_not_amounts(self):
        raw = json.dumps([
            {"amount": 1250.75, "currency": "RUB"},
            {"amount": 12.5, "frozenBalance": 1.0, "currency": "USDT"},
        ]).encode()
        self.assertEqual(probe.balance_currencies(raw), ("RUB", "USDT"))

    def test_rejects_malformed_and_non_finite_balances(self):
        for raw in (b"{}", b"[{\"currency\":\"RUB\",\"amount\":NaN}]", b"[] " * 30000):
            with self.subTest(raw=raw[:20]), self.assertRaises(probe.ProbeError):
                probe.balance_currencies(raw)


class CredentialsTests(unittest.TestCase):
    def test_root_only_file_and_redacted_repr(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp) / "platega.env"
            path.write_text("PLATEGA_MERCHANT_ID=11111111-2222-4333-8444-555555555555\nPLATEGA_SECRET=secret-value-never-print\n")
            path.chmod(0o600)
            value = probe.load_credentials(path)
            self.assertEqual(value.merchant_id, "11111111-2222-4333-8444-555555555555")
            self.assertNotIn("secret-value-never-print", repr(value))

    def test_rejects_unexpected_or_weak_credentials(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp) / "platega.env"
            path.write_text("PLATEGA_MERCHANT_ID=bad\nPLATEGA_SECRET=x\n")
            path.chmod(0o600)
            with self.assertRaises(probe.ProbeError):
                probe.load_credentials(path)


class RequestTests(unittest.TestCase):
    def test_fixed_read_only_request_uses_documented_headers_and_no_redirects(self):
        credentials = probe.MerchantCredentials("11111111-2222-4333-8444-555555555555", "secret-value-never-print")

        class Response:
            status = 200
            headers = {"Content-Type": "application/json"}

            def __enter__(self):
                return self

            def __exit__(self, *_):
                return None

            def geturl(self):
                return "https://api.payplatform.cc/balance/all"

            def read(self, limit):
                return b"[]"

        class Opener:
            def open(self, request, timeout):
                self.request = request
                self.timeout = timeout
                return Response()

        opener = Opener()
        with mock.patch.object(probe.urllib.request, "build_opener", return_value=opener):
            status, body = probe.request_balances(credentials)
        self.assertEqual((status, body), (200, b"[]"))
        self.assertEqual(opener.request.get_method(), "GET")
        self.assertEqual(opener.request.full_url, "https://api.payplatform.cc/balance/all")
        self.assertEqual(opener.request.get_header("X-merchantid"), credentials.merchant_id)
        self.assertEqual(opener.request.get_header("X-secret"), credentials.secret)
        self.assertEqual(opener.timeout, 10)
        self.assertIsInstance(probe.NoRedirectHandler(), probe.urllib.request.HTTPRedirectHandler)

    def test_eu_host_is_fixed_and_redirects_are_refused(self):
        credentials = probe.MerchantCredentials("11111111-2222-4333-8444-555555555555", "secret-value-never-print")

        class Response:
            status = 200
            headers = {"Content-Type": "application/json"}

            def __enter__(self): return self
            def __exit__(self, *_): return None
            def geturl(self): return "https://api.eu.payplatform.cc/balance/all"
            def read(self, limit): return b"[]"

        class Opener:
            def open(self, request, timeout):
                self.request = request
                return Response()

        opener = Opener()
        with mock.patch.object(probe.urllib.request, "build_opener", return_value=opener):
            probe.request_balances(credentials, eu=True)
        self.assertEqual(opener.request.full_url, "https://api.eu.payplatform.cc/balance/all")
        self.assertIsNone(probe.NoRedirectHandler().redirect_request(None, None, 302, "Found", {}, "https://elsewhere.test/"))


if __name__ == "__main__":
    unittest.main()
