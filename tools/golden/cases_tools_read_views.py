import copy
import json
from datetime import timedelta
from pathlib import Path

from tank.agents.context import ModelContext, clean_value
from tank.event_tools import (
    LAYERS,
    EventToolService,
    compact_series,
    query_terms,
    statement_relevance,
)
from tank.settings import Settings
from tank.storage import MemoryRepository
from tank.util import canonical_json, iso, parse_time

ROOT = Path(__file__).resolve().parents[2]
GOLDEN = "internal/eventtools/read/testdata/golden/"
RULES = GOLDEN + "rules.jsonl.gz"
LOOKUPS = GOLDEN + "lookups.jsonl.gz"
NOW = parse_time("2026-12-24T00:00:00Z")
ITEM = "ITM-00000000000000000000000001"
PAGE = "web-" + "1" * 32
UNI, AAVE, WLD, BTC = "uniswap:UNI", "aave:AAVE", "world:WLD", "bitcoin:BTC"


def service():
    return EventToolService(MemoryRepository(), Settings(config_dir=ROOT / "config"), None, None)


def ago(**span):
    return iso(NOW - timedelta(**span))


def ahead(**span):
    return iso(NOW + timedelta(**span))


def stripped(value):
    if isinstance(value, dict):
        return {key: stripped(item) for key, item in value.items() if "_prec_" not in key + "_"}
    if isinstance(value, list):
        return [stripped(item) for item in value]
    return value


STORAGE = {
    "code_version",
    "config_version",
    "evidence_mode",
    "instrument_id",
    "received_ts",
    "recorded_at",
    "schedule_as_of",
    "semantic_fingerprint",
}


def without_columns(row, nulls=False):
    return {
        key: value
        for key, value in stripped(row).items()
        if key not in STORAGE and not (nulls and value is None)
    }


def relevance(query, statement):
    terms = query_terms(query)
    return {"terms": terms, "relevance": statement_relevance(terms, statement)}


def series(value):
    return compact_series(value)


async def unlocks(rows):
    tools = service()
    for number, row in enumerate(rows):
        key = f"{UNI}:{row.get('date') or ''}:{row.get('label') or 'unlabelled'}:{number:04d}"
        await tools.repo.put("mkt.unlocks", key, {"token_id": UNI, "observed_at": ago(hours=1), **row})
    facts = await tools.get_token_facts({"token_id": UNI}, {})
    shown = [without_columns(row) for row in facts["unlocks"]]
    return {"unlocks": shown, "summary": facts["unlock_summary"]}


async def volume(token, tickers):
    tools = service()
    for instrument, (native, usd, age) in tickers.items():
        row = {
            "instrument_id": instrument,
            "token_id": token,
            "ts": iso(NOW - timedelta(seconds=age)),
            "volume_native": native,
            "volume_usd": usd,
            "usd_reason": None if usd is not None else "QUOTE_USD_RATE_UNAVAILABLE",
        }
        await tools.repo.put("mkt.tickers_24h", instrument, row)
    return await tools.covered_daily_volume(token, NOW)


async def registry(args):
    result = await service().get_registry(args, {})
    if args:
        del result["dependency_map"]
    return result


async def open_events(events, args):
    tools = service()
    for number, row in enumerate(events):
        row = dict(row)
        for index, (status, last) in enumerate(row.pop("sessions", [])):
            sid = f"SES-{number:03d}-{index}"
            await tools.repo.put(
                "ops.agent_sessions",
                sid,
                {"session_id": sid, "event_id": row["event_id"], "status": status, "last_item_at": last},
            )
        await tools.repo.put("evt.events", row["event_id"], row)
    return await tools.list_open_events(args, {})


