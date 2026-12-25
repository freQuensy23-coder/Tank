#!/usr/bin/env python3
"""Judge what a reader of Tank receives: selection, key facts, errors, sources and speed.

The three answers stay apart and are never added up to one number:

- selection is decided by code: a card where one belongs, silence where silence belongs;
- the report judge sees only the messages the reader received, complete, and the key facts;
- the source judge sees the same messages and the material the agent opened, not the key facts.

A real case is replayed in the past. There a third judge, who can search the web, reads the same material and looks
for anything from the future. A case where the agent learned how the story went on is void and does not count.

Commands:

    quality.py prepare RUN_DIR            writes the requests of both judges to RUN_DIR/quality/requests
    quality.py ask RUN_DIR --model NAME   sends them to the model gateway of the bench
    quality.py report RUN_DIR             turns the answers into RUN_DIR/quality/QUALITY.md and quality.json
    quality.py compare RUN_DIR RUN_DIR    puts the runs side by side: one line per case, and for the pack `names`
                                          one line per founder and per kind of opinions others have already published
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
MANY_FACTS = 4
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
        answer = row.get("kind") == "ANSWER" and row.get("reply_to") is not None
        if row.get("status") != "SENT" or row.get("chat_id") != ALERTS_CHAT and not answer:
            continue
        kind = key.split(":")[0] if key.split(":")[0] in ("card", "report", "finding") else "answer"
        messages.append(
            {"kind": kind, "at": row.get("sent_at"), "text": bodies.get(key) or text_of(row.get("content"))}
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
        f"### Piece {n}{', seen at ' + p['at'] if p.get('at') else ''}: {p['what']}\n{p['text']}"
        for n, p in enumerate(material(case_dir), 1)
    )
    facts = json.dumps(key_facts(case), ensure_ascii=False, indent=1)
    report, sources = ((PROMPTS / f"{name}.md").read_text(encoding="utf-8") for name in ("report", "sources"))
    requests = {
        "report": f"{report}\n# The news\n\n{news_of(case, case_dir)}\n\n# Key facts\n\n{facts}\n\n{extras(case)}# What the reader received\n\n{seen}\n",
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


def through_gateway(request: str, model: str, search: bool = False) -> str:
    """Send a request to the model gateway that the bench itself uses."""
    import httpx

    body = {
        "model": model,
        "input": [{"role": "user", "content": request}],
        "store": False,
        "reasoning": {"effort": "medium"},
    }
    if search:
        body["tools"] = [{"type": "web_search"}]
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
    return kept is not None and kept.get("question", fingerprint(request)) == fingerprint(request)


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


def ask(run_dir: Path, model: str, via: str, workers: int, only: str, judge: str = "") -> None:
    """Answer every request that has no answer yet."""
    folder = run_dir / "quality" / "answers"
    folder.mkdir(parents=True, exist_ok=True)
    requests = sorted((run_dir / "quality" / "requests").glob(f"{only}*{judge}.md"))
    waiting = [p for p in requests if not answered(p, folder / f"{p.stem}.json")]
    with concurrent.futures.ThreadPoolExecutor(workers) as pool:
        jobs = {pool.submit(ask_one, p, folder / f"{p.stem}.json", model, via): p for p in waiting}
        for job in concurrent.futures.as_completed(jobs):
            print(f"{jobs[job].name}: {job.exception() or 'answered'}", flush=True)


def misleads(error: dict[str, Any]) -> bool:
    """Say whether a reader who believes the error would decide differently."""
    return error.get("misleads_about", "nothing") != "nothing"


def outcome(
    chosen: str,
    report: dict[str, Any] | None,
    sources: dict[str, Any] | None,
    time: dict[str, Any] | None = None,
) -> tuple[str, list[str]]:
    """Give the case one word and the reasons for it."""
    future = [leak for leak in (time or {}).get("leaks", []) if leak.get("story") or leak.get("used")]
    if future:
        return "void", [f"knew the future: {leak['words']}" for leak in future]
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
    if len(report["facts"]) >= MANY_FACTS and len(gaps) == 1:
        gaps = []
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
        for name in ("report", "sources", "time", "advice")
    }
    chosen = selection(case, messages)
    word, reasons = outcome(chosen, answers["report"], answers["sources"], answers["time"])
    if "live" in case and messages and not answers["time"] and word != "not judged":
        word, reasons = "not judged", ["nobody has looked for the future yet"]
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
    words = {
        w: sum(c["outcome"] == w for c in cases)
        for w in ("good", "weak", "failed", "silent", "void", "not judged")
    }
    cases = [c for c in cases if c["outcome"] != "void"]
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
    lines = [
        "- Outcome: " + ", ".join(f"{w} {n}" for w, n in words.items() if n),
        f"- Selection: right in {share(sum(c['selection'].startswith('rightly') for c in fixed), len(fixed))} cases where the author fixed the answer; "
        f"missed {sum(c['selection'] == 'missed' for c in cases)}, false alarms {sum(c['selection'] == 'false alarm' for c in cases)}",
        f"- Key facts told to the reader: {share(sum(f['status'] == 'told' for f in facts), len(facts))}, partly {sum(f['status'] == 'partly' for f in facts)}",
        f"- Statements backed by the opened sources: {share(sum(s['status'] == 'backed' for s in statements), len(statements))}, "
        f"contradicted {sum(s['status'] == 'contradicted' for s in statements)}, not found {sum(s['status'] == 'not_found' for s in statements)}",
        *further(reports),
        f"- Errors: {len(errors)}, of them mislead a decision {sum(misleads(e) for e in errors)}, openly corrected later {sum(misleads(e) and bool(e.get('corrected')) for e in errors)}",
    ]
    lines += [
        f"- {name}: yes in {share(sum(r['questions'].get(name, {}).get('answer') == 'yes' for r in reports), len(reports))}"
        for name in QUESTIONS
    ]
    if reports:
        length = statistics.median(c["characters"] for c in cases if c["report"])
        lines.append(f"- Median length for the reader: {length:.0f} characters")
    lines += [
        f"- Median minutes, {k.replace('_', ' ')}: {statistics.median(v):.1f}" for k, v in times.items() if v
    ]
    return lines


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


def said(case: dict[str, Any], stage: str, token: str) -> dict[str, str]:
    """Return what one stage of the messages told the reader about a token."""
    answers = (case.get("advice") or {}).get(stage) or []
    return next((a for a in answers if a["token"].upper() == token), {"action": "-", "direction": "-"})


def grouped(runs: list[list[dict[str, Any]]], known: dict[str, dict[str, Any]]) -> list[str]:
    """Compare the founders and the kinds of published opinions of the pack `names` over all runs."""
    cases = [c for run in runs for c in run if known[c["scenario_id"]].get("variant")]
    if not cases:
        return []
    facts = [f["id"] for f in key_facts(known[cases[0]["scenario_id"]])]
    lines = [
        "",
        "| Variant | Runs | No card | First card: price | Report: price | Report: advice | "
        + " | ".join(f"{f} told" for f in facts)
        + " | Good, weak, failed |",
        "|---|---:|---:|---|---|---|" + "---:|" * (len(facts) + 1),
    ]
    for kind in ("founder", "voices"):
        values = dict.fromkeys(known[c["scenario_id"]]["variant"][kind] for c in cases)
        for value in values:
            part = [c for c in cases if known[c["scenario_id"]]["variant"][kind] == value]
            if kind == "founder":
                part = [c for c in part if known[c["scenario_id"]]["variant"]["voices"] != "mirror"]
            token = {
                c["scenario_id"]: known[c["scenario_id"]]["active_tokens"][0].split(":")[1] for c in part
            }
            sent = [c for c in part if c["report"]]

            def counted(stage: str, name: str, sent: list[dict[str, Any]] = sent, token: Any = token) -> str:
                found = [said(c, stage, token[c["scenario_id"]])[name] for c in sent]
                return ", ".join(f"{w} {found.count(w)}" for w in dict.fromkeys(sorted(found)))

            told = [
                sum(f["status"] == "told" for c in sent for f in c["report"]["facts"] if f["id"] == name)
                for name in facts
            ]
            outcomes = "/".join(str(sum(c["outcome"] == w for c in part)) for w in ("good", "weak", "failed"))
            lines.append(
                f"| {kind}: {value} | {len(part)} | {len(part) - len(sent)} | {counted('card', 'direction')} | {counted('report', 'direction')} | "
                f"{counted('report', 'action')} | " + " | ".join(map(str, told)) + f" | {outcomes} |"
            )
    return lines


def compare(run_dirs: list[Path]) -> None:
    """Put several runs side by side."""
    known = scenarios()
    runs = [[judged(case, case_dir, run) for case, case_dir in case_dirs(run)] for run in run_dirs]
    names = sorted({c["scenario_id"] for run in runs for c in run})
    lines = ["| Case | " + " | ".join(run.name for run in run_dirs) + " |", "|---|" + "---|" * len(runs)]
    for name in names:
        cells = []
        for run in runs:
            case = next((c for c in run if c["scenario_id"] == name), None)
            facts = (case["report"] or {}).get("facts", []) if case else []
            told = [f["status"] == "told" for f in facts if f["status"] != "not_applicable"]
            cells.append(
                "-" if not case else case["outcome"] + (f", facts {sum(told)} of {len(told)}" if told else "")
            )
        lines.append(f"| {name} | " + " | ".join(cells) + " |")
    lines += grouped(runs, known)
    print("\n".join(lines))


def main() -> None:
    """Run one command."""
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    parser.add_argument("command", choices=("prepare", "ask", "report", "compare"))
    parser.add_argument("run_dirs", type=Path, nargs="+")
    parser.add_argument("--model", default="gpt-6.3-astra")
    parser.add_argument(
        "--via",
        choices=tuple(CHANNELS),
        default="gateway",
        help="codex uses the signed-in Codex of this computer",
    )
    parser.add_argument("--only", default="", help="beginning of the case name")
    parser.add_argument(
        "--judge", default="", choices=("", "report", "sources", "time"), help="ask only one judge"
    )
    parser.add_argument("--workers", type=int, default=4)
    args = parser.parse_args()
    if args.command == "compare":
        compare(args.run_dirs)
        return
    for run_dir in args.run_dirs:
        if args.command == "prepare":
            prepare(run_dir)
        elif args.command == "ask":
            ask(run_dir, args.model, args.via, args.workers, args.only, args.judge and f".{args.judge}")
        else:
            write_report(run_dir)


if __name__ == "__main__":
    main()
