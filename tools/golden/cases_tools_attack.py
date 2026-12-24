import copy
import json

from cases_tools_contract_arguments import (
    CARD,
    CLAIM,
    EDGE,
    EVENT,
    FOREIGN,
    ITEM,
    MILESTONE,
    OBSERVED,
    OTHER,
    RECORDED,
    SCORES,
    WATCH,
    arguments,
    assessment,
)

ATTACK = "internal/toolargs/testdata/golden/attack.jsonl.gz"
LEAF = {"metric": "deriv.native_oi_chg_pct", "op": ">", "value": 5, "window": "W1H", "persist_count": 2}
BASES = {
    "get_item": {"item_id": ITEM},
    "search_tank_items": {"query": "World", "days": 5, "source_ids": ["S14"]},
    "list_open_events": {"token_id": "world:WLD", "entity_id": "world", "name": "World"},
    "get_event": {"event_id": EVENT},
    "get_registry": {"token_id": "world:WLD", "entity_id": "world"},
    "get_token_facts": {"token_id": "world:WLD"},
    "web_search": {"query": "World"},
    "fetch_page": {"url": "https://example.org/a", "timeout_s": 8},
    "record_event": RECORDED,
    "add_observation": OBSERVED,
    "merge_into": {"event_id": OTHER},
    "set_assessment": assessment(SCORES, [CLAIM]),
    "set_beneficiaries": {
        "edges": [EDGE],
        "layer_reasons": {"VENUE_DEX": "None"},
        "no_credible_secondary_reason": "None",
    },
    "get_market_truth": {
        "token_ids": ["world:WLD"],
        "cutoff": "2026-12-23T10:00:00Z",
        "cutoff_prec": "EXACT",
    },
    "get_decision": {"token_id": "world:WLD"},
    "publish_card": CARD,
    "schedule_milestone": MILESTONE,
    "set_watch_condition": {
        "action": "ARM",
        "token_id": "world:WLD",
        "conditions": [LEAF],
        "expires_in_hours": 5,
    },
    "propose_token_context_edit": {
        "token_id": "world:WLD",
        "updated_markdown": "# World",
        "reason": "The launch",
        "claim_ids": [CLAIM],
    },
}
HOSTILE = [
    None,
    True,
    0,
    -1,
    2.5,
    1e300,
    "",
    " ",
    "5",
    "world:WLD",
    "WLD",
    "\u0000",
    "\u0130stanbul \u2028 \ufeff",
    "2026-12-23T10:00:00",
    "2026-12-23T24:00:00Z",
    "2026-02-30T00:00:00Z",
    "9999-12-31T23:59:59-12:00",
    "not-a-url",
    "javascript:alert(1)",
    "http://[::1",
    EVENT,
    ITEM,
    FOREIGN,
    WATCH,
    [],
    [None],
    ["a", "a"],
    {},
    {"id": EVENT},
]
RAW = [
    "null",
    "[]",
    '""',
    "1",
    '{"query": "a", "query": "b"}',
    '{"query": "\\ud800"}',
    '{"\\u0000": 1}',
]


def changed(value):
    if isinstance(value, dict):
        for key in value:
            shorter = {name: part for name, part in value.items() if name != key}
            yield shorter
            for part in changed(value[key]):
                yield dict(value, **{key: part})
        yield dict(value, extra=1)
        yield dict(value, event_id=EVENT)
    elif isinstance(value, list):
        for at, one in enumerate(value):
            for part in changed(one):
                yield [*value[:at], part, *value[at + 1 :]]
        yield value + value
    yield from HOSTILE


def known_layers(value):
    edges = value.get("edges") if isinstance(value, dict) else None
    given = [edge["layer"] for edge in edges if "layer" in edge] if all_records(edges) else []
    return all(layer == EDGE["layer"] for layer in given)


def all_records(value):
    return isinstance(value, list) and all(isinstance(one, dict) for one in value)


def cases():
    for tool, base in BASES.items():
        texts = [json.dumps(value) for value in changed(copy.deepcopy(base)) if known_layers(value)] + RAW
        for number, text in enumerate(dict.fromkeys(texts)):
            yield ATTACK, f"{tool} {number}", arguments, [tool, EVENT, ITEM, text]
