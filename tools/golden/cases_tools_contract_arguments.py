import copy
import json
from types import SimpleNamespace

from cases_tools_contract_schema import CONFIG, REGISTRY, TOOLS, example

from tank.agents.context import ModelContext, clean_value
from tank.storage import MemoryRepository
from tank.util import canonical_json

ARGUMENTS = "internal/toolargs/testdata/golden/arguments.jsonl.gz"
RESULTS = "internal/toolargs/testdata/golden/results.jsonl.gz"
REFERENCES = "internal/toolargs/testdata/golden/references.jsonl.gz"
WORLD = json.loads((CONFIG.parent / "world.json").read_text())
SOURCES = json.loads((CONFIG / "sources.yaml").read_text())


def record_id(prefix, number):
    return f"{prefix}-{number:026d}"


class Frozen:
    def load_config(self, name):
        return {"registry": REGISTRY, "sources": SOURCES}[name]

    def read_config_json(self, relative):
        return json.loads((CONFIG / relative).read_text())


async def boundary(session):
    repo = MemoryRepository()
    for table, field, key in (
        ("ingest.source_items", "items", "item_id"),
        ("evt.events", "events", "event_id"),
        ("evt.claims", "claims", "claim_id"),
        ("ana.watch_conditions", "conditions", "cond_id"),
    ):
        for row in WORLD[field]:
            await repo.put(table, row[key], copy.deepcopy(row))
    return ModelContext(repo, Frozen(), session)


async def arguments(tool, event_id, item_id, raw):
    payload = {"kind": "NEW_ITEM", "item_id": item_id} if item_id else {"kind": "MILESTONE"}
    session = {
        "session_id": "SES-1",
        "event_id": event_id,
        "active_message_id": "active",
        "message_log": [{"message_id": "active", "payload": payload}],
        "item_id": record_id("ITM", 9) if event_id else None,
    }
    return await (await boundary(session)).arguments(tool, json.loads(raw))


async def result(tool, value):
    context = await boundary({})
    return canonical_json(clean_value(await context.result(tool, value)))


async def unknown_result(tool, value):
    context = ModelContext(SimpleNamespace(get=nothing), Frozen(), {})
    return canonical_json(clean_value(await context.result(tool, value)))


async def nothing(*_):
    return None


EVENT, OTHER = record_id("EVT", 1), record_id("EVT", 2)
ITEM = record_id("ITM", 1)
CLAIM, SECOND, FOREIGN = (record_id("CLM", n) for n in (1, 2, 3))
WATCH, FOREIGN_WATCH = record_id("CND", 1), record_id("CND", 2)
MOMENT = {"value": "2026-12-23T10:00:00Z", "precision": "EXACT", "quote": None}
RECORDED = {
    "is_event": True,
    "statement": "World product is live",
    "certainty": "HIGH",
    "certainty_reason": "Official launch",
    "entities": [{"entity_id": "world", "role": "ACTOR"}],
    "token_ids": ["world:WLD"],
    "event_time": MOMENT,
    "public_at": dict(MOMENT, basis="Primary source"),
    "freshness": "FRESH",
    "next_milestone": None,
    "checked_sources": ["https://example.org/launch"],
    "claims": [
        {
            "type": "STATE",
            "subject": "World",
            "predicate": "launched",
            "object": "product",
            "state_claim": "LIVE",
            "verified": True,
            "directionality": "BOTH",
            "evidence_class": "PRIMARY_FACT",
            "quote": "Product is live.",
            "evidence": [{"item_id": ITEM, "quote": "Product is live."}],
        }
    ],
}
OBSERVED = {
    "link": "CORROBORATION",
    "claims": [],
    "freshness": "FRESH",
    "public_at": dict(MOMENT, basis="Source"),
}
CARD = {"kind": "FULL", "what": "World launched", "verdict": "Live", "why": []}
MILESTONE = {"milestone": "Mainnet", "due_at": "2026-11-01T00:00:00Z", "source_id": "S15"}
EDGE = {
    "entity_id": "world",
    "token_id": "world:WLD",
    "role": "PRIMARY",
    "layer": "ISSUER_PRODUCT",
    "direction": "POSITIVE",
    "causal_chain": "World runs the product",
    "directionality": "BOTH",
    "exposure_score": 8,
    "edge_certainty": "HIGH",
    "evidence": [CLAIM],
}