async def token_facts(token, supply, chains, tickers):
    tools = service()
    for number, row in enumerate(supply):
        await tools.repo.put("mkt.supply_obs", f"{number:04d}", {"token_id": token, **row})
        for point in row.get("unlocks", []):
            key = f"{token}:{point['date']}:{point['label']}"
            await tools.repo.put("mkt.unlocks", key, {"token_id": token, "observed_at": row["ts"], **point})
    for number, (event_id, chain) in enumerate(chains):
        await tools.repo.put(
            "evt.capture_chains", f"{number:04d}", {**chain, "event_id": event_id, "version": 1}
        )
    for number, (instrument, native, usd, ts) in enumerate(tickers):
        await tools.repo.put(
            "mkt.tickers_24h",
            f"{number:04d}",
            {
                "instrument_id": instrument,
                "token_id": token,
                "ts": ts,
                "volume_native": native,
                "volume_usd": usd,
                "usd_reason": None if usd is not None else "QUOTE_USD_RATE_UNAVAILABLE",
            },
        )
    result = await tools.get_token_facts({"token_id": token}, {})
    for chain in result["capture_chains"]:
        del chain["version"]
    result["capture_chains"].reverse()
    result["supply_obs"] = [without_columns(row, nulls=True) for row in result["supply_obs"]]
    result["unlocks"] = [without_columns(row) for row in result["unlocks"]]
    return stripped(result)


async def event(klass, observations, assessed, mapped):
    tools = service()

    async def nothing(*_, **__):
        return None

    tools.escalate_source = nothing
    for item, source in ((ITEM, "S01"), (PAGE, "WEB")):
        await tools.repo.put(
            "ingest.source_items",
            item,
            {
                "item_id": item,
                "source_id": source,
                "source_class": "OFFICIAL",
                "title": f"Document of {source}",
                "url": f"https://example.org/{source}",
                "text": "The protocol launches.",
                "observed_at": iso(NOW),
                "observed_at_prec": "COLLECTION_ONLY",
            },
        )
    recorded = await tools.record_event(extraction(), {})
    eid = recorded["event_id"]
    for args in observations:
        await tools.add_observation({**args, "event_id": eid}, {})
    claims = [row["claim_id"] for row in await tools.rows("evt.claims", eid)]
    if assessed:
        await tools.set_assessment({"event_id": eid, "assessment": assessment(klass, claims[0])}, {})
    if mapped:
        await tools.set_beneficiaries({"event_id": eid, **beneficiaries(claims[0])}, {})
    raw = await tools.get_event({"event_id": eid}, {})
    chains = await tools.rows("evt.capture_chains", eid)
    context = ModelContext(tools.repo, tools.settings, {"session_id": "SES-1"})
    shown = stripped(copy.deepcopy(raw))
    for name in ("best_source_class", "checked_sources", "timing_confidence"):
        del shown["event"][name]
    for name in ("quote", "precision_reason"):
        del shown["event"]["event_time"][name]
    shown["event"]["lifecycle"] = "OPEN"
    text = canonical_json(clean_value(await context.result("get_event", shown)))
    return {"stored": {**raw, "capture_chains": chains}, "shown": json.loads(text)}


def claim(state=None, verified=True, **changes):
    return (
        ({"state_claim": state} if state else {})
        | {
            "type": "STATE" if state else "FACT",
            "subject": "Protocol",
            "predicate": "launches",
            "object": "product",
            "directionality": "BOTH",
            "evidence_class": "PRIMARY_FACT",
            "quote": "The protocol launches.",
            "verified": verified,
        }
        | changes
    )


def moment(value="2026-12-23T10:00:00Z", **changes):
    return {"value": value, "precision": "EXACT", "quote": None} | changes


def extraction():
    return {
        "item_id": ITEM,
        "is_event": True,
        "statement": "Protocol launches",
        "certainty": "HIGH",
        "certainty_reason": "Official post",
        "entities": [{"entity_id": "uniswap", "role": "ACTOR"}, {"name": "Acme Labs", "role": "PARTNER"}],
        "token_ids": [UNI],
        "token_names": ["ZZZQ"],
        "event_time": moment(),
        "public_at": moment(basis="Post"),
        "freshness": "FRESH",
        "claims": [claim("APPROVED"), claim(verified=False, verification_missing="No official post")],
        "next_milestone": None,
        "checked_sources": ["https://example.org/S01"],
    }


