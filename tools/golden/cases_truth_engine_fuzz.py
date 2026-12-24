import json
import random
from datetime import timedelta
from decimal import Decimal

from cases_truth_context_fuzz import book, horizons, lead_bars, number, reference, some, tier
from cases_truth_context_fuzz_supply import KINDS, chains, inventory, metadata, series_rows, supply_row
from cases_truth_context_rows import plain
from cases_truth_flow import market
from truth_engine_rows import revived, stored

from tank.analysis import truth
from tank.util import iso

DAY = timedelta(days=1)
WORLDS = 2600
KEPT = 12
METRICS = (
    "deriv.funding_vs_normal",
    "deriv.native_oi_chg_pct",
    "deriv.native_oi_vs_normal",
    "deriv.oi_class",
    "liq.depth_p1_vs_pre",
    "liq.spread_ratio",
    "price.close_vs_level",
    "price.repricing_band",
    "price.vs_anchor_pct",
    "spot.classification",
    "spot.cohort.cwb_buy",
    "spot.cohort.cwb_sell",
    "spot.cohort.direction",
    "dc.class",
    "mt.move_class",
    "mt.divergence_state",
    "unknown.metric",
)
CONFIGS = (
    {},
    {},
    {},
    {},
    {"min_spot_venues": 1, "history_min_days": 3},
    {"significant_flow_sigma": 1.5, "depth_band_pct": 2},
    {"size_buckets_usd": [5000, 50000, 500000], "large_ticket_usd": 50000},
    {"absorption_min_bursts": 1, "min_spot_venues": 3},
)


def leaning(rng, rows, share):
    side = rng.choice([1, 1, -1, -1, 0])
    for row in rows:
        if side and rng.random() < share:
            low, high = sorted((row["buy"], row["sell"]))
            row["buy"], row["sell"] = (high, low) if side > 0 else (low, high)
            usd = sorted((row["buy_usd"], row["sell_usd"]))
            row["buy_usd"], row["sell_usd"] = usd[::-1] if side > 0 else usd
    return rows


def volumes(rng, windows, instruments):
    rows = []
    for name in windows:
        for kind in ("SPOT", "PERP"):
            low, high = sorted((number(rng, 1, 500, 3), number(rng, 1, 900, 3)))
            known = rng.random() < 0.9
            rows.append(
                {
                    "market": kind,
                    "window": name,
                    "value": some(rng, number(rng, 1, 1200, 3), 0.95),
                    "previous": some(rng, number(rng, 1, 600, 3), 0.95),
                    "samples": 90 if known else 0,
                    "normal_low": low if known else None,
                    "normal_high": high if known else None,
                }
            )
    return {"normals": rows, "buckets": []}


def basis(rng, rows, start):
    for row in rows["history"]:
        if rng.random() < 0.8:
            low, high = sorted((number(rng, -20, 20, 3), number(rng, -20, 20, 3)))
            row |= {"basis_samples": 90, "basis_low": low, "basis_high": high}
            row |= {"basis_first": start - rng.choice([5, 30, 80]) * DAY, "basis_last": start}
    for row in rows["endpoints"]:
        row["basis_start_bps"] = rng.choice([None, 1.5, 3.25, 8.0])
    for row in rows["liquidations"]:
        count = row["observations"]
        total = float((row["long_usd"] or 0) + (row["short_usd"] or 0))
        row["total_usd"] = total if count else None
        row["total_usd_missing"] = row["long_usd_missing"] + row["short_usd_missing"]
        row["first_half_count"] = count // 2
        row["first_half_usd"] = round(total * rng.choice([0, 0.4, 0.75]), 3) if count else None


def books(rng, windows, venues, start):
    rows, torn = [], rng.random() < 0.3
    for name in windows:
        scale = rng.choice([1e4, 1e6])
        for venue in venues:
            row = book(rng, name, venue, start, scale)
            row["ask_building"] = rng.choice([True, False, None])
            row["ask_testable_bars"] = rng.choice([0, 2])
            row["ask_recovered_bars"] = rng.choice([0, 1, 2])
            if rng.random() < 0.4:
                row["burst_replenished"] = [True] * row["bursts"]
                row["burst_resilient"] = [True] * row["bursts"]
            rows.append(row)
    pairs = [
        {
            "a_venue": first,
            "b_venue": second,
            "problem": rng.choice([0, 0, 0, 1]),
            "persistent": torn and rng.random() < 0.4,
            "closed": rng.random() < 0.2,
            "confirmed": rng.random() < 0.6,
        }
        for index, first in enumerate(venues)
        for second in venues[index + 1 :]
    ]
    return {
        "books": rows,
        "tiers": [tier(rng, name, venue, rng.random() < 0.8) for name in windows for venue in venues],
        "pairs": pairs,
        "tier_usd": [[name, some(rng, [1e5, 1e6, 5e6], 0.9) or [None] * 3] for name in windows],
    }


