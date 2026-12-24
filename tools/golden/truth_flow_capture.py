import functools
import json
import os

import pytest
from record import encode
from truth_flow_rows import new_change, new_derivatives, new_graph, new_spot

from tank.analysis import truth

SEEN = set()
CURRENT = {}


def logged(name, args):
    text = json.dumps([name, encode(args)], sort_keys=True)
    if text in SEEN:
        return
    SEEN.add(text)
    with open(os.environ["TRUTH_FLOW_CAPTURE"], "a") as out:
        out.write(json.dumps({"test": CURRENT.get("test"), "fn": name, "args": encode(args)}) + "\n")


def watched(name, convert, original):
    @functools.wraps(original)
    def call(*args, **kwargs):
        config = truth._PARAMETERS.get() or {}
        logged(name, convert(config, *args, **kwargs))
        return original(*args, **kwargs)

    return call


truth.spot_truth = watched("spot_truth", new_spot, truth.spot_truth)
truth.oi_stats = watched("oi_stats", new_change, truth.oi_stats)
truth.derivatives_truth = watched("derivatives_truth", new_derivatives, truth.derivatives_truth)
truth.spot_window_graph = watched("window_graph", new_graph, truth.spot_window_graph)


@pytest.hookimpl(tryfirst=True)
def pytest_runtest_setup(item):
    CURRENT["test"] = item.nodeid.split("/")[-1].removesuffix("[asyncio]")


