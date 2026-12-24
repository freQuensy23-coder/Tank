from datetime import UTC, datetime, timedelta

from tank.util import iso

END = datetime(2026, 12, 20, 12, 0, tzinfo=UTC)
START = END - timedelta(hours=4)
HOUR = timedelta(hours=1)
KINDS = (
    "EXCHANGE_INVENTORY",
    "WALLET_FLOWS",
    "UNLOCKS",
    "LENDING",
    "CHAIN_LIQUIDITY",
    "FUNDAMENTALS",
    "UNLOCK",
    "FLOW",
    "INVENTORY",
)
CLASSES = ("UNLOCK_DISTRIBUTION", "TREASURY_INTERNAL", "MM_INVENTORY", "CEX_CUSTODY_MIGRATION", "AMBIGUOUS")
FIGURES = (
    12.5,
    "7.10",
    0,
    None,
    "nan",
    "Infinity",
    "bad",
    True,
    {"value": "3.0"},
    {},
    1e-7,
    1e21,
    " 8 ",
    [1],
)
STAMPS = (1797552000, "1797552000", 1797638400, "2026-12-19T00:00:00Z", True, "never", 1900000000, None)


def some(rng, value, share=0.85):
    return value if rng.random() < share else None


def flow(rng, at):
    row = {
        "ts": some(rng, iso(at - rng.choice([0, 1, 3, 4, 5]) * HOUR), 0.95),
        "qty_native": rng.choice(["1.50", 3, 2.25, None, {"value": "9"}]),
    }
    if rng.random() < 0.8:
        row["classification"] = rng.choice(CLASSES)
    if rng.random() < 0.8:
        row["reaches_exchange"] = rng.choice([True, True, False, None, 1])
    return row


def unlock(rng):
    at = iso(END + rng.choice([-1, 0, 24, 336, 337]) * HOUR)
    row = {rng.choice(["date", "ts"]): some(rng, at, 0.95), "amount": "100.5"}
    if rng.random() < 0.5:
        row |= {"pct_circulating": 1.25, "recipient_class": "TEAM", "transferable": True}
    return row


def protocol(rng):
    metric = {"source_url": "https://example.com/fees", "available": rng.choice([True, True, None, False])}
    for name in ("total24h", "total30d"):
        if rng.random() < 0.9:
            metric[name] = rng.choice(FIGURES)
    if rng.random() < 0.7:
        metric["totalDataChart"] = [
            rng.choice([[rng.choice(STAMPS), rng.choice(FIGURES)], [1797552000, 5.5], [1], None, 7])
            for _ in range(rng.randrange(5))
        ]
    return {"dailyHoldersRevenue": metric} if rng.random() < 0.95 else {}


def supply_row(rng, kind):
    at = END - rng.choice([-2, 0, 1, 3, 4, 7, 30]) * HOUR
    row = {rng.choice(["kind", "kind", "kind", "type"]): kind, "token_id": "t:T", "ts": iso(at)}
    if rng.random() < 0.7:
        row["ts_prec"] = "COLLECTION_ONLY"
    if rng.random() < 0.85:
        row["available"] = rng.random() < 0.85
    if row.get("available") is False and rng.random() < 0.7:
        row["reason"] = rng.choice(["SOURCE_FAILED", "TOKEN_NOT_CONFIGURED", None])
    if rng.random() < 0.6:
        row["received_ts"] = rng.choice([iso(at), iso(END + HOUR), None, True, "garbage"])
    if kind == "WALLET_FLOWS":
        row["flows"] = [flow(rng, END) for _ in range(rng.randrange(4))]
    elif kind == "UNLOCKS":
        row["unlocks"] = [unlock(rng) for _ in range(rng.randrange(4))]
    elif kind == "UNLOCK":
        row |= {name: value for name, value in unlock(rng).items() if name != "ts"}
    elif kind == "FLOW":
        row |= {"class": rng.choice(CLASSES), "to_exchange": rng.choice([True, False, None])}
    elif kind == "LENDING" and rng.random() < 0.8:
        row["pools"] = [{"pool_id": name, "utilization": 0.5, "apy": 3} for name in ("p1", "p2")]
    elif kind == "FUNDAMENTALS":
        row["protocols"] = {
            name: protocol(rng) for name in rng.sample(["uni", "aave", "Z", "\u00e9"], rng.randrange(4))
        }
        row["identity_evidence"] = {"parent": "x", "ratio": 0.30000000000000004}
    elif kind == "CHAIN_LIQUIDITY" and rng.random() < 0.5:
        row["chain"] = rng.choice(["ethereum", "base"])
    elif "INVENTORY" in kind and rng.random() < 0.5:
        row |= {"coverage_errors": ["timeout"], "unsupported_venues": ["gate"]}
    return row


