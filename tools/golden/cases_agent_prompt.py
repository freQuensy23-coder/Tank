import json
import re
from types import SimpleNamespace

from cases_news_store import LEFT_OUT, columns, ingest, parsed_rows
from cases_tools_contract_arguments import CONFIG, Frozen
from cases_tools_contract_schema import TOOLS
from record import ROOT

from tank.agents.context import ModelContext
from tank.event_tools import EventToolService
from tank.openma_sync import AGENTS, SYSTEM, skill_digest
from tank.storage import MemoryRepository
from tank.util import canonical_json, sha256

PROMPT = "internal/agent/prompt/testdata/golden/prompt.jsonl.gz"
MESSAGES = "internal/agent/modelctx/testdata/golden/messages.jsonl.gz"
REMINDERS = "internal/agent/modelctx/testdata/golden/reminders.jsonl.gz"
ANALYST = "tank-event-analyst"
SKILLS = ROOT / "internal/agent/prompt/testdata/config/skills"
GUIDANCE = ROOT / "vendor/openma/apps/agent/src/harness/platform-guidance.ts"
SOURCES = {row["source_id"]: row for row in json.loads((CONFIG / "sources.yaml").read_text())["sources"]}
PARSED = {name: (source_id, parsed) for name, source_id, parsed in parsed_rows()}
SESSION = "SES-00000000000000000000000001"
EVENT = "EVT-00000000000000000000000001"
WATCH = "CND-00000000000000000000000001"
CALL = "CAL-00000000000000000000000001"
TURN = "turn"
AT = "2026-12-23T12:00:00Z"
EVENT_ONLY = {"timing_confidence", "checked_sources", "best_source_class"}


def system_prompt():
    source = GUIDANCE.read_text()
    guidance = [
        json.loads(re.search(rf"export const {name} =\s*(\".*\");", source)[1])
        for name in ("authenticatedCommandGuidance", "loopStopGuidance", "sessionOutputsGuidance")
    ]
    skills = [
        f'<skill name="{name}">\n{(SKILLS / name / "SKILL.md").read_text().strip()}\n</skill>'
        for name in AGENTS[ANALYST][1]
    ]
    parts = [SYSTEM, *guidance, *skills]
    return {"parts": [sha256(part) for part in parts], "whole": sha256("\n\n".join(parts))}


def skill_digests():
    files = {
        f"skills/{path.relative_to(SKILLS).as_posix()}": path for path in SKILLS.rglob("*") if path.is_file()
    }
    frozen = SimpleNamespace(_config_snapshot=files, read_config_bytes=lambda name: files[name].read_bytes())
    return {name: skill_digest(frozen, name) for name in AGENTS[ANALYST][1]}


def tool_list():
    kept = [row for name, row in TOOLS.items() if name != "propose_pattern"]
    kept.sort(key=lambda row: row["name"] != "web_search")
    return [[row["name"], row["description"], canonical_json(row["input_schema"])] for row in kept]


def item_id(number):
    return f"ITM-{number:026d}"


def without_precisions(value):
    if isinstance(value, dict):
        return {key: without_precisions(item) for key, item in value.items() if "_prec_" not in f"{key}_"}
    return [without_precisions(item) for item in value] if isinstance(value, list) else value


def accepted_event(event):
    shown = {key: value for key, value in event.items() if key not in EVENT_ONLY}
    shown["lifecycle"] = {"DETECTED": "OPEN"}.get(event["lifecycle"], event["lifecycle"])
    shown["event_time"] = {key: event["event_time"][key] for key in ("value", "precision")}
    if event["next_milestone"]:
        shown["next_milestone"] = {
            key: event["next_milestone"][key]
            for key in ("kind", "due_at", "source")
            if key in event["next_milestone"]
        }
    return shown


def accepted_item(item):
    return {key: value for key, value in item.items() if key not in LEFT_OUT}


def accepted(content):
    content = without_precisions(content)
    if content.get("item"):
        content["item"] = accepted_item(content["item"])
    if content.get("current_event"):
        content["current_event"] = accepted_event(content["current_event"])
    return content


async def world(items, extraction, expired):
    repo = MemoryRepository()
    tools = EventToolService(repo, Frozen(), None, None)
    tools.settings.config_version = tools.settings.code_version = "test"
    tools.settings.ops_progress_enabled = False
    stored = []
    for number, given in enumerate(items, 1):
        row = {**await ingest(given["source"], given["parsed"]), "item_id": item_id(number)}
        row.pop("source", None)
        await repo.put("ingest.source_items", row["item_id"], row)
        stored.append(row)
    session = {"session_id": SESSION, "event_id": None}
    if extraction:
        recorded = await tools.record_event({**extraction, "item_id": item_id(1)}, {})
        session["event_id"] = recorded["event_id"]
        if expired:
            event = await repo.get("evt.events", recorded["event_id"])
            await repo.put(
                "evt.events",
                event["event_id"],
                {**event, "call_expired": True, "call_expired_ids": [CALL]},
            )
    return repo, session, stored


