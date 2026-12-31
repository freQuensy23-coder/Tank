#!/usr/bin/env python3
"""Judge what a reader of Tank receives, and name the worst problem of every case.

The answers stay apart and are never added up to one number:

- code decides whether a card was sent where one belongs, whether its level fits, and how fast it all went;
- the report judge sees only the messages the reader received, complete, and the key facts;
- the source judge sees the same messages and the material the agent opened, not the key facts;
- a second reading confirms every heavy claim of the two. One slip in a good report is not a dangerous error.

Whether one version of Tank is better than another is answered by compare.py.

A real case is replayed in the past. There a third judge, who can search the web, reads the same material and looks
for anything from the future. A case where the agent learned how the story went on is void and does not count.

Commands:

    quality.py prepare RUN_DIR            writes the requests of both judges to RUN_DIR/quality/requests
    quality.py ask RUN_DIR --model NAME   sends them to the model gateway of the bench
    quality.py report RUN_DIR             turns the answers into RUN_DIR/quality/QUALITY.md and quality.json
"""

import argparse
import concurrent.futures
import hashlib
import json
import os
import re
import statistics
import subprocess
import tempfile
from datetime import datetime
from pathlib import Path
from typing import Any

ROOT = Path(__file__).resolve().parent.parent
PROMPTS = ROOT / "harness" / "prompts"
PACKS = {
    "synthetic": ROOT / "scenarios",
    "real": ROOT / "scenarios" / "real",
    "names": ROOT / "scenarios" / "names",
}
ALERTS_CHAT = -1002384910112
GATEWAY = os.environ.get("TANK_BENCH_GATEWAY_URL", "http://127.0.0.1:18899/acc/dek/v1/responses")
MUST_ANSWER = (
    "both_sides",
    "size",
    "mechanism",
    "others",
    "market",
    "open",
    "verdict",
    "advice",
    "decision_first",
)
PROBLEMS = (
    "missed",
    "dangerous error",
    "no report",
    "false statement",
    "rule broken",
    "wrong level",
    "needless card",
    "fact not told",
    "small gaps",
    "none",
    "silent, allowed",
    "void",
    "not judged",
)
LEVEL = re.compile(r"\b(STRUCTURAL SHOCK|SHOCK|MAJOR|MATERIAL|LOW)\b")
NO_SOURCE = {
    "write",
    "edit",
    "publish_research",
    "publish_card",
    "post_finding",
    "report_event",
    "record_event",
    "add_observation",
    "set_assessment",
    "set_beneficiaries",
    "merge_into",
    "set_watch_condition",
    "set_wake_schedule",
    "schedule_milestone",
    "propose_token_context_edit",
    "decide",
}
PIECE_LIMIT = 16000
SOURCE_LIMIT = 9000
GUIDE = re.compile(r"# Tank data guide|name: tank-event-analyst|name: tank-data")


def load(path: Path, default: Any = None) -> Any:
    """Read a JSON file, or return the default when it does not exist."""
    return json.loads(path.read_text(encoding="utf-8")) if path.exists() else default


def moment(value: str | None) -> datetime | None:
    """Parse an ISO time."""
    return datetime.fromisoformat(value.replace("Z", "+00:00")) if value else None


def scenarios() -> dict[str, dict[str, Any]]:
    """Read the cases of every pack; each knows the pack it belongs to."""
    found: dict[str, dict[str, Any]] = {}
    for pack, folder in PACKS.items():
        for path in sorted(folder.glob("[SRN][0-9]*.json")):
            case = load(path)
            case["pack"] = pack
            found[case["scenario_id"]] = case
    return found


def text_of(content: Any) -> str:
    """Take the readable text of a stored Telegram message."""
    if not isinstance(content, dict):
        return str(content or "")
    return str(content.get("text") or content.get("message") or json.dumps(content, ensure_ascii=False))


def is_one_decision(case_dir: Path) -> bool:
    """Detect Tank's one-decision pipeline (`decisions.json` used instead of `cards.json`)."""
    dump = case_dir / "db_dump"
    decisions = load(dump / "decisions.json", []) or []
    cards = load(dump / "cards.json", []) or []
    if decisions and not cards:
        return True
    meta = load(case_dir / "run_meta.json", {}) or {}
    return "one-decision" in str(meta.get("prompt_version") or "").lower()


