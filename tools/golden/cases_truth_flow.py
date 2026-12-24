import json
import os
import random
import subprocess
import sys
import tempfile
from collections import defaultdict
from datetime import UTC, datetime, timedelta
from decimal import Decimal
from pathlib import Path

from truth_flow_rows import old_endpoint, old_flow, old_snapshot

from tank.analysis import truth, truth_sql
from tank.util import iso

ROOT = Path(__file__).resolve().parents[2]
RECORDED = "internal/truth/flow/testdata/golden/recorded.jsonl.gz"
SEEDED = "internal/truth/flow/testdata/golden/seeded.jsonl.gz"
EDGES = "internal/truth/flow/testdata/golden/edges.jsonl.gz"
END = datetime(2026, 12, 20, 12, 0, tzinfo=UTC)
SECOND = timedelta(seconds=1)
DAY = timedelta(days=1)
UNIT_FILES = (
    "test_agents.py",
    "test_card_template.py",
    "test_fixture_reference.py",
    "test_formula_vectors.py",
    "test_holders_revenue.py",
    "test_market_audit_paths.py",
    "test_market_service.py",
    "test_truth.py",
    "test_truth_bar_segments.py",
    "test_truth_condition_values.py",
    "test_truth_liquidation_missing_usd.py",
    "test_truth_oi_sql.py",
    "test_truth_reference_precision.py",
    "test_truth_start_fixture.py",
    "test_truth_time_precision.py",
    "test_truth_volume_sql.py",
)
SERVER_FILES = ("test_truth_funding_sql.py", "test_truth_oi_sql.py")
REAL_CLOCK = (
    "test_market_service.py::test_actual_producer_tier_metadata_controls_90second_oi_and_funding_freshness",
    "test_truth.py::test_assessment_cpu_runs_off_event_loop_and_default_cutoff_is_closed_minute",
)
MISSING_FILE = ("test_truth_oi_sql.py::test_retained_f11_binance_and_bybit_endpoints_make_the_composite",)
SPOT = ("binance", "bybit", "coinbase", "kraken", "okx")
PERPS = ("binance", "bybit", "hyperliquid", "okx")


def under(config, function, *args):
    token = truth._PARAMETERS.set(config)
    try:
        return truth.precise(function)(*args)
    finally:
        truth._PARAMETERS.reset(token)


def spot_truth(config, rows, volumes, start, end):
    return under(config, truth.spot_truth, [old_flow(row) for row in rows], volumes, start, end)


def oi_stats(config, endpoint, history, seconds):
    history = None if history is None else truth_sql.OiHistory(**history)
    return under(config, truth.oi_stats, old_endpoint(endpoint), history, timedelta(seconds=float(seconds)))


def derivatives_truth(config, snapshot, window, start, end):
    return under(config, truth.derivatives_truth, dict(old_snapshot(snapshot), _primary=window), start, end)


def window_graph(config, snapshot, start, end, anchored):
    def calculated():
        given = old_snapshot(snapshot)
        spots, windows, primary, _ = truth.spot_window_graph(given, start, end, anchored)
        relative = {
            "windows": defaultdict(lambda: {"r_raw": None}),
            "context_inputs": {"rv24": None, "rv_normal_range": None},
        }
        evidence = {}
        for name, seconds in windows.items():
            scoped = dict(given, token_id=given["token_id"] or "", _primary=name)
            wstart = end - timedelta(seconds=seconds)
            derivatives = truth.derivatives_truth(dict(scoped, token_id=given["token_id"]), wstart, end)
            liquidity = {"per_venue": []}
            truth.enrich_evidence(scoped, wstart, end, spots, name, derivatives, relative, liquidity)
            fragmentation = liquidity["fragmentation"]
            evidence[name] = {
                "top_sign_flips": fragmentation["top_sign_flips"],
                "funding_path_validated": fragmentation["funding_path_validated"],
                "range": derivatives["funding_dispersion_normal_range_8h"],
                "beyond": derivatives["funding_dispersion_beyond_normal"],
            }
        return {"primary": primary, "spots": spots, "evidence": evidence}

    return under(config, calculated)


FUNCTIONS = {
    function.__name__: function for function in (spot_truth, oi_stats, derivatives_truth, window_graph)
}


def revived(value):
    if isinstance(value, list):
        return [revived(item) for item in value]
    if not isinstance(value, dict):
        return value
    if value.keys() == {"$dec"}:
        return Decimal(value["$dec"])
    if value.keys() == {"$time"}:
        return datetime.fromisoformat(value["$time"])
    return {key: revived(item) for key, item in value.items()}


