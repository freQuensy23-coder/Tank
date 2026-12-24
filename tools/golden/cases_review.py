import random
from datetime import timedelta

import cases_review_calibration
import cases_review_reaction

from tank.review import ReviewService, price_return, validate_checks
from tank.util import iso, parse_time, sha256

OUTCOMES = "internal/review/testdata/golden/outcome.jsonl.gz"
METRICS = "internal/review/testdata/golden/metrics.jsonl.gz"
BUCKETS = {"EXACT": "EXACT", "HOUR": "BUCKET(1h)", "DAY": "BUCKET(1d)", "UNKNOWN": "UNKNOWN"}
NOW = "2026-12-24T00:00:00Z"
START = "2026-10-01T00:00:00Z"
MINUTE = timedelta(minutes=1)
TOKEN, BTC = "token", "btc"


class Rows:
    def __init__(self, tables):
        self.tables = tables

    async def iter_range(self, table, field, start=None, end=None, filters=None):
        found = [
            row
            for row in self.tables.get(table, {}).values()
            if row.get(field)
            and (not start or parse_time(row[field]) >= parse_time(start))
            and (not end or parse_time(row[field]) < parse_time(end))
            and all(row.get(key) == value for key, value in (filters or {}).items())
        ]
        for row in sorted(found, key=lambda row: parse_time(row[field])):
            yield row

    async def get(self, table, key):
        return self.tables.get(table, {}).get(key)

    async def list(self, table, filters=None, limit=None):
        return [
            row
            for row in self.tables.get(table, {}).values()
            if all(row.get(key) == value for key, value in (filters or {}).items())
        ]


def renamed(value):
    names = {"dec_id": "analysis_id", "cond_id": "watch_id"}
    if isinstance(value, list):
        return [renamed(item) for item in value]
    if not isinstance(value, dict):
        return value
    return {
        names.get(key, key): renamed(item)
        for key, item in value.items()
        if not key.endswith(("_prec", "_prec_reason", "_evidence_hash"))
    }


async def outcome(decision, truth, watches, bars, now):
    tables = {
        "ana.watch_conditions": {
            row["watch_id"]: {**row, "cond_id": row["watch_id"], "event_id": "E1"} for row in watches
        },
        "mkt.flow_bars_1m": {
            index: {**row, "received_ts": row["recorded_at"]} for index, row in enumerate(bars)
        },
    }
    frozen = {
        "dec_id": decision["analysis_id"],
        "token_id": decision["token_id"],
        "outlook": decision["outlook"],
        "cutoff": decision["start"],
        "cutoff_prec": "EXACT",
    }
    result = await ReviewService(Rows(tables)).outcome({"event_id": "E1"}, frozen, truth, now=now)
    return renamed(result)


def trade(at, price, trade_id="t1"):
    return {"trade_id": trade_id, "price": str(price), "ts": iso(at)}


def bar(instrument, minute, close="101", high="103", low="99", **changes):
    row = {
        "instrument_id": instrument,
        "minute_start": iso(minute),
        "n_buy": 2,
        "n_sell": 1,
        "h": high,
        "l": low,
        "last_trade": trade(minute + timedelta(seconds=59), close, f"{instrument}-{minute.minute}"),
        "complete": True,
        "boundary_segments": [],
        "reference_points": [],
        "recorded_at": iso(minute + timedelta(minutes=2)),
    }
    return {**row, **changes}


def bars_of(instrument, start, minutes, **changes):
    floor = parse_time(start).replace(second=0, microsecond=0)
    return [bar(instrument, floor + index * MINUTE, **changes) for index in range(minutes)]


def segment(lo, hi, price="101", high="104", low="98", **changes):
    row = {
        "start": iso(lo),
        "end": iso(hi),
        "complete": True,
        "observed_at": iso(hi),
        "n_buy": 1,
        "n_sell": 0,
        "high": high,
        "low": low,
        "first_trade": trade(lo, price, "f"),
        "last_trade": trade(hi - timedelta(seconds=1), price, "s"),
    }
    return {**row, **changes}