async def message(payload, items, extraction, expired):
    repo, session, stored = await world(items, extraction, expired)
    wanted = next((row for row in stored if row["item_id"] == payload.get("item_id")), None)
    return canonical_json(accepted(await ModelContext(repo, Frozen(), session).message(payload, wanted)))


async def merged(payload, items, extraction, expired):
    repo, session, stored = await world(items, extraction, expired)
    context = ModelContext(repo, Frozen(), session)
    shown = []
    for key in payload["item_ids"]:
        single = {"kind": payload["kind"], "event_id": payload["event_id"], "item_id": key}
        row = next(row for row in stored if row["item_id"] == key)
        shown.append(accepted(await context.message(single, row)))
    if len(shown) == 1:
        return canonical_json(shown[0])
    whole = dict(shown[0])
    del whole["item"]
    del whole["message"]["document"]
    return canonical_json({**whole, "items": [one["item"] for one in shown]})


async def reminder(payload, items, refused):
    repo, session, stored = await world(items, None, False)
    for number, (tool, status, reason) in enumerate(refused):
        await repo.put(
            "ops.tool_calls",
            f"call-{number}",
            {
                "session_id": SESSION,
                "call_id": f"call-{number}",
                "tool": tool,
                "status": status,
                "native_turn_message_id": TURN,
                "native_turn_call_index": number,
                "result": {"ok": False, "error": {"reason": reason}},
            },
        )
    payload = {**payload, "turn_message_id": TURN}
    return canonical_json(
        await ModelContext(repo, Frozen(), session).message(payload, stored[0] if stored else None)
    )


def given(name=None, source_id="S01", **parsed):
    if name:
        source_id, parsed = PARSED[name]
    source = SOURCES[source_id]
    parsed = {key: value for key, value in parsed.items() if key != "_payload"}
    return {"source": source, "parsed": parsed, "stored": columns(source, parsed)}


def plain(title="Protocol fee goes live", text="The fee is live.", url="https://example.org/fee"):
    return given(
        external_id="1",
        title=title,
        text=text,
        url=url,
        published_at="2026-12-23T10:00:00Z",
        published_at_precision="EXACT",
    )


def claim(quote, state=None, verified=True, evidence=(1,)):
    return {
        "type": "STATE" if state else "FACT",
        "subject": "World",
        "predicate": "launched",
        "object": "fee",
        "state_claim": state,
        "quote": quote,
        "verified": verified,
        "directionality": "BOTH",
        "evidence_class": "PRIMARY_FACT",
        "evidence": [{"item_id": item_id(number), "quote": quote} for number in evidence],
    }


def extraction(**changes):
    start = {"value": "2026-12-23T10:00:00Z", "precision": "EXACT", "quote": None}
    return {
        "is_event": True,
        "statement": f"Protocol fee goes live, see {EVENT}",
        "certainty": "HIGH",
        "certainty_reason": "Official text",
        "entities": [{"entity_id": "world", "role": "ACTOR"}],
        "token_ids": ["world:WLD"],
        "event_time": start,
        "public_at": {**start, "basis": "Article timestamp"},
        "freshness": "FRESH",
        "claims": [claim("The fee is live.", "LIVE")],
        "next_milestone": None,
        "checked_sources": ["https://example.org/fee"],
        **changes,
    }


