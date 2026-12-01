#!/usr/bin/env python3
"""Portable layout, health (no upstream), missing-key API, and path allowlist."""

from __future__ import annotations

import json
import os
import sys
import threading
import unittest
import urllib.error
import urllib.request
from http.server import ThreadingHTTPServer
from pathlib import Path

ROOT = Path(__file__).resolve().parent
APP = ROOT.parent / "app"
sys.path.insert(0, str(APP))
import server  # noqa: E402


def _get(url: str, timeout: float = 3):
    req = urllib.request.Request(url, method="GET")
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        body = resp.read()
        return resp.status, resp.headers.get_content_type(), body


class _Env:
    def __init__(self, **changes):
        self.changes = changes
        self.saved = {}

    def __enter__(self):
        for k, v in self.changes.items():
            self.saved[k] = os.environ.get(k)
            if v is None:
                os.environ.pop(k, None)
            else:
                os.environ[k] = v
        return self

    def __exit__(self, *exc):
        for k, old in self.saved.items():
            if old is None:
                os.environ.pop(k, None)
            else:
                os.environ[k] = old


class ConfigTests(unittest.TestCase):
    def test_defaults_and_env_override(self):
        with _Env(USAGE_UPSTREAM=None, USAGE_BIND_HOST=None, USAGE_PORT=None):
            cfg = server.runtime_config()
        self.assertEqual(cfg["upstream"], "https://tsen.ai-union.club")
        self.assertEqual(cfg["bind_host"], "127.0.0.1")
        self.assertEqual(cfg["port"], 18765)
        self.assertTrue(cfg["html_path"].endswith(str(Path("static") / "index.html")))
        self.assertTrue(Path(cfg["html_path"]).is_file())
        self.assertNotIn("key", cfg)
        self.assertNotIn("CLIPROXY", json.dumps(cfg))

        with _Env(USAGE_UPSTREAM="https://example.test/base/", USAGE_BIND_HOST="0.0.0.0", USAGE_PORT="8080"):
            cfg = server.runtime_config()
        self.assertEqual(cfg["upstream"], "https://example.test/base")
        self.assertEqual(cfg["bind_host"], "0.0.0.0")
        self.assertEqual(cfg["port"], 8080)

    def test_html_resolved_from_script_not_workspace(self):
        path = Path(server.STATIC_HTML).resolve()
        self.assertEqual(path, (APP / "static" / "index.html").resolve())
        self.assertNotEqual(str(path), "/workspace/用量统计-日周月-分区版.html")
        text = path.read_text(encoding="utf-8")
        self.assertIn("科技创新实验室 · api 中转站", text)
        self.assertIn("这是离线快照，不是实时数据", text)
        self.assertIn("2026-01-16T12:17:30+08:00", text)
        self.assertNotIn("/workspace", text)


class HttpPortableTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        # Never start background refresh or talk to upstream.
        cls.httpd = ThreadingHTTPServer(("127.0.0.1", 0), server.Handler)
        cls.thread = threading.Thread(target=cls.httpd.serve_forever, daemon=True)
        cls.thread.start()
        host, port = cls.httpd.server_address
        cls.base = f"http://127.0.0.1:{port}"

    @classmethod
    def tearDownClass(cls):
        cls.httpd.shutdown()
        cls.httpd.server_close()

    def test_health_without_key_does_not_mark_live(self):
        with _Env(CLIPROXY_MANAGEMENT_KEY=None):
            status, ctype, body = _get(self.base + "/health")
        data = json.loads(body)
        self.assertEqual(status, 200)
        self.assertIn("json", ctype)
        self.assertTrue(data["ok"])
        self.assertEqual(data["status"], "up")
        self.assertFalse(data["configured"])
        self.assertIs(data["live"], False)

    def test_api_without_key_is_503_not_live(self):
        with _Env(CLIPROXY_MANAGEMENT_KEY=None):
            with self.assertRaises(urllib.error.HTTPError) as ctx:
                _get(self.base + "/api/usage?period=today")
        self.assertEqual(ctx.exception.code, 503)
        data = json.loads(ctx.exception.read())
        self.assertFalse(data.get("ok"))
        self.assertEqual(data.get("error"), "server_not_configured")
        self.assertNotEqual(data.get("live"), True)

    def test_static_index_and_root(self):
        for path in ("/", "/index.html"):
            status, ctype, body = _get(self.base + path)
            self.assertEqual(status, 200, path)
            self.assertIn("html", ctype)
            text = body.decode("utf-8")
            self.assertIn("科技创新实验室 · api 中转站", text)
            self.assertIn("离线快照", text)
            self.assertIn('id="snapshot"', text)

    def test_live_version_uses_config_then_image_tag(self):
        cases = (
            (" v0.2.0 ", "usage-dashboard:local", "v0.2.0"),
            (" ", "registry.example:5000/team/usage-dashboard:v0.2.1", "v0.2.1"),
            (None, "registry.example:5000/team/usage-dashboard@sha256:0123", ""),
            (None, None, ""),
            ("v1 & <beta>", "usage-dashboard:local", "v1 &amp; &lt;beta&gt;"),
        )
        for version, image, expected in cases:
            with self.subTest(version=version, image=image):
                with _Env(USAGE_DASHBOARD_VERSION=version, USAGE_DASHBOARD_IMAGE=image):
                    for path in ("/", "/index.html"):
                        status, _, body = _get(self.base + path)
                        self.assertEqual(status, 200)
                        self.assertIn(f'<span class="build-mark">{expected}</span>', body.decode("utf-8"))

    def test_logo_is_served_as_png(self):
        status, ctype, body = _get(self.base + "/brand-cow.png")
        self.assertEqual(status, 200)
        self.assertEqual(ctype, "image/png")
        self.assertEqual(body, server.BRAND_PNG.read_bytes())
        self.assertTrue(body.startswith(b"\x89PNG\r\n\x1a\n"))

    def test_path_allowlist_rejects_traversal_and_other_files(self):
        for path in (
            "/static/index.html",
            "/server.py",
            "/periods.py",
            "/../server.py",
            "/../../etc/passwd",
            "/api/usage?period=http://127.0.0.1",
            "/api/usage?period=today&from=2020-01-01",
            "/api/usage",
        ):
            with self.assertRaises(urllib.error.HTTPError) as ctx:
                _get(self.base + path)
            self.assertIn(ctx.exception.code, (400, 404), path)


if __name__ == "__main__":
    unittest.main(verbosity=2)
