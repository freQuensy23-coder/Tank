import copy
import inspect
import json
import os
import subprocess
import sys
import tempfile
from collections import Counter
from decimal import Decimal
from pathlib import Path

from cases_truth_context_edges import edges
from cases_truth_context_fuzz import fuzzed
from cases_truth_context_rows import instant, with_evidence

from tank.analysis import truth

ROOT = Path(__file__).resolve().parents[2]
VECTORS = "internal/truth/{}/testdata/golden/{}.jsonl.gz"
PLACES = {
    "relative_truth": "relative",
    "liquidity_truth": "liquidity",
    "enrich_evidence": "liquidity",
    "lead_lag_sequence": "liquidity",
    "supply_truth": "quality",
    "available_field_freshness": "quality",
    "data_confidence": "quality",
    "capture_cadence": "quality",
}

CONTAINERS = ("test_storage.py", "test_scheduler_late_capture.py", "test_clickhouse_retention.py")
EVERY = "integration or not integration"
UNRECORDED = (
    "test_market_capture_refresh.py::test_wait_data_watch_refreshes_truth_before_decision_and_replays_lost_ack[postgres]",
    "test_market_capture_refresh.py::test_cancelled_preflight_reuses_job_before_any_decision_ledger[postgres]",
    "test_market_capture_refresh.py::test_condition_firing_during_refresh_wait_is_deferred_until_its_own_refresh[postgres]",
    "test_truth.py::test_dense_minute_btc_context_matches_saved_hourly_downsample",
    "test_truth_oi_sql.py::test_retained_f11_binance_and_bybit_endpoints_make_the_composite",
)


def under(config, function, *args, **kwargs):
    token = truth._PARAMETERS.set(config)
    try:
        return function(*args, **kwargs)
    finally:
        truth._PARAMETERS.reset(token)


def relative_truth(config, snapshot, relative, start, end, outcome):
    snapshot = with_evidence(snapshot, {"relative": relative})
    return under(
        config, truth.relative_truth, snapshot, instant(start), instant(end), include_outcome=outcome
    )


def scoped(record, window, start, end):
    record.update(window=window, start=start, cutoff=end)


def completed(liquidity, window, start, end):
    scoped(liquidity, window, start, end)
    if liquidity["per_venue"]:
        liquidity["coverage"] = {"venues": [v["venue"] for v in liquidity["per_venue"]]}
        liquidity["observed_at"] = min(v["observed_at"] for v in liquidity["per_venue"])
    scoped(liquidity["elasticity"], window, start, end)
    scoped(liquidity["replenishment"], window, start, end)
    return liquidity


def measured(snapshot, window, start, end, venues, moved):
    spot = {"venues": [{"venue": venue} for venue in venues]}
    found = truth.liquidity_truth(
        snapshot, instant(start), instant(end), spot, {"windows": {window: dict(moved)}}
    )
    return completed(found, window, start, end)


def liquidity_truth(config, window, start, end, anchor, venues, moved, evidence):
    snapshot = with_evidence({"_primary": window, "_event_anchor": instant(anchor)}, evidence)
    return under(config, measured, snapshot, window, start, end, venues, moved)


def spot_of(row):
    venues = [
        {name: Decimal(value) if name in QUANTITIES else value for name, value in venue.items()}
        for venue in row["venues"]
    ]
    volume = row["composite_max"]["volume"]
    return row | {
        "venues": venues,
        "composite_max": {"volume": None if volume is None else Decimal(volume)},
        "composite_cohort": {"cohort": True} if row["composite_cohort"] else None,
        "cohort_consistent": {},
        "size_profile": None,
    }


QUANTITIES = ("volume_native", "cvd", "sum_sq_qty")