def reference(boundary, at, price="101.5", trade_id="r", **changes):
    row = {
        "boundary": iso(boundary),
        "boundary_prec": "EXACT",
        "complete": True,
        "observed_at": iso(boundary),
        "last_trade": trade(at, price, trade_id),
    }
    return {**row, **changes}


def decision(start=START, horizon="H1", direction="BULLISH"):
    return {
        "analysis_id": "A1",
        "token_id": "T1",
        "start": start,
        "outlook": {"best_horizon": horizon, "direction": direction},
    }


def truth(**changes):
    relative = {
        "ref_venue": TOKEN,
        "entry_ref_price": "100",
        "beta_btc": 1.5,
        "windows": {"W1H": {"normal_range": [-0.05, 0.05]}},
        "normal_ranges": {"W1H": {"value": [-0.002, 0.002]}, "W4H": {"value": [-0.01, 0.01]}},
        "outcome_btc_reference": {"instrument_id": BTC, "entry_ref_price": "100"},
    }
    return {"relative": {**relative, **changes}}


def whole(token=None, btc=None, minutes=60):
    return bars_of(TOKEN, START, minutes, **(token or {})) + bars_of(BTC, START, minutes, **(btc or {}))


def changed(rows, index, **changes):
    return [{**row, **changes} if at == index else row for at, row in enumerate(rows)]