def message_cases():
    new = {"kind": "NEW_ITEM", "item_id": item_id(1)}
    added = {"kind": "ITEM_ADDED", "item_id": item_id(1), "event_id": EVENT}
    for name in PARSED:
        yield f"item {name}", (new, [given(name)], None, False)
    yield "a re-analysed item", ({**new, "reanalysis_attempt": 2}, [plain()], None, False)
    hidden = f"Refers to {EVENT}, {'a' * 40} and https://example.org/{'b' * 64}"
    yield "text that looks like an id", (new, [plain(hidden, hidden)], None, False)
    yield "text named like a token", (new, [plain("uniswap:UNI", "uniswap")], None, False)
    yield "an item of a known event", (added, [plain()], extraction(), False)
    unknown = {"value": None, "precision": None, "quote": None}
    vote = {"kind": "Vote ends", "due_at": "2026-12-26T10:00:00Z", "source_id": "S01"}
    facts = [
        claim("First", "APPROVED", True, (1, 2, 1)),
        claim("Second", None, False),
        claim("Third", "PAUSED", True, (2,)),
        claim("Fourth", None, True, ()),
    ]
    rich = extraction(
        claims=facts,
        next_milestone=vote,
        event_time=unknown,
        certainty="LOW",
        token_ids=["world:WLD", "uniswap:UNI"],
        entities=[{"entity_id": "world", "role": "ACTOR"}, {"entity_id": "uniswap", "role": "TARGET"}],
    )
    pair = [plain(), given("post-quoted")]
    yield "an event with several facts", (added, pair, rich, False)
    bare = extraction(claims=[], entities=[], token_ids=[], event_time=unknown)
    yield "an event without facts", (added, [plain()], bare, False)

    condition = {
        "cond_id": WATCH,
        "event_id": EVENT,
        "token_id": "uniswap:UNI",
        "role": "UPGRADE",
        "human_text": "Data confidence becomes high",
        "expr": {"metric": "dc.class", "op": "==", "value": "HIGH"},
        "status": "FIRED",
        "created_at": "2026-12-23T10:00:00Z",
        "expires_at": "2026-12-26T10:00:00Z",
        "fired_at": AT,
        "last_evaluated_at": AT,
        "counters": {
            "dc.class@": {"value": "HIGH", "matched": True, "since": AT, "observations": 1.0},
        },
    }
    fired = {"kind": "CONDITION_FIRED", "event_id": EVENT, "watch_id": WATCH}
    yield (
        "a fired condition",
        ({**fired, "token_id": "uniswap:UNI", "condition": condition}, [plain()], extraction(), False),
    )
    question = {"review_at": AT, "review_question": f"Did {EVENT} pay the uniswap fee?"}
    timed = {
        **{key: value for key, value in condition.items() if key not in {"counters", "role", "expr"}},
        "token_id": None,
        "role": "AGENT",
        "agent_defined": True,
        "human_text": question["review_question"],
        "expr": question,
    }
    yield (
        "a timed review",
        ({**fired, "token_id": None, "condition": timed, **question}, [plain()], extraction(), False),
    )
    for name, instruction in {
        "due": "Verify outcome against the scheduled official source; retain a quote. "
        "Mark a missed window explicitly.",
        "missed": "Milestone verification window elapsed without accepted resolution.",
    }.items():
        payload = {
            "kind": "MILESTONE",
            "event_id": EVENT,
            "watch_id": WATCH,
            "milestone": "Vote ends",
            "outcome": None,
            "quotes": [],
            "evidence": [],
            "verification_required": True,
            "instruction": instruction,
        }
        yield f"a milestone {name}", (payload, [plain()], extraction(next_milestone=vote), False)
    call = {
        "call_id": CALL,
        "event_id": EVENT,
        "token_id": "world:WLD",
        "status": "OPEN",
        "opened_by_version": 1,
        "opened_at": "2026-12-16T12:00:00Z",
        "entry_ref_price": "1.250",
        "invalidation_price": None,
    }
    yield (
        "an expired call",
        ({"kind": "CALL_EXPIRED", "event_id": EVENT, "call": call}, [plain()], extraction(), True),
    )


def reminder_cases():
    base = {
        "kind": "COMPLETION_REMINDER",
        "session_id": SESSION,
        "item_id": item_id(1),
        "reminded_kind": "NEW_ITEM",
        "attempt": 1,
        "reminder": 1,
        "reminder_limit": 20,
    }
    joined = {**base, "reminded_kind": "ITEM_ADDED", "reminder": 7, "attempt": 3}
    assess = {**base, "missing": "ASSESSMENT", "event_id": EVENT, "reminder": 2}
    refused = [
        ["record_event", "REFUSED", "$.event_time.quote: required field missing"],
        ["web_search", "ERROR", None],
        ["merge_into", "REFUSED", f"$.event_id: {EVENT} is\nunknown to uniswap:UNI"],
    ]
    for name, payload in {"new": base, "added": joined, "assessment": assess}.items():
        yield f"{name}", (payload, [plain()], [])
        yield f"{name} after refusals", (payload, [plain()], refused)
    long = "\u00a0Длинный  заголовок\n" * 20
    for name, one in {
        "long title": plain(long),
        "title with ids": plain(f"{EVENT} and https://example.org/{'a' * 40} {'c' * 40}"),
        "title of a token": plain("uniswap:UNI"),
        "title of an entity": plain("uniswap"),
        "no url": plain("Only a title", "x", None),
        "no title": plain(""),
    }.items():
        yield name, (base, [one], [])
    yield "no item", (base, [], [])


def cases():
    yield PROMPT, "system", system_prompt, ()
    yield PROMPT, "tools", tool_list, ()
    yield PROMPT, "skills", skill_digests, ()
    for name, args in message_cases():
        yield MESSAGES, name, message, args
    union = {
        "kind": "ITEM_ADDED",
        "event_id": EVENT,
        "absorbed_event_id": "EVT-00000000000000000000000002",
        "item_ids": [item_id(2), item_id(1), item_id(3)],
        "reading_ids": ["OBS-00000000000000000000000001"],
    }
    three = [plain(), given("post-quoted"), given("vote")]
    yield MESSAGES, "a merge of three items", merged, (union, three, extraction(), False)
    single = {**union, "item_ids": [item_id(2)]}
    yield MESSAGES, "a merge of one item", merged, (single, three, extraction(), False)
    for name, args in reminder_cases():
        yield REMINDERS, name, reminder, args