def inventory(rng, window):
    count = rng.randrange(3)
    change = some(rng, "12.50")
    samples = rng.choice([0, 80, 80])
    return {
        "window": window,
        "current_at": some(rng, iso(END), 0.95),
        "first_at": some(rng, iso(END - rng.choice([3, 7, 60, 60]) * 24 * HOUR), 0.95),
        "observed_balances": some(rng, 4),
        "complete_balances": 3,
        "comparable_balances": count,
        "base": "100",
        "total": "112.50",
        "change": change,
        "pct": change and round(rng.uniform(-0.2, 0.3), 5),
        "samples": samples,
        "normal_low": -0.1 if samples else None,
        "normal_high": 0.1 if samples else None,
        "venues": [some(rng, "binance"), "okx"][:count],
        "chainids": [1, some(rng, 56)][:count],
        "contracts": ["0xabc", None][:count],
        "qty_native": ["10.0", "2E+3"][:count],
        "chg_native": ["-1", "0.000000001"][:count],
        "chg_pct": [some(rng, 0.25), None][:count],
    }


def chains(rng):
    return [
        {
            "chain": name,
            "observed_at": iso(END),
            "reason": rng.choice([None, None, None, "SOURCE_FAILED", "NOT_LISTED"]),
            "supply_usd": some(rng, "123456789.10"),
            "supply_chg_24h": some(rng, "-5"),
            "supply_chg_7d": some(rng, "17.25"),
        }
        for name in rng.sample(["base", "ethereum", "solana"], rng.randrange(4))
    ]


def metadata(rng):
    marks = {
        "okx:spot:T": iso(END - rng.choice([-60, 0, 30, 600]) * timedelta(seconds=1)),
        "bybit:perp:T": None,
    }
    collections = {
        "flow_bars": rng.choice([60, {"cadence_s": 60}, {}]),
        "klines": {
            "cadence_s": rng.choice([60, 60.0, None]),
            "observed_through": rng.choice([marks, iso(END), None]),
        },
        "books": rng.choice([{"cadence_s": 10}, {"cadence_s": {"cadence_s": 20}}, 15.5, {"cadence_s": 0}]),
        "oi": {
            "cadence_s": rng.choice([60, 300]),
            "cadence_s_by_metric": {"bybit.oi": rng.choice([300, 0, None])},
        },
        "funding": rng.choice([{"cadence_s": 300}, {}]),
        "supply": {"by_kind": {"EXCHANGE_INVENTORY": 900, "LENDING": None, "UNLOCKS": {"cadence_s": 86400}}},
        "liquidations": {
            "cadence_s": 30,
            "observed_through": rng.choice([marks | {"bybit:perp:T": iso(END)}, iso(END), {}]),
            "coverage_status_by_instrument": rng.choice([{"bybit:perp:T": "CONNECTED"}, None]),
        },
    }
    found = {"collections": {name: entry for name, entry in collections.items() if rng.random() < 0.8}}
    if rng.random() < 0.8:
        found["tier"] = rng.choice(["HOT", "BASE", "hot", "UNKNOWN"])
    return found


def snapshot(rng, supply):
    venues = rng.sample(["binance", "bybit", "coinbase", "okx"], rng.randrange(1, 5))
    row = {
        "token_id": "t:T",
        "cutoff": iso(END),
        "supply": supply,
        "instruments": [
            {"instrument_id": f"{venue}:{market}:{token}", "token_id": f"{token.lower()}:{token}"}
            | ({"capture_tier": "HOT"} if rng.random() < 0.3 else {})
            for token in ("T", "BTC")
            for venue in venues
            for market in rng.choice([("spot", "perp"), ("spot",)])
        ],
        "semantics": [
            {
                "metric_family": "oi",
                "metric_key": "bybit.oi",
                "source_interval_s": 300,
                "publish_lag_s": rng.choice([None, 45.5]),
            }
            | {"timestamp_semantics": rng.choice(["BUCKET_END", "BUCKET_START"])},
            {
                "metric_family": "oi",
                "metric_key": "binance.oi",
                "instrument_id": "binance:perp:T",
                "cadence_s": 45,
            },
            {
                "metric_family": "oi",
                "metric_key": "okx.oi",
                "instrument_id": "okx:perp:T",
                "source_interval_s": 60.5,
            },
        ],
    }
    if rng.random() < 0.8:
        row["capture_metadata"] = metadata(rng)
    if rng.random() < 0.3:
        row["capture_tier"] = rng.choice(["HOT", "UNKNOWN", "BASE"])
    return row