def observation(link, claims, **changes):
    return {
        "item_id": PAGE,
        "link": link,
        "claims": claims,
        "public_at": moment("2026-12-23T12:00:00Z", basis="Page"),
        "freshness": "NORMAL",
    } | changes


def assessment(klass, cited):
    missing = {"value": None, "reason": "NOT_SUPPORTED", "rationale": "Why", "evidence": []}
    dims = {
        name: dict(missing)
        for name in (
            "magnitude",
            "permanence",
            "distribution_expansion",
            "mechanical_flows",
            "surprise",
            "implementation",
        )
    }
    dims["economic_directness"] = {"value": 6, "reason": None, "rationale": "Fees", "evidence": [cited]}
    empty = {
        "unit": "USD",
        "window": None,
        "observed_at": None,
        "precision": None,
        "coverage": None,
        "reason": "NOT_SUPPORTED",
        "value": None,
    }
    steps = (
        "headline_activity",
        "eligible_activity",
        "effective_fees",
        "protocol_capture",
        "token_flow_annual_usd",
        "token_flow_pct_mcap",
    )
    return {
        "dims": dims,
        "class": klass,
        "class_reasons": ["Fees reach the token"],
        "impact_horizon": {
            "impact_start": "WEEKS",
            "ramp_shape": "GRADUAL",
            "dependencies": [],
            "time_to_materiality": "Unknown",
            "timing_confidence": "LOW",
        },
        "capture_chains": [
            {
                **{name: dict(empty) for name in steps},
                "token_id": UNI,
                "token_mechanism": {"type": "BUYBACK", "active": True, "evidence": [cited]},
                "capture_score": 7,
            }
        ],
    }


def beneficiaries(cited):
    return {
        "edges": [
            {
                "entity_id": "uniswap",
                "token_id": UNI,
                "role": "PRIMARY",
                "layer": "VENUE_DEX",
                "direction": "POSITIVE",
                "causal_chain": "More fees",
                "directionality": "BOTH",
                "exposure_score": 6,
                "edge_certainty": "HIGH",
                "evidence": [cited],
            }
        ],
        "layer_reasons": {layer: "No credible candidate" for layer in LAYERS},
    }


def rule_cases():
    for name, args in {
        "plain": ("Bitcoin ETF approves", "SEC approves spot Bitcoin ETFs"),
        "repeated": ("ETF etf Etf", "ETFs"),
        "empty": ("", "Anything"),
        "punctuation": ("  - , ", "Anything"),
        "part": ("coin", "Bitcoin coins"),
        "sharp": ("STRASSE \u0130stanbul", "Stra\u00dfe in \u0130STANBUL"),
        "marks": ("foo_bar $TAO \u0661\u0662", "Foo_Bar tao \u0661\u0662\u0663"),
        "accents": ("cafe\u0301", "Caf\u00e9 cafe\u0301"),
        "cyrillic": (
            "\u0411\u0418\u0422\u041a\u041e\u0418\u041d \u0440\u043e\u0441\u0442",
            "\u0431\u0438\u0442\u043a\u043e\u0438\u043d \u0440\u0430\u0441\u0442\u0435\u0442",
        ),
        "marks-inside": (
            "\u0939\u093f\u0928\u094d\u0926\u0940",
            "\u0939\u093f\u0928\u094d\u0926\u0940 \u0939\u093f\u0928",
        ),
    }.items():
        yield RULES, f"relevance-{name}", relevance, args
    for name, value in {
        "short": list(range(14)),
        "long": list(range(15)),
        "nested": {"a": [[1] * 20 for _ in range(16)], "b": {"c": ["x"] * 30, "d": None}},
        "scalar": "x" * 100,
    }.items():
        yield RULES, f"series-{name}", series, (value,)
    yield from unlock_cases()
    yield from volume_cases()
    for name, args in {
        "all": {},
        "token": {"token_id": WLD},
        "entity": {"entity_id": "world"},
        "entity-without-token": {"entity_id": "openai"},
        "both": {"token_id": UNI, "entity_id": "world"},
        "alias": {"name": "CoW Protocol"},
        "ticker": {"name": " $wld "},
        "outside": {"name": "Ripple"},
        "outside-ticker": {"name": "$Ripple"},
        "blank": {"name": "  "},
        "name-and-token": {"name": "Ripple", "token_id": AAVE},
    }.items():
        yield RULES, f"registry-{name}", registry, (args,)


