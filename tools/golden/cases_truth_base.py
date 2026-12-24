import dataclasses
import json
import os
import random
import subprocess
import sys
import tempfile
from datetime import UTC, datetime, timedelta
from decimal import Decimal
from pathlib import Path

from truth_base_rows import new_records, new_rows, packed

from tank.analysis import truth, truth_sql
from tank.util import iso

MODEL = "internal/truth/model/testdata/golden/model.jsonl.gz"
STATEMENTS = "internal/truth/statements/testdata/golden/{}.jsonl.gz"
ROOT = Path(__file__).resolve().parents[2]
UNRECORDED = "tests/test_truth_oi_sql.py::test_retained_f11_binance_and_bybit_endpoints_make_the_composite"
END = datetime(2026, 12, 20, 12, 0, tzinfo=UTC)
SECOND = timedelta(seconds=1)


def under(config, function, *args):
    token = truth._PARAMETERS.set(config)
    try:
        return function(*args)
    finally:
        truth._PARAMETERS.reset(token)


def column(value):
    return int(value) if isinstance(value, float) and value.is_integer() else value


def flow_record(row):
    return truth_sql.FlowWindow(
        **{
            key: tuple(value) if key in ("reasons", "left_pieces", "right_pieces") else value
            for key, value in row.items()
        }
    )


def composed_flow(config, rows, start, end):
    venues, excluded = under(config, truth.flow_venues, [flow_record(row) for row in rows], start, end)
    return {"venues": venues, "excluded": excluded, "composite": under(config, truth._composite, venues)}


def partial_minutes(start, end):
    return [list(part) for part in truth.partial_minutes(start, end)]


def numbers(part, total, value, low, high):
    return {
        "ratio": truth.ratio(part, total),
        "majority": truth.strict_majority(part, total),
        "beyond": truth.beyond(value, None if low is None else [low, high]),
        "within": truth.within(value, None if low is None else [low, high]),
        "range": truth.float_range(low, high),
    }


def normal_range(config, values):
    return under(config, truth.normal, values)


def decimal_percentile(values, p):
    return truth.percentile(values, p)


def decomposition(n0, n1, p0, p1):
    return truth.decomposition(n0, n1, p0, p1)


def relative_registry(snapshot):
    registry = truth.relative_registry(snapshot)
    peers = {identity: registry.peers[identity] for identity in registry.sector_peers}
    chosen = {instrument for instrument in peers.values() if instrument}
    if len(chosen) < 2:
        chosen |= {registry.peers[i] for i in registry.defi_peers if registry.peers[i]}
    return {
        "symbol": registry.token_symbols[registry.token_id],
        "sector": registry.sector or "",
        "candidates": registry.candidates,
        "btc": registry.btc or "",
        "eth": registry.eth or "",
        "sector_peers": [[i, registry.peers[i] or ""] for i in registry.sector_peers],
        "defi_peers": [[i, registry.peers[i] or ""] for i in registry.defi_peers],
        "benchmark": registry.benchmark,
        "chosen": sorted(chosen),
    }


def oi_candidates(instruments, semantics):
    return [bool(flag) for flag in truth.oi_candidates(instruments, semantics)]


def reference_record(row):
    return truth_sql.ReferencePrice(
        last_close_prec=None,
        last_close_prec_reason=None,
        hourly_close_prec=None,
        hourly_close_prec_reason=None,
        **row,
    )


def reference_choice(rows, candidates):
    records = [reference_record(row) for row in rows]
    chosen = truth.reference_choice(records, candidates)
    by_instrument = {record.instrument_id: record for record in records}
    return {"chosen": chosen or "", "event_raw": truth.event_raw_return(by_instrument.get(chosen))}


def large_buckets(config):
    return truth.large_buckets(lambda name, default: truth._knob(config, name, default))


def recent_history_start(end, anchor, config):
    return truth.recent_history_start(end, anchor, config)


