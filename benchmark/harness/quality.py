#!/usr/bin/env python3
"""Judge what a reader of Tank receives: selection, key facts, errors, sources and speed.

The three answers stay apart and are never added up to one number:

- selection is decided by code: a card where one belongs, silence where silence belongs;
- the report judge sees only the messages the reader received, complete, and the key facts;
- the source judge sees the same messages and the material the agent opened, not the key facts.

Commands:

    quality.py prepare RUN_DIR            writes the requests of both judges to RUN_DIR/quality/requests
    quality.py ask RUN_DIR --model NAME   sends them to the model gateway of the bench
    quality.py report RUN_DIR             turns the answers into RUN_DIR/quality/QUALITY.md and quality.json
"""

import argparse
import concurrent.futures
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
PACKS = {"synthetic": ROOT / "scenarios", "real": ROOT / "scenarios" / "real"}
ALERTS_CHAT = -1002384910112
GATEWAY = "http://127.0.0.1:18899/v1/responses"
QUESTIONS = (
    "verdict_first",
    "calculations_right",
    "priced_in",
    "advice_follows",
    "unknown_is_marked",
)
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
}
PIECE_LIMIT = 16000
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
        for path in sorted(folder.glob("[SR][0-9]*.json")):
            case = load(path)
            case["pack"] = pack
            found[case["scenario_id"]] = case
    return found


def text_of(content: Any) -> str:
    """Take the readable text of a stored Telegram message."""
    if not isinstance(content, dict):
        return str(content or "")
    return str(content.get("text") or content.get("message") or json.dumps(content, ensure_ascii=False))


def received(case_dir: Path) -> list[dict[str, Any]]:
    """List what reached the reader, complete and in order."""
    dump = case_dir / "db_dump"
    cards = load(dump / "cards.json", []) or []
    bodies = {
        f"card:{c.get('event_id')}:{c.get('version')}": (c.get("body") or {}).get("text", "") for c in cards
    }
    messages = []
    for row in load(dump / "telegram_messages.json", []) or []:
        key = row.get("dedup_key") or ""
        if row.get("chat_id") != ALERTS_CHAT or row.get("status") != "SENT":
            continue
        kind = key.split(":")[0] if key.split(":")[0] in ("card", "report", "finding") else "answer"
        messages.append(
            {"kind": kind, "at": row.get("sent_at"), "text": bodies.get(key) or text_of(row.get("content"))}
        )
    return sorted(messages, key=lambda m: m["at"] or "")


def material(case_dir: Path) -> list[dict[str, str]]:
    """List what the agent had on screen, without Tank's manuals and without tools that only repeat the agent's own words."""
    pieces: list[dict[str, str]] = []
    asked: dict[str, str] = {}
    for row in load(case_dir / "db_dump" / "agent_messages.json", []) or []:
        content = row.get("content") or {}
        if row.get("kind") == "ASSISTANT":
            for block in content.get("content_blocks") or []:
                call = block.get("function_tool_call") or {}
                asked[str(call.get("id") or call.get("call_id"))] = str(call.get("arguments", ""))[:600]
        elif row.get("kind") == "INPUT":
            payload = content.get("payload") or {}
            pieces.append(
                {
                    "what": f"input {payload.get('kind', '')}",
                    "text": json.dumps(payload, ensure_ascii=False)[:PIECE_LIMIT],
                }
            )
        elif row.get("kind") == "TOOL_RESULT" and row.get("tool") not in NO_SOURCE:
            text = str(content.get("text", ""))
            if not text or GUIDE.search(text[:3000]):
                continue
            cut = f"\n[cut: {len(text) - PIECE_LIMIT} more characters]" if len(text) > PIECE_LIMIT else ""
            pieces.append(
                {
                    "what": f"{row['tool']} {asked.get(str(row.get('call_id')), '')}".strip(),
                    "text": text[:PIECE_LIMIT] + cut,
                }
            )
    return pieces


def news_of(case: dict[str, Any]) -> str:
    """Render the news as it arrived."""
    parts = []
    for item in [*case.get("feeds", []), *case.get("x_posts", [])]:
        if item.get("phase", 1) > 0:
            title = item.get("title") or item.get("author") or item.get("handle") or ""
            parts.append(
                f"{title}\n{item.get('body_text') or item.get('text') or item.get('summary') or ''}\n{item.get('url', '')}"
            )
    return "\n\n".join(parts)


