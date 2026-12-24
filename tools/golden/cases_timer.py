import random
from datetime import timedelta
from types import SimpleNamespace

from tank.scheduler import Scheduler, depth_ratio, funding_state, metric_value
from tank.storage import MemoryRepository
from tank.time_precision import chosen_boundary
from tank.util import iso, parse_time

METRICS = "internal/watch/testdata/golden/metrics.jsonl.gz"
CONDITIONS = "internal/watch/testdata/golden/conditions.jsonl.gz"
SHAPES = "internal/watch/testdata/golden/shapes.jsonl.gz"
START = parse_time("2026-10-18T00:00:00Z")
SHOWN = ("window", "count", "matched", "value", "data_available", "unavailable_reason", "cutoff", "history")

NAMES = [
    "event.state",
    "event.contradiction_fatal",
    "milestone.outcome",
    "spot.cohort.direction",
    "spot.cohort.cwb_buy",
    "spot.cohort.cwb_sell",
    "spot.classification",
    "deriv.native_oi_chg_pct",
    "deriv.native_oi_vs_normal",
    "deriv.oi_class",
    "deriv.funding_vs_normal",
    "mt.move_class",
    "mt.divergence_state",
    "dc.class",
    "price.repricing_band",
    "price.close_vs_level",
    "price.vs_anchor_pct",
    "liq.depth_p1_vs_pre",
    "liq.spread_ratio",
    "relative.close_1h_price",
    "spot.W1H.direction",
    "absent.metric",
]
FULL = {
    "spot": {
        "W1H": {
            "direction": "BUY",
            "classification": "BROAD",
            "cw_breadth": {"buy": "0.8", "sell": 0.2},
            "exact_majority": {"buy": True},
        },
        "W4H": {"direction": "SELL", "cw_breadth": {"buy": None}, "exact_majority": {"buy": None}},
    },
    "derivatives": {
        "windows": {
            "W1H": {
                "synchronized": {"oi_native_chg_pct": "1.5", "native_oi_vs_normal": 2, "oi_class": "RISING"},
                "per_venue": [{"funding_vs_normal": "BELOW"}, {"funding_vs_normal": "ABOVE"}],
            },
            "W4H": {"synchronized": None, "per_venue": []},
        }
    },
    "move_class": "SPOT_LED",
    "divergence": {"state": "NONE"},
    "data_confidence": {"class": "HIGH"},
    "relative": {
        "repricing_band": "LOW",
        "close_1h_price": "270.50",
        "windows": {"EVENT": {"r_raw": 0.0125}},
    },
    "liquidity": {
        "aggregate_depth_p1_usd": "300000.50",
        "pre_event_depth_p1_usd": 700000,
        "spread_ratio": "1.25",
    },
}
FLAT = {
    "derivatives": {
        "synchronized": {"oi_native_chg_pct": "-3"},
        "per_venue": [{"funding_vs_normal": "WITHIN"}, {"funding_vs_normal": "BELOW"}],
    }
}
EVENT = {
    "event_state": "LIVE",
    "contradiction_fatal": False,
    "next_milestone": {"outcome": "VERIFIED"},
}


async def conditions(expr, created_at, rearmed, series, steps):
    repo = MemoryRepository()
    series = dict(series)

    async def assess(event_id, token_id, cutoff):
        at = parse_time(cutoff.value)
        found = {}
        for start, state in series.items():
            if parse_time(start) <= at:
                found = state
        return found

    scheduler = Scheduler(repo, SimpleNamespace(), None, SimpleNamespace(assess=assess))
    await repo.put(
        "ana.watch_conditions",
        "c",
        {
            "cond_id": "c",
            "event_id": "e",
            "token_id": "t",
            "status": "ARMED",
            "created_at": created_at,
            "expires_at": iso(START + timedelta(hours=30)),
            "expr": expr,
            **({"rearmed_from": "b"} if rearmed else {}),
        },
    )
    results = []
    for step in steps:
        series.update(step["corrected"])
        await repo.put("evt.events", "e", {"event_id": "e", "event_state": step["state"]})
        stamp = chosen_boundary(parse_time(step["cutoff"]), precision="EXACT")
        await scheduler.eval_conditions(stamp.fields("cutoff"))
        row = await repo.get("ana.watch_conditions", "c")
        result = {"status": row["status"], "cleared": bool(row.get("cleared_at"))}
        if row["status"] == "FIRED":
            result["counters"] = {path: shown(value) for path, value in row["counters"].items()}
        results.append(result)
        if row["status"] != "ARMED":
            break
    return results


def shown(counter):
    kept = {name: counter[name] for name in SHOWN if name in counter}
    if "history" in kept:
        kept["history"] = [shown(row) for row in kept["history"]]
    return kept


def leaf(metric, op, value, window="W1H", count=1):
    made = {"metric": metric, "window": window, "op": op, "value": value}
    if count > 1:
        made["persist"] = {"count": count, "unit": "consecutive_windows"}
    return made


def truth(direction, share, price):
    reason = {"proofs": [{"metric": "spot.cohort.direction", "window": "W1H", "reason": "GAP"}]}
    window = {"direction": direction, "cw_breadth": {"buy": share}}
    if share is not None:
        window["exact_majority"] = {"buy": float(share) > 0.5}
    return {
        "spot": {"W1H": window, "W4H": window},
        "relative": {"close_1h_price": price},
        **({"_condition_evaluation": reason} if direction is None else {}),
    }