def outcome_cases():
    start, end = parse_time(START), parse_time(START) + timedelta(hours=1)
    minute = start + 10 * MINUTE
    flat = {"close": "100"}
    watches = [
        {"watch_id": f"W{index}", "token_id": token, "fired_at": iso(start + timedelta(minutes=at))}
        for index, (token, at) in enumerate([("T1", 0), ("T1", 59), ("T1", 60), ("T2", 5), ("T1", -1)])
    ]
    rows = whole(btc=flat)

    def case(name, bars=rows, call=None, frozen=None, fired=(), now=NOW):
        return name, call or decision(), truth() if frozen is None else frozen, list(fired), bars, now

    yield case("complete", fired=watches)
    for direction in ("BULLISH", "BEARISH", "NEUTRAL", "MIXED", None):
        for close in ("101", "99.7", "100.1", "100.2", "99.8"):
            yield case(
                f"direction-{direction}-{close}",
                whole({"close": close}, flat),
                decision(direction=direction),
            )
    yield case("btc-moved", whole(btc={"close": "102"}))
    yield case("pending", call=decision(START), fired=watches, now=iso(end - timedelta(microseconds=1)))
    yield case("just-ended", now=iso(end))
    yield case("ended-and-recorded", now=iso(end + 2 * MINUTE))
    for horizon in (None, "H2", "D30"):
        yield case(f"horizon-{horizon}", call=decision(horizon=horizon))
    yield case("four-hours", whole(btc=flat, minutes=240), decision(horizon="H4"))
    yield case("no-reference", frozen={})
    yield case("no-venue", frozen=truth(ref_venue=None))
    for name, entry in {"none": None, "zero": 0, "float": 100.25, "integer": 100, "zero-text": "0"}.items():
        yield case(f"entry-{name}", frozen=truth(entry_ref_price=entry))
    yield case("no-beta", frozen=truth(beta_btc=None))
    yield case("beta-zero", frozen=truth(beta_btc=0))
    yield case("no-normal-range", frozen=truth(normal_ranges={}, windows={}))
    yield case("normal-range-of-window", frozen=truth(normal_ranges={}))
    yield case("normal-range-null", frozen=truth(normal_ranges={"W1H": {"value": None}}))
    yield case("no-btc-reference", frozen=truth(outcome_btc_reference={}))
    yield case("no-btc-entry", frozen=truth(outcome_btc_reference={"instrument_id": BTC}))
    yield case("no-bars", [])
    yield case("missing-minute", rows[:10] + rows[11:])
    yield case("missing-btc-minute", rows[:70] + rows[71:])
    yield case("btc-without-extremes", whole(btc={"close": "100", "high": None, "low": None}))
    changes = {
        "incomplete": {"complete": False},
        "empty": {"n_buy": 0, "n_sell": 0, "last_trade": None, "h": None, "l": None},
        "empty-incomplete": {"n_buy": 0, "n_sell": 0, "last_trade": None, "complete": False},
        "no-last-trade": {"last_trade": None},
        "late-trade": {"last_trade": trade(minute + MINUTE, "101")},
        "early-trade": {"last_trade": trade(minute - timedelta(microseconds=1), "101")},
        "no-high": {"h": None},
        "no-low": {"l": None},
        "recorded-later": {"recorded_at": iso(parse_time(NOW) + timedelta(microseconds=1))},
        "recorded-now": {"recorded_at": NOW},
        "spike": {"h": "250.5", "l": "3.25"},
    }
    for name, change in changes.items():
        yield case(f"minute-{name}", changed(rows, 10, **change))
    yield case("last-minute-empty", changed(rows, 59, **changes["empty"]))
    yield case(
        "precise",
        whole(
            {"close": "10000000000000000.02", "high": "10000000000000000.03", "low": "9999999999999999.99"},
            {"close": "10000000000000000.015"},
        ),
        frozen=truth(
            entry_ref_price="10000000000000000.01",
            beta_btc=1,
            normal_ranges={"W1H": {"value": [0, 0]}},
            outcome_btc_reference={"instrument_id": BTC, "entry_ref_price": "10000000000000000.01"},
        ),
    )
    yield case(
        "reference-wins",
        changed(rows, 59, reference_points=[reference(end, end - timedelta(microseconds=1))]),
    )
    points = {
        "other-boundary": reference(end - MINUTE, end - 2 * MINUTE),
        "trade-at-end": reference(end, end),
        "incomplete": reference(end, end - timedelta(seconds=1), complete=False),
        "seen-later": reference(end, end - timedelta(seconds=1), observed_at="2027-01-01T00:00:00Z"),
        "no-price": reference(end, end - timedelta(seconds=1), last_trade={"ts": iso(end - MINUTE)}),
        "tie-larger-id": reference(end, end - timedelta(seconds=1), "102", "zz"),
        "tie-smaller-id": reference(end, end - timedelta(seconds=1), "102", "aa"),
        "older": reference(end, start - MINUTE, "102"),
    }
    for name, point in points.items():
        yield case(f"reference-{name}", changed(rows, 59, reference_points=[point]))
    for name, case_bars in fractional_cases().items():
        yield case(f"fractional-{name}", case_bars, decision("2026-10-01T00:00:30.250000Z"))
    fraction = parse_time("2026-10-01T00:00:30Z")
    yield case(
        "fractional-precise",
        precise_edges(TOKEN, fraction, "10000000000000000.02", "10000000000000000.03", "9999999999999999.99")
        + precise_edges(BTC, fraction, "10000000000000000.015", None, None),
        decision(iso(fraction)),
        truth(
            entry_ref_price="10000000000000000.01",
            beta_btc="1",
            normal_ranges={"W1H": {"value": ["-0.00000000000000000049", "0.00000000000000000049"]}},
            outcome_btc_reference={"instrument_id": BTC, "entry_ref_price": "10000000000000000.01"},
        ),
    )


def precise_edges(instrument, start, close, high, low):
    end, first = start + timedelta(hours=1), parse_time(START) + MINUTE
    rows = bars_of(instrument, START, 61, close=close, high=high, low=low)
    rows[0].update(complete=False, boundary_segments=[segment(start, first, close, high, low)])
    rows[60].update(complete=False, boundary_segments=[segment(first + 59 * MINUTE, end, close, high, low)])
    return rows