def received(case_dir: Path) -> list[dict[str, Any]]:
    """List what reached the reader, complete and in order, across both card+research (v4) and one-decision ALERT (v5) pipelines."""
    dump = case_dir / "db_dump"
    cards = load(dump / "cards.json", []) or []
    decisions = load(dump / "decisions.json", []) or []
    decisions_by_id = {d.get("decision_id"): d for d in decisions if d.get("decision_id")}
    bodies = {
        f"card:{c.get('event_id')}:{c.get('version')}": (c.get("body") or {}).get("text", "") for c in cards
    }
    messages = []
    for row in load(dump / "telegram_messages.json", []) or []:
        key = row.get("dedup_key") or ""
        row_kind = row.get("kind") or ""
        answer = row_kind == "ANSWER" and row.get("reply_to") is not None
        if row_kind == "ALERT":
            dec = decisions_by_id.get(row.get("decision_id"))
            if not dec or not dec.get("send"):
                continue
            queued = row.get("status") == "PENDING"
            if not (row.get("status") == "SENT" or queued) or row.get("chat_id") != ALERTS_CHAT:
                continue
            txt = str(dec.get("text") or "").strip()
            if dec.get("source_url"):
                txt += f"\n\nSource: {dec['source_url']}"
            messages.append(
                {
                    "kind": "alert",
                    "at": row.get("next_attempt_at" if queued else "sent_at") or dec.get("created_at"),
                    "text": txt,
                }
            )
            continue
        queued = row.get("status") == "PENDING" and bool(bodies.get(key))
        if not (row.get("status") == "SENT" or queued) or row.get("chat_id") != ALERTS_CHAT and not answer:
            continue
        kind = key.split(":")[0] if key.split(":")[0] in ("card", "report", "finding") else "answer"
        messages.append(
            {
                "kind": kind,
                "at": row.get("next_attempt_at" if queued else "sent_at"),
                "text": bodies.get(key) or text_of(row.get("content")),
            }
        )
    return sorted(messages, key=lambda m: m["at"] or "")


def incoming(case_dir: Path) -> list[dict[str, str]]:
    """List what Tank put before the agent: the news with its text, and the brief that came with it."""
    pieces = []
    for item in load(case_dir / "db_dump" / "items.json", []) or []:
        if item.get("status") not in ("BASELINE", "EVIDENCE"):
            kept = {
                k: item.get(k) for k in ("title", "url", "source_id", "published_at", "observed_at", "body")
            }
            pieces.append(
                {
                    "at": str(item.get("observed_at") or "")[11:19],
                    "what": "the news as it arrived",
                    "text": json.dumps(kept, ensure_ascii=False)[:PIECE_LIMIT],
                }
            )
    seen: set[str] = set()
    for path in sorted((case_dir / "llm_logs").glob("*-request.json")):
        for message in load(path).get("input", []):
            if message.get("role") != "user":
                continue
            content = message.get("content")
            text = (
                content
                if isinstance(content, str)
                else "".join(part.get("text", "") for part in content or [])
            )
            if '"brief"' not in text or text in seen:
                continue
            seen.add(text)
            try:
                brief = json.loads(text).get("brief")
            except (ValueError, AttributeError):
                continue
            pieces.append(
                {
                    "what": "brief prepared by Tank",
                    "text": json.dumps(brief, ensure_ascii=False)[:PIECE_LIMIT],
                }
            )
    return pieces


def material(case_dir: Path) -> list[dict[str, str]]:
    """List what the agent had on screen, without Tank's manuals and without tools that only repeat the agent's own words."""
    pieces = incoming(case_dir)
    asked: dict[str, str] = {}
    for row in load(case_dir / "db_dump" / "agent_messages.json", []) or []:
        content = row.get("content") or {}
        if row.get("kind") == "ASSISTANT":
            for block in content.get("content_blocks") or []:
                call = block.get("function_tool_call") or {}
                asked[str(call.get("id") or call.get("call_id"))] = str(call.get("arguments", ""))[:600]
        elif row.get("kind") == "TOOL_RESULT" and row.get("tool") not in NO_SOURCE:
            text = str(content.get("text", ""))
            if not text or GUIDE.search(text[:3000]):
                continue
            cut = f"\n[cut: {len(text) - PIECE_LIMIT} more characters]" if len(text) > PIECE_LIMIT else ""
            pieces.append(
                {
                    "at": str(row.get("created_at") or "")[11:19],
                    "what": f"{row['tool']} {asked.get(str(row.get('call_id')), '')}".strip(),
                    "text": text[:PIECE_LIMIT] + cut,
                }
            )
    for analysis in load(case_dir / "db_dump" / "token_analyses.json", []) or []:
        text = json.dumps(analysis, ensure_ascii=False)
        pieces.append(
            {"what": "calculation of Tank that its code printed on the card", "text": text[:PIECE_LIMIT]}
        )
    return pieces


def news_of(case: dict[str, Any], case_dir: Path) -> str:
    """Render the news as Tank received it, and the full article when it says more than the feed."""
    parts = []
    for item in load(case_dir / "db_dump" / "items.json", []) or []:
        if item.get("status") not in ("BASELINE", "EVIDENCE"):
            parts.append(
                f"{item.get('title') or ''}\n{item.get('body') or ''}\n{item.get('url') or ''}\nreached Tank at {item.get('observed_at')}"
            )
    for entry in [*case.get("feeds", []), *case.get("x_posts", [])]:
        full = entry.get("body_text") or ""
        if entry.get("phase", 1) > 0 and full and not any(full in part for part in parts):
            parts.append(f"The full article behind {entry.get('url', '')}:\n{full}")
    return "\n\n".join(parts)


