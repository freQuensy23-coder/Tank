#!/usr/bin/env python3
"""Write the token sheets as they could have stood before a real case.

    sheets_as_of.py            for every real case that is older than the sheets

The sheets of Tank were written on 10 November 2026. A case of October or of 9 November would find its own future in
them: the sheet of Avalanche already tells how the price jumped after the news of the day before. A strong model
takes the later lines out, then reads the result again; the program keeps every other line as it is. Tokens a case
is not about get no sheet.
"""

import argparse
import json
import os
import re
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime
from pathlib import Path
from typing import Any

import httpx

ROOT = Path(__file__).resolve().parent.parent
PROMPT = ROOT / "harness" / "prompts" / "sheet_as_of.md"
GATEWAY = os.environ.get("TANK_BENCH_GATEWAY_URL", "http://127.0.0.1:18899/acc/dek/v1/responses")
SHEETS = Path(os.environ.get("TANK_BENCH_TOKEN_SHEETS", "/home/private/tank-token-research"))
TARGET = ROOT / "bin" / "real" / "sheets"
WRITTEN = "2026-11-10T14:00:00+00:00"
EDIT = {
    "type": "object",
    "additionalProperties": False,
    "required": ["n", "text"],
    "properties": {"n": {"type": "integer"}, "text": {"type": "string"}},
}
SCHEMA = {
    "type": "object",
    "additionalProperties": False,
    "required": ["edits"],
    "properties": {"edits": {"type": "array", "items": EDIT}},
}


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


def ask(request: str, model: str) -> list[dict[str, Any]]:
    """Ask via local Codex proxy (dima account), without tools and without the internet."""
    body = {
        "model": model,
        "input": [{"role": "user", "content": request}],
        "store": False,
        "stream": False,
        "reasoning": {"effort": "medium"},
    }
    resp = httpx.post(
        GATEWAY,
        headers={"Authorization": f"Bearer {_api_key()}"},
        json=body,
        timeout=300.0,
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
        raise ValueError(f"sheets_as_of returned no JSON: {text[:200]}")
    edits: list[dict[str, Any]] = json.loads(text[start : end + 1])["edits"]
    return edits


def as_of(sheet: str, present: str, model: str) -> tuple[str, list[int]]:
    """Take out what came later, in two readings."""
    counts = []
    for _ in range(2):
        lines = sheet.splitlines()
        numbered = "\n".join(f"{n}: {line}" for n, line in enumerate(lines, 1))
        prompt = (
            PROMPT.read_text(encoding="utf-8")
            .replace("{written}", WRITTEN[:10])
            .replace("{present}", present)
        )
        edits = {e["n"]: e["text"] for e in ask(f"{prompt}\n# The sheet\n\n{numbered}\n", model)}
        counts.append(len(edits))
        kept = [edits.get(n, line) for n, line in enumerate(lines, 1)]
        sheet = "\n".join(line for n, line in enumerate(kept, 1) if line.strip() or n not in edits) + "\n"
        if not edits:
            break
    return sheet, counts


def main() -> None:
    """Write the sheets that are missing."""
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    parser.add_argument("--model", default="gpt-6.3-astra")
    parser.add_argument("--workers", type=int, default=5)
    args = parser.parse_args()
    waiting = []
    for path in sorted((ROOT / "scenarios" / "real").glob("R*.json")):
        case = json.loads(path.read_text(encoding="utf-8"))
        cutoff = datetime.fromisoformat(case["live"]["cutoff"])
        if cutoff >= datetime.fromisoformat(WRITTEN):
            continue
        for symbol in (token.split(":")[1] for token in case["active_tokens"]):
            target = TARGET / path.stem / f"{symbol}.claims.md"
            if not target.exists():
                waiting.append((SHEETS / target.name, target, cutoff.strftime("%Y-%m-%d %H:%M")))

    def write(job: tuple[Path, Path, str]) -> None:
        source, target, present = job
        before = source.read_text(encoding="utf-8")
        after, counts = as_of(before, present, args.model)
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(after, encoding="utf-8")
        print(
            f"{target.parent.name} {target.name}: {len(before)} -> {len(after)} characters, lines changed in each reading {counts}",
            flush=True,
        )

    with ThreadPoolExecutor(args.workers) as pool:
        for job in [pool.submit(write, one) for one in waiting]:
            job.result()


if __name__ == "__main__":
    main()