def prices(rng, start, end, venues):
    names = [f"{venue}:spot:T" for venue in venues]
    benchmarks = ["binance:spot:BTC", "coinbase:spot:BTC"]
    found = horizons(rng, [*truth.WINDOWS, "EVENT", "PRE24H", "W12H", "W3D", "W7D"])
    for row in found:
        if rng.random() < 0.6 and row["raw_return"] is not None:
            row["btc_adjusted_return"] = row["measure"] = row["raw_return"]
        if rng.random() < 0.3:
            row["sample_count"] = 90
            row |= {"history_q025": -0.004, "history_q25": -0.001, "history_q75": 0.001, "history_q975": 0.004}
            row["percentile"] = 0.9
            row["history_last_end"] = iso(end)
    return {
        "ref": names[0] if names else None,
        "btc": benchmarks[0],
        "references": [reference(rng, name, start, end) for name in sorted({*names, *benchmarks})],
        "horizons": found,
        "peers": [],
    }


def supplied(rng):
    row = supply_row(rng, rng.choice(KINDS))
    if row.get("received_ts") in (True, "garbage"):
        del row["received_ts"]
    return row


def captured_supply(rng):
    rows = [supplied(rng) for _ in range(rng.choice([0, 0, 2, 6]))]
    kinds = {row.get("kind", row.get("type")) for row in rows}
    return [row for row in rows if "UNLOCKS" not in kinds or row.get("kind", row.get("type")) != "UNLOCK"]


def captured_series(rng, instruments, end):
    found = series_rows(rng, instruments)
    for row in found["health"]:
        row["last_at"] = row["last_at"] or iso(end - DAY)
    return found


def supplies(rng, windows):
    return {
        "inventory": [inventory(rng, name) for name in windows if rng.random() < 0.9],
        "pools": [{"pool_id": "p1", "chg_24h": some(rng, 0.125)}],
        "chains": chains(rng),
    }


def grown(row, factor):
    row["oi_native_end"] = round(row["oi_native_start"] * factor, 6)
    row["oi_usd_start"], row["oi_usd_end"] = row["oi_native_start"] * 100, row["oi_native_end"] * 101


def steady_interest(rng, evidence, start, factor):
    for row in evidence["oi"]["endpoints"]:
        row["oi_native_start"] = row["oi_native_start"] or 1000.0
        row["start_observed_at"] = row["start_observed_at"] or start
        row["start_exact"], row["start_ts_bucket_s"] = True, None
        row["end_exact"], row["end_ts_bucket_s"] = True, None
        grown(row, factor)
    for row in evidence["oi"]["history"]:
        ends = {"native_first_end": start - 60 * DAY, "native_last_end": start}
        row |= {"first_observation": start - 60 * DAY, "native_low": -0.05, "native_high": 0.05} | ends
        row |= {"usd_low": -0.06, "usd_high": 0.06}
        row |= {"usd_first_end": ends["native_first_end"], "usd_last_end": start}


def steady_funding(rng, evidence, start, rate):
    for row in evidence["funding"]["venues"]:
        row |= {"samples": 90, "history_first": start - 60 * DAY, "history_last": start}
        row |= {"normal_low": -0.0002, "normal_high": 0.0003}
        for name, at in (("settled", start), ("estimate", start), ("start", start)):
            row |= {f"{name}_rate": Decimal(rate), f"{name}_interval_h": Decimal(8), f"{name}_at": at}
            row[f"{name}_exact"] = True
            if name != "start":
                row[f"{name}_eq"] = float(rate)


def moving(evidence, end, change):
    for row in evidence["relative"]["horizons"]:
        row |= {"raw_return": change, "btc_adjusted_return": change, "measure": change, "sample_count": 90}
        row |= {"history_q025": -0.01, "history_q25": -0.002, "history_q75": 0.002, "history_q975": 0.01}
        row |= {"percentile": 0.6, "beta_btc_pairs": 2000, "beta_btc_ols": 1.0}
        row["history_last_end"] = iso(end)