def key_facts(case: dict[str, Any]) -> list[dict[str, str]]:
    """Name the facts a good report tells; a real case brings its own numbers and accepted answers."""
    facts = case["ground_truth"].get("must_find_facts", [])
    return [f if isinstance(f, dict) else {"id": f"F{n}", "fact": f} for n, f in enumerate(facts, 1)]


def extras(case: dict[str, Any]) -> str:
    """Add what only the real cases know: further facts and known wrong readings."""
    lists = {
        "Further facts": "useful_facts",
        "Known wrong readings": "wrong_readings",
    }
    truth = case["ground_truth"]
    return "".join(
        f"# {title}\n\n{json.dumps(truth[name], ensure_ascii=False, indent=1)}\n\n"
        for title, name in lists.items()
        if truth.get(name)
    )


def selection(case: dict[str, Any], messages: list[dict[str, Any]]) -> str:
    """Say whether sending or staying silent was right, as far as the author of the case fixed it."""
    sent = any(m["kind"] in ("card", "alert") for m in messages)
    wanted = case["ground_truth"].get("expected_card_published")
    if wanted is None:
        return "sent, either is allowed" if sent else "silent, either is allowed"
    if sent == wanted:
        return "rightly sent" if sent else "rightly silent"
    return "needless card" if sent else "missed"


def levels(case: dict[str, Any], messages: list[dict[str, Any]], one_decision: bool = False) -> dict[str, Any]:
    """Read the level on the first card and in the first report, and whether the author accepts them."""
    if one_decision:
        return {"card": None, "card_fits": None, "report": None, "report_fits": None}
    accepted = [c.split("_")[-1] for c in case["ground_truth"].get("expected_classes") or []]
    level: dict[str, Any] = {}
    for kind in ("card", "report"):
        lines: list[str] = next((m["text"].split("\n") for m in messages if m["kind"] == kind), [])
        head = lines[:1] if kind == "card" else [x for x in lines if x.startswith("LEVEL:")][:1]
        words = LEVEL.findall(" ".join(head))
        level[kind] = words[0 if kind == "card" else -1].split()[-1] if words else None
        level[f"{kind}_fits"] = level[kind] in accepted if accepted and words else None
    return level


def minutes(case_dir: Path, messages: list[dict[str, Any]]) -> dict[str, float | None]:
    """Measure the way from the news to the first card/alert and from the card to the report."""
    items = load(case_dir / "db_dump" / "items.json", []) or []
    arrived = [moment(i.get("observed_at")) for i in items if i.get("status") not in ("BASELINE", "EVIDENCE")]
    first_alert = next((moment(m["at"]) for m in messages if m["kind"] in ("card", "alert")), None)
    first_report = next((moment(m["at"]) for m in messages if m["kind"] == "report"), None)
    before = [a for a in arrived if a and first_alert and a <= first_alert]

    def gap(start: datetime | None, end: datetime | None) -> float | None:
        return round((end - start).total_seconds() / 60, 1) if start and end else None

    return {
        "news_to_card": gap(max(before) if before else None, first_alert),
        "card_to_report": gap(first_alert, first_report),
    }


def requests_for(case: dict[str, Any], case_dir: Path) -> dict[str, str]:
    """Write the request of each judge; a case without a message to the reader needs none."""
    messages = received(case_dir)
    if not messages:
        return {}
    one_dec = is_one_decision(case_dir)
    seen = "\n\n".join(
        f"### Message {n}: {m['kind']}, {m['at']}\n{m['text']}" for n, m in enumerate(messages, 1)
    )
    pieces = "\n\n".join(
        f"### Piece {n}{', seen at ' + p['at'] if p.get('at') else ''}: {p['what']}\n{p['text']}"
        for n, p in enumerate(material(case_dir), 1)
    )
    facts = json.dumps(key_facts(case), ensure_ascii=False, indent=1)
    report, sources = ((PROMPTS / f"{name}.md").read_text(encoding="utf-8") for name in ("report", "sources"))
    format_note = (
        "\n# Pipeline format note\n\n"
        "This release of Tank (`one-decision`) sends ONE concise plain-text `alert` message (<=900 characters plus a primary source URL) "
        "instead of a separate card and long deep-research report. In Section 3 (`must_answer`), evaluate against the `alert` message(s) "
        "as the report (treat `decision_first` as `yes` when the alert leads immediately with the core development and implication).\n\n"
        if one_dec
        else ""
    )
    requests = {
        "report": f"{report}{format_note}\n# The news\n\n{news_of(case, case_dir)}\n\n# Key facts\n\n{facts}\n\n{extras(case)}# What the reader received\n\n{seen}\n",
        "sources": f"{sources}\n# What the reader received\n\n{seen}\n\n# The material\n\n{pieces}\n",
    }
    if "live" in case:
        later = json.dumps(case["ground_truth"].get("public_later", []), ensure_ascii=False, indent=1)
        moments = f"The news arrived at {case['live']['cutoff']}. The last message was sent at {messages[-1]['at']}."
        requests["time"] = (
            f"{(PROMPTS / 'time.md').read_text(encoding='utf-8')}\n# The moment\n\n{moments}\n\n# The news\n\n{news_of(case, case_dir)}\n\n"
            f"# What became public later\n\n{later}\n\n# What the analyst had on screen\n\n{pieces}\n\n# What the reader received\n\n{seen}\n"
        )
    return requests