def assessment(scores, evidence):
    return {
        "assessment": {
            "dims": {
                name: {
                    "value": value,
                    "reason": None if value is not None else "NOT_SUPPORTED",
                    "rationale": "Judged from the launch",
                    "evidence": evidence if value else [],
                }
                for name, value in scores.items()
            },
            "class": "MATERIAL",
            "impact_horizon": {
                "impact_start": "WEEKS",
                "ramp_shape": "GRADUAL",
                "dependencies": [],
                "time_to_materiality": "Unknown",
                "timing_confidence": "LOW",
            },
        }
    }


SCORES = {
    "economic_directness": 4,
    "magnitude": None,
    "permanence": 6,
    "distribution_expansion": 0,
    "mechanical_flows": None,
    "surprise": 8,
    "implementation": None,
}


def claimed(**changes):
    return dict(RECORDED, claims=[dict(RECORDED["claims"][0], **changes)])


def argument_cases():
    reference = {"statement": "World product is live"}
    given = [
        ("list_open_events", {"token_id": "", "entity_id": ""}),
        ("list_open_events", {"token_id": None, "entity_id": "uniswap"}),
        ("list_open_events", {"token_id": "nope:NOPE", "entity_id": ""}),
        ("list_open_events", {"token_id": "cow-protocol:COW"}),
        ("list_open_events", {"token_id": "worldcoin:WLD"}),
        ("list_open_events", {"entity_id": "Uniswap Labs"}),
        ("list_open_events", {"entity_or_token": "Uniswap"}),
        ("list_open_events", {"name": "Ripple"}),
        ("list_open_events", {"token_id": "ripple:XRP"}),
        ("get_registry", {"token_id": "", "entity_id": None}),
        ("get_registry", {"token_id": "uniswap:UNI", "entity_id": ""}),
        ("get_registry", {"entity_id": "cow-protocol"}),
        ("get_registry", {"entity_id": "solana's"}),
        ("get_registry", {"entity_or_token": "Uniswap"}),
        ("search_tank_items", {"query": "x", "days": "", "source_ids": None}),
        ("search_tank_items", {"query": "x", "days": None, "source_ids": ["S14"]}),
        ("search_tank_items", {"query": "x", "source_ids": ["S14", "SEC"]}),
        ("search_tank_items", {"query": None, "days": None}),
        ("search_tank_items", {"days": ""}),
        ("search_tank_items", {"query": "x", "days": 0}),
        ("search_tank_items", {"query": "x", "sources": ["SEC"]}),
        ("search_tank_items", {"query": "x", "limit": 5, "zeta": 1}),
        ("fetch_page", {"url": "https://example.org/a", "timeout_s": ""}),
        ("fetch_page", {"url": "https://example.org/a", "timeout_s": 0}),
        ("web_search", {"query": f"see {EVENT} and session_notes_of_the_day_before"}),
        ("get_token_facts", {"token_id": "BTC"}),
        ("get_token_facts", {"token_id": "Bitcoin (BTC)"}),
        ("get_token_facts", {"token": "BTC"}),
        ("get_item", {}),
        ("get_item", {"item_id": record_id("ITM", 2)}),
        ("get_item", {"item_id": record_id("ITM", 99)}),
        ("get_item", {"item_id": EVENT}),
        ("get_item", {"item_id": "anything"}),
        ("get_item", {"item_id": "web-1"}),
        ("get_item", {"document": {"url": "https://example.org/launch"}}),
        ("get_event", {}),
        ("get_event", {"event_id": OTHER}),
        ("get_event", {"event_id": CLAIM}),
        ("get_event", {"event_id": record_id("EVT", 99)}),
        ("get_event", {"event": reference}),
        ("merge_into", {"event_id": EVENT}),
        ("merge_into", {"event": reference}),
        *[("merge_into", {"event_id": record_id("EVT", n)}) for n in (2, 3, 4, 5, 99)],
        ("merge_into", {}),
        ("get_decision", {"token_id": "world:WLD"}),
        ("get_decision", {"token": "World (WLD)"}),
        ("get_market_truth", {"tokens": ["World (WLD)"]}),
        ("get_market_truth", {"token_ids": ["world:WLD", "WLD", "nobody"]}),
        ("publish_card", CARD),
        ("publish_card", dict(CARD, unconfirmed="")),
        ("publish_card", dict(CARD, unconfirmed="   ")),
        ("publish_card", dict(CARD, what="")),
        ("publish_card", dict(CARD, event_id=EVENT)),
        ("publish_card", dict(CARD, what=f"see {CLAIM}")),
        (
            "publish_card",
            dict(CARD, why=["fine", f"https://example.org/{CLAIM} is fine", f"but not {WATCH}."]),
        ),
        ("publish_card", {"kind": "FULL", "verdict": "v", "why": ["w"], "headline": "x"}),
        ("schedule_milestone", MILESTONE),
        ("schedule_milestone", dict(MILESTONE, due_at_prec="", due_at_bucket_size_s="")),
        ("schedule_milestone", dict(MILESTONE, due_at_bucket_size_s=-1)),
        ("schedule_milestone", dict(MILESTONE, source_id="")),
        ("schedule_milestone", {"milestone": "Vote", "due_at": "2026-10-30", "source": "Snapshot"}),
        ("set_watch_condition", {"action": "DISARM", "cond_id": WATCH}),
        ("set_watch_condition", {"action": "DISARM", "cond_id": FOREIGN_WATCH}),
        ("set_watch_condition", {"action": "DISARM", "cond_id": ITEM}),
        ("set_watch_condition", {"action": "DISARM", "condition": {"text": "Coverage high"}}),
        ("set_watch_condition", {"action": "ARM", "token": "World (WLD)", "conditions": []}),
        ("record_event", RECORDED),
        ("record_event", dict(RECORDED, is_event=False, no_event_reason="Opinion only", claims=[])),
        ("record_event", dict(RECORDED, is_event=False, no_event_reason="")),
        ("record_event", dict(RECORDED, statement=f"Matches {EVENT}")),
        ("record_event", dict(RECORDED, statement="world:WLD integrates with binance:spot:BTCUSDT via S14")),
        ("record_event", claimed(quote=f"checksum {'a' * 64} of {EVENT}")),
        ("record_event", claimed(evidence=[{"item_id": record_id("ITM", 99), "quote": "x"}])),
        ("record_event", claimed(evidence=[{"document": {"url": "u"}, "quote": "x"}])),
        ("record_event", claimed(evidence="Product is live.")),
        ("record_event", dict(RECORDED, entities=[{"entity_id": "World", "role": "ACTOR"}])),
        ("add_observation", OBSERVED),
        ("add_observation", dict(OBSERVED, item_id=record_id("ITM", 2))),
        ("add_observation", dict(OBSERVED, item_id=ITEM)),
        ("add_observation", dict(OBSERVED, claims=claimed(supersedes_claim_ids=[CLAIM, FOREIGN])["claims"])),
        ("add_observation", dict(OBSERVED, claims=claimed(supersedes_claim_ids=[SECOND])["claims"])),
        ("add_observation", dict(OBSERVED, claims=claimed(supersedes_claim_ids=["CLM-1"])["claims"])),
        ("add_observation", dict(OBSERVED, claims=[{"supersedes_claims": [{"quote": "x"}]}])),
        ("add_observation", dict(OBSERVED, document={"url": "https://example.org/launch"})),
        ("set_beneficiaries", {"edges": [EDGE]}),
        ("set_beneficiaries", {"edges": [EDGE, dict(EDGE, evidence=[CLAIM, FOREIGN])]}),
        ("set_beneficiaries", {"edges": [dict(EDGE, evidence=["Product is live."])]}),
        ("set_beneficiaries", {"edges": [{"entity": "World", "token": "World (WLD)"}]}),
        ("set_assessment", assessment(SCORES, [CLAIM])),
        ("set_assessment", assessment(dict(SCORES, distribution_expansion=None), [CLAIM, SECOND])),
        ("set_assessment", assessment(SCORES, [])),
        ("set_assessment", assessment(SCORES, [{"quote": "Product is live.", "subject": "World"}])),
        ("set_assessment", {"assessment": {"dims": None}}),
        ("propose_nothing", {}),
        ("get_item", []),
        ("get_item", "text"),
        ("get_item", None),
        *[(tool, example(row["input_schema"])) for tool, row in TOOLS.items() if tool != "propose_pattern"],
        ("propose_nothing", []),
    ]
    for index, (tool, value) in enumerate(given):
        raw = json.dumps(value, ensure_ascii=False)
        for label, event_id, item_id in (
            ("bound", EVENT, ITEM),
            ("callback", EVENT, None),
            ("new", None, ITEM),
            ("bare", None, None),
        ):
            yield ARGUMENTS, f"{index}-{tool}-{label}", arguments, (tool, event_id, item_id, raw)


