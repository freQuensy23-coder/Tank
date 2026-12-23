"""Captured flow bars through ClickHouse batch storage to the ordinary horizon review."""

import os
from contextlib import AsyncExitStack
from datetime import timedelta
from decimal import Decimal
from itertools import pairwise

import pytest

from tank.review import ReviewService, price_return
from tank.storage import MemoryRepository
from tank.util import iso, new_id, utcnow


def flow_piece(trades, start, end):
    """The aggregates of buys of one unit each, given as (trade id, time, price), over [start, end)."""
    points = [
        {"trade_id": str(number), "price": price, "ts": iso(at), "ts_prec": "EXACT"}
        for number, at, price in trades
        if start <= at < end
    ]
    prices = [Decimal(point["price"]) for point in points]
    total = str(sum(prices))
    return {
        "buy_qty": str(len(points)),
        "sell_qty": "0",
        "buy_usd": total,
        "sell_usd": "0",
        "n_buy": len(points),
        "n_sell": 0,
        "sum_sq_qty": str(len(points)),
        "size_buckets": {"B5": {"buy_qty": str(len(points)), "sell_qty": "0", "n": len(points)}},
        "open": points[0]["price"],
        "high": str(max(prices)),
        "low": str(min(prices)),
        "close": points[-1]["price"],
        "first_trade": points[0],
        "last_trade": points[-1],
        "complete": True,
        "gap_reason": None,
    }


def flow_bar(instrument_id, minute, trades, boundaries):
    """A complete minute bar as tank-capture writes it, split at the review boundaries it holds."""
    close = minute + timedelta(minutes=1)
    cuts = [at for at in boundaries if minute <= at <= close]
    bounds = sorted({minute, close, *cuts})
    pieces = [
        flow_piece(trades, start, end)
        | {
            "start": iso(start),
            "start_prec": "EXACT",
            "end": iso(end),
            "end_prec": "EXACT",
            "observed_at": iso(),
            "observed_at_prec": "COLLECTION_ONLY",
            "coverage_reason": None,
        }
        for start, end in pairwise(bounds)
        if cuts
    ]
    points = [
        {
            "instrument_id": instrument_id,
            "boundary": iso(at),
            "boundary_prec": "EXACT",
            "last_trade": flow_piece(trades, minute, at)["last_trade"],
            "complete": True,
            "observed_at": iso(),
            "observed_at_prec": "COLLECTION_ONLY",
            "coverage_reason": None,
        }
        for at in cuts
        if at > minute
    ]
    return flow_piece(trades, minute, close) | {
        "instrument_id": instrument_id,
        "token_id": "T",
        "venue": "binance",
        "market_type": "SPOT",
        "quote_asset": "USDT",
        "minute_start": iso(minute),
        "minute_start_prec": "BUCKET(60s)",
        "received_ts": iso(),
        "received_ts_prec": "COLLECTION_ONLY",
        "boundary_segments": pieces,
        "reference_points": points,
    }


@pytest.mark.integration
@pytest.mark.asyncio
@pytest.mark.parametrize("subminute", [False, True])
@pytest.mark.parametrize(
    "backend", ["memory", pytest.param("database", marks=[pytest.mark.integration, pytest.mark.postgres])]
)
async def test_stored_flow_batch_reaches_the_horizon_review(subminute, backend, postgres_template):
    async with AsyncExitStack() as resources:
        if backend == "database":
            url = os.getenv("TANK_TEST_DATABASE_URL")
            if not url or not os.getenv("CLICKHOUSE_TEST_URL"):
                pytest.skip("requires isolated TANK_TEST_DATABASE_URL and CLICKHOUSE_TEST_URL")
            repo = await resources.enter_async_context(postgres_template.repository(url))
        else:
            repo = await MemoryRepository().open()
            await repo.migrate()
            resources.push_async_callback(repo.close)
        prefix = new_id("typed-review")
        start = (utcnow() - timedelta(hours=2)).replace(second=0, microsecond=0)
        floor = start
        if subminute:
            start += timedelta(seconds=30)
        end = start + timedelta(hours=1)
        first_price = "10000000000000000.01"
        entry = "10000000000000000.00"
        close = "10000000000000000.02"
        count = 61 if subminute else 60
        records = []
        for number in range(count):
            minute = floor + timedelta(minutes=number)
            trades = [
                (2 * number + 1, minute + timedelta(seconds=10), first_price),
                (2 * number + 2, minute + timedelta(seconds=50), close),
            ]
            records.append(flow_bar(prefix, minute, trades, [start, end]))
        assert all(
            row["first_trade"]["price"] == first_price and row["last_trade"]["price"] == close
            for row in records
        )
        changed = await repo.put_market_batch("mkt.flow_bars_1m", records)
        assert len(changed) == count
        stored = await repo.list_latest(
            "mkt.flow_bars_1m", "minute_start", filters={"instrument_id": prefix}, limit=1
        )
        assert stored[0]["last_trade"]["price"] == close
        result = await ReviewService(repo).outcome(
            {"alert_id": prefix, "version": 1, "event_id": prefix},
            {
                "dec_id": prefix,
                "token_id": "T",
                "cutoff": iso(start),
                "cutoff_prec": "EXACT",
                "outlook": {"best_horizon": "H1"},
            },
            {"relative": {"ref_venue": prefix, "entry_ref_price": entry}},
            now=iso(),
        )
        assert result["status"] == "COMPLETED"
        assert result["coverage"]["endpoint_source"] == "TYPED_LAST_TRADE"
        assert (
            result["realized_return"] == float(price_return(first_price if subminute else close, entry)) > 0
        )
        assert result["coverage"]["partial_boundary"] is subminute
        if subminute:
            assert all(piece["complete"] for piece in result["coverage"]["boundary_segments"])
        assert result["start_prec"] == result["end_prec"] == "EXACT"
        assert result["computed_at_prec"] == "COLLECTION_ONLY"