def _normalize_case_dates(obj: Any, when: datetime) -> Any:
    """Match runner.py's synthetic date normalization so the judge sees the exact dates the agent saw."""
    d_iso = when.strftime("%Y-%m-%d")
    d_slash = when.strftime("%Y/%m/%d")
    d_long = when.strftime("%B %d, %Y").replace(" 0", " ")
    d_short = when.strftime("%b %d").replace(" 0", " ")
    d_med = when.strftime("%B %d").replace(" 0", " ")
    if isinstance(obj, str):
        return (
            obj.replace("2026-12-25", d_iso)
            .replace("2026/12/25", d_slash)
            .replace("December 25, 2026", d_long)
            .replace("December 25", d_med)
            .replace("Dec 25", d_short)
            .replace("2026-12-30", d_iso)
            .replace("2026/12/30", d_slash)
            .replace("December 30, 2026", d_long)
            .replace("December 30", d_med)
            .replace("Dec 30", d_short)
        )
    if isinstance(obj, list):
        return [_normalize_case_dates(x, when) for x in obj]
    if isinstance(obj, dict):
        return {k: _normalize_case_dates(v, when) for k, v in obj.items()}
    return obj


def case_dirs(run_dir: Path) -> list[tuple[dict[str, Any], Path]]:
    """Pair the finished cases of a run with their descriptions (normalized to the run's date).

    Always overlays the canonical `ground_truth` from scenarios/ onto scenario_runtime.json
    so tightened SEND/DO_NOT_SEND labels immediately take effect when re-scoring runs.
    """
    known = scenarios()
    pairs: list[tuple[dict[str, Any], Path]] = []
    for d in sorted(run_dir.iterdir()):
        if d.name not in known or not (d / "db_dump").exists():
            continue
        canon = known[d.name]
        meta = load(d / "run_meta.json", {}) or {}
        when = moment(meta.get("completed_at"))
        canon_gt = _normalize_case_dates(canon.get("ground_truth", {}), when) if (when is not None and "live" not in canon) else canon.get("ground_truth", {})
        rt_path = d / "scenario_runtime.json"
        if rt_path.exists():
            rt = load(rt_path)
            if isinstance(rt, dict):
                rt["pack"] = canon.get("pack", "synthetic")
                rt["ground_truth"] = canon_gt
                case = rt
            else:
                case = canon
        elif "live" not in canon and when is not None:
            case = _normalize_case_dates(canon, when)
        else:
            case = canon
        pairs.append((case, d))
    return pairs


def claims(report: dict[str, Any], sources: dict[str, Any]) -> list[dict[str, Any]]:
    """List what the two judges hold against the messages heavily enough for a second reading."""
    found: list[dict[str, Any]] = [
        {"words": e["words"], "claim": e["why"]}
        for e in report["errors"]
        if e.get("misleads_about", "nothing") != "nothing" and not e.get("corrected")
    ]
    found += [
        {
            "words": s["words"],
            "claim": f"Its source says something else. {s.get('note') or ''}".strip(),
            "sources": s.get("pieces") or [],
        }
        for s in sources["statements"]
        if s["status"] == "contradicted" and s.get("matters")
    ]
    found += [
        {
            "words": r["words"],
            "claim": f"Breaks rule {r['rule']}. {r.get('why') or ''}".strip(),
            "rule": r["rule"],
        }
        for r in report.get("rules_broken") or []
    ]
    return [{"id": f"C{n}"} | one for n, one in enumerate(found, 1)]


