import functools
import inspect
import json
import os

import pytest
from cases_truth_context_rows import given_snapshot, plain, stored_evidence

from tank.analysis import truth
from tank.util import iso

CURRENT = {"test": "", "calls": []}
MOVED = ("r_raw", "beyond_normal")


def evidence(snapshot, *names):
    return {name: stored_evidence(name, snapshot.get(name + "_sql")) for name in names}


def config():
    return plain(dict(truth._PARAMETERS.get() or {}))


def moved(relative):
    return {name: {key: row.get(key) for key in MOVED} for name, row in relative["windows"].items()}


def venue(row):
    return {name: plain(row[name]) for name in ("venue", "volume_native", "cvd", "sum_sq_qty") if name in row}


def spot(row):
    return {
        "venues": [venue(item) for item in row["venues"]],
        "composite_max": {"volume": plain(row["composite_max"]["volume"])},
        "composite_cohort": bool(row.get("composite_cohort")),
        "topn": {"venues": list((row.get("topn") or {}).get("venues", []))},
        "direction": row.get("direction"),
    }


def relative_truth(snapshot, start, end, include_outcome=True):
    given = given_snapshot(snapshot, end)
    given.pop("supply", None)
    given.pop("capture_metadata", None)
    return {
        "config": config(),
        "snapshot": given,
        "relative": evidence(snapshot, "relative")["relative"],
        "start": iso(start),
        "end": iso(end),
        "outcome": include_outcome,
    }


def liquidity_truth(snapshot, start, end, spot, relative):
    window = snapshot.get("_primary", "W4H")
    anchor = snapshot.get("_event_anchor", start)
    return {
        "config": config(),
        "window": window,
        "start": iso(start),
        "end": iso(end),
        "anchor": None if anchor is None else iso(anchor),
        "venues": [row["venue"] for row in spot.get("venues", [])],
        "moved": moved(relative).get(window, dict.fromkeys(MOVED)),
        "evidence": liquidity_evidence(snapshot, window),
    }


def of_window(rows, window):
    return [row for row in rows or [] if row["window"] == window]


def enrichment_evidence(snapshot, window):
    found = evidence(snapshot, "liquidity", "flow", "funding", "relative", "series")
    liquidity, flow, funding = found["liquidity"], found["flow"], found["funding"]
    if liquidity:
        books = of_window(liquidity["books"], window)
        others = [row for row in liquidity["books"] if row["books"]]
        liquidity["books"] = books if any(row["books"] for row in books) else books + others[:1]
        liquidity["tiers"] = of_window(liquidity["tiers"], window)
        liquidity["tier_usd"] = [row for row in liquidity["tier_usd"] if row[0] == window]
    if flow:
        flow |= {"spot": of_window(flow["spot"], window), "flips": of_window(flow["flips"], window)}
        flow["perp"] = of_window(flow["perp"], "W15M")
    if funding:
        found["funding"] = {
            "dispersion": of_window(funding["dispersion"], window),
            "confirmations": funding["confirmations"],
        }
    if found["relative"]:
        rows = found["relative"]["horizons"]
        found["relative"] = {"horizons": [row for row in rows if row["name"] == window]}
    if found["series"]:
        found["series"] = {"lead_lag": found["series"]["lead_lag"]}
    return found


def liquidity_evidence(snapshot, window):
    found = enrichment_evidence(snapshot, window)
    return {name: found[name] for name in ("liquidity", "flow")}


def enrich_evidence(snapshot, start, end, spots, primary, deriv, relative, liquidity):
    given = given_snapshot(snapshot, end)
    given.pop("supply", None)
    given.pop("capture_metadata", None)
    return {
        "config": config(),
        "snapshot": given,
        "window": primary,
        "start": iso(start),
        "end": iso(end),
        "lead_start": iso(snapshot.get("_lead_start", start)),
        "event": bool(snapshot.get("_has_event")),
        "spots": [[name, spot(row)] for name, row in spots.items()],
        "moved": moved(relative),
        "funding": {
            "perps": [
                [row["instrument_id"], row.get("funding_8h_eq") is not None]
                for row in deriv.get("per_venue", [])
            ],
            "dispersion": plain(deriv.get("funding_dispersion_8h")),
        },
        "evidence": enrichment_evidence(snapshot, primary),
    }


def supply_truth(snapshot, start, end):
    return {
        "config": config(),
        "snapshot": given_snapshot(snapshot, end),
        "supply": evidence(snapshot, "supply")["supply"],
        "window": snapshot.get("_primary") or "W4H",
        "start": iso(start),
        "end": iso(end),
    }


def available_field_freshness(snapshot, end):
    return {
        "snapshot": given_snapshot(snapshot, end),
        "series": evidence(snapshot, "series")["series"],
        "end": iso(end),
    }


def data_confidence(snapshot, spot, derivatives, end):
    coverage = spot["coverage"]
    exact = coverage.get("exact_majority")
    if "exact_majority" not in coverage:
        exact = truth.strict_majority(coverage["covered_share_est"], 1)
    synchronized = derivatives.get("synchronized")
    return {
        "config": config(),
        "snapshot": given_snapshot(snapshot, end),
        "series": evidence(snapshot, "series")["series"],
        "spot": {
            "venues": [row["venue"] for row in spot.get("venues", [])],
            "coverage": {"exact_majority": exact, "n_complete": coverage["n_complete"]},
        },
        "synchronized": synchronized
        and {
            "venues": list(synchronized["venues"]),
            "classification_ready": bool(synchronized.get("classification_ready")),
        },
        "end": iso(end),
    }


def watched(name, describe, original):
    signature = inspect.signature(original)

    @functools.wraps(original)
    def call(*args, **kwargs):
        bound = signature.bind(*args, **kwargs)
        entry = [name, describe(**bound.arguments)]
        result = original(*args, **kwargs)
        CURRENT["calls"].append(json.dumps(entry))
        return result

    return call


for _describe in (
    relative_truth,
    liquidity_truth,
    enrich_evidence,
    supply_truth,
    available_field_freshness,
    data_confidence,
):
    _name = _describe.__name__
    setattr(truth, _name, watched(_name, _describe, getattr(truth, _name)))


@pytest.hookimpl(hookwrapper=True)
def pytest_runtest_call(item):
    CURRENT["calls"] = []
    yield
    test = item.nodeid.split("/")[-1].removesuffix("[asyncio]")
    with open(os.environ["TRUTH_CONTEXT_CAPTURE"], "a") as out:
        for call in CURRENT["calls"]:
            out.write(json.dumps({"test": test, "call": json.loads(call)}) + "\n")
