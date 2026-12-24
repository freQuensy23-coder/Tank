import json
import random
from datetime import UTC, datetime, timedelta

from cases_truth_context_fuzz_supply import freshness_inputs, supply_inputs

from tank.util import iso

END = datetime(2026, 12, 20, 12, 0, tzinfo=UTC)
SECOND = timedelta(seconds=1)
DAY = timedelta(days=1)
WINDOWS = {"W15M": 900, "W1H": 3600, "W4H": 14400, "W24H": 86400}
VENUES = ("binance", "bybit", "coinbase", "kraken", "okx")
TOKENS = {
    "btc:BTC": "BENCHMARK",
    "eth:ETH": "BENCHMARK",
    "aave:AAVE": "LENDING_CREDIT",
    "morpho:MORPHO": "LENDING_CREDIT",
    "uni:UNI": "DEX_EXECUTION",
    "crv:CRV": "DEX_EXECUTION",
    "wld:WLD": "IDENTITY_PAYMENTS",
    "odd:ODD": None,
}


def some(rng, value, share=0.85):
    return value if rng.random() < share else None


def number(rng, low, high, digits=6):
    return round(rng.uniform(low, high), digits)


def configs(rng):
    return rng.choice(
        [
            {},
            {},
            {},
            {"history_min_days": 3, "historical_lookback_days": 12.3456789},
            {"base_retention_days": 30, "min_spot_venues": 3, "depth_band_pct": 0.5},
            {"depth_band_pct": 2, "significant_flow_sigma": 1.5, "quote_conversion_uncertainty_bps": 5},
            {"size_buckets_usd": [5000, 50000, 500000], "large_ticket_usd": 50000},
            {"large_ticket_usd": 25000},
        ]
    )


def quantiles(rng, spread):
    values = sorted(number(rng, -spread, spread) for _ in range(4))
    if rng.random() < 0.05:
        return [values[0]] * 4
    return values


def horizon(rng, name, shared):
    low, lower, upper, high = quantiles(rng, 0.05)
    calm, calmer = quantiles(rng, 0.03)[2:]
    quiet, wild = sorted(abs(value) for value in quantiles(rng, 0.03)[1:3])
    btc = quantiles(rng, 0.05)
    raw, moved = number(rng, -0.06, 0.06), number(rng, -0.06, 0.06)
    samples = rng.choice([0, 1, 90, 90, 90])
    return shared | {
        "name": name,
        "length_s": WINDOWS.get(name, 7200),
        "raw_return": some(rng, rng.choice([raw, 0.0, raw, raw])),
        "btc_return": some(rng, number(rng, -0.06, 0.06)),
        "eth_return": some(rng, number(rng, -0.06, 0.06)),
        "btc_adjusted_return": some(rng, rng.choice([moved, low, high, moved])),
        "eth_adjusted_return": some(rng, moved / 2),
        "measure": some(rng, moved),
        "sample_count": samples,
        "history_q025": low if samples else None,
        "history_q25": lower if samples else None,
        "history_q75": upper if samples else None,
        "history_q975": high if samples else None,
        "percentile": number(rng, 0, 1) if samples else None,
        "history_last_end": iso(END - timedelta(hours=rng.randrange(9))) if samples else None,
        "btc_realized_vol_24h": some(rng, abs(number(rng, 0, 0.04))),
        "btc_return_24h_q025": btc[0],
        "btc_return_24h_q25": btc[1],
        "btc_return_24h_q975": btc[3],
        "btc_realized_vol_24h_q025": abs(calm),
        "btc_realized_vol_24h_q975": abs(calmer),
        "btc_return_24h_samples": rng.choice([0, 90, 90, 90]),
        "btc_realized_vol_24h_samples": rng.choice([0, 90, 90, 90]),
        "ref_realized_vol_24h": some(rng, abs(number(rng, 0, 0.04))),
        "ref_realized_vol_24h_q025": quiet,
        "ref_realized_vol_24h_q975": wild,
        "ref_realized_vol_24h_samples": rng.choice([0, 90, 90, 90]),
    }


