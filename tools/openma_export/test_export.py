import contextlib
import hashlib
import io
import json
import os
import tempfile
import threading
import unittest
import urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from unittest import mock

import export

SESSIONS = [
    {"id": "sesn_a", "status": "idle", "archived_at": None, "metadata": {"tank_identity": "x"}},
    {"id": "sesn_b", "status": "running", "archived_at": None, "metadata": {}},
    {"id": "sesn_gone", "status": "idle", "archived_at": "2026-12-01T00:00:00Z"},
    {"id": "sesn_dead", "status": "terminated", "archived_at": None},
    {"id": "sesn_replay", "status": "idle", "metadata": {"tank_replay_run_id": "r"}},
    {"id": "../odd id", "status": "idle"},
]


class Service(BaseHTTPRequestHandler):
    def log_message(self, *_):
        return

    def do_GET(self):
        parts = urllib.parse.urlsplit(self.path)
        query = dict(urllib.parse.parse_qsl(parts.query))
        self.server.seen.append((parts.path, query, dict(self.headers)))
        if parts.path == self.server.broken:
            self.send_error(500)
            return
        if parts.path == "/v1/sessions":
            rows = SESSIONS
        else:
            session_id = urllib.parse.unquote(parts.path.split("/")[3])
            rows = [{"id": f"{session_id}-{n}", "type": "agent.message", "text": "é\ud800"} for n in range(5)]
        start = int(query.get("page", 0))
        end = start + 2
        page = "0" if self.server.loops else str(end) if end < len(rows) else None
        body = json.dumps({"data": rows[start:end], "next_page": page}).encode()
        self.send_response(200)
        if parts.path == self.server.cut:
            self.send_header("Content-Length", str(len(body) + 1))
        self.end_headers()
        self.wfile.write(body)


class ExportTest(unittest.TestCase):
    def setUp(self):
        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Service)
        self.server.seen, self.server.broken, self.server.loops = [], None, False
        self.server.cut = None
        threading.Thread(target=self.server.serve_forever, daemon=True).start()
        self.addCleanup(self.server.server_close)
        self.addCleanup(self.server.shutdown)
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.out = Path(folder.name) / "export"

    def run_export(self, **environment):
        url = f"http://127.0.0.1:{self.server.server_address[1]}/"
        stdout, stderr = io.StringIO(), io.StringIO()
        values = {"TANK_OPENMA_URL": url, "http_proxy": "http://127.0.0.1:9", **environment}
        with (
            mock.patch.dict(os.environ, values, clear=True),
            contextlib.redirect_stdout(stdout),
            contextlib.redirect_stderr(stderr),
        ):
            code = export.main(["--out", str(self.out)])
        return code, stdout.getvalue() + stderr.getvalue()

    def manifest(self):
        return json.loads((self.out / "export.json").read_text())

    def test_every_page_of_the_living_sessions_is_saved(self):
        code, printed = self.run_export(TANK_OPENMA_API_KEY="very-secret")
        self.assertEqual(code, 0)
        self.assertNotIn("very-secret", printed)
        manifest = self.manifest()
        self.assertEqual(
            [row["session_id"] for row in manifest["sessions"]], ["sesn_a", "sesn_b", "../odd id"]
        )
        self.assertEqual(
            {row["session_id"]: row["reason"] for row in manifest["left"]},
            {"sesn_gone": "archived", "sesn_dead": "terminated", "sesn_replay": "replay"},
        )
        for row in manifest["sessions"]:
            content = (self.out / row["file"]).read_bytes()
            self.assertEqual(hashlib.sha256(content).hexdigest(), row["sha256"])
            saved = json.loads(content)
            self.assertEqual(saved["session"]["id"], row["session_id"])
            self.assertEqual(
                [e["id"] for e in saved["events"]], [f"{row['session_id']}-{n}" for n in range(5)]
            )
        files = sorted(path.name for path in self.out.iterdir())
        self.assertEqual(files, sorted([row["file"] for row in manifest["sessions"]] + ["export.json"]))
        self.assertEqual(self.out.stat().st_mode & 0o777, 0o700)
        self.assertEqual({path.stat().st_mode & 0o777 for path in self.out.iterdir()}, {0o600})
        for path, query, headers in self.server.seen:
            self.assertEqual(headers["X-Api-Key"], "very-secret")
            self.assertEqual(headers["Anthropic-Beta"], "managed-agents-2026-04-01")
            self.assertEqual(query.get("order"), "asc" if path.endswith("/events") else None)

    def test_a_session_that_cannot_be_read_is_named(self):
        self.server.broken = "/v1/sessions/sesn_a/events"
        code, printed = self.run_export()
        self.assertEqual(code, 1)
        self.assertEqual(
            json.loads(printed)["failed"], [{"session_id": "sesn_a", "reason": "OpenMA answered 500"}]
        )
        self.assertEqual([row["session_id"] for row in self.manifest()["sessions"]], ["sesn_b", "../odd id"])

    def test_a_cut_answer_is_named(self):
        self.server.cut = "/v1/sessions/sesn_b/events"
        code, printed = self.run_export()
        self.assertEqual(code, 1)
        self.assertEqual(
            json.loads(printed)["failed"],
            [{"session_id": "sesn_b", "reason": "OpenMA did not answer: IncompleteRead"}],
        )
        self.assertEqual([row["session_id"] for row in self.manifest()["sessions"]], ["sesn_a", "../odd id"])

    def test_no_manifest_without_the_list_of_sessions(self):
        self.assertEqual(self.run_export()[0], 0)
        self.server.broken = "/v1/sessions"
        code, printed = self.run_export()
        self.assertEqual((code, printed), (1, "error: OpenMA answered 500\n"))
        self.assertFalse((self.out / "export.json").exists())

    def test_a_repeated_page_ends_the_export(self):
        self.server.loops = True
        self.assertEqual(self.run_export(), (1, "error: OpenMA repeats a page\n"))


if __name__ == "__main__":
    unittest.main()