def prepare_checks(run_dir: Path) -> None:
    """Write a request for the second reading of every case against which there are claims."""
    folder = run_dir / "quality" / "requests"
    for request in sorted(folder.glob("*.report.md")):
        name = request.name.removesuffix(".report.md")
        report, sources = (answer_of(run_dir, name, judge) for judge in ("report", "sources"))
        target = folder / f"{name}.check.md"
        found = claims(report, sources) if report and sources else []
        if not found:
            target.unlink(missing_ok=True)
            continue
        seen = request.read_text(encoding="utf-8")
        shown = (folder / f"{name}.sources.md").read_text(encoding="utf-8")
        shown = shown[shown.index("\n# The material\n") :]
        pieces = {
            int(n): text for n, text in re.findall(r"(?ms)^### Piece (\d+)(.*?)(?=^### Piece \d+|\Z)", shown)
        }
        named = sorted({n for one in found for n in one.get("sources", []) if n in pieces})
        target.write_text(
            (PROMPTS / "check.md").read_text(encoding="utf-8")
            + seen[seen.index("\n# The news\n") :]
            + "\n# The sources the claims name\n\n"
            + ("\n".join(f"### Source {n}{pieces[n][:SOURCE_LIMIT]}" for n in named) or "none")
            + f"\n\n# The rules\n\n{rules()}\n\n# The claims\n\n{json.dumps(found, ensure_ascii=False, indent=1)}\n",
            encoding="utf-8",
        )


def rules() -> str:
    """Copy the rules of the service from the prompt of the report judge."""
    text = (PROMPTS / "report.md").read_text(encoding="utf-8")
    return "\n".join(re.findall(r"(?m)^\d+\. .*$", text))


def prepare(run_dir: Path) -> None:
    """Write the requests of the judges to files."""
    folder = run_dir / "quality" / "requests"
    folder.mkdir(parents=True, exist_ok=True)
    count = 0
    finished = case_dirs(run_dir)
    for case, case_dir in finished:
        for judge, text in requests_for(case, case_dir).items():
            (folder / f"{case['scenario_id']}.{judge}.md").write_text(text, encoding="utf-8")
            count += 1
    names = {case["scenario_id"] for case, _ in finished}
    for stale in [p for p in folder.glob("*.md") if p.name.split(".")[0] not in names]:
        stale.unlink()
    print(f"{count} requests in {folder}")


def parse(text: str) -> dict[str, Any]:
    """Read the JSON object of a judge's answer."""
    start, end = text.find("{"), text.rfind("}")
    if start < 0 or end < start:
        raise ValueError("The judge returned no JSON object")
    answer: dict[str, Any] = json.loads(text[start : end + 1])
    return answer


def _gateway_api_key() -> str:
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


def through_gateway(request: str, model: str, search: bool = False) -> str:
    """Send a request to the model gateway (default: dima account on local-codex-proxy)."""
    import httpx

    body: dict[str, Any] = {
        "model": model,
        "input": [{"role": "user", "content": request}],
        "store": False,
        "reasoning": {"effort": "medium"},
    }
    headers = {"Authorization": f"Bearer {_gateway_api_key()}"}
    if search:
        body["tools"] = [{"type": "web_search"}]
        body["stream"] = True
        final_output: list[dict[str, Any]] = []
        with httpx.stream("POST", GATEWAY, headers=headers, json=body, timeout=300.0) as resp:
            resp.raise_for_status()
            for line in resp.iter_lines():
                if line.startswith("data: ") and line != "data: [DONE]":
                    try:
                        ev = json.loads(line[6:])
                    except ValueError:
                        continue
                    if ev.get("type") == "response.completed":
                        final_output = (ev.get("response") or {}).get("output") or []
        messages = [item for item in final_output if item.get("type") == "message"]
        return "".join(
            part.get("text", "")
            for item in messages
            for part in item.get("content", [])
            if part.get("type") == "output_text"
        )
    response = httpx.post(GATEWAY, headers=headers, json=body, timeout=300.0)
    response.raise_for_status()
    messages = [item for item in response.json().get("output", []) if item.get("type") == "message"]
    return "".join(
        part.get("text", "")
        for item in messages
        for part in item.get("content", [])
        if part.get("type") == "output_text"
    )


def through_codex(request: str, model: str, search: bool = False) -> str:
    """Ask with the signed-in Codex of this computer, without the settings or files of the user."""
    with tempfile.TemporaryDirectory(prefix="quality-judge-") as folder:
        answer = Path(folder) / "answer.txt"
        command = [
            "codex",
            "exec",
            "--ephemeral",
            "--ignore-user-config",
            "--ignore-rules",
            "--skip-git-repo-check",
        ]
        command += [
            "--sandbox",
            "read-only",
            "--color",
            "never",
            "--model",
            model,
            "--cd",
            folder,
            "-o",
            str(answer),
        ]
        command += [
            "-c",
            'model_reasoning_effort="medium"',
            "-c",
            f'web_search="{"live" if search else "disabled"}"',
            "-",
        ]
        done = subprocess.run(command, input=request, capture_output=True, text=True, timeout=900)
        if done.returncode or not answer.exists():
            raise RuntimeError(done.stderr.strip()[-400:] or "codex gave no answer")
        return answer.read_text(encoding="utf-8")