def horizons(rng, names):
    def first():
        return some(rng, iso(END - rng.choice([2, 5, 90, 90, 90]) * DAY), 0.95)

    shared = {
        "beta_btc_pairs": rng.choice([0, 71, 72, 168, 2000]),
        "beta_btc_ols": some(rng, number(rng, 0, 2)),
        "beta_btc": number(rng, 0, 2),
        "beta_eth_pairs": rng.choice([0, 167, 168, 2000]),
        "beta_eth_ols": some(rng, number(rng, 0, 2)),
        "beta_eth": number(rng, 0, 2),
        "price_first_close": first(),
        "price_last_close": iso(END),
        "history_resolution_s": some(rng, rng.choice([60.0, 3600.0]), 0.9),
        "btc_first_close": first(),
        "btc_last_close": iso(END),
        "ref_hourly_first": first(),
        "ref_hourly_last": iso(END),
    }
    return [horizon(rng, name, shared) for name in names if rng.random() < 0.93]


def trade(rng, at):
    row = {"trade_id": str(rng.randrange(99)), "ts": iso(at), "price": str(number(rng, 90, 110, 3))}
    if rng.random() < 0.6:
        row["ts_prec"] = rng.choice(["EXACT", "BUCKET(1s)", "COLLECTION_ONLY"])
    return some(rng, json.dumps(row), 0.7)


def reference(rng, instrument, start, end):
    hour = end.replace(minute=0, second=0, microsecond=0)
    close = some(rng, str(number(rng, 90, 110, 4)), 0.9)
    return {
        "instrument_id": instrument,
        "last_close": close,
        "last_close_time": close and iso(end - timedelta(minutes=rng.randrange(3))),
        "hourly_close": some(rng, "100.25"),
        "hourly_close_time": some(rng, iso(hour - timedelta(hours=rng.choice([0, 0, 1])))),
        "flow_volume_native": some(rng, number(rng, 1, 1e6), 0.7),
        "flow_detail": rng.choice(["FULL_MINUTE_COVERAGE_INCOMPLETE", "BOUNDARY_AGGREGATE_UNAVAILABLE"]),
        "anchor_trade": trade(rng, start),
        "entry_trade": trade(rng, end),
    }


def relative_inputs(rng):
    end = END + rng.choice([0, 0, 754.25, 59.999999]) * SECOND
    start = end - rng.choice([900, 5400.5, 7200, 86400, 200000]) * SECOND
    token = rng.choice(list(TOKENS))
    instruments = [
        {"instrument_id": f"{venue}:spot:{name}", "token_id": name, "market_type": "SPOT"}
        for name in TOKENS
        for venue in rng.sample(VENUES, 2)
    ]
    own = [row["instrument_id"] for row in instruments if row["token_id"] == token]
    benchmarks = [r["instrument_id"] for r in instruments if r["token_id"] == "btc:BTC"]
    names = [*WINDOWS, "EVENT", "PRE24H", "W12H", "W3D", "W7D"]
    chosen = some(rng, own[0], 0.93)
    anchor = {"ts": iso(start), "type": rng.choice(["KNOWN_TO_US_AT", "PUBLISHED_AT", "T0"])}
    snapshot = {
        "token_id": token,
        "cutoff": iso(end),
        "anchor": rng.choice([anchor, anchor, iso(start), None]),
        "expected_direction": rng.choice(["BULLISH", "BEARISH", "LOSER", -1, 1, None]),
        "instruments": instruments,
        "tokens": [
            {"token_id": name, "symbol": name.split(":")[1], "sector": sector}
            for name, sector in TOKENS.items()
        ],
    }
    evidence = {
        "ref": chosen,
        "references": [reference(rng, i, start, end) for i in sorted({*own, *benchmarks})],
        "horizons": horizons(rng, names),
        "peers": [
            {
                "instrument_id": row["instrument_id"],
                "name": name,
                "peer_return": some(rng, number(rng, -0.05, 0.05)),
            }
            for row in instruments
            if row["token_id"] != token and rng.random() < 0.8
            for name in (*WINDOWS, "EVENT")
        ],
    }
    return configs(rng), snapshot, evidence, iso(start), iso(end), rng.random() < 0.8


