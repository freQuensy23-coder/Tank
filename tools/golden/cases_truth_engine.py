import json
import os
import re
import subprocess
import sys
import tempfile
from collections import Counter
from decimal import Decimal
from pathlib import Path

from cases_truth_context import CONTAINERS, EVERY, UNRECORDED, under
from cases_truth_engine_fuzz import worlds
from cases_truth_engine_moves import condition_needs, needs, selections
from truth_engine_rows import revived

from tank.analysis import truth, truth_sql
from tank.util import jsonable

ROOT = Path(__file__).resolve().parents[2]
DOCUMENTS = "internal/truth/testdata/golden/{}.jsonl.gz"
CONDITIONS = "internal/truth/condition/testdata/golden/{}.jsonl.gz"
MOVES = (*truth.RISK_ORDER, "PASSIVE_SPOT_ABSORPTION", "UNKNOWN")
IDENTIFIER = re.compile(r"\b01[0-9A-HJKMNP-TV-Z]{24}\b")
MEASURED_WAIT = re.compile(r'("bounded_wait_s": )(0\.0\d+)')
SHAPE = "Literal TDD §2 bare fields retained"


def market_truth(config, snapshot, evidence):
    seen = {}
    original = truth.decisive_facts

    def kept(*args, **kwargs):
        seen["args"], seen["kwargs"] = args, kwargs
        return original(*args, **kwargs)

    truth.decisive_facts = kept
    try:
        result = truth.compute_market_truth(revived(snapshot, evidence), config=config)
    finally:
        truth.decisive_facts = original
    del result["measurement_metadata"]
    result["measurement_context"]["shape_policy"] = SHAPE
    for readiness in (result["detail"], result["data_confidence"]["capture_readiness"]):
        for run in readiness["backfill_runs"]:
            del run["backfill_id"]
    facts = {}
    for move in MOVES:
        args = list(seen["args"])
        args[5] = move
        found = under(config, truth.precise(original), *args, **seen["kwargs"])
        facts[move] = [truth.canonical_fact_text(fact) for fact in found]
    return {"truth": result, "facts": facts}


def condition_values(config, snapshot, evidence, requirements):
    result = truth.compute_condition_values(revived(snapshot, evidence), requirements, config=config)
    evaluation = result["_condition_evaluation"]
    del evaluation["request_key"]
    for proof in evaluation["proofs"]:
        del proof["dependency_fingerprint"]
    return result


FUNCTIONS = {"market_truth": market_truth, "condition_values": condition_values}


MISSING = (*UNRECORDED, "test_telegram_followups.py")


def settled(line):
    names = {}
    line = IDENTIFIER.sub(lambda found: names.setdefault(found[0], f"{len(names) + 1:026d}"), line)
    return MEASURED_WAIT.sub(lambda found: found[1] + str(round(float(found[2]), 1)), line)


def captured():
    with tempfile.TemporaryDirectory() as directory:
        target = Path(directory) / "capture.jsonl"
        tests = sorted(
            str(path)
            for path in (ROOT / "tests").glob("test_*.py")
            if path.name not in CONTAINERS
            and any(word in path.read_text() for word in ("truth", "condition_values"))
        )
        environment = os.environ | {
            "TRUTH_ENGINE_CAPTURE": str(target),
            "PYTHONPATH": os.pathsep.join((str(ROOT / "src"), str(Path(__file__).resolve().parent))),
            "PYTHONDONTWRITEBYTECODE": "1",
        }
        plugins = ("cases_truth_context_clock", "truth_engine_capture", "no:cacheprovider")
        options = [option for name in plugins for option in ("-p", name)]
        missing = [option for name in MISSING for option in ("--deselect", f"tests/{name}")]
        found = subprocess.run(
            (sys.executable, "-m", "pytest", *options, "-q", "--timeout=300", "-m", EVERY, *missing, *tests),
            cwd=ROOT,
            env=environment,
            capture_output=True,
            text=True,
        )
        if found.returncode:
            raise RuntimeError(found.stdout[-3000:] + found.stderr[-2000:])
        seen = {}
        for line in target.read_text().splitlines():
            entry = json.loads(settled(line))
            seen.setdefault(json.dumps(entry["call"], sort_keys=True), entry)
        return list(seen.values())


def recorded():
    calls = Counter()
    for entry in captured():
        name, args = entry["call"]
        if "skipped" in args:
            continue
        calls[entry["test"]] += 1
        yield DOCUMENTS.format("suite"), f"{entry['test']} {calls[entry['test']]}", FUNCTIONS[name], args


def benchmark(row):
    decimals = {name: Decimal(row[name]) for name in ("price_start", "price_end") if row.get(name)}
    return jsonable(truth.benchmark_reaction(truth_sql.BenchmarkReaction.decode(row | decimals)))


def benchmarks():
    row = {"venue": "binance", "quote_volume_24h": 5.5, "price_start": "100.50", "price_end": "101.000"}
    row |= {"price_start_observed_at": "2026-12-20T11:00:00Z", "price_end_observed_at": "2026-12-20T12:00:00.25Z"}
    row |= {"r_raw": 0.004975124378109453, "venues": 2}
    yield "complete", row
    yield "no-end", row | {"price_end": None, "price_end_observed_at": None, "r_raw": None}
    yield "no-start", row | {"price_start": None, "price_start_observed_at": None, "r_raw": None}
    yield "flat", row | {"r_raw": 0.0}
    yield "nothing", dict.fromkeys(row) | {"venues": 0, "quote_volume_24h": 0.0}


def cases():
    yield from recorded()
    for index, args, requirements in worlds(market_truth):
        yield DOCUMENTS.format("worlds"), f"world-{index}", market_truth, args
        asked = args | {"requirements": requirements}
        yield CONDITIONS.format("values"), f"world-{index}", condition_values, asked
    for name, function, args in selections():
        yield CONDITIONS.format("moves"), name, function, args
    for name, args in needs():
        yield CONDITIONS.format("needs"), name, condition_needs, args
    for name, row in benchmarks():
        yield DOCUMENTS.format("benchmark"), name, benchmark, {"row": row}
