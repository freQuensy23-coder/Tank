"""TDD §0 timestamp siblings distinguish chosen bounds from source provenance."""

from dataclasses import replace
from types import SimpleNamespace

import pytest
from test_truth_start_fixture import synthetic_start_snapshot

from tank.analysis.truth import MarketTruthService, compute_market_truth
from tank.util import parse_time


def packet():
    value = synthetic_start_snapshot()

    keep = {"A:spot:T", "binance:perp:T"}
    value["instruments"] = [r for r in value["instruments"] if r["instrument_id"] in keep]
    value["semantics"] = [r for r in value["semantics"] if r["venue"] in {"A", "binance"}]
    value["flow_bars"] = [
        r for r in value["flow_bars"] if r["instrument_id"] == "A:spot:T" and r.get("reference_points")
    ]
    value["klines"] = [
        r
        for r in value["klines"]
        if r["instrument_id"] in keep
        and parse_time(r["open_time"])
        in {parse_time("2026-10-16T08:00:00Z"), parse_time("2026-10-16T11:59:00Z")}
    ]
    for collection, stamp in (("oi", "ts"), ("funding", "settlement_time")):
        value[collection] = [
            r
            for r in value[collection]
            if parse_time(r[stamp])
            in {parse_time("2026-10-16T08:00:00Z"), parse_time("2026-10-16T12:00:00Z")}
        ]
    value["books"] = [r for r in value["books"] if r["instrument_id"] == "A:spot:T"]
    value["anchor"]["ts_prec"] = "BUCKET(1h)"
    value["assembled_at"] = "2026-10-16T12:00:02Z"
    value["assembled_at_prec"] = "COLLECTION_ONLY"
    oi = value["oi_sql"]
    value["oi_sql"] = replace(oi, endpoints=tuple(replace(e, start_ts_prec="EXACT") for e in oi.endpoints))
    funding = value["funding_sql"]
    value["funding_sql"] = replace(
        funding,
        venues=tuple(replace(v, settled_at_prec="EXACT", start_at_prec="EXACT") for v in funding.venues),
    )
    for row in value["klines"]:
        row["open_time_prec"] = f"BUCKET({row['interval_s']}s)"
    return value


def test_pure_truth_selected_bounds_exact_and_source_precision_propagated():
    from copy import deepcopy

    snapshot = packet()
    original = deepcopy(snapshot)
    result = compute_market_truth(snapshot)
    assert snapshot == original
    assert result["cutoff_prec"] == "EXACT"
    assert result["requested_cutoff_prec"] == "EXACT"
    assert result["assembled_at_prec"] == "COLLECTION_ONLY"
    assert result["relative"]["anchor"]["ts_prec"] == "BUCKET(1h)"
    assert result["relative"]["windows"]["EVENT"]["start_prec"] == "BUCKET(1h)"
    assert result["relative"]["windows"]["EVENT"]["cutoff_prec"] == "EXACT"
    venue = result["derivatives"]["per_venue"][0]
    assert venue["funding_settled_last_observed_at_prec"] == "EXACT"
    assert venue["funding_start_observed_at_prec"] == "EXACT"
    assert result["relative"]["anchor"]["price_observed_at_prec"] == "EXACT"
    assert result["relative"]["anchor"]["price_observed_at_prec_reason"] is None
    assert result["relative"]["entry_price_observed_at_prec"] == "EXACT"
    assert result["relative"]["windows"]["W1H"]["observed_at_prec"] == "BUCKET(60s)"
    assert venue["start_observed_at_prec"] == "EXACT" and venue["end_observed_at_prec"] == "EXACT"


@pytest.mark.asyncio
@pytest.mark.usefixtures("relative_statements")
async def test_actual_service_preserves_event_public_and_anchor_precision_without_iso_inference():
    event = {"public_at": "2026-10-16T08:00:00Z", "public_at_prec": "BUCKET(1h)"}

    class Repo:
        async def get(self, *args):
            return event

        async def put(self, *args, **kwargs):
            pass

    class Market:
        async def snapshot(self, token_id, cutoff, anchor=None):
            value = packet()
            value["anchor"] = anchor
            return value

    result = await MarketTruthService(
        Repo(), SimpleNamespace(config_version="t", code_version="t"), Market()
    ).assess("E", "T", "2026-10-16T12:00:00Z")
    assert result["event_public_at_prec"] == "BUCKET(1h)"
    assert result["relative"]["anchor"]["ts_prec"] == "BUCKET(1h)"
    del event["public_at_prec"]
    legacy = await MarketTruthService(
        Repo(), SimpleNamespace(config_version="t", code_version="t"), Market()
    ).assess("E", "T", "2026-10-16T12:00:00Z")
    assert legacy["event_public_at_prec"] is None
    assert legacy["relative"]["anchor"]["ts_prec"] is None


@pytest.mark.parametrize("precision", ["BUCKET(1h)", None])
def test_supplied_uncertain_cutoff_and_offset_window_bounds_keep_uncertainty(precision):
    snapshot = packet()
    snapshot["cutoff_prec"] = precision
    snapshot["cutoff_prec_reason"] = "INCOMPLETE" if precision is None else None
    result = compute_market_truth(snapshot)
    assert result["cutoff_prec"] == precision
    assert result["requested_cutoff_prec"] == precision
    assert result["relative"]["windows"]["W1H"]["start_prec"] == precision
    assert result["relative"]["windows"]["W1H"]["cutoff_prec"] == precision
    assert result["analysis_window"]["end_prec"] == precision


@pytest.mark.integration
def test_canonical_book_exchange_timestamp_reaches_liquidity_precision():
    snapshot = packet()
    iid = "A:spot:T"
    summary = {
        "instrument_id": iid,
        "token_id": "T",
        "exchange_ts": snapshot["cutoff"],
        "exchange_ts_prec": "EXACT",
        "exchange_ts_prec_reason": None,
        "received_ts": snapshot["assembled_at"],
        "received_ts_prec": "COLLECTION_ONLY",
        "received_ts_prec_reason": None,
        "mid": "100.05",
        "best_bid": "100",
        "best_ask": "100.1",
        "spread_bps": "9.995002498750625",
        "depth": {side: {"p0_5": None, "p1": None, "p2": None} for side in ("bid", "ask")},
        "quote_asset": "USD",
        "quote_usd_rate": "1",
        "range_covered_pct": {"bid": "0.04997501249375312", "ask": "0.04997501249375312"},
        "levels_received": 2,
        "integrity_ok": True,
        "integrity_method": "DOCUMENTED_LEVEL2_DELIVERY",
        "gap_reason": None,
        "bids": [["100", "1000000"]],
        "asks": [["100.1", "1000000"]],
    }
    snapshot["books"] = [row for row in snapshot["books"] if row["instrument_id"] != iid] + [summary]
    result = compute_market_truth(snapshot)
    observed = next(row for row in result["liquidity"]["per_venue"] if row["venue"] == "A")
    assert observed["precision"] == "EXACT"