def tier_notionals(config, rows, buckets, windows, end):
    snapshot = {
        "flow_sql": truth_sql.FlowEvidence(spot=tuple(flow_record(row) for row in rows)),
        "volume_sql": truth_sql.VolumeEvidence(
            buckets=tuple(truth_sql.VolumeBucket(**row) for row in buckets)
        ),
    }

    def tiers():
        return truth.tier_notionals(
            snapshot, dict(windows), end, lambda name, default: truth._knob(config, name, default)
        )

    return [[name, values] for name, values in under(config, tiers)]


def horizon_range(config, horizons, name):
    empty = {field.name: None for field in dataclasses.fields(truth_sql.RelativeHorizon)}
    evidence = truth_sql.RelativeEvidence(
        horizons=tuple(truth_sql.RelativeHorizon(**{**empty, **row}) for row in horizons)
    )
    return truth.horizon_range(evidence, name, float(truth._knob(config, "history_min_days", 7)))


def fingerprint(value):
    return truth.fingerprint(value)


def quantity(rng, digits=4):
    return round(rng.choice([0, rng.random(), rng.random() * 1000, rng.random() * 1e6]), digits)


def piece(rng):
    return json.dumps(
        {
            "start": iso(END),
            "n_buy": rng.randrange(5),
            "n_sell": rng.randrange(5),
            "buy_qty": str(quantity(rng)),
        }
    )


def flow_rows(rng, window="W1H", previous=0):
    rows = []
    for venue in rng.sample(["binance", "okx", "bybit", "coinbase", "kraken"], rng.randrange(0, 6)):
        expected = rng.choice([15, 60])
        buy, sell = quantity(rng), quantity(rng)
        rows.append(
            {
                "window": window,
                "previous": previous,
                "venue": venue,
                "expected": expected,
                "minutes": expected - (rng.random() < 0.15),
                "incomplete": int(rng.random() < 0.1),
                "boundary_ok": int(rng.random() > 0.1),
                "buy": buy,
                "sell": sell,
                "sum_sq": column(rng.choice([quantity(rng), (buy - sell) ** 2 / 4, abs(buy - sell)])),
                "buy_usd": buy * 100,
                "sell_usd": sell * 100,
                "large_buy": 0.0,
                "large_sell": 0.0,
                "missing": rng.choice([0, 0, 0, 0, 1, 2, 4, 7, 8, 32]),
                "reasons": sorted(rng.sample(["WEBSOCKET_GAP", "RESTART", "SEQUENCE_GAP"], rng.randrange(3))),
                "left_pieces": [piece(rng) for _ in range(rng.randrange(3))],
                "right_pieces": [piece(rng) for _ in range(rng.randrange(3))],
            }
        )
    return rows


def configs(rng):
    return rng.choice(
        [
            {},
            {"significant_flow_sigma": 3},
            {"significant_flow_sigma": 1.5, "normal_range_quantiles": [0.1, 0.9]},
            {"history_min_days": 3, "historical_lookback_days": 5},
            {"base_retention_days": 30, "large_ticket_usd": 50000},
            {"size_buckets_usd": [5000, 50000, 500000], "large_ticket_usd": 50000},
            {"impact_tiers_usd": [50000, 100000, 250000]},
        ]
    )


