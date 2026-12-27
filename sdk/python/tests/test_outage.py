"""El servidor de mentira aplica la escritura y corta o pierde la respuesta: repetir a ciegas la aplicaría dos veces."""

import socket
import struct
import sys
import threading
import unittest
import urllib.error
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from jighub import Client, JighubError  # noqa: E402

ISSUES = "/api/v1/projects/acme/api/issues"
MERGE = "/api/v1/projects/acme/api/proposals/1/merge"


class Fake(ThreadingHTTPServer):
    def __init__(self, steps):
        super().__init__(("127.0.0.1", 0), Handler)
        self.steps, self.requests, self.applied, self.keys = steps, 0, 0, set()


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        server = self.server
        step = server.steps[min(server.requests, len(server.steps) - 1)]
        server.requests += 1
        self.rfile.read(int(self.headers.get("Content-Length") or 0))
        key = self.headers.get("Idempotency-Key")
        if self.command != "GET" and step != "not-done" and not (key and key in server.keys):
            server.applied += 1
            if key:
                server.keys.add(key)
        if step == "cut":
            self.connection.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, struct.pack("ii", 1, 0))
            self.connection.close()
            self.close_connection = True
            return
        status, body = {
            "proxy": (502, b"<html>Bad Gateway</html>"),
            "unsure": (503, b'{"error":{"code":"unavailable","applied":"unknown","retry":{"safe":false}}}'),
            "not-done": (503, b'{"error":{"code":"server_busy","applied":"no"}}'),
            "ok": (200, b"{}"),
        }[step]
        self.send_response(status)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    do_POST = do_DELETE = do_GET

    def handle(self):
        try:
            super().handle()
        except (OSError, ValueError):
            pass  # la conexión que se cortó a propósito


class OutageTest(unittest.TestCase):
    def run_case(self, method, path, steps):
        server, waits = Fake(steps), []
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        client = Client(f"http://127.0.0.1:{server.server_address[1]}", sleep=waits.append)
        try:
            client.request(method, path, body={} if method == "POST" else None)
            failed = None
        except (JighubError, urllib.error.URLError) as error:
            failed = str(error)
        return server, failed

    def test_a_write_that_may_have_been_applied_is_not_repeated(self):
        for method, path, step in (("POST", MERGE, "cut"), ("DELETE", ISSUES + "/1", "proxy"), ("POST", ISSUES, "unsure")):
            server, failed = self.run_case(method, path, [step, "ok"])
            self.assertEqual((server.requests, server.applied), (1, 1), (method, step))
            self.assertIn("no se sabe si", failed)

    def test_what_is_safe_is_repeated(self):
        for method, path, steps, requests, applied in (
            ("POST", ISSUES, ["cut", "ok"], 2, 1),
            ("POST", ISSUES, ["proxy", "ok"], 2, 1),
            ("POST", MERGE, ["not-done", "ok"], 2, 1),
            ("GET", ISSUES, ["proxy", "cut", "ok"], 3, 0),
        ):
            server, failed = self.run_case(method, path, steps)
            self.assertEqual((server.requests, server.applied, failed), (requests, applied, None), (method, steps))

    def test_a_refused_connection_sent_nothing(self):
        with socket.socket() as free:
            free.bind(("127.0.0.1", 0))
            port = free.getsockname()[1]
        waits = []
        client = Client(f"http://127.0.0.1:{port}", sleep=waits.append)
        with self.assertRaisesRegex(urllib.error.URLError, "el servidor no contesta \\(puede que"):
            client.request("POST", MERGE, body={})
        self.assertEqual(len(waits), 6)


if __name__ == "__main__":
    unittest.main()
