"""Keep the canonical support upload API behind the long body timeout route."""
from pathlib import Path
import re
import unittest


ROOT = Path(__file__).resolve().parents[2]


class SupportUploadProxyContracts(unittest.TestCase):
    def test_user_and_r1_admin_message_routes_share_bounded_upload_policy(self):
        nginx = (ROOT / 'frontend/nginx.conf').read_text()
        matches = re.finditer(
            r'location ~ \^/api/\(([^)]*)\)\$?\s*\{(?P<body>.*?)\n    \}',
            nginx,
            re.S,
        )
        match = next((item for item in matches if 'support/messages' in item.group(1)), None)
        self.assertIsNotNone(match, 'support upload location is required')
        routes = set(match.group(1).split('|'))
        self.assertIn('user/support/messages', routes)
        self.assertIn('admin/support/messages', routes)
        body = match.group('body')
        self.assertIn('client_max_body_size 102m;', body)
        self.assertIn('client_body_timeout 240s;', body)
        self.assertIn('proxy_request_buffering off;', body)
        self.assertIn('proxy_read_timeout 330s;', body)
        self.assertIn('proxy_send_timeout 330s;', body)

    def test_go_http_servers_do_not_cut_off_supported_uploads(self):
        startup = (ROOT / 'internal/r1profile/startup.go').read_text()
        shared = (ROOT / 'internal/http/server.go').read_text()
        for source in (startup, shared):
            self.assertRegex(source, r'ReadTimeout:\s*5\s*\*\s*time\.Minute')
            self.assertRegex(source, r'WriteTimeout:\s*5\s*\*\s*time\.Minute')


if __name__ == '__main__':
    unittest.main()
