"""Проверки изоляции локального стенда. Используют только временные вымышленные файлы."""

import base64
import http.client
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from urllib.parse import urlsplit


class ComparisonAccess(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        root = Path(temp.name)
        refs = root / 'screens'
        refs.mkdir()
        (root / 'desk-seed.sqlite').write_bytes(b'private')
        (refs / 'inbox.png').write_bytes(b'example-png')
        for name in ('memory-graph', 'memory-node-1'):
            (refs / (name+'.png')).write_bytes(b'graph-png')
        (refs / 'files.png').symlink_to(root / 'desk-seed.sqlite')
        (refs / 'unknown.png').write_bytes(b'not-allowed')
        policy = "default-src 'self'; frame-ancestors 'none'"
        fixture = {'/': {'body': base64.b64encode(b'test page').decode(),
                         'headers': {'Content-Security-Policy': policy}}}
        (root / 'responses.json').write_text(json.dumps(fixture))
        self.proc = subprocess.Popen([sys.executable, '-B', str(Path(__file__).with_name('server.py')), str(root), str(refs)],
                                     text=True, stdout=subprocess.PIPE)
        self.addCleanup(self.shutdown)
        self.url = urlsplit(self.proc.stdout.readline().strip())
        self.assertEqual(self.url.hostname, '127.0.0.1')

    def shutdown(self):
        self.proc.terminate()
        self.proc.wait(timeout=5)
        self.proc.stdout.close()

    def request(self, route, expected, method='GET', **headers):
        conn = http.client.HTTPConnection(self.url.hostname, self.url.port, timeout=5)
        try:
            conn.request(method, route, headers=headers)
            response = conn.getresponse()
            body = response.read()
            self.assertEqual(response.status, expected, route)
            self.assertNotIn(b'private', body)
            return response.headers, body
        finally:
            conn.close()

    def test_assets_and_origins(self):
        headers, page = self.request('/compare', 200)
        self.assertIn("frame-ancestors 'none'", headers['Content-Security-Policy'])
        self.assertRegex(page, rb'compare\.js\?v=[0-9]+')
        self.request('/compare.js', 200)
        self.assertEqual(self.request('/reference/inbox.png', 200)[1], b'example-png')
        for name in ('memory-graph', 'memory-node-1'):
            self.assertEqual(self.request('/reference/'+name+'.png?v=1', 200)[1], b'graph-png')
        for path in ['/reference/memory-node-2.png', '/desk-seed.sqlite', '/responses.json', '/reference/files.png', '/reference/unknown.png',
                     '/reference/%2e%2e/desk-seed.sqlite', '/reference/%2Fetc%2Fhosts', '/server.py']:
            self.request(path, 404)
        self.request('/compare', 403, Host='unknown.test')
        self.request('/reference/inbox.png', 403, **{'Sec-Fetch-Site': 'cross-site'})
        for method in ('PUT','POST','DELETE','PATCH'):
            self.request('/ui', 405, method)

    def test_only_the_synthetic_frame_can_be_embedded(self):
        self.request('/preview-frame', 403)
        self.request('/preview-frame', 403, **{'Sec-Fetch-Site':'same-origin','Sec-Fetch-Dest':'document'})
        headers, page = self.request('/preview-frame', 200, **{'Sec-Fetch-Site':'same-origin','Sec-Fetch-Dest':'iframe'})
        self.assertIn("frame-ancestors 'self'", headers['Content-Security-Policy'])
        ordinary, original = self.request('/', 200)
        self.assertEqual(original, page)
        self.assertIn("frame-ancestors 'none'", ordinary['Content-Security-Policy'])


if __name__ == '__main__':
    unittest.main()