def unlock_cases():
    def row(label="Team", date=None, qty="1000", **changes):
        return {
            "label": label,
            "kind": "POTENTIAL_SUPPLY",
            "date": date,
            "qty": qty,
            "sale_inferred": False,
        } | changes

    daily = [
        row(label, ahead(days=day, hours=1))
        for label in ("Team", "Investors", "Ecosystem", "Treasury")
        for day in range(-30, 60)
    ]
    for name, rows in {
        "none": [],
        "one-past": [row(date=ago(days=3))],
        "one-next": [row(date=ahead(days=5))],
        "at-cutoff": [row(date=iso(NOW))],
        "window-edges": [
            row(date=ago(days=14)),
            row(date=ahead(days=14)),
            row(date=ago(days=14, microseconds=1)),
            row(date=ahead(days=14, microseconds=1)),
        ],
        "undated": [row(), row("Investors", ahead(days=1)), row("Advisers")],
        "many-undated": [row(f"L{number:02d}") for number in range(20)],
        "undated-after-dated": [row(date=ahead(days=n)) for n in range(1, 13)]
        + [row(f"U{n}") for n in range(5)],
        "no-quantity": [row(date=ahead(days=1), qty=None), row(date=ahead(days=2), qty="5")],
        "no-label": [row(None, ahead(days=1)), row("", ahead(days=2))],
        "quantities": [
            row(date=ahead(days=1), qty="0.1"),
            row(date=ahead(days=2), qty="1000000000000000000.123456789012345678"),
            row(date=ahead(days=3), qty="2.50"),
            row(date=ahead(days=4), qty="1E+3"),
        ],
        "equal-distance": [row("A", ago(days=2)), row("B", ahead(days=2)), row("A", ahead(days=2))],
        "daily": daily,
    }.items():
        yield RULES, f"unlocks-{name}", unlocks, (rows,)


def volume_cases():
    binance, coinbase = "binance:spot:BTCUSDT", "coinbase:spot:BTC-USD"
    kraken, okx = "kraken:spot:XBT/USD", "okx:spot:BTC-USDT"
    for name, token, tickers in [
        ("none", BTC, {}),
        ("one", BTC, {binance: ("12000.5", "900000000", 120)}),
        ("two", BTC, {binance: ("12000.5", "900000000", 120), coinbase: ("8000", "600000000.25", 60.04)}),
        ("stale", BTC, {kraken: ("100", "7500000", 10800), okx: ("500", "1", 3600.000001)}),
        ("limit", BTC, {okx: ("500", "1", 3600)}),
        ("unpriced", BTC, {okx: ("500", None, 0)}),
        ("partly-priced", BTC, {okx: ("500", None, 0.25), binance: ("0.10", "7.00", 0.35)}),
        ("perpetual", BTC, {"binance:perp:BTCUSDT": ("500", "5", 0)}),
        ("no-spot", "nobody:NONE", {}),
        ("plain-key", "NONE", {}),
    ]:
        yield RULES, f"volume-{name}", volume, (token, tickers)


def open_case(event_id, *, entities=(), tokens=(), statement="News", hours=1.0, **changes):
    return {
        "event_id": event_id,
        "lifecycle": "OPEN",
        "statement": statement,
        "entities": [{"entity_id": entity, "role": "SUBJECT"} for entity in entities],
        "tokens_mentioned": list(tokens),
        "event_state": "ANNOUNCED",
        "state_verified": True,
        "certainty": "HIGH",
        "freshness": "FRESH",
        "public_at": ago(hours=hours, minutes=5),
        "known_to_us_at": ago(hours=hours),
    } | changes