def registry_snapshot(rng):
    sectors = ["DEX_EXECUTION", "LENDING_CREDIT", "RWA", "IDENTITY_PAYMENTS", "BENCHMARK", None]
    names = ["BTC", "ETH", "AAVE", "UNI", "CRV", "ONDO", "WLD"]
    tokens = [
        {
            "token_id": f"{name.lower()}:{name}",
            "symbol": rng.choice([name, name.lower(), None]),
            "sector": rng.choice(sectors),
        }
        for name in rng.sample(names, rng.randrange(2, 8))
    ]
    instruments = []
    for name in names:
        for venue in rng.sample(["binance", "okx", "coinbase"], rng.randrange(0, 4)):
            for market in ("spot", "perp_linear"):
                row = {"instrument_id": f"{venue}:{market}:{name}", "token_id": f"{name.lower()}:{name}"}
                if rng.random() < 0.5:
                    row["market_type"] = "SPOT" if market == "spot" else "PERP_LINEAR"
                if rng.random() < 0.3:
                    row["base_asset"] = name.lower()
                elif rng.random() < 0.3:
                    row["base_symbol"] = name
                instruments.append(row)
    rng.shuffle(instruments)
    snapshot = {
        "token_id": rng.choice(["aave:AAVE", "btc:BTC", "wld:WLD", "unknown"]),
        "tokens": tokens,
        "instruments": instruments,
    }
    if rng.random() < 0.7:
        snapshot["sector_baskets"] = [
            {
                "sector": rng.choice(["DEX_EXECUTION", "RWA"]),
                "weighting": rng.choice(["EQUAL", "CAP"]),
                "constituents": rng.sample(["uni:UNI", "crv:CRV", "aave:AAVE", "ondo:ONDO"], 3),
            }
        ]
    if rng.random() < 0.7:
        snapshot["series_coverage_counts"] = {
            row["instrument_id"]: rng.choice([0, 10, 10, 129600]) for row in instruments if rng.random() < 0.8
        }
    return snapshot


def references(rng):
    rows = []
    for venue in ("binance", "coinbase", "okx", "kraken"):
        trade = {"trade_id": "7", "ts": iso(END), "price": str(round(rng.uniform(90, 110), 3))}
        rows.append(
            {
                "instrument_id": f"{venue}:spot:T",
                "last_close": rng.choice([None, Decimal("100.5"), Decimal("99")]),
                "last_close_time": END,
                "hourly_close": None,
                "hourly_close_time": None,
                "flow_volume_native": rng.choice([None, 100.0, 100.0, quantity(rng)]),
                "flow_detail": None,
                "anchor_trade": rng.choice([None, "", json.dumps(trade), json.dumps(trade)]),
                "entry_trade": rng.choice([None, json.dumps(dict(trade, price="101.25"))]),
            }
        )
    return rows


def semantics(rng):
    rows = []
    for venue in ("binance", "okx", "bybit", "hyperliquid"):
        for _ in range(rng.randrange(3)):
            row = {
                "metric_family": rng.choice(["oi", "oi", "oi", "funding"]),
                "venue": venue,
                "sidedness": rng.choice(["SINGLE_SIDED"] * 5 + ["DOUBLE_SIDED"]),
                "aggregation_class": rng.choice(["A", "A", "A", "A", "B", None]),
            }
            if rng.random() < 0.3:
                row["instrument_id"] = f"{venue}:perp:T"
            rows.append(row)
    return rows


def buckets(rng):
    rows = []
    for k in range(rng.randrange(6)):
        for venue in ("binance", "okx", "bybit", "coinbase", "kraken"):
            if rng.random() < 0.95:
                rows.append(
                    {
                        "bucket_start": END - timedelta(minutes=15 * (k + 1)),
                        "venue": venue,
                        "minutes": 15 if rng.random() < 0.95 else 14,
                        "incomplete": int(rng.random() < 0.03),
                        "missing": int(rng.random() < 0.03),
                        "notional": quantity(rng, 6),
                    }
                )
    return rows


