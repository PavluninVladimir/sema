#!/usr/bin/env python3
"""Read-only, loopback-only transport for synthetic Go-rendered responses."""

import base64
import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
import sys
from urllib.parse import parse_qs, unquote, urlsplit

if len(sys.argv) not in (2, 3):
    raise SystemExit("usage: python3 tools/desk-preview/server.py <fixture-directory> [synthetic-screenshots]")
ROOT = Path(sys.argv[1]).resolve()
SNAPSHOT = ROOT / "responses.json"
REFERENCES = Path(sys.argv[2]).resolve(strict=True) if len(sys.argv) == 3 else None
TOOLS = Path(__file__).resolve().parent
SCREENS = {"agenda", "calendar-week", "inbox", "tasks-personal", "tasks-personal_wiki",
           "chat-1", "memory", "memory-graph", "memory-node-1", "files", "settings-models", "settings-agents", "health", "notifications"}


class FixtureServer(ThreadingHTTPServer):
    daemon_threads = True

    def snapshot(self):
        stamp = SNAPSHOT.stat().st_mtime_ns
        if stamp != getattr(self, "stamp", None):
            fresh = json.loads(SNAPSHOT.read_bytes())
            self.data = fresh
            self.stamp = stamp
        return self.data


class Handler(BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        return

    def comparison(self, path, head_only):
        # Ограниченный список ресурсов стенда. Рабочий сервер эти маршруты не знает.
        assets = {"/compare": ("compare.html", "text/html; charset=utf-8"),
                  "/compare.js": ("compare.js", "text/javascript; charset=utf-8")}
        if path in assets:
            name, mime = assets[path]
            asset = TOOLS / name
        elif path in {"/reference/" + name + ".png" for name in SCREENS}:
            asset, mime = REFERENCES / path.split("/")[-1], "image/png"
        else:
            self.send_error(404)
            return
        if not asset.is_file() or asset.is_symlink():
            self.send_error(404)
            return
        raw = asset.read_bytes()
        if path == "/compare":
            # В отличие от файлов приложения ресурсы сверки не имеют номера релиза.
            stamp = str((TOOLS / "compare.js").stat().st_mtime_ns).encode()
            raw = raw.replace(b"compare.js?v=preview7", b"compare.js?v=" + stamp)
        self.send_response(200)
        self.send_header("Content-Type", mime)
        self.send_header("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'unsafe-inline'; "
                         "img-src 'self'; frame-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
        self.send_header("Cross-Origin-Resource-Policy", "same-origin")
        self.send_header("X-Content-Type-Options", "nosniff")
        self.send_header("Cache-Control", "no-store")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        if not head_only:
            self.wfile.write(raw)

    def send_fixture(self, head_only=False):
        if self.headers.get("Sec-Fetch-Site") == "cross-site" and not (
            self.headers.get("Sec-Fetch-Mode") == "navigate" and urlsplit(self.path).path in ("/", "/compare")
        ):
            self.send_error(403)
            return
        expected = f"127.0.0.1:{self.server.server_port}"
        if self.headers.get("Host") not in (expected, f"localhost:{self.server.server_port}"):
            self.send_error(403)
            return
        parts = urlsplit(self.path)
        query = parse_qs(parts.query, keep_blank_values=True, max_num_fields=40)
        addr = query.get("screen", ["inbox"])[0] or "inbox"
        data = self.server.snapshot()
        path = unquote(parts.path)
        if REFERENCES and (path in ("/compare", "/compare.js") or path.startswith("/reference/")):
            return self.comparison(path, head_only)
        if REFERENCES and path == "/preview-frame":
            if self.headers.get("Sec-Fetch-Site") != "same-origin" or self.headers.get("Sec-Fetch-Dest") != "iframe":
                self.send_error(403)
                return
            key = "/"
        elif path == "/ui":
            prefix = "phone:" if self.headers.get("X-Sema-Phone") == "1" else "desk:"
            part = query.get("part", [""])[0]
            key = f"part:{addr}:{part}" if part else prefix + addr
            if not part and key not in data and addr.startswith("calendar:") and "~" in addr:
                key = prefix + addr.split("~", 1)[0]
        elif path == "/api/pwa/calendar":
            key = "cal:" + addr
            if key not in data and "~" in addr:
                key = "cal:" + addr.split("~", 1)[0]
        elif path == "/api/pwa/agenda":
            key = "agenda-share" if query.get("share") == ["1"] else "agenda"
        elif path == "/api/ui" and addr == "tasks:personal":
            key = "mail-tasks"
        elif path == "/api/ui" and addr == "settings":
            key = "settings:" + query.get("search", [""])[0].strip().lower()
            if key not in data:
                key = "settings:"
        else:
            key = path
        entry = data.get(key)
        if entry is None:
            self.send_error(404, "This address has no synthetic fixture")
            return
        raw = base64.b64decode(entry["body"])
        self.send_response(200)
        for header, value in entry["headers"].items():
            if path == "/preview-frame" and header.lower() == "content-security-policy":
                value = value.replace("frame-ancestors 'none'", "frame-ancestors 'self'")
            self.send_header(header, value)
        self.send_header("Cache-Control", "no-store")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        if not head_only:
            self.wfile.write(raw)

    def do_GET(self):
        self.send_fixture()

    def do_HEAD(self):
        self.send_fixture(head_only=True)

    def reject_write(self):
        self.send_error(405, "Synthetic visual fixtures are read-only")

    do_POST = do_PUT = do_PATCH = do_DELETE = reject_write


if __name__ == "__main__":
    with FixtureServer(("127.0.0.1", 0), Handler) as server:
        server.snapshot()
        url = f"http://127.0.0.1:{server.server_port}/"
        (ROOT / "url").write_text(url + "\n")
        print(url, flush=True)
        if REFERENCES:
            print("Сравнение с Desk", url + "compare", flush=True)
        server.serve_forever()