def result_values():
    text = "Use registry token_id uniswap:UNI, entity_id bitcoin, instrument_id binance:spot:BTCUSDT and source_id S01."
    url = "https://example.org/uniswap:UNI?source_id=S01"
    claims = WORLD["claims"]
    yield (
        "diagnostics",
        "test",
        {
            "error": {
                "reason": text,
                "details": [text, url],
                "quote": text,
                "title": text,
                "text": text,
                "url": url,
            },
            "quote": text,
            "text": text,
            "url": url,
            "note": f"World (WLD) · world:WLD and S14 moved; see {EVENT}",
            "reason": f"S14, S1 S14.x S14-a S14. {EVENT}.",
        },
    )
    edges = [
        "S14",
        "xS14",
        ":S14",
        "-S14",
        "S14:",
        "S14.",
        "S14. b",
        "S14.b",
        "S14.-",
        "жS14",
        "S14ж",
        "(S14)",
    ]
    yield "keys", "test", {"reason": edges, "errors": [" ".join(edges), "http:// S14 " + EVENT, "", "S01S14"]}
    session = "session_" + "a" * 20
    opaque = [
        EVENT,
        f"x{EVENT}",
        f"{EVENT}x",
        f"({EVENT})",
        f"{EVENT}-1",
        f"{EVENT}.5",
        f"ж{EVENT}",
        EVENT.lower(),
        EVENT[:-1],
        session,
        session[:-1],
        session + "---",
        session + "-ж",
        session + "ж",
        "a_" + session,
        "xsession_" + "a" * 30,
        "a" * 31,
        "a" * 32,
        "A" * 64,
        "a" * 65,
        "g" + "a" * 32,
        "a" * 32 + "-1",
        "0" * 40 + "g",
        "12345678-1234-1234-1234-123456789abc",
        "12345678-1234-1234-1234-123456789abcd",
        "12345678-1234-1234-123456789abc",
        "SES-1",
        f"{EVENT} {EVENT}{EVENT}",
        f"see http://a.b/{EVENT} {EVENT}",
        f"see https://a.b/\u00a0{EVENT}",
        "",
    ]
    yield (
        "opaque",
        "test",
        {"list": opaque, "text": opaque[0], opaque[0]: 1, opaque[1]: 2, "a": {opaque[9]: 1}},
    )
    private = {
        "raw_sha256": "x",
        "code_version": "x",
        "rawRef": "x",
        "updatedBy": "x",
        "cancel_provenance": {"a": 1},
        "producingSessionProvenance": {"a": 1},
        "id": 1,
        "Version": 1,
        "kept": 1,
        "feed": "x",
        "parameters": {},
        "hash": 1,
    }
    yield "private", "test", {**private, "nested": [private, [private]]}
    yield (
        "empty-ids",
        "test",
        {
            "token_id": None,
            "token_ids": [],
            "item_id": "",
            "claim_ids": None,
            "supersedes_claim_ids": [],
            "source_id": "NONE",
            "entity_ids": [],
            "evidence": [],
            "certainty_evidence_claims": [],
        },
    )
    yield (
        "registry-ids",
        "test",
        {
            "token_id": "UNRESOLVED:Foo",
            "token_ids": ["uniswap:UNI", "a:b:C"],
            "entity_id": "UNRESOLVED:Bar",
            "entity_ids": ["uniswap", "nobody"],
            "instrument_id": "binance:spot:BTCUSDT",
            "instrument_ids": ["a:b"],
            "source_id": "S01",
            "uniswap:UNI": 1,
            "binance:spot:BTCUSDT": [2],
            "uniswap": 3,
        },
    )
    yield "registry", "get_registry", REGISTRY
    yield (
        "market",
        "get_market_truth",
        {
            "market_truth": [
                {
                    "mta_id": record_id("MTA", 1),
                    "event_id": EVENT,
                    "token_id": "uniswap:UNI",
                    "spot": {
                        "cvd": "-42.125",
                        "unit": "NATIVE_TOKEN",
                        "complete": False,
                        "excluded": ["kraken"],
                        "n": 1.5,
                    },
                    "measurement_metadata": {"hash": "c" * 64},
                }
            ]
        },
    )
    yield "item", "get_item", WORLD["items"][0]
    yield "item-of-text", "get_item", WORLD["items"][1]
    yield (
        "claims",
        "record_event",
        {"accepted_claims": claims, "dropped_claims": [], "tokens_mentioned": ["world:WLD"]},
    )
    yield (
        "claim-by-id",
        "test",
        {"claim_id": CLAIM, "claim_ids": [CLAIM, "CLM-1", FOREIGN], "certainty_evidence_claims": [SECOND]},
    )
    yield (
        "evidence",
        "test",
        {
            "evidence": [
                CLAIM,
                ITEM,
                EVENT,
                WATCH,
                record_id("CLM", 99),
                "plain S14",
                5,
                {"item_id": ITEM, "quote": "q"},
                {"item_id": record_id("ITM", 2)},
            ],
            "other": {"evidence": "text", "supersedes_claim_ids": [CLAIM]},
        },
    )
    yield (
        "references",
        "test",
        {
            "list": [CLAIM, ITEM, OTHER, record_id("EVT", 99), WATCH, f"in {CLAIM}"],
            "event_id": EVENT,
            "x": OTHER,
        },
    )
    yield (
        "conditions",
        "get_decision",
        {"conditions": WORLD["conditions"], "cond_id": WATCH, "conditions_shown": [WATCH]},
    )
    yield (
        "event",
        "get_event",
        {"event": dict(WORLD["events"][0], tokens_mentioned=["world:WLD"]), "claims": claims},
    )
    yield (
        "card",
        "publish_card",
        {"published": True, "delivery_status": "PENDING", "event_id": EVENT, "text": "x", "max": 5},
    )
    yield "card-refused", "publish_card", {"published": False, "reason": "GATE", "error": f"{EVENT} S14"}
    for tool in (
        "add_observation",
        "set_assessment",
        "set_beneficiaries",
        "get_registry",
        "get_token_facts",
        "get_item",
    ):
        yield f"reminder-{tool}", tool, {"registry": {}, "a": 1}
        yield f"no-reminder-{tool}", tool, {"token_id": "world:WLD"}
    for value in (None, 5, 1.5, True, [], "S14", f"{EVENT}", ["uniswap:UNI", None, [EVENT]], {}):
        yield f"plain-{json.dumps(value)}", "get_registry", value


def result_cases():
    for name, tool, value in result_values():
        yield REFERENCES, f"known-{name}", result, (tool, value)
        yield RESULTS, f"unknown-{name}", unknown_result, (tool, value)


def argument_and_result_cases():
    yield from argument_cases()
    yield from result_cases()
