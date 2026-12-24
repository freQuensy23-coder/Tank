import json
import random
from datetime import timedelta

from cases_truth_engine import condition_values, market_truth
from cases_truth_engine_fuzz import METRICS, buying, moving, steady_interest, world
from truth_engine_rows import revived, stored

from tank.util import parse_time

EDGES = "internal/truth/testdata/golden/edges.jsonl.gz"
SEED = 41
WORLDS = 900
EVERY = [{"metric": metric, "window": window} for metric in METRICS for window in ("W4H", "EVENT")]
SCENES = ("BENCHMARK", "DISTRIBUTION")


def benchmark_token(rng, snapshot, evidence, start, end):
    snapshot["tokens"][0]["symbol"] = "BTC"
    if rng.random() < 0.6:
        moving(evidence, end, rng.choice([0.05, 0.005, -0.04]))


def spot_rows(evidence, window):
    return [row for row in evidence["flow"]["spot"] if row["window"] == window and not row["previous"]]


def distribution(rng, snapshot, evidence, start, end):
    primary = "EVENT" if snapshot.get("anchor") and 900 <= (end - start).total_seconds() <= 86400 else "W4H"
    steady_interest(rng, evidence, start, 1.0)
    moving(evidence, end, 0.001)
    buying(evidence, 1, True)
    outside = max((row["venue"] for row in spot_rows(evidence, primary)), default=None)
    for row in evidence["flow"]["spot"]:
        if row["venue"] == outside and row["window"] == "W24H":
            row["incomplete"] = 1
    inside = [row for row in spot_rows(evidence, primary) if row["venue"] != outside]
    for row in spot_rows(evidence, primary):
        low, high = 90.0, 100.0
        row["buy"], row["sell"], row["sum_sq"] = low, high, 1.0
        if row["venue"] == outside:
            row["buy"], row["sell"] = 50.0 + 10.0 * len(inside), 50.0
    for row in evidence["supply"]["inventory"]:
        row |= {"change": "12.50", "pct": 0.5, "samples": 90, "normal_low": -0.1, "normal_high": 0.1}
        row |= {"first_at": end - timedelta(days=60), "current_at": end}
    flow = {
        "kind": "WALLET_FLOWS",
        "ts": snapshot["cutoff"],
        "flows": [
            {
                "ts": (end - timedelta(minutes=5)).isoformat(),
                "classification": rng.choice(["TREASURY_INTERNAL", "UNLOCK_DISTRIBUTION"]),
                "qty_native": "5.50",
                "reaches_exchange": rng.random() < 0.8,
                "tx_hash": rng.choice(["0xabc", None]),
            }
        ],
    }
    balances = {"kind": "EXCHANGE_INVENTORY", "ts": snapshot["cutoff"], "coverage_errors": []}
    choice = rng.choice([[flow], [balances], [flow, balances]])
    snapshot["supply"] = [json.loads(json.dumps(row)) for row in choice]


def edge_worlds(seed, count):
    rng = random.Random(seed)
    for index in range(count):
        config, snapshot, evidence = world(rng)
        end = parse_time(snapshot["cutoff"])
        anchor = snapshot.get("anchor")
        start = parse_time(anchor["ts"]) if anchor else end - timedelta(hours=4)
        scene = rng.choice(SCENES)
        (benchmark_token if scene == "BENCHMARK" else distribution)(rng, snapshot, evidence, start, end)
        evidence = stored(revived(snapshot, json.loads(json.dumps(evidence, default=str))))
        yield index, scene, {"config": config, "snapshot": snapshot, "evidence": evidence}


def marks(scene, result):
    truth, found = result["truth"], set()
    for fact in truth["decisive_fact_details"]:
        if fact["metric"] == "relative.r_raw":
            found.add(f"raw {truth['primary_window']} {'unavailable' in fact['text']}")
        if fact["metric"].startswith("supply"):
            found.add("covered " + str(sorted(fact["coverage"] or {})))
            found.add(f"hashes {fact['evidence'][0]['flows']}")
    if scene == "DISTRIBUTION" and truth["move_class"] == scene:
        found.add(f"{truth['primary_window']} {truth['class_confidence']} {truth['support']}")
    return found


def cases():
    seen = set()
    for index, scene, args in edge_worlds(SEED, WORLDS):
        found = marks(scene, market_truth(**json.loads(json.dumps(args))))
        if not found <= seen:
            seen |= found
            yield EDGES, f"{scene}-{index}", market_truth, args
            if scene == "DISTRIBUTION":
                continue
            yield EDGES, f"{scene}-{index} conditions", condition_values, args | {"requirements": EVERY}
