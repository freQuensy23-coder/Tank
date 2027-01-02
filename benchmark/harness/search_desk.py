"""Answer the searches of a replayed case with the web search of Codex: the signed-in one or the local proxy.

The fake internet writes a question to `<recording>/search/<key>.ask`. The desk asks once, keeps the raw list of
the search engine in `<key>.json`, and never asks the same question again.
"""

import json
import os
import re
import subprocess
import tempfile
import threading
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from typing import Any

import httpx

TASK = """Run this web search exactly as written:
{query}
Open no pages and run no other search. Then answer with the single word done."""
GATEWAY = os.environ.get("TANK_BENCH_GATEWAY_URL", "http://127.0.0.1:18899/acc/dek/v1/responses")
MODEL = "gpt-6.3-astra"
OWN_LOGIN_MODEL = "gpt-6.1-sol"


def _api_key() -> str:
    key = os.environ.get("LOCAL_CODEX_API_KEY", "").strip()
    if key:
        return key
    bashrc = Path.home() / ".bashrc"
    if bashrc.exists():
        for line in bashrc.read_text(encoding="utf-8", errors="ignore").splitlines():
            m = re.match(r"^\s*(?:export\s+)?LOCAL_CODEX_API_KEY=(.+)$", line)
            if m:
                return m.group(1).strip().strip('"').strip("'")
    raise RuntimeError("LOCAL_CODEX_API_KEY is not set")


def clean(address: str) -> str:
    """Drop the marks that only track a visitor."""
    address, _, query = address.partition("?")
    kept = [
        part
        for part in query.split("&")
        if "=" in part and not re.match(r"(utm_|\.?tsrc|ref=|fbclid|gclid|tr$|ty$)", part)
    ]
    return address + ("?" + "&".join(kept) if kept else "")


def results_of(events: str) -> list[dict[str, str]]:
    """Take the list of the search engine itself out of the log of `codex exec`, not the words of the model."""
    found: dict[str, dict[str, str]] = {}
    for line in events.splitlines():
        try:
            event = json.loads(line)
        except ValueError:
            continue
        item: dict[str, Any] = event.get("item") or {}
        if event.get("type") != "item.completed" or item.get("type") != "web_search":
            continue
        if (item.get("action") or {}).get("type") != "search":
            continue
        for one in item.get("results") or []:
            address = clean(one.get("url") or "")
            if address.startswith("http") and address not in found:
                words = " ".join((one.get("snippet") or "").split())
                found[address] = {"url": address, "title": one.get("title") or "", "description": words[:420]}
    return list(found.values())


def search(query: str, before: str, own_login: bool = False) -> list[dict[str, str]]:
    """Search twice side by side, once with the day of the case as the limit, and join both lists."""
    with ThreadPoolExecutor(2) as pool:
        once = search_signed_in if own_login else search_once
        lists = list(pool.map(once, (f"{query} before:{before[:10]}", query)))
    return list({one["url"]: one for part in lists for one in part}.values())


def search_once(query: str) -> list[dict[str, str]]:
    """Ask the search engine one question via the dima local-codex-proxy endpoint."""
    body = {
        "model": MODEL,
        "input": [{"role": "user", "content": TASK.format(query=query)}],
        "tools": [{"type": "web_search"}],
        "include": ["web_search_call.action.sources"],
        "store": False,
        "stream": True,
        "reasoning": {"effort": "low"},
    }
    found: dict[str, dict[str, str]] = {}
    with httpx.stream(
        "POST",
        GATEWAY,
        headers={"Authorization": f"Bearer {_api_key()}"},
        json=body,
        timeout=120.0,
    ) as resp:
        resp.raise_for_status()
        for line in resp.iter_lines():
            if not line.startswith("data: ") or line == "data: [DONE]":
                continue
            try:
                ev = json.loads(line[6:])
            except ValueError:
                continue
            if ev.get("type") != "response.output_item.done":
                continue
            item = ev.get("item") or {}
            if item.get("type") != "web_search_call":
                continue
            action = item.get("action") or {}
            for src in action.get("sources") or []:
                address = clean(src.get("url") or "")
                if address.startswith("http") and address not in found:
                    found[address] = {
                        "url": address,
                        "title": src.get("title") or "",
                        "description": " ".join((src.get("snippet") or "").split())[:420],
                    }
    return list(found.values())


def search_signed_in(query: str) -> list[dict[str, str]]:
    """Ask the search engine one question through the signed-in Codex."""
    with tempfile.TemporaryDirectory(prefix="search-desk-") as folder:
        command = ["codex", "exec", "--ephemeral", "--ignore-user-config", "--ignore-rules", "--skip-git-repo-check"]
        command += ["--sandbox", "read-only", "--color", "never", "--model", OWN_LOGIN_MODEL, "--cd", folder, "--json"]
        command += ["-c", 'model_reasoning_effort="low"', "-c", 'web_search="live"', "-"]
        done = subprocess.run(command, input=TASK.format(query=query), capture_output=True, text=True, timeout=150)
    return results_of(done.stdout)


class SearchDesk(threading.Thread):
    """Watch a recording for questions and answer them."""

    def __init__(self, recording: Path, own_login: bool = False, workers: int = 3) -> None:
        super().__init__(daemon=True)
        self.own_login = own_login
        self.folder = recording / "search"
        self.folder.mkdir(parents=True, exist_ok=True)
        self.folder.chmod(0o777)
        self.over = threading.Event()
        self.pool = ThreadPoolExecutor(workers)
        self.taken: set[str] = set()

    def answer(self, question: Path) -> None:
        """Answer one question; a failed one may be asked again."""
        asked = json.loads(question.read_text(encoding="utf-8"))
        try:
            found = search(asked["query"], asked["before"], self.own_login)
        except Exception as error:
            print(f"[search desk] {asked['query'][:80]}: {error}", flush=True)
            found = []
        if found:
            target = question.with_suffix(".json")
            part = target.with_suffix(".part")
            part.write_text(
                json.dumps(asked | {"results": found}, ensure_ascii=False, indent=1), encoding="utf-8"
            )
            part.rename(target)
        question.unlink(missing_ok=True)
        self.taken.discard(question.name)

    def run(self) -> None:
        """Look for questions until the case is over."""
        while not self.over.wait(0.3):
            for question in self.folder.glob("*.ask"):
                if question.name not in self.taken:
                    self.taken.add(question.name)
                    self.pool.submit(self.answer, question)

    def stop(self) -> None:
        """Take no more questions."""
        self.over.set()
        self.pool.shutdown(wait=False, cancel_futures=True)