def captured(directory, name, files, *options):
    target = Path(directory) / name
    environment = os.environ | {
        "TRUTH_FLOW_CAPTURE": str(target),
        "PYTHONPATH": os.pathsep.join((str(ROOT / "src"), str(Path(__file__).resolve().parent))),
        "PYTHONDONTWRITEBYTECODE": "1",
    }
    plugins = ("-p", "truth_flow_capture", "-p", "no:cacheprovider", "-q", "--timeout=300")
    left_out = [option for test in (*REAL_CLOCK, *MISSING_FILE) for option in ("--deselect", f"tests/{test}")]
    tests = [f"tests/{file}" for file in files]
    found = subprocess.run(
        (sys.executable, "-m", "pytest", *plugins, *options, *left_out, *tests),
        cwd=ROOT,
        env=environment,
        capture_output=True,
        text=True,
    )
    if found.returncode:
        raise RuntimeError(found.stdout[-2000:] + found.stderr[-2000:])
    with target.open() as lines:
        return [json.loads(line) for line in lines]


def recorded_cases():
    counts, seen = defaultdict(int), set()
    with tempfile.TemporaryDirectory() as directory:
        calls = captured(directory, "unit.jsonl", UNIT_FILES)
        calls += captured(directory, "server.jsonl", SERVER_FILES, "-m", "integration")
    for call in calls:
        text = json.dumps([call["fn"], call["args"]], sort_keys=True)
        if text in seen:
            continue
        seen.add(text)
        label = f"{call['test']}#{call['fn']}"
        counts[label] += 1
        yield RECORDED, f"{label}-{counts[label]}", FUNCTIONS[call["fn"]], revived(call["args"])


def quantity(rng):
    return rng.choice([0.0, 100.0, 250.0, round(rng.random() * 1000, 4), round(rng.random() * 1e6, 2)])


def piece(rng):
    return json.dumps({"start": iso(END), "n_buy": rng.randrange(5), "n_sell": rng.randrange(5)})


def coverage(rng, expected, clean):
    return {
        "expected": expected,
        "minutes": expected - (rng.random() > clean),
        "incomplete": int(rng.random() > clean),
        "boundary_ok": int(rng.random() < clean),
    }


def flow_row(rng, window, previous, venue, tilt, clean):
    size = rng.choice([100.0, 100.0, 400.0, round(rng.uniform(1, 1e5), 3)])
    tilt = tilt if rng.random() < 0.7 else -tilt
    buy, sell = rng.choice([(size, 0.0), (size, size), (size * 0.75, size * 0.25), (0.0, 0.0)])
    if tilt < 0:
        buy, sell = sell, buy
    large = rng.choice([0.0, 100000.0, 250000.0, round(rng.uniform(1e5, 1e6), 2)])
    return (
        {"window": window, "previous": previous, "venue": venue}
        | coverage(rng, 60, clean)
        | {
            "buy": buy,
            "sell": sell,
            "sum_sq": rng.choice([(buy - sell) ** 2 / 4, abs(buy - sell), (buy - sell) ** 2, 0.0]),
            "buy_usd": rng.choice([buy * 100, large * 2]),
            "sell_usd": sell * 100,
            "large_buy": large,
            "large_sell": rng.choice([large, 0.0, 300000.0]),
            "missing": 0 if rng.random() < clean else rng.choice([1, 2, 4, 7, 8, 16, 32]),
            "reasons": rng.sample(["WEBSOCKET_GAP", "RESTART", "SEQUENCE_GAP"], rng.randrange(3)),
            "left_pieces": [piece(rng) for _ in range(rng.randrange(3))],
            "right_pieces": [piece(rng) for _ in range(rng.randrange(3))],
        }
    )


def flow_rows(rng, window, previous, venues, clean):
    tilt = rng.choice([1, -1])
    return [flow_row(rng, window, previous, venue, tilt, clean) for venue in venues]


def flip_rows(rng, window, venues):
    rows = []
    for k in range(rng.choice([0, 2, 3, 6])):
        for venue in venues:
            buy, sell = rng.choice([(100.0, 0.0), (0.0, 100.0), (50.0, 50.0)])
            row = {"window": window, "k": k, "venue": venue} | coverage(rng, 15, 0.995)
            row |= {"buy": buy, "sell": sell, "sum_sq": 100.0, "missing": rng.choice([0] * 60 + [1, 8])}
            rows.append(row)
    rng.shuffle(rows)
    return rows


