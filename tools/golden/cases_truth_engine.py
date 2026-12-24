import json
import os
import subprocess
import sys
import tempfile
from collections import Counter
from pathlib import Path

from cases_truth_context import CONTAINERS, EVERY, UNRECORDED, under
from truth_engine_rows import revived

from tank.analysis import truth, truth_sql

ROOT = Path(__file__).resolve().parents[2]
DOCUMENTS = "internal/truth/testdata/golden/{}.jsonl.gz"
MOVES = (*truth.RISK_ORDER, "PASSIVE_SPOT_ABSORPTION", "UNKNOWN")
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
            entry = json.loads(line)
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


def cases():
    yield from recorded()