def supply_inputs(rng):
    for index in range(350):
        kinds = [rng.choice(KINDS) for _ in range(rng.randrange(12))]
        rows = [supply_row(rng, kind) for kind in kinds]
        evidence = {
            "inventory": [inventory(rng, name) for name in ("W1H", "W4H") if rng.random() < 0.9],
            "pools": [{"pool_id": name, "chg_24h": some(rng, 0.125)} for name in ("p1", "p3")],
            "chains": chains(rng),
        }
        config = rng.choice([{}, {"history_min_days": 3}])
        args = (config, snapshot(rng, rows), evidence, "W4H", iso(START), iso(END))
        yield "supply_truth", f"supply-{index}", args


def health(rng, series, instrument, key="", kind=""):
    last = END - rng.choice([0, 5, 20, 60, 120, 300, 645, 700, 4000]) * timedelta(seconds=1)
    size = rng.choice([None, 300]) if series == "oi" else None
    return {
        "series": series,
        "instrument_id": instrument,
        "metric_key": key,
        "kind": kind,
        "rows": 3,
        "last_at": some(rng, iso(last), 0.95),
        "last_exact": size is not None or rng.random() < 0.6,
        "last_ts_bucket_s": size,
        "last_interval_h": some(rng, rng.choice([1.0, 8.0, 0.0])) if series == "funding" else None,
        "valid_at": some(
            rng, iso(last + timedelta(seconds=60 if series in ("klines", "flow_bars") else 0)), 0.9
        ),
        "usd_volume": some(rng, round(rng.uniform(0, 1e6), 2)) if series == "klines" else None,
    }


def series_rows(rng, instruments):
    rows = []
    for item in instruments:
        name, venue = item["instrument_id"], item["instrument_id"].split(":")[0]
        for series in ("flow_bars", "klines", "books", "tickers", "liquidations"):
            if rng.random() < 0.85:
                rows.append(health(rng, series, name))
        if ":perp:" in name:
            rows.append(health(rng, "oi", name, venue + ".oi"))
            for kind in ("SETTLED", "CURRENT_ESTIMATE"):
                if rng.random() < 0.85:
                    rows.append(health(rng, "funding", name, venue + ".funding", kind))
    rng.shuffle(rows)
    return {"health": rows}


def freshness_inputs(rng):
    for index in range(150):
        supply = [supply_row(rng, rng.choice(KINDS)) for _ in range(rng.randrange(5))]
        given = snapshot(rng, supply)
        series = series_rows(rng, given["instruments"])
        yield "available_field_freshness", f"freshness-{index}", (given, series, iso(END))
        venues = sorted({item["instrument_id"].split(":")[0] for item in given["instruments"]})
        count = rng.randrange(len(venues) + 1)
        spot = {
            "venues": venues[:count],
            "coverage": {"exact_majority": rng.choice([True, True, False, None]), "n_complete": count},
        }
        synchronized = some(rng, {"venues": venues[:2], "classification_ready": rng.random() < 0.7})
        config = rng.choice([{}, {"min_spot_venues": 1}])
        yield (
            "data_confidence",
            f"confidence-{index}",
            (config, given, series, spot, synchronized, iso(END)),
        )
        for collection in ("oi", "funding", "supply", "books", "klines", "tickers", "liquidations", "other"):
            row = {
                "instrument_id": rng.choice(["binance:perp:T", "okx:perp:T"]),
                "metric_key": rng.choice(["binance.oi", "bybit.oi", None]),
                "kind": rng.choice([*KINDS, None]) if collection == "supply" else None,
            }
            yield "capture_cadence", f"cadence-{index}-{collection}", (given, collection, row)