def scenario(chance):
    count = chance.choice((1, 2, 2, 3))
    window = chance.choice(("W1H", "W1H", "W1H", "W4H"))
    leaves = [leaf("spot.cohort.direction", "==", "BUY", window, count)]
    if chance.random() < 0.5:
        leaves.append(leaf("spot.cohort.cwb_buy", ">", 0.5, window, chance.choice((1, count))))
    if chance.random() < 0.3:
        leaves.append(leaf("price.close_vs_level", "<", "10", "W1H"))
    if chance.random() < 0.3:
        leaves.append(leaf("event.state", "in", ["LIVE", "ENACTED"]))
    expr = leaves[0] if len(leaves) == 1 else {"all": leaves}
    created = START + timedelta(minutes=chance.randrange(0, 180))
    series = []
    for hour in range(25):
        direction = chance.choice(("BUY", "BUY", "BUY", "SELL", None))
        share = chance.choice(("0.8", "0.6", "0.5", "0.50001", None))
        price = chance.choice(("9", "9.99", "10", None))
        series.append([iso(START + timedelta(hours=hour)), truth(direction, share, price)])
    steps = []
    minute = 0
    while minute < 24 * 60:
        minute += chance.choice((7, 20, 33))
        at = START + timedelta(minutes=minute)
        if at < created:
            continue
        corrected = []
        if chance.random() < 0.15:
            hour = min(chance.randrange(0, minute // 60 + 1), 24)
            late = truth(chance.choice(("BUY", "SELL", None)), "0.7", "9")
            corrected.append([series[hour][0], late])
        state = chance.choice(("LIVE", "LIVE", "PAUSED"))
        steps.append({"cutoff": iso(at), "state": state, "corrected": corrected})
    return expr, iso(created), chance.random() < 0.4, series, steps


def shapes():
    buy = leaf("spot.cohort.direction", "==", "BUY")
    twice = leaf("spot.cohort.direction", "==", "BUY", count=2)
    live = leaf("event.state", "==", "LIVE")
    both = {"metric": "price.close_vs_level", "op": "<", "value": 10}
    yield "event-leaf-ignores-persistence", leaf("event.state", "==", "LIVE", count=3)
    yield "event-leaf-window", leaf("event.state", "!=", "PAUSED", "W1D")
    yield "nested", {"all": [{"all": [buy, live]}, {"all": [both, {"all": [live]}]}]}
    yield "nested-persistent", {"all": [{"all": [twice, live]}, both]}
    yield "empty", {"all": []}
    yield "null-not-equal", leaf("absent.metric", "!=", "BUY")
    yield "null-with-event", {"all": [leaf("absent.metric", "==", None), live]}
    yield "milestone-outcome", leaf("milestone.outcome", "==", "VERIFIED")
    yield "in-list", leaf("spot.cohort.direction", "in", ["SELL", "BUY"])
    yield "minute-window", leaf("spot.W1H.direction", "==", "BUY", "W5M", 3)
    yield "day-window", leaf("spot.W1H.direction", "==", "BUY", "W1D", 2)
    yield "one-window-next-to-a-long-one", {"all": [leaf("spot.W4H.direction", "==", "BUY", "W4H", 2), both]}
    yield "sell-share", leaf("spot.cohort.cwb_sell", ">=", "0.2")


def shape_run(expr, rearmed):
    series = [[iso(START + timedelta(hours=hour)), truth("BUY", "0.8", "9")] for hour in range(-1, 50)]
    series[3][1] = truth("SELL", "0.2", "11")
    states = ["LIVE", "PAUSED", "LIVE"]
    steps = [
        {
            "cutoff": iso(START + timedelta(minutes=minute)),
            "state": states[number % 3],
            "corrected": [],
        }
        for number, minute in enumerate(range(1, 26 * 60, 5))
    ]
    return expr, iso(START + timedelta(seconds=30)), rearmed, series, steps


def cases():
    for label, state in (("full", FULL), ("flat", FLAT), ("empty", {})):
        for metric in NAMES:
            for window in ("W1H", "W4H"):
                event = EVENT if label == "full" else {"next_milestone": None}
                yield METRICS, f"{label}-{metric}-{window}", metric_value, (state, event, metric, window)
    depths = [
        ("200.0000000000000000000000000000000001", "400"),
        ("200", "400"),
        ("1", "3"),
        ("0", "5"),
        ("0.00", "5E+3"),
        ("5", "0"),
        ("5", "0.000"),
        (1, 7.5),
        ("1E+90", "7E-90"),
        ("123456789.123456789", "0.000000003"),
        ("-1.50", "2"),
        (None, "1"),
        ("1", None),
        ("text", "1"),
    ]
    for number, (current, before) in enumerate(depths):
        sizes = {"aggregate_depth_p1_usd": current, "pre_event_depth_p1_usd": before}
        yield METRICS, f"depth-{number:02d}", depth_ratio, (sizes,)
    states = [
        [],
        ["ABOVE"],
        ["BELOW", "BELOW"],
        ["BELOW", "WITHIN"],
        ["WITHIN"],
        ["ABOVE", "BELOW"],
        ["ABOVE", None],
        [None],
    ]
    for number, venues in enumerate(states):
        pack = {"per_venue": [{"funding_vs_normal": state} for state in venues]}
        yield METRICS, f"funding-{number}", funding_state, (pack,)
    yield METRICS, "funding-absent", funding_state, ({},)
    chance = random.Random(20261018)
    for number in range(160):
        yield CONDITIONS, f"random-{number:03d}", conditions, scenario(chance)
    for label, expr in shapes():
        for rearmed in (False, True):
            yield SHAPES, f"{label}-{'rearmed' if rearmed else 'new'}", conditions, shape_run(expr, rearmed)