def configuration(rng):
    return rng.choice(
        [
            {},
            {},
            {},
            {"significant_flow_sigma": 3},
            {"min_spot_venues": 1},
            {"min_spot_venues": 3, "significant_flow_sigma": 1.5},
            {"history_min_days": 3},
            {"size_buckets_usd": [5000, 50000, 500000], "large_ticket_usd": 50000},
            {"large_ticket_usd": 70000},
        ]
    )


def history_row(rng, window, series, instrument, cohort, start):
    first = start - rng.choice([2, 7, 60, 90]) * DAY
    low, high = rng.choice([(-0.05, 0.05), (-0.001, 0.001), (-0.5, 0.5), (None, None)])
    usd = rng.choice([(-0.05, 0.05), (-0.001, 0.001), (None, None)])
    ends = (first + DAY, start)
    return {
        "window": window,
        "series": series,
        "instrument_id": instrument,
        "cohort": cohort,
        "observations": rng.choice([1, 500]),
        "first_observation": rng.choice([first] * 9 + [None]),
        "last_observation": start,
        "native_samples": 100,
        "native_low": low,
        "native_high": high,
        "native_first_end": None if low is None else ends[0],
        "native_last_end": None if low is None else ends[1],
        "usd_samples": 100,
        "usd_low": usd[0],
        "usd_high": usd[1],
        "usd_first_end": None if usd[0] is None else ends[0],
        "usd_last_end": None if usd[0] is None else ends[1],
        "pair_tolerance_s": 60.0,
        "basis_samples": 0,
        "basis_low": None,
        "basis_high": None,
        "basis_first": None,
        "basis_last": None,
    }


def endpoint_row(rng, window, series, instrument, cohort, start, end):
    native = rng.choice([1000.0, round(rng.uniform(1, 1e6), 3), 0.0])
    price = round(rng.uniform(1, 100), 4)
    grown = round(native * rng.choice([1, 1.2, 0.8, 1.0001, 0]), 6)
    later = round(price * rng.choice([1, 1.1, 0.9, 1.3]), 4)
    seen = rng.random() < 0.95
    return {
        "window": window,
        "series": series,
        "instrument_id": instrument,
        "cohort": cohort,
        "start_observed_at": start + rng.choice([0, 1.5, -20]) * SECOND if seen else None,
        "oi_native_start": native if seen else None,
        "oi_usd_start": rng.choice([native * price] * 5 + [None, 0.0]) if seen else None,
        "end_observed_at": end - rng.choice([0, 0.25, 30]) * SECOND,
        "oi_native_end": rng.choice([grown] * 9 + [None]),
        "oi_usd_end": rng.choice([grown * later] * 5 + [None]),
        "end_mark": rng.choice([later, None]),
        "end_exact": rng.choice([True, True, False]),
        "end_ts_bucket_s": rng.choice([None, None, 300]),
        "basis_bps": rng.choice([None, 3.25, -12.0]),
        "basis_start_bps": None,
        "start_exact": rng.choice([True, False]) if seen else None,
        "start_ts_bucket_s": rng.choice([None, 300]) if seen else None,
    }


def funding_row(rng, window, instrument, start, end):
    def rate(at):
        value, hours = rng.choice(["0.0001", "0.00500000", "-0.0002"]), rng.choice(["8", "4", "1", None])
        if rng.random() < 0.2:
            return None, None, None, None, None
        equivalent = None if hours is None else float(value) * 8 / float(hours)
        return Decimal(value), None if hours is None else Decimal(hours), at, equivalent, rng.random() < 0.7

    settled, estimate, before = rate(end - 3600 * SECOND), rate(end - 5 * SECOND), rate(start)
    known = rng.random() < 0.8
    return {
        "window": window,
        "instrument_id": instrument,
        "settled_rate": settled[0],
        "settled_interval_h": settled[1],
        "settled_at": settled[2],
        "settled_eq": settled[3],
        "estimate_rate": estimate[0],
        "estimate_interval_h": estimate[1],
        "estimate_at": estimate[2],
        "estimate_eq": estimate[3],
        "start_rate": before[0],
        "start_interval_h": before[1],
        "start_at": before[2],
        "samples": 50 if known else 0,
        "history_first": start - rng.choice([3, 7, 60]) * DAY if known else None,
        "history_last": start if known else None,
        "normal_low": rng.choice([-0.0001, 0.0001]) if known else None,
        "normal_high": rng.choice([0.0001, 0.0003, 0.02]) if known else None,
        "settled_exact": settled[4],
        "estimate_exact": estimate[4],
        "start_exact": before[4],
    }