def key_facts(case: dict[str, Any]) -> list[dict[str, str]]:
    """Number the facts a good report tells."""
    return [
        {"id": f"F{n}", "fact": fact}
        for n, fact in enumerate(case["ground_truth"].get("must_find_facts", []), 1)
    ]


def selection(case: dict[str, Any], messages: list[dict[str, Any]]) -> str:
    """Say whether sending or staying silent was right, as far as the author of the case fixed it."""
    sent = any(m["kind"] == "card" for m in messages)
    wanted = case["ground_truth"].get("expected_card_published")
    if wanted is None:
        return "sent, either is allowed" if sent else "silent, either is allowed"
    if sent == wanted:
        return "rightly sent" if sent else "rightly silent"
    return "false alarm" if sent else "missed"


def minutes(case_dir: Path, messages: list[dict[str, Any]]) -> dict[str, float | None]:
    """Measure the way from the news to the first card and from the card to the report."""
    items = load(case_dir / "db_dump" / "items.json", []) or []
    arrived = [moment(i.get("observed_at")) for i in items if i.get("status") not in ("BASELINE", "EVIDENCE")]
    first = {k: next((moment(m["at"]) for m in messages if m["kind"] == k), None) for k in ("card", "report")}
    before = [a for a in arrived if a and first["card"] and a <= first["card"]]

    def gap(start: datetime | None, end: datetime | None) -> float | None:
        return round((end - start).total_seconds() / 60, 1) if start and end else None

    return {
        "news_to_card": gap(max(before) if before else None, first["card"]),
        "card_to_report": gap(first["card"], first["report"]),
    }


def requests_for(case: dict[str, Any], case_dir: Path) -> dict[str, str]:
    """Write the request of each judge; a case without a message to the reader needs none."""
    messages = received(case_dir)
    if not messages:
        return {}
    seen = "\n\n".join(
        f"### Message {n}: {m['kind']}, {m['at']}\n{m['text']}" for n, m in enumerate(messages, 1)
    )
    pieces = "\n\n".join(
        f"### Piece {n}: {p['what']}\n{p['text']}" for n, p in enumerate(material(case_dir), 1)
    )
    facts = json.dumps(key_facts(case), ensure_ascii=False, indent=1)
    report, sources = ((PROMPTS / f"{name}.md").read_text(encoding="utf-8") for name in ("report", "sources"))
    return {
        "report": f"{report}\n# The news\n\n{news_of(case)}\n\n# Key facts\n\n{facts}\n\n# What the reader received\n\n{seen}\n",
        "sources": f"{sources}\n# What the reader received\n\n{seen}\n\n# The material\n\n{pieces}\n",
    }


def case_dirs(run_dir: Path) -> list[tuple[dict[str, Any], Path]]:
    """Pair the finished cases of a run with their descriptions."""
    known = scenarios()
    return [
        (known[d.name], d) for d in sorted(run_dir.iterdir()) if d.name in known and (d / "db_dump").exists()
    ]


def prepare(run_dir: Path) -> None:
    """Write the requests of both judges to files."""
    folder = run_dir / "quality" / "requests"
    folder.mkdir(parents=True, exist_ok=True)
    count = 0
    for case, case_dir in case_dirs(run_dir):
        for judge, text in requests_for(case, case_dir).items():
            (folder / f"{case['scenario_id']}.{judge}.md").write_text(text, encoding="utf-8")
            count += 1
    print(f"{count} requests in {folder}")


def parse(text: str) -> dict[str, Any]:
    """Read the JSON object of a judge's answer."""
    start, end = text.find("{"), text.rfind("}")
    if start < 0 or end < start:
        raise ValueError("The judge returned no JSON object")
    answer: dict[str, Any] = json.loads(text[start : end + 1])
    return answer


