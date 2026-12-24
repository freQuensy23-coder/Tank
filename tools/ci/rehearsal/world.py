import base64
import hashlib
import itertools
import json
import ssl
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs

FOLDER = Path("/world")
MAGIC = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
LOCK = threading.Lock()
BOT = 7

NUMBERS = itertools.count(int(time.time()) % 1_000_000 * 1000)


def note(**entry):
    with LOCK, (FOLDER / "log.jsonl").open("a") as log:
        log.write(json.dumps({"at": time.time(), **entry}) + "\n")


def updates(offset):
    file = FOLDER / "updates.json"
    found = json.loads(file.read_text()) if file.exists() else []
    return [update for update in found if update["update_id"] >= offset]


class World(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    plain = False

    def log_message(self, *arguments):
        pass

    def answer(self, value, status=200):
        content = json.dumps(value).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(content)))
        self.end_headers()
        self.wfile.write(content)

    def do_GET(self):
        self.serve()

    def do_POST(self):
        self.serve()

    def do_DELETE(self):
        self.serve()

    def serve(self):
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        host = (self.headers.get("Host") or "").split(":")[0]
        if self.headers.get("Upgrade", "").lower() == "websocket":
            self.stream()
        elif self.plain:
            self.openma()
        elif host == "api.telegram.org":
            self.telegram(body)
        elif exchange := self.exchange(host, body):
            self.answer(exchange)
        else:
            self.answer({"error": "the rehearsal has no answer"}, 503)

    def stream(self):
        accept = base64.b64encode(hashlib.sha1((self.headers["Sec-WebSocket-Key"] + MAGIC).encode()).digest())
        self.send_response(101)
        self.send_header("Upgrade", "websocket")
        self.send_header("Connection", "Upgrade")
        self.send_header("Sec-WebSocket-Accept", accept.decode())
        self.end_headers()
        self.wfile.flush()
        self.connection.settimeout(5)
        while True:
            try:
                if not self.connection.recv(65536):
                    break
            except TimeoutError:
                pass
            self.connection.sendall(b"\x81\x02{}")
        self.close_connection = True

    def exchange(self, host, body):
        path, _, query = self.path.partition("?")
        if host in ("api.binance.com", "fapi.binance.com") and path.endswith("/depth"):
            return {"lastUpdateId": 1, "bids": [["1", "1"]], "asks": [["2", "1"]]}
        if host == "www.okx.com" and path == "/api/v5/public/instruments":
            name = parse_qs(query).get("instId", [""])[0]
            fields = {"instId": name, "ctValCcy": name.split("-")[0], "ctVal": "1", "ctMult": "1"}
            return {"code": "0", "data": [{**fields, "tickSz": "0.1", "lotSz": "1", "state": "live"}]}
        if host == "api.hyperliquid.xyz" and b"metaAndAssetCtxs" in body:
            names = json.loads((FOLDER / "hyperliquid.json").read_text())
            return [{"universe": [{"name": name, "szDecimals": 2} for name in names]}, [{} for _ in names]]
        return None

    def telegram(self, body):
        method = self.path.split("?")[0].rsplit("/", 1)[-1]
        kind = self.headers.get("Content-Type", "")
        request = json.loads(body) if body and "json" in kind else {"raw": body.decode("utf-8", "replace")}
        if method == "getUpdates":
            offset = int(request.get("offset") or 0)
            note(host="telegram", method=method, offset=offset, agent=self.headers.get("User-Agent"))
            found = updates(offset)
            if not found:
                time.sleep(1)
            self.answer({"ok": True, "result": found})
            return
        note(host="telegram", method=method, body=request, agent=self.headers.get("User-Agent"))
        if method == "getMe":
            self.answer({"ok": True, "result": {"id": BOT, "is_bot": True, "username": "rehearsal"}})
        elif method.startswith("send") and method != "sendChatAction":
            number = next(NUMBERS)
            chat = {"id": int(request.get("chat_id") or 0), "type": "supergroup"}
            result = {"message_id": number, "date": int(time.time()), "chat": chat}
            self.answer({"ok": True, "result": result})
            note(host="telegram", method="sent", body=request, number=number)
        else:
            self.answer({"ok": True, "result": True})

    def openma(self):
        path = self.path.split("?")[0]
        note(host="openma", method=self.command, path=path)
        file = FOLDER / "openma.json"
        sessions = json.loads(file.read_text()) if file.exists() else {}
        parts = path.strip("/").split("/")
        if path in ("/health", "/healthz"):
            self.answer({"status": "ok"})
        elif self.command == "GET" and parts == ["v1", "sessions"]:
            self.answer({"data": [one["session"] for one in sessions.values()], "next_page": None})
        elif self.command == "GET" and parts[:2] == ["v1", "sessions"] and parts[2] in sessions:
            one = sessions[parts[2]]
            self.answer(
                {"data": one["events"], "next_page": None} if parts[3:] == ["events"] else one["session"]
            )
        else:
            self.answer({"error": "the rehearsal has no answer"}, 503)


class Plain(World):
    plain = True


def listen(port, handler, context=None):
    server = ThreadingHTTPServer(("0.0.0.0", port), handler)
    server.daemon_threads = True
    if context:
        server.socket = context.wrap_socket(server.socket, server_side=True, do_handshake_on_connect=False)
    threading.Thread(target=server.serve_forever).start()


def main():
    if sys.argv[1:] == ["openma"]:
        listen(8787, Plain)
        return
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.load_cert_chain(FOLDER / "server.pem", FOLDER / "server.key")
    listen(443, World, context)


if __name__ == "__main__":
    main()