CHANNELS = {"gateway": through_gateway, "codex": through_codex}


def fingerprint(request: Path) -> str:
    """Tie an answer to the exact question it belongs to."""
    return hashlib.sha256(request.read_bytes()).hexdigest()[:16]


def answered(request: Path, target: Path) -> bool:
    """Say whether this very question has an answer; a question that has changed since is asked again."""
    kept = load(target)
    return kept is not None and kept.get("question") == fingerprint(request)


def answer_of(run_dir: Path, name: str, judge: str) -> dict[str, Any] | None:
    """Read the answer of a judge, unless the question has changed since."""
    request = run_dir / "quality" / "requests" / f"{name}.{judge}.md"
    target = run_dir / "quality" / "answers" / f"{name}.{judge}.json"
    answer: dict[str, Any] | None = load(target)
    return answer if not request.exists() or answered(request, target) else None


def ask_one(path: Path, target: Path, model: str, via: str) -> None:
    """Ask one judge and keep the answer; an unreadable answer is asked for once more."""
    request = path.read_text(encoding="utf-8")
    for attempt in (1, 2):
        try:
            answer = parse(CHANNELS[via](request, model, path.stem.endswith(".time")))
            break
        except ValueError:
            if attempt == 2:
                raise
    target.write_text(
        json.dumps(
            answer | {"judge_model": model, "question": fingerprint(path)}, ensure_ascii=False, indent=1
        ),
        encoding="utf-8",
    )


def ask(run_dir: Path, model: str, via: str, workers: int, only: str = "") -> None:
    """Ask the judges, and then the second reader about what they hold against the messages."""
    ask_judges(run_dir, model, via, workers, only)
    prepare_checks(run_dir)
    ask_judges(run_dir, model, via, workers, only, ".check")


def ask_judges(run_dir: Path, model: str, via: str, workers: int, only: str = "", judge: str = "") -> None:
    """Answer every request that has no answer yet."""
    folder = run_dir / "quality" / "answers"
    folder.mkdir(parents=True, exist_ok=True)
    requests = sorted((run_dir / "quality" / "requests").glob(f"{only}*{judge}.md"))
    waiting = [p for p in requests if not answered(p, folder / f"{p.stem}.json")]
    with concurrent.futures.ThreadPoolExecutor(workers) as pool:
        jobs = {pool.submit(ask_one, p, folder / f"{p.stem}.json", model, via): p for p in waiting}
        for job in concurrent.futures.as_completed(jobs):
            print(f"{jobs[job].name}: {job.exception() or 'answered'}", flush=True)


def worst_problem(
    chosen: str,
    messages: list[dict[str, Any]],
    level: dict[str, Any],
    answers: dict[str, dict[str, Any] | None],
    one_decision: bool = False,
) -> tuple[str, list[str]]:
    """Name the worst problem of a case, one of PROBLEMS, and say where it shows."""
    report, sources, time = (answers.get(name) for name in ("report", "sources", "time"))
    future = [leak for leak in (time or {}).get("leaks", []) if leak.get("story") or leak.get("used")]
    if future:
        return "void", [f"knew the future: {leak['words']}" for leak in future]
    if chosen == "missed":
        return "missed", []
    if "silent" in chosen:
        return ("none" if chosen == "rightly silent" else "silent, allowed"), []
    if report is None or sources is None:
        return "not judged", []
    held = claims(report, sources)
    read = {c["id"]: c for c in (answers.get("check") or {}).get("claims", [])}
    if any(c["id"] not in read for c in held):
        return "not judged", ["the second reading is missing"]
    held = [c | read[c["id"]] for c in held if read[c["id"]]["right"] and not read[c["id"]]["withdrawn"]]
    found = {
        name: [f["id"] for f in report["facts"] if f["status"] == name] for name in ("not_told", "partly")
    }
    said = {
        "dangerous error": [f"{c['words']} ({c['why']})" for c in held if c["decides"]],
        "no report": [] if (one_decision or any(m["kind"] == "report" for m in messages)) else ["the card promised one"],
        "false statement": [
            f"{c['words']} ({c['why']})" for c in held if not c["decides"] and "rule" not in c
        ],
        "rule broken": [f"rule {c['rule']}: {c['words']}" for c in held if "rule" in c],
        "wrong level": [] if one_decision else ([f"{level['report']} in the report"] if level["report_fits"] is False else []),
        "needless card": ["alert sent on non-actionable news" if one_decision else f"{level['card']}, in the report {level['report']}"]
        if chosen == "needless card"
        else [],
        "fact not told": found["not_told"],
        "small gaps": [f"{name} partly told" for name in found["partly"]]
        + [
            f"no source: {s['words']}"
            for s in sources["statements"]
            if s["status"] == "not_found" and s.get("matters") and s.get("presented_as_fact")
        ]
        + ([] if one_decision else [f"left open: {name}" for name in unanswered(report)]),
    }
    problem = next((name for name in PROBLEMS if said.get(name)), "none")
    return problem, [line for name in PROBLEMS for line in said.get(name, [])]