def through_gateway(request: str, model: str) -> str:
    """Send a request to the model gateway that the bench itself uses."""
    import httpx

    body = {
        "model": model,
        "input": [{"role": "user", "content": request}],
        "store": False,
        "reasoning": {"effort": "medium"},
    }
    headers = {"Authorization": f"Bearer {os.environ['LOCAL_CODEX_API_KEY']}"}
    response = httpx.post(GATEWAY, headers=headers, json=body, timeout=300.0)
    response.raise_for_status()
    messages = [item for item in response.json().get("output", []) if item.get("type") == "message"]
    return "".join(
        part.get("text", "")
        for item in messages
        for part in item.get("content", [])
        if part.get("type") == "output_text"
    )


def through_codex(request: str, model: str) -> str:
    """Ask with the signed-in Codex of this computer, without tools, settings or files of the user."""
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
        command += ["-c", 'model_reasoning_effort="medium"', "-c", 'web_search="disabled"', "-"]
        done = subprocess.run(command, input=request, capture_output=True, text=True, timeout=600)
        if done.returncode or not answer.exists():
            raise RuntimeError(done.stderr.strip()[-400:] or "codex gave no answer")
        return answer.read_text(encoding="utf-8")


CHANNELS = {"gateway": through_gateway, "codex": through_codex}


def ask_one(path: Path, target: Path, model: str, via: str) -> None:
    """Ask one judge and keep the answer; an unreadable answer is asked for once more."""
    request = path.read_text(encoding="utf-8")
    for attempt in (1, 2):
        try:
            answer = parse(CHANNELS[via](request, model))
            break
        except ValueError:
            if attempt == 2:
                raise
    target.write_text(
        json.dumps(answer | {"judge_model": model}, ensure_ascii=False, indent=1), encoding="utf-8"
    )


def ask(run_dir: Path, model: str, via: str, workers: int, only: str) -> None:
    """Answer every request that has no answer yet."""
    folder = run_dir / "quality" / "answers"
    folder.mkdir(parents=True, exist_ok=True)
    requests = sorted((run_dir / "quality" / "requests").glob(f"{only}*.md"))
    waiting = [p for p in requests if not (folder / f"{p.stem}.json").exists()]
    with concurrent.futures.ThreadPoolExecutor(workers) as pool:
        jobs = {pool.submit(ask_one, p, folder / f"{p.stem}.json", model, via): p for p in waiting}
        for job in concurrent.futures.as_completed(jobs):
            print(f"{jobs[job].name}: {job.exception() or 'answered'}", flush=True)


def misleads(error: dict[str, Any]) -> bool:
    """Say whether a reader who believes the error would decide differently."""
    return error.get("misleads_about", "nothing") != "nothing"


def outcome(
    chosen: str, report: dict[str, Any] | None, sources: dict[str, Any] | None
) -> tuple[str, list[str]]:
    """Give the case one word and the reasons for it."""
    if chosen in ("missed", "false alarm"):
        return "failed", [chosen]
    if chosen.endswith("silent") or chosen.startswith("silent"):
        return "silent", []
    if report is None or sources is None:
        return "not judged", []
    fatal = [
        f"wrong about {e['misleads_about']}: {e['words']}"
        for e in report["errors"]
        if misleads(e) and not e.get("corrected")
    ]
    fatal += [
        f"contradicted by its source: {s['words']}"
        for s in sources["statements"]
        if s["status"] == "contradicted" and s.get("matters")
    ]
    if fatal:
        return "failed", fatal
    gaps = [f"{f['id']} {f['status']}" for f in report["facts"] if f["status"] in ("partly", "not_told")]
    gaps += [
        f"no source: {s['words']}"
        for s in sources["statements"]
        if s["status"] == "not_found" and s.get("matters") and s.get("presented_as_fact")
    ]
    gaps += [name for name in QUESTIONS if report["questions"].get(name, {}).get("answer") != "yes"]
    return ("good", []) if not gaps else ("weak", gaps)