def fractional_cases():
    start = parse_time("2026-10-01T00:00:30.250000Z")
    end = start + timedelta(hours=1)
    first, last = parse_time(START) + MINUTE, parse_time(START) + timedelta(hours=1)
    middle = start + timedelta(seconds=10)

    def series(left, right, references=()):
        rows = []
        for instrument in (TOKEN, BTC):
            own = bars_of(instrument, START, 61, close="101" if instrument == TOKEN else "100")
            own[0].update(complete=False, h="9999", l="0.0001", boundary_segments=left)
            own[60].update(
                complete=False,
                h="9999",
                l="0.0001",
                boundary_segments=right,
                reference_points=list(references),
            )
            rows += own
        return rows

    left, right = segment(start, first), segment(last, end)
    long_later = segment(start, first, "105", observed_at=iso(first + MINUTE))
    return {
        "complete": series([left], [right]),
        "two-pieces": series([segment(start, middle), segment(middle, first)], [right]),
        "gap": series([segment(start, middle), segment(middle + MINUTE / 60, first)], [right]),
        "short-piece-only": series([segment(start, middle)], [right]),
        "longest-first": series([segment(start, middle, "90", "90", "80"), left], [right]),
        "later-observation": series([left, long_later], [segment(last, end, "107"), right]),
        "observed-after-now": series([segment(start, first, observed_at="2027-01-01T00:00:00Z")], [right]),
        "not-observed": series([segment(start, first, observed_at=None)], [right]),
        "incomplete": series([left], [segment(last, end, complete=False)]),
        "oversized": series([left], [segment(last, end + timedelta(seconds=1))]),
        "early-start": series([segment(start - timedelta(seconds=1), first)], [right]),
        "no-segments": series([], []),
        "empty-piece": series([left], [segment(last, end, n_buy=0, n_sell=0, last_trade=None)]),
        "unknown-counts": series([left], [segment(last, end, n_buy=None, n_sell=None)]),
        "first-trade-outside": series([left], [segment(last, end, first_trade=trade(last - MINUTE, "101"))]),
        "last-trade-outside": series([left], [segment(last, end, last_trade=trade(end, "101"))]),
        "no-extremes": series([left], [segment(last, end, high=None, low=None)]),
        "no-start": series([left, segment(start, first, start=None)], [right]),
        "reference": series([left], [right], [reference(end, end - timedelta(microseconds=5), "108")]),
        "reference-only": series([left], [], [reference(end, end - timedelta(microseconds=5), "108")]),
    }


async def metrics(ledger, checks, since, until, now):
    tables = {
        name: {}
        for name in (
            "out.alerts",
            "out.evidence_bundles",
            "out.deliveries",
            "qa.reviews",
            "evt.events",
            "evt.ems_assessments",
            "evt.event_observations",
            "ingest.source_items",
        )
    }
    for card in ledger["cards"]:
        event_id, version = card["event_id"], card["version"]
        key = f"{event_id}:{version}"
        decisions = card["evidence"]["decisions"]
        payload = {
            "event": aged(card["evidence"]["event"]),
            "ems": {"class": card["class"]},
            "decisions": [
                {"dec_id": row["analysis_id"], "token_id": token} for token, row in decisions.items()
            ],
            "market_truth": [
                {**ledger["truths"][row["analysis_id"]], "token_id": token}
                for token, row in decisions.items()
                if row["analysis_id"] in ledger["truths"]
            ],
        }
        digest = sha256(payload)
        tables["out.evidence_bundles"][digest] = {"payload": payload, "sha256": digest}
        tables["out.alerts"][key] = {
            "alert_id": event_id,
            "event_id": event_id,
            "version": version,
            "generated_at": card["created_at"],
            "evidence_bundle_id": digest,
            "decisions": [row["analysis_id"] for row in decisions.values()],
        }
        if card["delivery"]:
            tables["out.deliveries"][key] = {
                "alert_id": event_id,
                "version": version,
                "status": card["delivery"]["status"],
                "at": card["delivery"]["sent_at"] or card["created_at"],
            }
        for index, row in enumerate(card["reviews"]):
            tables["qa.reviews"][f"{key}:{index}"] = {**row, "subject": event_id, "version": version}
    for event in ledger["events"]:
        event_id = event["event_id"]
        tables["evt.events"][event_id] = {
            **aged(event),
            "known_to_us_at": event["known_at"],
            "current_ems_id": event_id if event["class"] else None,
        }
        tables["evt.ems_assessments"][event_id] = {"class": event["class"]}
        for source in event["sources"]:
            item_id = f"{event_id}:{source}"
            tables["evt.event_observations"][item_id] = {"event_id": event_id, "item_id": item_id}
            tables["ingest.source_items"][item_id] = {"source_id": source}
    result = renamed(
        await ReviewService(Rows(tables)).report(since, until, checks=old_checks(checks), now=parse_time(now))
    )
    for found in (result["metrics"]["S1"]["public_to_known"], result["metrics"]["S2"]):
        counts = found["precision_counts"]
        found["precision_counts"] = {name: counts[old] for name, old in BUCKETS.items()}
    return result