def liquidation_row(rng, window, instrument):
    def amounts(side, count):
        row = {f"{side}_count": count}
        for unit in ("usd", "native"):
            lacking = rng.choice([0, 0, 0, 1]) if count else 0
            row[f"{side}_{unit}"] = quantity(rng) if count > lacking else None
            row[f"{side}_{unit}_missing"] = lacking
        return row

    long, short = rng.choice([0, 1, 4]), rng.choice([0, 1, 4])
    return (
        {"window": window, "instrument_id": instrument, "observations": long + short}
        | amounts("long", long)
        | amounts("short", short)
        | dict.fromkeys(("total_usd", "first_half_usd"))
        | dict.fromkeys(("total_usd_missing", "first_half_count", "first_half_usd_missing"), 0)
    )


def watermarks(rng, instruments, start):
    marks = {"coverage_start": {}, "observed_through": {}}
    for row in instruments:
        if rng.random() < 0.8:
            marks["coverage_start"][row["instrument_id"]] = iso(start - rng.choice([0, 90000, -60]) * SECOND)
        if rng.random() < 0.9:
            marks["observed_through"][row["instrument_id"]] = iso(END + rng.choice([0, 1, 60, -1]) * SECOND)
    return {"collections": {"liquidations": marks}}


def derivative_rows(rng, windows, instruments, end):
    perps = distinct(row["instrument_id"] for row in instruments if ":spot:" not in row["instrument_id"])
    cohort = ",".join(rng.sample(perps, min(2, len(perps))))
    rows = defaultdict(list)
    for window, seconds in windows.items():
        start = end - seconds * SECOND
        series = [(n + 1, instrument, instrument) for n, instrument in enumerate(perps)]
        if cohort and rng.random() < 0.8:
            series.append((0, "composite", cohort))
        for number, instrument, members in series:
            if rng.random() < 0.95:
                rows["endpoints"].append(endpoint_row(rng, window, number, instrument, members, start, end))
            if rng.random() < 0.9:
                rows["history"].append(history_row(rng, window, number, instrument, members, start))
        for instrument in perps:
            if rng.random() < 0.95:
                rows["funding"].append(funding_row(rng, window, instrument, start, end))
            if rng.random() < 0.9:
                rows["liquidations"].append(liquidation_row(rng, window, instrument))
        rows["dispersion"].append(
            {
                "window": window,
                "samples": 100,
                "history_first": start - rng.choice([3, 30]) * DAY,
                "history_last": start,
                "normal_low": 0.0,
                "normal_high": rng.choice([0.00005, 0.0001, 0.05]),
            }
        )
    rows["volume_instruments"] = distinct(row["instrument_id"] for row in instruments)
    for window in windows:
        for instrument in rows["volume_instruments"]:
            present = rng.random() < 0.97
            rows["volumes"].append(
                {
                    "window": window,
                    "instrument_id": instrument,
                    "current_usd": quantity(rng) if present else None,
                    "previous_usd": quantity(rng),
                }
            )
    return rows


def distinct(names):
    return list(dict.fromkeys(names))


def instrument_rows(rng):
    rows = []
    for venue in rng.sample(PERPS, rng.choice([0, 1, 2, 3, 4, 4, 4])):
        row = {"instrument_id": f"{venue}:perp:T", "token_id": "t"}
        if rng.random() < 0.5:
            row |= {"venue": venue, "market_type": "PERP_LINEAR"}
        if rng.random() < 0.1:
            row["liq_coverage"] = rng.choice(["COMPLETE", "SAMPLED"])
        if rng.random() < 0.1:
            del row["token_id"]
        rows.append(row)
    rows += [{"instrument_id": f"{venue}:spot:T", "token_id": "t"} for venue in rng.sample(SPOT, 3)]
    rows.append({"instrument_id": "okx:perp:OTHER", "token_id": "other"})
    if rng.random() < 0.2:
        rows.append(dict(rows[0]))
    return rows