def enrich_evidence(config, snapshot, window, start, end, lead_start, event, spots, moved, funding, evidence):
    snapshot = with_evidence(snapshot, evidence) | {
        "_primary": window,
        "_event_anchor": instant(lead_start) if event else None,
        "_lead_start": instant(lead_start),
        "_has_event": event,
    }
    spots = {name: spot_of(row) for name, row in spots}
    dispersion = funding["dispersion"]
    derivatives = {
        "per_venue": [
            {"instrument_id": name, "funding_8h_eq": Decimal(0) if known else None}
            for name, known in funding["perps"]
        ],
        "funding_dispersion_8h": None if dispersion is None else Decimal(dispersion),
    }
    relative = {
        "windows": {name: dict(values) for name, values in moved.items()},
        "context_inputs": {"rv24": None, "rv_normal_range": None},
    }

    def composed():
        venues = [v["venue"] for v in spots[window]["venues"]]
        liquidity = measured(snapshot, window, start, end, venues, moved[window])
        truth.enrich_evidence(
            snapshot, instant(start), instant(end), spots, window, derivatives, relative, liquidity
        )
        return liquidity

    liquidity = under(config, composed)
    return {
        "liquidity": liquidity,
        "lead_lag": derivatives["lead_lag"],
        "normal": {name: value for name, value in derivatives.items() if "normal" in name},
        "size_profile": spots[window]["size_profile"],
        "cohorts": {
            name: {key: spot[key] for key in ("cohort_consistent", "cohort_comparisons")}
            for name, spot in spots.items()
        },
    }


def lead_lag_sequence(snapshot, series):
    mover, sequence = truth.lead_lag_sequence(with_evidence(snapshot, {"series": series}))
    return {"first_mover": mover, "sequence": sequence}


def supply_truth(config, snapshot, supply, window, start, end):
    snapshot = with_evidence(copy.deepcopy(snapshot), {"supply": supply}) | {"_primary": window}
    found = under(config, truth.supply_truth, snapshot, instant(start), instant(end))
    scoped(found, window, start, end)
    return found


def available_field_freshness(snapshot, series, end):
    return truth.available_field_freshness(with_evidence(snapshot, {"series": series}), instant(end))


def data_confidence(config, snapshot, series, spot, synchronized, end):
    snapshot = with_evidence(snapshot, {"series": series})
    spot = spot | {"venues": [{"venue": venue} for venue in spot["venues"]]}
    found = under(config, truth.data_confidence, snapshot, spot, {"synchronized": synchronized}, instant(end))
    found["class"] = found.pop("class_")
    return found


def capture_cadence(snapshot, collection, row):
    return list(truth.capture_cadence(snapshot, collection, row))


def captured():
    with tempfile.TemporaryDirectory() as directory:
        target = Path(directory) / "capture.jsonl"
        tests = sorted(
            str(path)
            for path in (ROOT / "tests").glob("test_*.py")
            if path.name not in CONTAINERS
            and ("truth" in path.read_text() or "compute_market" in path.read_text())
        )
        environment = os.environ | {
            "TRUTH_CONTEXT_CAPTURE": str(target),
            "PYTHONPATH": os.pathsep.join((str(ROOT / "src"), str(Path(__file__).resolve().parent))),
            "PYTHONDONTWRITEBYTECODE": "1",
        }
        options = (
            "-p",
            "cases_truth_context_clock",
            "-p",
            "cases_truth_context_capture",
            "-p",
            "no:cacheprovider",
            "-q",
            "--timeout=300",
        )
        missing = [option for name in UNRECORDED for option in ("--deselect", f"tests/{name}")]
        found = subprocess.run(
            (sys.executable, "-m", "pytest", *options, "-m", EVERY, *missing, *tests),
            cwd=ROOT,
            env=environment,
            capture_output=True,
            text=True,
        )
        if found.returncode:
            raise RuntimeError(found.stdout[-2000:] + found.stderr[-2000:])
        seen = {}
        for line in target.read_text().splitlines():
            entry = json.loads(line)
            seen.setdefault(json.dumps(entry["call"], sort_keys=True), entry)
        return list(seen.values())


def cases():
    functions = globals()
    calls = Counter()
    for entry in captured():
        name, args = entry["call"]
        test = entry["test"]
        calls[test] += 1
        yield (
            VECTORS.format(PLACES[name], "suite"),
            f"{test} {calls[test]}",
            functions[name],
            args,
        )
    for kind, drawn in (("fuzz", fuzzed()), ("edges", edges())):
        for name, label, args in drawn:
            named = inspect.signature(functions[name]).bind(*args).arguments
            yield VECTORS.format(PLACES[name], kind), label, functions[name], dict(named)