def book(rng, window, venue, start, scale):
    def depth(low=0.2, high=2.0):
        return some(rng, number(rng, low, high, 3) * scale, 0.93)

    bid, ask, bursts = depth(), depth(), rng.choice([0, 0, 1, 3])
    priced = rng.choice([1, 100])
    pre_bid, pre_ask = depth(0.5, 4), depth(0.5, 4)
    return {
        "window": window,
        "venue": venue,
        "books": rng.choice([0, 5, 5, 5, 5, 5, 5]),
        "latest_at": iso(END - rng.randrange(20) * SECOND),
        "latest_spread": some(rng, number(rng, 0.1, 9, 3)),
        "latest_bid": bid,
        "latest_ask": ask,
        "latest_bid_native": some(rng, bid and bid / priced),
        "latest_ask_native": some(rng, ask and ask / priced),
        "latest_covered": rng.choice([None, "1.5", '{"bid": 1.25, "ask": 2}']),
        "pre_books": rng.choice([0, 4, 4, 4]),
        "pre_bid": pre_bid,
        "pre_ask": pre_ask,
        "pre_bid_native": pre_bid and pre_bid / priced,
        "pre_ask_native": pre_ask and pre_ask / priced,
        "pre_native_missing": rng.choice([0, 0, 0, 0, 1, 2, 3]),
        "pre_depth": pre_bid and pre_ask and pre_bid + pre_ask,
        "pre_spread": some(rng, number(rng, 0.1, 9, 3)),
        "window_bid": depth(),
        "window_ask": depth(),
        "bars": rng.choice([0, 15, 15]),
        "bursts": bursts,
        "burst_at": [iso(start + timedelta(minutes=n)) for n in range(bursts)],
        "burst_replenished": [rng.choice([True, True, False, None]) for _ in range(bursts)],
        "burst_recovery_s": [some(rng, number(rng, 1, 60, 3)) for _ in range(bursts)],
        "burst_resilient": [rng.choice([True, False, None]) for _ in range(bursts)],
    }


def tier(rng, window, venue, filled):
    row = {
        "window": window,
        "venue": venue,
        "observed_at": iso(END),
        "ask_p1": some(rng, number(rng, 1e4, 1e6, 2), 0.95),
    }
    for name in ("slippage_t1", "slippage_t2", "slippage_t3", "split_t1", "split_t2", "split_t3"):
        row[name] = some(rng, number(rng, 0.01, 80, 9), 0.92) if filled else None
    return row


def liquidity_evidence(rng, window, start, filled):
    scale = rng.choice([1e4, 1e6])
    venues = rng.sample(VENUES, rng.choice([0, 1, 2, 3, 3, 4]))
    size = rng.choice([1.0, 0.5, 0.123456789])
    tiers = [rng.choice([size * 1e5, 0.0, size * 1e5, size * 1e5]), size * 1e6, size * 5e6]
    pairs = [
        {
            "a_venue": first,
            "b_venue": second,
            "problem": rng.choice([0, 0, 0, 1, 2]),
            "persistent": rng.random() < 0.3,
            "closed": rng.random() < 0.15,
            "confirmed": rng.random() < 0.5,
        }
        for n, first in enumerate(sorted(venues))
        for second in sorted(venues)[n + 1 :]
    ]
    other = rng.choice([name for name in WINDOWS if name != window])
    return {
        "books": [book(rng, name, venue, start, scale) for name in (window, other) for venue in venues],
        "tiers": [
            tier(rng, name, venue, filled)
            for name in (window, other)
            for venue in venues
            if rng.random() < 0.95
        ],
        "pairs": pairs,
        "tier_usd": [[window, some(rng, tiers, 0.9) or [None] * 3]] if rng.random() < 0.95 else [],
    }