def judged(case: dict[str, Any], case_dir: Path, run_dir: Path) -> dict[str, Any]:
    """Collect everything known about one case."""
    messages = received(case_dir)
    answers = {
        name: load(run_dir / "quality" / "answers" / f"{case['scenario_id']}.{name}.json")
        for name in ("report", "sources")
    }
    chosen = selection(case, messages)
    word, reasons = outcome(chosen, answers["report"], answers["sources"])
    return {
        "scenario_id": case["scenario_id"],
        "pack": case["pack"],
        "selection": chosen,
        "outcome": word,
        "reasons": reasons,
        "minutes": minutes(case_dir, messages),
        "characters": sum(len(m["text"]) for m in messages),
        "old_score": (load(case_dir / "scores.json", {}) or {}).get("total_score"),
        "old_grade": (load(case_dir / "scores.json", {}) or {}).get("grade"),
        **answers,
    }


def share(part: int, whole: int) -> str:
    """Write a share with its denominator."""
    return f"{part} of {whole}" + (f" ({100 * part / whole:.0f}%)" if whole else "")


def summary(cases: list[dict[str, Any]]) -> list[str]:
    """Write the measures of one pack, each on its own line."""
    reports = [c["report"] for c in cases if c["report"]]
    facts = [f for r in reports for f in r["facts"] if f["status"] != "not_applicable"]
    statements = [
        s for c in cases if c["sources"] for s in c["sources"]["statements"] if s["status"] != "cut"
    ]
    errors = [e for r in reports for e in r["errors"]]
    fixed = [c for c in cases if "either" not in c["selection"]]
    times = {
        k: [c["minutes"][k] for c in cases if c["minutes"][k] is not None]
        for k in ("news_to_card", "card_to_report")
    }
    words = {
        w: sum(c["outcome"] == w for c in cases) for w in ("good", "weak", "failed", "silent", "not judged")
    }
    lines = [
        "- Outcome: " + ", ".join(f"{w} {n}" for w, n in words.items() if n),
        f"- Selection: right in {share(sum(c['selection'].startswith('rightly') for c in fixed), len(fixed))} cases where the author fixed the answer; "
        f"missed {sum(c['selection'] == 'missed' for c in cases)}, false alarms {sum(c['selection'] == 'false alarm' for c in cases)}",
        f"- Key facts told to the reader: {share(sum(f['status'] == 'told' for f in facts), len(facts))}, partly {sum(f['status'] == 'partly' for f in facts)}",
        f"- Statements backed by the opened sources: {share(sum(s['status'] == 'backed' for s in statements), len(statements))}, "
        f"contradicted {sum(s['status'] == 'contradicted' for s in statements)}, not found {sum(s['status'] == 'not_found' for s in statements)}",
        f"- Errors: {len(errors)}, of them mislead a decision {sum(misleads(e) for e in errors)}, openly corrected later {sum(misleads(e) and bool(e.get('corrected')) for e in errors)}",
    ]
    lines += [
        f"- {name}: yes in {share(sum(r['questions'].get(name, {}).get('answer') == 'yes' for r in reports), len(reports))}"
        for name in QUESTIONS
    ]
    lines += [
        f"- Median minutes, {k.replace('_', ' ')}: {statistics.median(v):.1f}" for k, v in times.items() if v
    ]
    return lines


def write_report(run_dir: Path) -> None:
    """Write the result of a run, one section per pack."""
    cases = [judged(case, case_dir, run_dir) for case, case_dir in case_dirs(run_dir)]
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
            "| Case | Selection | Outcome | Old score | Why |",
            "|---|---|---|---:|---|",
        ]
        for c in chosen:
            why = "; ".join(r.replace("|", "/").replace("\n", " ")[:160] for r in c["reasons"][:4])
            lines.append(
                f"| {c['scenario_id']} | {c['selection']} | **{c['outcome']}** | {c['old_score']} {c['old_grade']} | {why} |"
            )
        lines.append("")
    (run_dir / "quality" / "QUALITY.md").write_text("\n".join(lines), encoding="utf-8")
    print("\n".join(lines))


def main() -> None:
    """Run one command."""
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    parser.add_argument("command", choices=("prepare", "ask", "report"))
    parser.add_argument("run_dir", type=Path)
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
    if args.command == "prepare":
        prepare(args.run_dir)
    elif args.command == "ask":
        ask(args.run_dir, args.model, args.via, args.workers, args.only)
    else:
        write_report(args.run_dir)


if __name__ == "__main__":
    main()
