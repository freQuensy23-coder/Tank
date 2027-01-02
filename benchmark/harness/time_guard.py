#!/usr/bin/env python3
"""Let a small model look at every page before the agent of a replayed case sees it: does it know the future?

The stand closes by rule what is clearly later. The rest goes to the guard: a rule cannot see that a page dated
09:25 copies a press release of 11:25. The stand writes `<recording>/guard/<key>.ask` with the pages; the guard
answers once in `<key>.json` and says why. `guard_check.py` measures how good the guard is.
"""

import json
import os
import re
import subprocess
import tempfile
import threading
import time
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from typing import Any

import httpx

ROOT = Path(__file__).resolve().parent.parent
PROMPT = ROOT / "harness" / "prompts" / "time_guard.md"
GATEWAY = os.environ.get("TANK_BENCH_GATEWAY_URL", "http://127.0.0.1:18899/acc/dek/v1/responses")
MODEL = "gpt-6-luna"
EXCERPT = 2600
SCHEMA = {
    "type": "object",
    "additionalProperties": False,
    "required": ["pages"],
    "properties": {
        "pages": {
            "type": "array",
            "items": {
                "type": "object",
                "additionalProperties": False,
                "required": ["n", "open", "why"],
                "properties": {
                    "n": {"type": "integer"},
                    "open": {"type": "boolean"},
                    "why": {"type": "string"},
                },
            },
        }
    },
}


def world_of(case: dict[str, Any], later: list[dict[str, Any]] | None = None) -> str:
    """Describe the moment of a case and what came after it."""
    news = [
        {k: one.get(k) for k in ("title", "summary", "text", "url", "published_at") if one.get(k)}
        for one in [*case.get("feeds", []), *case.get("x_posts", [])]
        if one.get("phase", 1) > 0
    ]
    known = case["ground_truth"].get("public_later", []) if later is None else later
    return (
        f"# The news of this case\n\n{json.dumps(news, ensure_ascii=False, indent=1)}\n\n"
        f"# What became public later\n\n{json.dumps(known, ensure_ascii=False, indent=1)}\n"
    )


def question(world: str, present: str, pages: list[dict[str, Any]]) -> str:
    """Write the request for some pages."""
    parts = [
        f"## Page {n}\nAddress: {p['url']}\nTime stamps: {p.get('stamps') or 'none'}\nDays named in the text: {p.get('days') or 'none'}\n"
        f"Title: {p.get('title', '')}\n"
        + (f"Words of the search engine: {p['snippet']}\n" if p.get("snippet") else "")
        + f"Text: {p.get('text', '')[:EXCERPT] or 'the page could not be opened'}"
        for n, p in enumerate(pages, 1)
    ]
    return (
        f"{PROMPT.read_text(encoding='utf-8')}\n# The present of the replay\n\n{present} UTC\n\n{world}\n# The pages\n\n"
        + "\n\n".join(parts)
        + "\n"
    )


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


def ask(request: str, model: str = MODEL, effort: str = "low") -> list[dict[str, Any]]:
    """Ask the model via local Codex proxy (dima account), without tools and without the internet."""
    body = {
        "model": model,
        "input": [{"role": "user", "content": request}],
        "store": False,
        "stream": False,
        "reasoning": {"effort": effort},
    }
    resp = httpx.post(
        GATEWAY,
        headers={"Authorization": f"Bearer {_api_key()}"},
        json=body,
        timeout=120.0,
    )
    resp.raise_for_status()
    messages = [item for item in resp.json().get("output", []) if item.get("type") == "message"]
    text = "".join(
        part.get("text", "")
        for item in messages
        for part in item.get("content", [])
        if part.get("type") == "output_text"
    )
    start, end = text.find("{"), text.rfind("}")
    if start < 0 or end < start:
        raise ValueError(f"time_guard returned no JSON: {text[:200]}")
    found: list[dict[str, Any]] = json.loads(text[start : end + 1])["pages"]
    return found


def ask_signed_in(request: str, model: str = MODEL, effort: str = "low") -> list[dict[str, Any]]:
    """Ask the signed-in Codex, without tools and without the internet."""
    with tempfile.TemporaryDirectory(prefix="time-guard-") as folder:
        schema, answer = Path(folder) / "schema.json", Path(folder) / "answer.json"
        schema.write_text(json.dumps(SCHEMA), encoding="utf-8")
        command = ["codex", "exec", "--ephemeral", "--ignore-user-config", "--ignore-rules", "--skip-git-repo-check"]
        command += ["--sandbox", "read-only", "--color", "never", "--model", model, "--cd", folder]
        command += ["--output-schema", str(schema), "-o", str(answer)]
        command += ["-c", f'model_reasoning_effort="{effort}"', "-c", 'web_search="disabled"', "-"]
        done = subprocess.run(command, input=request, capture_output=True, text=True, timeout=120)
        if done.returncode or not answer.exists():
            raise RuntimeError(done.stderr.strip()[-300:] or "codex gave no answer")
        found: list[dict[str, Any]] = json.loads(answer.read_text(encoding="utf-8"))["pages"]
        return found


class TimeGuard(threading.Thread):
    """Watch a recording for pages the stand is not sure about."""

    def __init__(self, recording: Path, case: dict[str, Any], own_login: bool = False, workers: int = 4) -> None:
        super().__init__(daemon=True)
        self.ask = ask_signed_in if own_login else ask
        self.folder = recording / "guard"
        self.folder.mkdir(parents=True, exist_ok=True)
        self.folder.chmod(0o777)
        self.world = world_of(case)
        self.over = threading.Event()
        self.pool = ThreadPoolExecutor(workers)
        self.taken: set[str] = set()

    def answer(self, waiting: Path) -> None:
        """Decide about the pages of one question; without a decision the stand keeps them closed."""
        asked = json.loads(waiting.read_text(encoding="utf-8"))
        started = time.monotonic()
        try:
            verdicts = self.ask(question(self.world, asked["present"], asked["pages"]))
        except (OSError, RuntimeError, ValueError, subprocess.SubprocessError) as error:
            print(f"[time guard] {asked['pages'][0]['url'][:80]}: {error}", flush=True)
        else:
            by_number = {v["n"]: v for v in verdicts}
            told = [
                by_number.get(n, {"n": n, "open": False, "why": "the guard said nothing"})
                for n in range(1, len(asked["pages"]) + 1)
            ]
            target = waiting.with_suffix(".json")
            part = target.with_suffix(".part")
            kept = {
                "present": asked["present"],
                "seconds": round(time.monotonic() - started, 1),
                "pages": [
                    {"key": p["key"], "url": p["url"], "stamps": p.get("stamps"), **v}
                    for p, v in zip(asked["pages"], told, strict=True)
                ],
            }
            part.write_text(json.dumps(kept, ensure_ascii=False, indent=1), encoding="utf-8")
            part.rename(target)
        waiting.unlink(missing_ok=True)
        self.taken.discard(waiting.name)

    def run(self) -> None:
        """Look for questions until the case is over."""
        while not self.over.wait(0.2):
            for waiting in self.folder.glob("*.ask"):
                if waiting.name not in self.taken:
                    self.taken.add(waiting.name)
                    self.pool.submit(self.answer, waiting)

    def stop(self) -> None:
        """Take no more questions."""
        self.over.set()
        self.pool.shutdown(wait=False, cancel_futures=True)