def flow(rng, window, venue, scale, previous=False):
    buy, sell = number(rng, 0, 3, 4) * scale, number(rng, 0, 3, 4) * scale
    if rng.random() < 0.05:
        sell = buy
    whole = rng.random() < 0.93
    return {
        "window": window,
        "previous": previous,
        "venue": venue,
        "expected": 15,
        "minutes": 15 if whole else 14,
        "incomplete": int(rng.random() < 0.03),
        "boundary_ok": rng.random() < 0.97,
        "buy": buy / 100,
        "sell": sell / 100,
        "sum_sq": abs(buy - sell),
        "buy_usd": buy,
        "sell_usd": sell,
        "large_buy": buy * rng.choice([0, 0.1, 0.7]),
        "large_sell": sell * rng.choice([0, 0.1, 0.7]),
        "missing": rng.choice([0] * 14 + [1, 2, 4, 8, 32]),
    }


def flips(rng, window):
    count, steady = rng.choice([0, 2, 3, 6]), rng.random() < 0.7
    return [
        {
            "window": window,
            "k": k,
            "venue": venue,
            "expected": 15,
            "minutes": 15,
            "incomplete": 0,
            "boundary_ok": True,
            "buy": rng.choice([10.0, 1.5, 2.0]),
            "sell": rng.choice([10.0, 1.5, 2.0]),
            "sum_sq": rng.choice([1.0, 0.0625, 400.0]),
            "missing": 0 if steady or rng.random() < 0.95 else 4,
        }
        for k in rng.sample(range(count), count)
        for venue in VENUES
        if steady or rng.random() < 0.97
    ]


def movement(rng):
    return {
        "r_raw": some(rng, rng.choice([number(rng, -0.05, 0.05), number(rng, -0.012, 0.012), 0.0]), 0.92),
        "beyond_normal": rng.choice([True, True, True, False, None]),
    }


def liquidity_inputs(rng, filled):
    window = rng.choice([*WINDOWS, "EVENT"])
    start = END - rng.choice([900, 3600, 7200.5]) * SECOND
    evidence = liquidity_evidence(rng, window, start, filled)
    scale = rng.choice([1e4, 1e5, 1e6])
    evidence_flow = {
        "spot": [
            flow(rng, window, venue, scale, previous)
            for previous in (False, True)
            for venue in VENUES
            if rng.random() < 0.9
        ]
    }
    return (
        configs(rng),
        window,
        iso(start),
        iso(END),
        some(rng, iso(start)),
        rng.sample(VENUES, rng.choice([0, 2, 4, 5])),
        movement(rng),
        {"liquidity": evidence, "flow": evidence_flow},
    )


def lead_bars(rng, instruments):
    gapless = rng.random() < 0.8
    return [
        {
            "instrument_id": row["instrument_id"],
            "bars": 15,
            "usable": gapless or rng.random() < 0.6,
            "first_exit_at": some(rng, iso(END - rng.choice([60, 60, 120, 600, 90]) * SECOND), 0.6),
        }
        for row in [*instruments, {"instrument_id": "elsewhere:spot:X"}]
        if rng.random() < 0.8
    ]


def markets(rng):
    return [
        {"instrument_id": f"{venue}:{market}:T", "token_id": "t:T", "venue": venue}
        for market in rng.choice([("spot", "perp"), ("spot", "perp"), ("spot",), ("perp",)])
        for venue in rng.sample(VENUES, rng.randrange(1, 3))
    ]


def spot(rng, scale):
    venues = []
    for venue in sorted(rng.sample(VENUES, rng.choice([0, 2, 3, 4, 5]))):
        volume = number(rng, 1, 9, 5) * scale
        net = number(rng, -1, 1, 5) * volume
        quantities = {"volume_native": volume, "cvd": net, "sum_sq_qty": volume}
        venues.append({"venue": venue} | {name: str(value) for name, value in quantities.items()})
    total = sum(float(row["volume_native"]) for row in venues)
    return {
        "venues": venues,
        "composite_max": {"volume": str(round(total, 6)) if venues else None},
        "composite_cohort": rng.random() < 0.8,
        "topn": {"venues": [row["venue"] for row in venues[:3]]},
        "direction": rng.choice(["BUY", "SELL", "NEUTRAL", None]),
    }