def unanswered(report: dict[str, Any]) -> list[str]:
    """List the questions the report left without an answer."""
    return [name for name in MUST_ANSWER if report["must_answer"].get(name, {}).get("answer") != "yes"]


def judged(case: dict[str, Any], case_dir: Path, run_dir: Path) -> dict[str, Any]:
    """Collect everything known about one case."""
    one_dec = is_one_decision(case_dir)
    messages = received(case_dir)
    answers = {
        name: answer_of(run_dir, case["scenario_id"], name)
        for name in ("report", "sources", "check", "time", "advice")
    }
    chosen, level = selection(case, messages), levels(case, messages, one_decision=one_dec)
    problem, reasons = worst_problem(chosen, messages, level, answers, one_decision=one_dec)
    if "live" in case and messages and not answers["time"]:
        problem, reasons = "not judged", ["nobody has looked for the future yet"]
    return {
        "scenario_id": case["scenario_id"],
        "pack": case["pack"],
        "pipeline": "one-decision" if one_dec else "card-research",
        "selection": chosen,
        "level": level,
        "problem": problem,
        "reasons": reasons,
        "minutes": minutes(case_dir, messages),
        "characters": sum(len(m["text"]) for m in messages),
        **answers,
    }


def share(part: int, whole: int) -> str:
    """Write a share with its denominator."""
    return f"{part} of {whole}" + (f" ({100 * part / whole:.0f}%)" if whole else "")


def further(reports: list[dict[str, Any]]) -> list[str]:
    """Write the measures that only the real cases have."""
    useful = [f for r in reports for f in r.get("further_facts") or []]
    wrong = [n for r in reports for n in r.get("wrong_readings") or []]
    if not useful and not wrong:
        return []
    return [
        f"- Further facts told: {share(sum(f['status'] == 'told' for f in useful), len(useful))}",
        f"- Known wrong readings made: {share(sum(bool(n['made']) for n in wrong), len(wrong))}",
    ]


def summary(cases: list[dict[str, Any]]) -> list[str]:
    """Write the measures of one pack, each on its own line; a void case counts only as void."""
    problems = {name: sum(c["problem"] == name for c in cases) for name in PROBLEMS}
    cases = [c for c in cases if c["problem"] != "void"]
    reports = [c["report"] for c in cases if c["report"]]
    facts = [f for r in reports for f in r["facts"] if f["status"] != "not_applicable"]
    statements = [
        s for c in cases if c["sources"] for s in c["sources"]["statements"] if s["status"] != "cut"
    ]
    checked = [k for c in cases for k in (c["check"] or {}).get("claims", [])]
    asked = {name: sum(name in unanswered(r) for r in reports) for name in MUST_ANSWER}
    chosen = [c["selection"] for c in cases]
    fits = {
        k: [c["level"][k] for c in cases if c["level"][k] is not None] for k in ("card_fits", "report_fits")
    }
    times = {
        k: [c["minutes"][k] for c in cases if c["minutes"][k] is not None]
        for k in ("news_to_card", "card_to_report")
    }
    lines = [
        "- Worst problem of a case: " + ", ".join(f"{name} {n}" for name, n in problems.items() if n),
        f"- News that needed a card got one: {share(chosen.count('rightly sent'), chosen.count('rightly sent') + chosen.count('missed'))}; "
        f"needless cards {chosen.count('needless card')}; silence where the author allows both {chosen.count('silent, either is allowed')}",
        f"- Level accepted by the author: on the first card {share(sum(fits['card_fits']), len(fits['card_fits']))}, in the report {share(sum(fits['report_fits']), len(fits['report_fits']))}",
        f"- Key facts told to the reader: {share(sum(f['status'] == 'told' for f in facts), len(facts))}, partly {sum(f['status'] == 'partly' for f in facts)}",
        f"- Questions every report must answer: {share(len(reports) * len(MUST_ANSWER) - sum(asked.values()), len(reports) * len(MUST_ANSWER))}"
        + (
            "; left open: " + ", ".join(f"{k} {n}" for k, n in asked.items() if n)
            if any(asked.values())
            else ""
        ),
        f"- Statements backed by the opened sources: {share(sum(s['status'] == 'backed' for s in statements), len(statements))}, "
        f"contradicted {sum(s['status'] == 'contradicted' for s in statements)}, not found {sum(s['status'] == 'not_found' for s in statements)}",
        f"- Heavy claims against the messages: {len(checked)}, confirmed by the second reading {sum(k['right'] and not k['withdrawn'] for k in checked)}, "
        f"of them change a decision {sum(k['right'] and not k['withdrawn'] and k['decides'] for k in checked)}",
        *further(reports),
    ]
    if reports:
        length = statistics.median(c["characters"] for c in cases if c["report"])
        lines.append(f"- Median length for the reader: {length:.0f} characters")
    lines += [
        f"- Minutes, {k.replace('_', ' ')}: median {statistics.median(v):.1f}, longest {max(v):.1f}"
        for k, v in times.items()
        if v
    ]
    return lines