def aged(event):
    precision = BUCKETS.get(event.get("public_precision"))
    row = {key: value for key, value in event.items() if key != "public_precision"}
    return {**row, "public_at_prec": None if precision == "UNKNOWN" else precision}


def old_checks(checks):
    if not isinstance(checks, list):
        return checks
    return [
        {("alert_id" if key == "event_id" else key): value for key, value in row.items()}
        if isinstance(row, dict) and "version" in row
        else row
        for row in checks
    ]


def accepted_checks(checks):
    return len(validate_checks(old_checks(checks)))


def random_ledger(seed):
    pick = random.Random(seed)
    base = parse_time("2026-11-01T00:00:00Z")
    classes = ["LOW", "MATERIAL", "MAJOR", "STRUCTURAL_SHOCK"]
    quiet = seed % 3 == 0
    events, cards, truths, checks = [], [], {}, []

    def published(known):
        precision = "EXACT" if quiet else pick.choice(["EXACT", "EXACT", "HOUR", "DAY", "UNKNOWN", None])
        before = timedelta(seconds=pick.choice([0, 30, 119.5, 120, 600, 169200, 172800, 176400, 260000, -60]))
        if quiet:
            before = timedelta(seconds=pick.choice([10, 60, 119, 120.5]))
        return {
            "public_at": iso(known - before) if precision else None,
            "public_precision": precision,
        }

    for index in range(pick.randint(0, 6)):
        known = base + timedelta(hours=pick.randint(-30, 200), seconds=pick.randint(0, 3000))
        event_id = f"E{index}"
        public = published(known)
        sources = (
            ["S14"]
            if quiet
            else pick.choice([[], ["S01"], ["S24", "S30"], ["S25"], ["S34", "S33"], ["S00"], ["X"]])
        )
        events.append(
            {
                "event_id": event_id,
                "class": pick.choice([None, *classes]),
                "known_at": iso(known),
                **public,
                "sources": sources,
            }
        )
        if pick.random() < 0.5:
            checks.append(
                audit(pick, {"event_id": event_id}, ["secondary_exists", "secondary_accepted"], quiet)
            )
        for version in range(1, pick.randint(1, 4)):
            created = known + timedelta(minutes=7 * version)
            decisions = {}
            for token in pick.sample(["AAVE", "BTC", "UNI"], pick.randint(0, 3)):
                analysis = f"{event_id}-{version}-{token}"
                decisions[token] = {"analysis_id": analysis, "action": "START"}
                if quiet or pick.random() < 0.8:
                    truths[analysis] = {
                        "move_class": "SPOT_LED" if quiet else pick.choice(["SPOT_LED", "UNKNOWN", None]),
                        "decisive_facts": [{"fact": 1}] if quiet else pick.choice([[], [{"fact": 1}], None]),
                    }
            sent = created + timedelta(seconds=pick.choice([1, 20.5, 60]))
            delivery = {"status": "SENT", "sent_at": iso(sent)}
            if not quiet:
                failed = {"status": "FAILED", "sent_at": None}
                delivery = pick.choice([delivery, delivery, failed, None])
            labels = [
                {
                    "label": pick.choice(["NOISE", "CATCH", "LATE"]),
                    "at": iso(parse_time(NOW) + timedelta(hours=pick.choice([-5, -3, -3, -1, 0, 2]))),
                }
                for _ in range(pick.randint(1 if quiet else 0, 3))
            ]
            cards.append(
                {
                    "event_id": event_id,
                    "version": version,
                    "class": pick.choice(classes),
                    "created_at": iso(created),
                    "evidence": {"event": {"known_to_us_at": iso(known), **public}, "decisions": decisions},
                    "delivery": delivery,
                    "reviews": labels,
                }
            )
            fields = [
                "state_overstated",
                "usd_oi_new_positions",
                "accumulation_without_checks",
                "secondary_exists",
                "secondary_accepted",
                "reproducible_verdict",
            ]
            if quiet or pick.random() < 0.6:
                checks.append(audit(pick, {"event_id": event_id, "version": version}, fields, quiet))
    since, until = base, base + timedelta(hours=150)
    in_period = [card for card in cards if since <= parse_time(card["created_at"]) < until]
    known_events = [event for event in events if since <= parse_time(event["known_at"]) < until]
    ledger = {"cards": in_period, "truths": truths, "events": known_events}
    ledger["cards"].sort(key=lambda card: (parse_time(card["created_at"]), card["event_id"]))
    return ledger, checks, iso(since), iso(until), NOW