def funding_evidence(rng, window, perps):
    low, high = sorted((number(rng, 0, 0.0002, 9), number(rng, 0.0001, 0.0004, 9)))
    rates = [0.0, number(rng, 0.0003, 0.002, 9), 0.0001, 0.0002]
    rows = [
        {"window": name, "samples": 90, "history_first": iso(END - rng.choice([3, 90, 90]) * DAY)}
        | {"history_last": iso(END), "normal_low": low, "normal_high": high}
        for name in (window, "W3D")
        if rng.random() < 0.95
    ]
    confirmed = [
        {
            "instrument_id": name,
            "rate_8h_eq": some(rng, rates[n % 4], 0.95),
            "as_of": iso(END),
            "confirmed": 1,
        }
        for n, name in enumerate(perps)
        if rng.random() < 0.95
    ]
    return {"dispersion": rows, "confirmations": confirmed}


def enrichment_inputs(rng, filled):
    window = rng.choice([*WINDOWS, "EVENT"])
    start = END - rng.choice([900, 3600, 7200.5]) * SECOND
    instruments = markets(rng)
    perps = [f"{venue}:perp:T" for venue in rng.sample(VENUES, rng.choice([0, 1, 2, 3]))]
    scale = rng.choice([1e5, 1e6])
    names = [*WINDOWS, "EVENT"]
    evidence = {
        "liquidity": liquidity_evidence(rng, window, start, filled),
        "flow": {
            "spot": [
                flow(rng, name, venue, scale, previous)
                for name in sorted({window, "W1H"})
                for previous in (False, True)
                for venue in VENUES
            ],
            "perp": [flow(rng, "W15M", name, scale) for name in perps if rng.random() < 0.97],
            "flips": flips(rng, window),
        },
        "funding": funding_evidence(rng, window, perps),
        "relative": {"horizons": horizons(rng, names)},
        "series": {"lead_lag": lead_bars(rng, instruments)},
    }
    evidence["flow"]["spot"].sort(key=lambda row: (row["window"], row["previous"], row["venue"]))
    classes = ["TRADE", "TRADE", "TAKER_ORDER", "N_A", None]
    snapshot = {
        "token_id": "t:T",
        "cutoff": iso(END),
        "instruments": instruments,
        "semantics": [
            {"venue": venue, "metric_family": "flow", "trade_aggregation": rng.choice(classes)}
            for venue in VENUES
            for _ in range(2)
        ],
    }
    return (
        configs(rng),
        snapshot,
        window,
        iso(start),
        iso(END),
        iso(END - 7200 * SECOND),
        rng.random() < 0.6,
        [[name, spot(rng, scale)] for name in names],
        {name: movement(rng) for name in names},
        {
            "perps": [[name, rng.random() < 0.95] for name in perps],
            "dispersion": some(rng, str(number(rng, 0, 0.0015, 9))) if perps else None,
        },
        evidence,
    )


def fuzzed():
    rng = random.Random(20261224)
    for index in range(240):
        yield "relative_truth", f"relative-{index}", relative_inputs(rng)
        yield "liquidity_truth", f"liquidity-{index}", liquidity_inputs(rng, index % 2 == 0)
        yield "enrich_evidence", f"enrichment-{index}", enrichment_inputs(rng, index % 2 == 0)
        instruments = markets(rng)
        snapshot = {"token_id": "t:T", "cutoff": iso(END), "instruments": instruments}
        bars = {"lead_lag": lead_bars(rng, instruments)}
        yield "lead_lag_sequence", f"lead-{index}", (snapshot, bars)
    yield from supply_inputs(random.Random(4171))
    yield from freshness_inputs(random.Random(4175))
