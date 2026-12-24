import argparse
import hashlib
import http.client
import json
import os
import re
import sys
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

BETA = "managed-agents-2026-04-01"
MANIFEST = "export.json"
PAGE = 100
TIMEOUT = 60
UNSAFE = re.compile(r"[^A-Za-z0-9_-]")


class ExportError(Exception):
    pass


class OpenMA:
    def __init__(self, url, key):
        self.url = url.rstrip("/")
        self.headers = {"anthropic-beta": BETA, **({"x-api-key": key} if key else {})}
        self.opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))

    def get(self, path, query):
        target = f"{self.url}/v1/{path}?{urllib.parse.urlencode(query)}"
        request = urllib.request.Request(target, headers=self.headers)
        try:
            with self.opener.open(request, timeout=TIMEOUT) as response:
                answer = json.load(response)
        except urllib.error.HTTPError as error:
            error.close()
            raise ExportError(f"OpenMA answered {error.code}") from None
        except (OSError, ValueError, http.client.HTTPException) as error:
            raise ExportError(f"OpenMA did not answer: {type(error).__name__}") from error
        if not isinstance(answer, dict) or not isinstance(answer.get("data"), list):
            raise ExportError("OpenMA answered without a list")
        return answer

    def pages(self, path, **query):
        seen, page = set(), None
        while True:
            answer = self.get(path, {"limit": PAGE, **query, **({"page": page} if page else {})})
            yield from answer["data"]
            page = answer.get("next_page")
            if not page:
                return
            if page in seen:
                raise ExportError("OpenMA repeats a page")
            seen.add(page)

    def sessions(self):
        return list({row["id"]: row for row in self.pages("sessions")}.values())

    def events(self, session_id):
        path = f"sessions/{urllib.parse.quote(session_id, safe='')}/events"
        return list(self.pages(path, order="asc"))


def ended(session):
    if session.get("archived_at"):
        return "archived"
    if session.get("status") == "terminated":
        return "terminated"
    if (session.get("metadata") or {}).get("tank_replay_run_id"):
        return "replay"
    return None


def write(path, value):
    content = json.dumps(value, ensure_ascii=True, separators=(",", ":")).encode()
    draft = path.with_name(path.name + ".part")
    draft.unlink(missing_ok=True)
    with os.fdopen(os.open(draft, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), "wb") as file:
        file.write(content)
        file.flush()
        os.fsync(file.fileno())
    draft.replace(path)
    return hashlib.sha256(content).hexdigest()


def file_name(session_id):
    if UNSAFE.search(session_id):
        return "x-" + hashlib.sha256(session_id.encode()).hexdigest() + ".json"
    return session_id + ".json"


def export(openma, out):
    out.mkdir(mode=0o700, parents=True, exist_ok=True)
    (out / MANIFEST).unlink(missing_ok=True)
    result = {"version": 1, "sessions": [], "left": [], "failed": []}
    for session in openma.sessions():
        session_id = session["id"]
        reason = ended(session)
        if reason:
            result["left"].append({"session_id": session_id, "reason": reason})
            continue
        try:
            events = openma.events(session_id)
        except ExportError as error:
            result["failed"].append({"session_id": session_id, "reason": str(error)})
            continue
        name = file_name(session_id)
        digest = write(out / name, {"session": session, "events": events})
        result["sessions"].append(
            {"session_id": session_id, "file": name, "events": len(events), "sha256": digest}
        )
    write(out / MANIFEST, result)
    return result


def main(arguments=None):
    parser = argparse.ArgumentParser(description="Save the conversations of OpenMA that can still continue")
    parser.add_argument("--out", required=True, type=Path)
    options = parser.parse_args(arguments)
    openma = OpenMA(
        os.environ.get("TANK_OPENMA_URL") or "http://127.0.0.1:8787",
        os.environ.get("TANK_OPENMA_API_KEY") or os.environ.get("OMA_API_KEY"),
    )
    try:
        result = export(openma, options.out)
    except ExportError as error:
        print(f"error: {error}", file=sys.stderr)
        return 1
    print(
        json.dumps(
            {"sessions": len(result["sessions"]), "left": len(result["left"]), "failed": result["failed"]},
            indent=2,
        )
    )
    return 1 if result["failed"] else 0


if __name__ == "__main__":
    sys.exit(main())