def buying(evidence, side, reach):
    for row in evidence["flow"]["spot"]:
        row |= {"minutes": row["expected"], "incomplete": 0, "boundary_ok": 1, "missing": 0}
        low, high = 25.0, 100.0 if reach else 26.0
        row["buy"], row["sell"] = (high, low) if side > 0 else (low, high)
        row["sum_sq"], row["buy_usd"], row["sell_usd"] = 10.0, row["buy"] * 100, row["sell"] * 100
        row["large_buy"], row["large_sell"] = row["buy_usd"] / 2, row["sell_usd"] / 4


def calm_books(evidence):
    evidence["liquidity"]["pairs"] = []
    for row in evidence["liquidity"]["books"]:
        for name in ("latest_bid", "latest_ask", "pre_bid", "pre_ask", "window_bid", "window_ask"):
            row[name] = 100000.0
        row |= {"books": 5, "pre_books": 4, "pre_depth": 200000.0, "pre_native_missing": 0}


def staged(rng, scene, evidence, start, end):
    calm_books(evidence)
    rate = "0.0001"
    if scene in ("ACCUMULATION", "ORGANIC"):
        steady_interest(rng, evidence, start, 1.02 if scene == "ORGANIC" else rng.choice([0.99, 1.01]))
        moving(evidence, end, rng.choice([0.001, 0.005, 0.009]))
        buying(evidence, 1, True)
    elif scene == "SQUEEZE":
        steady_interest(rng, evidence, start, 0.8)
        moving(evidence, end, 0.05)
        rate = "-0.0001"
    elif scene == "CHASE":
        steady_interest(rng, evidence, start, 1.4)
        moving(evidence, end, 0.05)
        buying(evidence, 1, False)
    elif scene == "MARKUP":
        steady_interest(rng, evidence, start, 1.0)
        for row in evidence["oi"]["endpoints"]:
            row["oi_usd_end"] = row["oi_native_start"] * 140
        moving(evidence, end, 0.009)
    elif scene == "ABSORBED":
        steady_interest(rng, evidence, start, rng.choice([0.99, 0.8]))
        moving(evidence, end, 0.001)
        buying(evidence, -1, True)
        for row in evidence["liquidity"]["books"]:
            row |= {"bursts": 3, "burst_at": [start] * 3, "burst_replenished": [True] * 3}
            row |= {"burst_recovery_s": [5.0] * 3, "burst_resilient": [True] * 3}
    elif scene == "DISTRIBUTED":
        steady_interest(rng, evidence, start, 0.8)
        moving(evidence, end, 0.001)
        buying(evidence, -1, True)
        longest = [row for row in evidence["flow"]["spot"] if row["window"] == "W24H"]
        buying({"flow": {"spot": longest}}, 1, True)
        primary = [row for row in evidence["flow"]["spot"] if row["window"] in ("EVENT", "W4H")]
        for row in primary:
            row["buy"], row["sell"] = 99.0, 100.0
            row["sum_sq"] = rng.choice([0.01, 10.0])
        for row in evidence["supply"]["inventory"]:
            row |= {"change": "12.50", "pct": 0.5, "samples": 90, "normal_low": -0.1, "normal_high": 0.1}
    steady_funding(rng, evidence, start, rate)


SCENES = ("ACCUMULATION", "ORGANIC", "SQUEEZE", "CHASE", "MARKUP", "ABSORBED", "DISTRIBUTED")


