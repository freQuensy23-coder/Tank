import functools
import json
import os

import pytest
from cases_truth_context_rows import plain
from truth_engine_rows import given, stored, thresholds

from tank.analysis import truth

CURRENT = {"calls": []}


def market_truth(snapshot, *, config=None):
    config = config or {}
    return {"config": thresholds(config), "snapshot": given(snapshot, config), "evidence": stored(snapshot)}


def condition_values(snapshot, requirements, *, config=None):
    config = config or {}
    return market_truth(snapshot, config=config) | {"requirements": plain(list(requirements))}


def watched(name, describe, original):
    @functools.wraps(original)
    def call(*args, **kwargs):
        try:
            entry = json.dumps([name, describe(*args, **kwargs)])
        except (TypeError, ValueError, KeyError, AttributeError) as exc:
            entry = json.dumps([name, {"skipped": type(exc).__name__ + ": " + str(exc)}])
        result = original(*args, **kwargs)
        CURRENT["calls"].append(entry)
        return result

    return call


def install():
    for name, function, describe in (
        ("market_truth", "compute_market_truth", market_truth),
        ("condition_values", "compute_condition_values", condition_values),
    ):
        setattr(truth, function, watched(name, describe, getattr(truth, function)))


install()


@pytest.hookimpl(hookwrapper=True)
def pytest_runtest_call(item):
    CURRENT["calls"] = []
    yield
    test = item.nodeid.split("/")[-1].removesuffix("[asyncio]")
    with open(os.environ["TRUTH_ENGINE_CAPTURE"], "a") as out:
        for call in CURRENT["calls"]:
            out.write(json.dumps({"test": test, "call": json.loads(call)}) + "\n")