def open_cases():
    mixed = [
        open_case("both", entities=["okx"], tokens=[BTC]),
        open_case("btc-only", tokens=[BTC], hours=2),
        open_case(
            "okx-only", entities=["okx"], hours=3, sessions=[("CLOSED", ago(hours=2.5)), ("OPEN", None)]
        ),
        open_case("world-entity", entities=["world"], hours=4, public_at=None, freshness=None),
        open_case("world-token", tokens=[WLD], hours=4),
        open_case("ripple", entities=["UNRESOLVED:Ripple"], tokens=["UNRESOLVED:XRP"], hours=5),
        open_case("dollar", tokens=["UNRESOLVED:$TAO"], hours=6),
        open_case("closed", tokens=[BTC], lifecycle="CLOSED"),
        open_case("denied", tokens=[BTC], lifecycle="INVALIDATED"),
        open_case("failed", tokens=[BTC], sessions=[("FAILED", ago(hours=1)), ("FAILED", None)]),
        open_case("retried", tokens=[WLD], hours=7, sessions=[("FAILED", None), ("OPEN", ago(hours=6.5))]),
    ]
    for name, args in {
        "all": {},
        "token": {"token_id": BTC},
        "entity": {"entity_id": "okx"},
        "token-and-entity": {"token_id": BTC, "entity_id": "okx"},
        "token-pair": {"token_id": WLD},
        "entity-pair": {"entity_id": "world"},
        "alias": {"name": "Worldcoin"},
        "unresolved": {"name": "ripple"},
        "unresolved-ticker": {"name": "$tao"},
        "nothing": {"name": "Solana", "token_id": WLD},
        "offset": {"offset": 3},
        "offset-past-the-end": {"offset": 50},
        "narrow": {"days": 0.125},
    }.items():
        yield LOOKUPS, f"open-{name}", open_events, (mixed, args)
    aged = [
        open_case("recent", hours=48),
        open_case("edge", hours=72),
        open_case("older", hours=120),
        open_case("routed", hours=144, sessions=[("OPEN", ago(hours=3))]),
        open_case("reviewed", hours=144, review_requested_at=ago(hours=24)),
        open_case("ancient", hours=2159),
    ]
    for days in (None, 7, 90):
        yield LOOKUPS, f"open-window-{days}".lower(), open_events, (aged, {"days": days})
    for days in (0, 91, -1, True):
        yield LOOKUPS, f"open-bad-days-{days}".lower(), open_events, ([], {"days": days})
    for number, offset in enumerate((-1, True, 1.5, "1")):
        yield LOOKUPS, f"open-bad-offset-{number}", open_events, ([], {"offset": offset})
    worded = [
        open_case("partial", statement="SEC delays a spot ETF decision"),
        open_case("full", statement="SEC approves spot Bitcoin ETFs", hours=5),
        open_case("full-newer", statement="Bitcoin ETF approves", hours=4),
        open_case("none", statement="Exchange lists a new token", hours=0.1),
    ]
    yield LOOKUPS, "open-query", open_events, (worded, {"query": "Bitcoin ETF approves"})
    yield LOOKUPS, "open-query-without-words", open_events, (worded, {"query": " ?! "})
    many = [open_case(f"evt-{n:03d}", statement=f"Development {n}", hours=n / 60) for n in range(123)]
    for offset in (0, 50, 100):
        yield LOOKUPS, f"open-page-{offset}", open_events, (many, {"offset": offset})
    equal = [open_case(name) for name in ("c", "a", "b")]
    yield LOOKUPS, "open-equal-times", open_events, (equal, {})
    large = [
        open_case(f"evt-{n}", statement=("\u20ac" if n % 2 else "x") * 9000, hours=n + 1) for n in range(10)
    ]
    yield LOOKUPS, "open-large", open_events, (large, {})
    yield LOOKUPS, "open-large-next", open_events, (large, {"offset": 2})
    huge = [open_case("huge", statement="x" * 60_000), open_case("small", hours=2)]
    yield LOOKUPS, "open-huge", open_events, (huge, {})
    yield LOOKUPS, "open-after-huge", open_events, (huge, {"offset": 1})


