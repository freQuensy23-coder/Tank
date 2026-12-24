import sys
from datetime import timedelta
from importlib import import_module
from pathlib import Path
from types import SimpleNamespace

from tank.analysis import truth as engine
from tank.analysis.truth_sql import BenchmarkReaction
from tank.market.capture import event_anchor
from tank.scheduler import CHECKPOINTS, Scheduler
from tank.time_precision import collection_clock
from tank.util import iso, parse_time

sys.path.append(str(Path(__file__).resolve().parents[2] / "tests"))

evidence = import_module("funding_helpers").evidence

VECTORS = "internal/reaction/testdata/golden/reaction.jsonl.gz"
END = "2026-10-16T12:00:00Z"
PERP = "bybit:perp:T"


def without_precision(value):
    if isinstance(value, dict):
        return {
            key: without_precision(item)
            for key, item in value.items()
            if not key.endswith(("_prec", "_prec_reason"))
        }
    return [without_precision(item) for item in value] if isinstance(value, list) else value


def anchor(event, now):
    precise = {
        **event,
        "event_time_prec": "EXACT",
        "public_at_prec": "EXACT",
        "known_to_us_at_prec": "EXACT",
        "state_verified": event["stage_verified"],
    }
    return without_precision(event_anchor(precise, now))


def window(at, checkpoint):
    found = Scheduler._reaction_window(
        None, {"anchor": {"ts": at, "ts_prec": "EXACT"}, "checkpoint": checkpoint}
    )
    return {"start": iso(found["start"]), "end": iso(found["end"])}


async def values(truth):
    async def nothing(*args, **kwargs):
        return {}

    async def outside(payload):
        return False

    settings = SimpleNamespace(config_version="c", code_version="v")
    scheduler = SimpleNamespace(
        repo=None,
        settings=settings,
        market=SimpleNamespace(snapshot=nothing),
        _yield_to_market_truth=nothing,
        _benchmark_only=outside,
        _reaction_window=lambda payload: Scheduler._reaction_window(None, payload),
    )
    kept = engine.compute_market_truth, engine.with_statements
    engine.compute_market_truth, engine.with_statements = lambda snapshot, config=None: truth, nothing
    try:
        measured = await Scheduler._measure_reaction(
            scheduler,
            {"event_id": "E1", "token_id": "T", "checkpoint": "POST_4H", "anchor": {"type": "T1", "ts": END}},
        )
    finally:
        engine.compute_market_truth, engine.with_statements = kept
    return measured_values(measured)


def measured_values(measured):
    data = without_precision(measured["checkpoint_data"])
    return {key: value for key, value in data.items() if key not in ("window_start", "window_end")}


async def benchmark(record):
    async def fetched(ch, instruments, start, end):
        return SimpleNamespace(**record)

    from tank import clickhouse_market
    from tank.analysis import truth_sql

    kept = clickhouse_market.client, truth_sql.benchmark_reaction
    clickhouse_market.client, truth_sql.benchmark_reaction = lambda repo, table: object(), fetched
    stamp = collection_clock(END)
    try:
        measured = await Scheduler._measure_benchmark(
            SimpleNamespace(repo=None, market=None),
            {"token_id": "bitcoin:BTC"},
            stamp,
            None,
            None,
            stamp,
            stamp,
        )
    finally:
        clickhouse_market.client, truth_sql.benchmark_reaction = kept
    return measured_values(measured)


def truth_document(**changes):
    document = {
        "relative": {"windows": {"EVENT": {"r_raw": 0.031, "r_btc_adj": 0.012, "pctile": 97.5}}},
        "spot": {
            "EVENT": {
                "composite_max": {"cvd": "125.5"},
                "venues": [{"venue": "bybit"}],
                "coverage": {"complete": True, "venues": ["bybit"]},
            }
        },
        "derivatives": {
            "windows": {
                "EVENT": {
                    "synchronized": {
                        "oi_native_chg_pct": 4.5,
                        "oi_native_start": "10",
                        "oi_native_end": "10.45",
                        "venues": ["bybit"],
                        "oi_class": "RISING",
                    },
                    "per_venue": [{"venue": "bybit", "funding_8h_eq": 0.0001}],
                    "liquidations": {"complete_venues_total": {"long": "5", "short": "0"}},
                }
            }
        },
    }
    return {**document, **changes}


def bybit(started):
    end = parse_time(END)
    start = end - timedelta(hours=4)
    seen = dict(observations=1, short_count=1, short_usd=100.0, total_usd=100.0, first_half_count=0)
    snapshot = {
        "_primary": "EVENT",
        "instruments": [{"instrument_id": PERP, "venue": "bybit", "market_type": "PERP_LINEAR"}],
        "funding_sql": evidence(end, [PERP], lengths={"EVENT": 14400}, liquidations={None: {PERP: seen}}),
        "capture_metadata": {
            "collections": {
                "liquidations": {
                    "coverage_start": {PERP: iso(started)},
                    "observed_through": {PERP: iso(end)},
                }
            }
        },
    }
    measured = engine.derivatives_truth(snapshot, start, end)
    return truth_document(derivatives={"windows": {"EVENT": without_precision(measured)}})


def cases():
    times = [None, "2026-12-01T10:00:00Z", "2026-12-24T00:00:00Z", "2027-01-02T00:00:00Z"]
    for event_time in times:
        for public_at in (None, "2026-12-01T09:00:00.250000Z"):
            for verified in (True, False):
                event = {
                    "event_time": event_time,
                    "stage_verified": verified,
                    "public_at": public_at,
                    "known_to_us_at": "2026-12-01T09:05:00Z",
                }
                yield (
                    VECTORS,
                    f"anchor-{event_time}-{public_at}-{verified}",
                    anchor,
                    (event, "2026-12-24T00:00:00Z"),
                )
    for checkpoint in CHECKPOINTS:
        yield VECTORS, f"window-{checkpoint}", window, ("2026-12-01T09:00:30.250000Z", checkpoint)
    end = parse_time(END)
    documents = {
        "complete": truth_document(),
        "empty": {},
        "no-spot": truth_document(
            spot={"EVENT": {"venues": [], "composite_max": None, "reason": "INCOMPLETE"}}
        ),
        "no-anchor": truth_document(relative={"windows": {"EVENT": {"r_raw": None, "reason": "INCOMPLETE"}}}),
        "no-interest": truth_document(derivatives={"windows": {"EVENT": {"synchronized": None}}}),
        "bybit-connected-before": bybit(end - timedelta(hours=4)),
        "bybit-connected-inside": bybit(end - timedelta(minutes=5)),
        "bybit-connected-a-second-late": bybit(end - timedelta(hours=4) + timedelta(seconds=1)),
    }
    for name, document in documents.items():
        yield VECTORS, f"values-{name}", values, (document,)
    fields = dict.fromkeys(field for field in BenchmarkReaction.__dataclass_fields__)
    measured = {
        **fields,
        "venue": "binance:spot:BTCUSDT",
        "price_start": "100",
        "price_start_observed_at": end - timedelta(hours=4),
        "price_end": "101",
        "price_end_observed_at": end,
        "r_raw": 0.01,
    }
    yield VECTORS, "benchmark-measured", benchmark, (measured,)
    yield VECTORS, "benchmark-without-start", benchmark, ({**measured, "price_start": None, "r_raw": None},)
    yield VECTORS, "benchmark-without-venue", benchmark, (fields,)