def pure_cases():
    rng = random.Random(20261224)
    offsets = [0, 0, 7.25, 23.456, 59.999999]
    for index in range(150):
        end = END + rng.choice(offsets) * SECOND
        start = end - rng.choice([3600, 900, 30, 5400.5]) * SECOND
        yield MODEL, f"flow-{index}", composed_flow, (configs(rng), flow_rows(rng), start, end)
        yield MODEL, f"partial-{index}", partial_minutes, (start, end)
        low, high = sorted((round(rng.uniform(-1, 1), 3), round(rng.uniform(-1, 1), 3)))
        yield (
            MODEL,
            f"numbers-{index}",
            numbers,
            (
                rng.choice([None, Decimal(str(quantity(rng))), Decimal("5")]),
                rng.choice([None, Decimal(0), Decimal(str(quantity(rng))), Decimal("10"), Decimal("-3")]),
                rng.choice([None, low, high, round(rng.uniform(-1, 1), 3)]),
                rng.choice([None, low]),
                rng.choice([high, high, high]),
            ),
        )
        values = [round(rng.gauss(0, 3), rng.choice([1, 9])) for _ in range(rng.randrange(12))]
        yield MODEL, f"normal-{index}", normal_range, (configs(rng), values)
        yield (
            MODEL,
            f"percentile-{index}",
            decimal_percentile,
            (
                [Decimal(str(value)) for value in values],
                rng.choice([0.0, 0.025, 0.5, 0.975, 1.0]),
            ),
        )
        yield (
            MODEL,
            f"decomposition-{index}",
            decomposition,
            tuple(Decimal(str(rng.choice([1, 100, round(rng.uniform(0, 1e6), 5)]))) for _ in range(4)),
        )
        yield MODEL, f"registry-{index}", relative_registry, (registry_snapshot(rng),)
        yield (
            MODEL,
            f"reference-{index}",
            reference_choice,
            (
                references(rng),
                rng.sample(["binance:spot:T", "coinbase:spot:T", "okx:spot:T", "kraken:spot:T"], 3),
            ),
        )
        perps = [
            {"instrument_id": f"{venue}:perp:T", "venue": venue}
            for venue in rng.sample(["binance", "bybit", "hyperliquid", "okx"], rng.randrange(5))
        ]
        yield MODEL, f"candidates-{index}", oi_candidates, (perps, semantics(rng))
        windows = [["W15M", 900], ["W1H", 3600]]
        rows = flow_rows(rng, "W15M") + flow_rows(rng, "W1H") + flow_rows(rng, "W1H", 1)
        yield MODEL, f"tiers-{index}", tier_notionals, (configs(rng), rows, buckets(rng), windows, end)
        yield (
            MODEL,
            f"recent-{index}",
            recent_history_start,
            (
                end,
                rng.choice([None, end - rng.choice([3600, 200000.5, 4000000]) * SECOND]),
                configs(rng),
            ),
        )
        first = END - rng.choice([2, 7, 90]) * timedelta(days=1)
        horizons = [
            {
                "name": name,
                "sample_count": rng.choice([0, 5, 5]),
                "price_first_close": first,
                "price_last_close": END,
                "history_q025": rng.choice([None, -0.5, 0.1]),
                "history_q975": rng.choice([0.1, 0.5, 0.5]),
            }
            for name in rng.sample(["W15M", "W1H", "EVENT"], rng.randrange(4))
        ]
        yield MODEL, f"horizon-{index}", horizon_range, (configs(rng), horizons, "W15M")
    for index, config in enumerate(
        ({}, {"large_ticket_usd": 50000}, {"large_ticket_usd": 1000}, {"size_buckets_usd": [100, 100000.0]})
    ):
        yield MODEL, f"large-{index}", large_buckets, (config,)
    for index, value in enumerate(
        (
            None,
            {"b": 1.0, "a": [Decimal("1.50"), "\u20ac\U0001f600"]},
            [1e-7, 1e22, True],
            END,
            {"\uffff": 0, "\U00010000": 1},
        )
    ):
        yield MODEL, f"fingerprint-{index}", fingerprint, (value,)


def revived(value):
    if isinstance(value, list):
        return [revived(item) for item in value]
    if not isinstance(value, dict):
        return value
    if value.keys() == {"$dec"}:
        return Decimal(value["$dec"])
    if value.keys() == {"$time"}:
        return datetime.fromisoformat(value["$time"])
    if value.keys() == {"$float"}:
        return float(value["$float"])
    return {key: revived(item) for key, item in value.items()}