def world(rng):
    base, windows, start, end, anchored = market(rng)
    for name in ("endpoints", "history", "funding", "liquidations", "volumes"):
        base.setdefault(name, [])
    distinct = {row["instrument_id"]: row for row in base["instruments"]}
    instruments = list(distinct.values()) + [
        {"instrument_id": f"{venue}:spot:BTC", "token_id": "btc:BTC"} for venue in ("binance", "coinbase")
    ]
    venues = sorted({row["venue"] for row in base["spot"]})
    share = rng.choice([1, 1, 0.8, 0])
    for name in windows:
        leaning(rng, [r for r in base["spot"] if r["window"] == name and not r["previous"]], share)
    basis(rng, base, start)
    own = [row for row in instruments if row.get("token_id") in (None, "t")]
    aggressor = [
        {"metric_family": "aggressor", "venue": venue, "market_type": "PERP_LINEAR"}
        for venue in ("binance", "bybit", "okx", "hyperliquid")
        if rng.random() < 0.85
    ]
    snapshot = {
        "token_id": "t",
        "cutoff": iso(end),
        "cutoff_prec": rng.choice(["EXACT", "BUCKET(60s)"]),
        "assembled_at": iso(end + timedelta(seconds=3)),
        "config_version": "cfg",
        "code_version": "code",
        "instruments": instruments,
        "tokens": [{"token_id": "t", "symbol": "T", "sector": None}, {"token_id": "btc:BTC", "symbol": "BTC"}],
        "semantics": [row | {"metric_family": "flow"} for row in base["semantics"]] + aggressor,
        "supply": captured_supply(rng),
        "capture_metadata": metadata(rng),
    }
    marks = base["capture_metadata"]["collections"]["liquidations"]
    if "liquidations" in snapshot["capture_metadata"]["collections"]:
        snapshot["capture_metadata"]["collections"]["liquidations"] |= marks
    if rng.random() < 0.6:
        snapshot["expected_direction"] = rng.choice(["BULLISH", "LOSER", None])
    if rng.random() < 0.6:
        status = rng.choice(["PENDING", "RUNNING", "PARTIAL", "FAILED", "DONE"])
        snapshot["capture_status"] = {"status": status, "reason": None}
        run = {"status": status, "started_at": iso(end - DAY), "finished_at": some(rng, iso(end), 0.5)}
        snapshot["backfill_runs"] = [run | {"anchor": iso(start)}]
    if anchored:
        snapshot["anchor"] = {"ts": iso(start), "type": rng.choice(["KNOWN_TO_US_AT", "PUBLISHED_AT", "T0"])}
        snapshot["anchor"]["ts_prec"] = rng.choice(["EXACT", "BUCKET(1h)", "COLLECTION_ONLY"])
    evidence = {
        "relative": prices(rng, start, end, venues),
        "volume": volumes(rng, windows, own)
        | {"instruments": base["volume_instruments"], "windows": base["volumes"]},
        "oi": {"endpoints": base["endpoints"], "history": base["history"]},
        "funding": {name: base[name] for name in ("dispersion", "confirmations", "liquidations")}
        | {"venues": base["funding"]},
        "flow": {name: base[name] for name in ("spot", "perp", "flips")} | {"large": []},
        "liquidity": books(rng, windows, venues, start),
        "supply": supplies(rng, windows),
        "series": captured_series(rng, own, end) | {"tickers": base["tickers"], "lead_lag": lead_bars(rng, own)},
    }
    primary = truth.condition_primary_bounds({"anchor": snapshot.get("anchor")}, end)[1]
    evidence["flow"]["perp"] = [row | {"window": primary} for row in evidence["flow"]["perp"]]
    evidence["flow"]["perp"].extend(row | {"window": "W15M"} for row in base["perp"] if primary != "W15M")
    if rng.random() < 0.5:
        staged(rng, rng.choice(SCENES), evidence, start, end)
    return rng.choice(CONFIGS), plain(snapshot), plain(evidence)


def reasons(value, path, found):
    if isinstance(value, dict):
        for key, item in value.items():
            if isinstance(item, str) and (key in ("reason", "class", "oi_class") or key.endswith("_reason")):
                found.add(f"{key}={item}")
            reasons(item, key, found)
    elif isinstance(value, list):
        for item in value:
            reasons(item, path, found)


def traits(result):
    move, divergence = result["move_class"], result["divergence"]
    found = {
        f"move={move}/{result['class_confidence']}",
        f"divergence={divergence['state']}/{move}",
        f"liquidity={result['liquidity']['liquidity_state']}",
        f"spot={result['spot'][result['primary_window']]['classification']}",
        f"confidence={result['data_confidence']['class']}",
        f"facts={len(result['decisive_facts'])}",
        *(f"eligible={name}" for name in result["eligible_before_divergence"]),
        *(f"flag={name}" for name in result["flags"]),
        *(f"unresolved={name}" for name in divergence["unresolved"]),
    }
    for name, value in result["derivatives"]["support_features"].items():
        if value is None or isinstance(value, bool):
            found.add(f"feature.{name}={value}")
    reasons(result, "", found)
    return found


def requirements(rng):
    windows = ("W15M", "W1H", "W4H", "W24H", "EVENT", "W3D")
    return [
        {"metric": metric, "window": rng.choice(windows)}
        for metric in rng.sample(METRICS, rng.randrange(1, 7))
    ] + ([{"metric": "spot.classification"}] if rng.random() < 0.1 else [])


def worlds(compute):
    rng, chooser = random.Random(20261224), random.Random(7)
    seen = {}
    for index in range(WORLDS):
        config, snapshot, evidence = world(rng)
        evidence = stored(revived(snapshot, evidence))
        args = {"config": config, "snapshot": snapshot, "evidence": evidence}
        found = traits(compute(**json.loads(json.dumps(args)))["truth"])
        fresh = {name for name in found if seen.get(name, 0) < 1}
        for name in found:
            seen[name] = seen.get(name, 0) + 1
        if fresh or index < KEPT:
            yield index, args, requirements(chooser)