def market(rng):
    end = END + rng.choice([0, 0, 0, 7.25, 23.456]) * SECOND
    anchored = rng.random() < 0.75
    length = rng.choice([600, 900, 5400.5, 7200, 86400, 200000]) if anchored else 14400
    windows = dict(truth.WINDOWS, EVENT=length)
    venues = rng.sample(SPOT, rng.choice([0, 1, 2, 3, 4, 5, 5]))
    instruments = instrument_rows(rng)
    clean = rng.choice([1, 0.99, 0.9])
    rows = derivative_rows(rng, windows, [r for r in instruments if r.get("token_id") != "other"], end)
    perps = distinct(row["instrument_id"] for row in instruments if ":perp:T" in row["instrument_id"])
    rows["spot"] = [
        row
        for window in windows
        for previous in (0, 1)
        for row in flow_rows(rng, window, previous, venues, clean)
    ]
    rows["perp"] = flow_rows(rng, "W15M", 0, perps, 0.99)
    rows["flips"] = [row for window in windows for row in flip_rows(rng, window, venues)]
    rows["confirmations"] = [
        {
            "instrument_id": instrument,
            "rate_8h_eq": rng.choice([0.0001, 0.005, 0.04, -0.0004] * 5 + [None]),
            "as_of": end,
            "confirmed": 3,
        }
        for instrument in perps
    ]
    rows["tickers"] = [
        {
            "instrument_id": f"{venue}:spot:T",
            "observed_at": end - rng.randrange(900) * SECOND,
            "volume_native": rng.choice([Decimal("240.50"), Decimal(0), Decimal("1000000"), None]),
        }
        for venue in SPOT * 2
        if rng.random() < 0.85
    ]
    semantics = [
        {
            "venue": venue,
            "trade_aggregation": rng.choice(["TAKER_ORDER", "TAKER_ORDER", "FILL", "N_A", None]),
        }
        for venue in SPOT
    ]
    snapshot = {
        "token_id": "t",
        "instruments": instruments,
        "semantics": semantics,
        "capture_metadata": watermarks(rng, instruments, end - 7200 * SECOND),
    }
    return snapshot | dict(rows), windows, end - length * SECOND, end, anchored


def only(snapshot, window):
    kept = ("token_id", "instruments", "semantics", "capture_metadata", "volume_instruments")
    named = ("endpoints", "history", "funding", "liquidations", "volumes")
    return {name: snapshot[name] for name in kept} | {
        name: [row for row in snapshot.get(name, []) if row["window"] == window] for name in named
    }


def seeded_cases():
    rng = random.Random(20261224)
    for index in range(120):
        config = configuration(rng)
        snapshot, _, start, end, anchored = market(rng)
        for name in ("endpoints", "history", "funding", "liquidations", "volumes"):
            snapshot.setdefault(name, [])
        yield SEEDED, f"windows-{index}", window_graph, (config, snapshot, start, end, anchored)
    for index in range(400):
        config = configuration(rng)
        snapshot, windows, _, end, _ = market(rng)
        window = rng.choice(list(windows))
        start = end - windows[window] * SECOND
        yield (
            SEEDED,
            f"derivatives-{index}",
            derivatives_truth,
            (config, only(snapshot, window), window, start, end),
        )
        tickers = {
            venue: rng.choice([Decimal("2400"), Decimal("9600.0"), Decimal(0), None])
            for venue in SPOT
            if rng.random() < 0.95
        }
        rows = [r for r in snapshot["spot"] if r["window"] == window and not r["previous"]]
        yield SEEDED, f"spot-{index}", spot_truth, (config, rows, tickers, start, end)


def edge_cases():
    instrument = "bybit:perp:T"
    start = END - 14400 * SECOND
    empty = ("endpoints", "history", "funding", "liquidations", "volume_instruments", "volumes")
    marks = {
        "none": None,
        "blank": "",
        "broken": "soon",
        "start": iso(start),
        "after": iso(start + SECOND),
        "end": iso(END),
    }
    for since, first in marks.items():
        for until, last in marks.items():
            found = {"coverage_start": {instrument: first}, "observed_through": {instrument: last}}
            snapshot = {
                "token_id": "t",
                "instruments": [{"instrument_id": instrument, "token_id": "t"}],
                "semantics": [],
                "capture_metadata": {"collections": {"liquidations": found}},
            } | {name: [] for name in empty}
            yield (
                EDGES,
                f"watermarks-{since}-{until}",
                derivatives_truth,
                ({}, snapshot, "W4H", start, END),
            )


def cases():
    yield from recorded_cases()
    yield from seeded_cases()
    yield from edge_cases()