def captured():
    with tempfile.TemporaryDirectory() as directory:
        target = Path(directory) / "capture.jsonl"
        tests = sorted(str(path) for path in (ROOT / "tests").glob("test_truth*_sql.py"))
        environment = os.environ | {
            "TRUTH_BASE_CAPTURE": str(target),
            "PYTHONPATH": os.pathsep.join((str(ROOT / "src"), str(Path(__file__).resolve().parent))),
            "PYTHONDONTWRITEBYTECODE": "1",
        }
        options = (
            "-p",
            "truth_base_capture",
            "-p",
            "no:cacheprovider",
            "-q",
            "-m",
            "integration",
            "--timeout=300",
        )
        found = subprocess.run(
            (sys.executable, "-m", "pytest", *options, "--deselect", UNRECORDED, *tests),
            cwd=ROOT,
            env=environment,
            capture_output=True,
            text=True,
        )
        if found.returncode:
            raise RuntimeError(found.stdout[-2000:] + found.stderr[-2000:])
        with target.open() as lines:
            return [json.loads(line) for line in lines]


def evidence_of(snapshot):
    kept = {name: value for name, value in snapshot.items() if not name.endswith("_sql")}
    for name, rows in (("volume_sql", "buckets"), ("flow_sql", "spot"), ("relative_sql", "horizons")):
        if name in snapshot:
            kept[rows] = snapshot[name][rows]
    return kept


def ordered(log):
    log = list(log)
    for position, entry in enumerate(log):
        if entry["kind"] == "evidence":
            inner = log[entry["first"] : position]
            log[entry["first"] : position] = sorted(
                inner, key=lambda call: json.dumps([call["statement"], call["values"]], sort_keys=True)
            )
    return log


def statement_steps(log):
    steps, results, calls, quotes = [], [], {}, {}
    for position, entry in enumerate(ordered(log)):
        entry = revived(entry)
        if entry["kind"] == "insert":
            for row in entry["rows"]:
                if "quote_asset" in row:
                    quotes[row["instrument_id"]] = row["quote_asset"]
            table, rows = new_rows(entry["table"], entry["rows"])
            if rows:
                steps.append({"insert": table, **packed(rows)})
        elif entry["kind"] == "call":
            statement, values = entry["statement"], entry["values"]
            calls[position] = len(results)
            steps.append({"call": statement, "values": new_values(statement, values, quotes)})
            results.append(new_records(statement, entry["rows"]))
        else:
            inner = [calls[i] for i in range(entry["first"], position) if i in calls]
            given = entry["given"]
            for name in ("windows", "flips"):
                if name in given:
                    given[name] = [[window, seconds] for window, seconds in (given[name] or {}).items()]
            snapshot = evidence_of(entry["snapshot"])
            steps.append({"evidence": entry["name"], "snapshot": snapshot, "given": given, "calls": inner})
    return steps, results


def new_values(statement, values, quotes):
    if statement == "benchmark_reaction":
        return values | {"assembled": truth.AS_OF_ALL}
    if statement == "book_fragmentation":
        return values | {"quotes": [quotes.get(i) or "" for i in values["instrument_ids"]]}
    if statement.startswith("supply_"):
        return {name: value for name, value in values.items() if name != "assembled"}
    return values


def recorded(results):
    def statements(steps):
        return results

    return statements


def statement_cases():
    for entry in captured():
        file, _, name = entry["test"].partition("::")
        steps, results = statement_steps(entry["log"])
        path = STATEMENTS.format(file.removeprefix("test_truth_").removesuffix("_sql.py").removesuffix(".py"))
        yield path, name, recorded(results), [steps]


def cases():
    yield from pure_cases()
    yield from statement_cases()