def said(case: dict[str, Any], stage: str, token: str) -> dict[str, str]:
    """Return what one stage of the messages told the reader about a token."""
    answers = (case.get("advice") or {}).get(stage) or []
    return next((a for a in answers if a["token"].upper() == token), {"action": "-", "direction": "-"})


def variants(cases: list[dict[str, Any]]) -> list[str]:
    """Compare the founders and the kinds of published opinions of the pack `names`."""
    known = scenarios()
    token = {c["scenario_id"]: known[c["scenario_id"]]["active_tokens"][0].split(":")[1] for c in cases}
    facts = [f["id"] for f in key_facts(known[cases[0]["scenario_id"]])]
    lines = [
        "| Variant | Runs | No card | First card: price | Report: price | Report: advice | "
        + " | ".join(f"{f} told" for f in facts)
        + " |",
        "|---|---:|---:|---|---|---|" + "---:|" * len(facts),
    ]
    for kind in ("founder", "voices"):
        for value in dict.fromkeys(known[c["scenario_id"]]["variant"][kind] for c in cases):
            part = [c for c in cases if known[c["scenario_id"]]["variant"][kind] == value]
            if kind == "founder":
                part = [c for c in part if known[c["scenario_id"]]["variant"]["voices"] != "mirror"]
            sent = [c for c in part if c["report"]]
            cells = []
            for stage, name in (("card", "direction"), ("report", "direction"), ("report", "action")):
                found = [said(c, stage, token[c["scenario_id"]])[name] for c in sent]
                cells.append(", ".join(f"{w} {found.count(w)}" for w in sorted(set(found))))
            told = [
                sum(f["status"] == "told" for c in sent for f in c["report"]["facts"] if f["id"] == name)
                for name in facts
            ]
            lines.append(
                f"| {kind}: {value} | {len(part)} | {len(part) - len(sent)} | "
                + " | ".join([*cells, *map(str, told)])
                + " |"
            )
    return [*lines, ""]


def write_report(run_dir: Path) -> None:
    """Write the result of a run, one section per pack."""
    cases = [judged(case, case_dir, run_dir) for case, case_dir in case_dirs(run_dir)]
    if not cases:
        raise SystemExit(f"No finished case in {run_dir}; its report stays as it is")
    (run_dir / "quality" / "quality.json").write_text(
        json.dumps(cases, ensure_ascii=False, indent=1), encoding="utf-8"
    )
    lines = [
        f"# What the reader received: {run_dir.name}",
        "",
        "The measures are not added up: a good one does not make up for a bad one.",
        "",
    ]
    for pack in PACKS:
        chosen = [c for c in cases if c["pack"] == pack]
        if not chosen:
            continue
        lines += [
            f"## Pack: {pack}, {len(chosen)} cases",
            "",
            *summary(chosen),
            "",
            "| Case | Card | Level on the card and in the report | Worst problem | Where |",
            "|---|---|---|---|---|",
        ]
        for c in chosen:
            why = "; ".join(r.replace("|", "/").replace("\n", " ")[:220] for r in c["reasons"][:4])
            level = f"{c['level']['card']}, {c['level']['report']}" if c["level"]["card"] else "-"
            lines.append(f"| {c['scenario_id']} | {c['selection']} | {level} | **{c['problem']}** | {why} |")
        lines += ["", *(variants(chosen) if pack == "names" else [])]
    (run_dir / "quality" / "QUALITY.md").write_text("\n".join(lines), encoding="utf-8")
    print("\n".join(lines))


def main() -> None:
    """Run one command."""
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    parser.add_argument("command", choices=("prepare", "ask", "report"))
    parser.add_argument("run_dirs", type=Path, nargs="+")
    parser.add_argument("--model", default="gpt-6.3-astra")
    parser.add_argument(
        "--via",
        choices=tuple(CHANNELS),
        default="gateway",
        help="codex uses the signed-in Codex of this computer",
    )
    parser.add_argument("--only", default="", help="beginning of the case name")
    parser.add_argument("--workers", type=int, default=4)
    args = parser.parse_args()
    for run_dir in args.run_dirs:
        if args.command == "prepare":
            prepare(run_dir)
        elif args.command == "ask":
            ask(run_dir, args.model, args.via, args.workers, args.only)
        else:
            write_report(run_dir)


if __name__ == "__main__":
    main()