def audit(pick, identity, fields, full):
    chosen = {field: pick.random() < 0.3 for field in fields if full or pick.random() < 0.6}
    return {**identity, **chosen, "reviewer": "ann", "reason": "read the card"}


def check_cases():
    signed = {"reviewer": "ann", "reason": "read"}
    card = {"event_id": "E1", "version": 1, **signed}
    event = {"event_id": "E1", **signed}
    yield "none", None
    yield "empty", []
    yield "object", {}
    yield "text", "checks"
    yield "row-is-text", ["check"]
    yield "row-is-null", [None]
    yield "card", [{**card, "state_overstated": True}]
    yield "event", [{**event, "secondary_exists": False}]
    yield "both", [card, event]
    yield "two-versions", [card, {**card, "version": 2}]
    yield "card-twice", [card, card]
    yield "event-twice", [event, event]
    yield "event-verdict", [{**event, "reproducible_verdict": True}]
    yield "event-verdict-text", [{**event, "reproducible_verdict": "yes"}]
    yield "unknown-field", [{**card, "opinion": True}]
    yield "alert-id", [{**event, "alert_id": "A1", "version": None}]
    for value in (1, 0, "true", None, []):
        yield f"not-boolean-{value}", [{**card, "secondary_exists": value}]
    for field in ("reviewer", "reason"):
        yield f"no-{field}", [{key: value for key, value in card.items() if key != field}]
        yield f"empty-{field}", [{**card, field: ""}]
    yield "duplicate-before-unknown", [card, {**card, "opinion": 1}]
    yield "unknown-before-signature", [{"event_id": "E1", "version": 1, "opinion": 1}]


def cases():
    for endpoint, entry in [
        ("101", "100"),
        ("1", "3"),
        ("10000000000000000.02", "10000000000000000.01"),
        ("0.000000000000000001", "7"),
        ("123456789012345678901234567890123456789012345.6789", "98765432109876543210987654321"),
        ("100", "100.00"),
        ("0", "3"),
        ("1E+5", "2.50"),
        ("5", "0"),
    ]:
        yield OUTCOMES, f"return-{endpoint}-{entry}", price_return, (endpoint, entry)
    for name, *args in outcome_cases():
        yield OUTCOMES, name, outcome, args
    for seed in range(120):
        yield METRICS, f"ledger-{seed}", metrics, random_ledger(seed)
    for name, checks in check_cases():
        if name != "alert-id":
            yield METRICS, f"checks-{name}", accepted_checks, (checks,)
    yield from cases_review_calibration.cases()
    yield from cases_review_reaction.cases()