def fact_cases():
    def supply(kind, hours, **payload):
        reason = payload.pop("reason", None)
        row = {"kind": kind, "ts": ago(hours=hours), "available": reason is None}
        return row | ({"reason": reason} if reason else {}) | payload

    def unlock(label, days):
        date = ahead(days=days) if days > 0 else ago(days=-days)
        return {
            "date": date,
            "qty": "1000.5",
            "label": label,
            "kind": "POTENTIAL_SUPPLY",
            "sale_inferred": False,
        }

    chart = [[1296432000 + day * 86400, str(day)] for day in range(40)]
    schedule = [unlock("Team", day) for day in range(-20, 30)]
    chains = [
        (
            f"EVT-{n}",
            {
                "token_id": BTC,
                "capture_score": n,
                "token_mechanism": {"active": True},
                "steps": list(range(n * 3)),
            },
        )
        for n in range(1, 8)
    ]
    tickers = [
        ("binance:spot:BTCUSDT", "11000", "800000000", ago(minutes=9)),
        ("binance:spot:BTCUSDT", "12000.5", "900000000", ago(minutes=2)),
        ("binance:spot:BTCUSDT", "1", "1", ahead(minutes=2)),
        ("coinbase:spot:BTC-USD", "8000", None, iso(NOW)),
        ("kraken:spot:XBT/USD", "100", "7500000", ago(hours=3)),
    ]
    rows = [
        supply("FUNDAMENTALS", 5, metrics={"dailyFees": {"total24h": "1", "totalDataChart": chart}}),
        supply(
            "FUNDAMENTALS",
            1,
            metrics={"dailyFees": {"total24h": "2", "totalDataChart": chart}},
            fee_scope="PROTOCOL",
        ),
        supply("CHAIN_LIQUIDITY", 3, chain="Base", series=[]),
        supply("CHAIN_LIQUIDITY", 2, chain="Ethereum", series=[{"ts": ago(hours=2), "usd": "5"}]),
        supply("LENDING", 9, pools=[1]),
        supply("LENDING", 4, reason="SOURCE_FAILED"),
        supply("UNLOCKS", 6, unlocks=schedule, inference_limits=["POTENTIAL_SUPPLY_IS_NOT_A_SALE"]),
    ]
    rows[0]["fee_scope"] = "PROTOCOL"
    yield LOOKUPS, "facts-everything", token_facts, (BTC, rows, chains, tickers)
    first, second = unlock("Team", 3), unlock("Team", 3) | {"qty": "7"}
    repeated = [first, unlock("Investors", 3), second, unlock("Team", 4)]
    yield (
        LOOKUPS,
        "facts-repeated-unlocks",
        token_facts,
        (WLD, [supply("UNLOCKS", 6, unlocks=repeated)], [], []),
    )
    yield LOOKUPS, "facts-nothing", token_facts, (WLD, [], [], [])


def event_cases():
    live = observation("STATE_UPDATE", [claim("LIVE"), claim()])
    denial = observation("DENIAL", [claim("CANCELLED")], certainty="LOW", certainty_reason="Denied")
    for name, args in {
        "recorded": ("MATERIAL", [], False, False),
        "assessed": ("MATERIAL", [], True, False),
        "mapped": ("MAJOR", [live], True, True),
        "shock": ("STRUCTURAL_SHOCK", [], True, False),
        "denied": ("MATERIAL", [denial], False, False),
    }.items():
        yield LOOKUPS, f"event-{name}", event, args


def view_cases():
    yield from rule_cases()
    yield from open_cases()
    yield from fact_cases()
    yield from event_cases()
