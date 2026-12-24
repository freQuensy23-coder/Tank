"""Storage contract of a captured flow bar in native units without quote/USD FX."""

import os

import pytest
import pytest_asyncio

from tank.clickhouse_market import RequiredFieldError
from tank.util import iso, new_id, utcnow

pytestmark = [pytest.mark.integration, pytest.mark.postgres]


@pytest_asyncio.fixture
async def native_flow_repo(postgres_template):
    url = os.environ.get("TANK_TEST_DATABASE_URL")
    if not url or not os.environ.get("CLICKHOUSE_TEST_URL"):
        pytest.skip("Requires isolated TANK_TEST_DATABASE_URL and CLICKHOUSE_TEST_URL")
    async with postgres_template.repository(url) as repo:
        await repo.migrate()
        yield repo


def native_bar():
    at = iso(utcnow().replace(second=0, microsecond=0))

    def trade(trade_id):
        return {"trade_id": trade_id, "price": "2.5", "ts": at, "ts_prec": "EXACT", "ts_prec_reason": None}

    return {
        "instrument_id": new_id("native-flow-test"),
        "token_id": "native-flow-test",
        "market_type": "SPOT",
        "venue": "binance",
        "quote_asset": "ETH",
        "minute_start": at,
        "minute_start_prec": "BUCKET(60s)",
        "minute_start_prec_reason": None,
        "received_ts": iso(),
        "received_ts_prec": "COLLECTION_ONLY",
        "received_ts_prec_reason": None,
        "buy_qty": "3",
        "sell_qty": "2",
        "buy_notional": None,
        "sell_notional": None,
        "notional_reason": "HISTORICAL_QUOTE_USD_RATE_UNAVAILABLE",
        "n_buy": 1,
        "n_sell": 1,
        "sum_sq_qty": "13",
        "open": "2.5",
        "high": "2.5",
        "low": "2.5",
        "close": "2.5",
        "vwap": "2.5",
        "quote_volume": "12.5",
        "volume_usd": None,
        "size_buckets": None,
        "null_reasons": dict.fromkeys(
            ("buy_usd", "buy_notional", "sell_usd", "sell_notional", "size_buckets"), "INCOMPLETE"
        ),
        "first_trade_id": "1",
        "last_trade_id": "2",
        "first_trade": trade("1"),
        "last_trade": trade("2"),
        "complete": True,
        "gap_reason": None,
        "trade_aggregation": "PER_TAKER_ORDER_SAME_PRICE",
        "boundary_segments": [],
        "reference_points": [],
    }


async def test_native_flow_roundtrip_preserves_quantities_and_unavailable_usd(native_flow_repo):
    typed_fields = (
        "buy_qty",
        "sell_qty",
        "n_buy",
        "n_sell",
        "sum_sq_qty",
        "buy_usd",
        "sell_usd",
        "size_buckets",
        "complete",
    )
    repo = native_flow_repo
    row = native_bar()
    key = new_id("native-flow-row")
    await repo.put("mkt.flow_bars_1m", key, row)
    persisted = await repo.get("mkt.flow_bars_1m", key)
    assert {field: persisted[field] for field in row} == row
    assert {field: persisted[field] for field in typed_fields} == {
        "buy_qty": "3",
        "sell_qty": "2",
        "n_buy": 1,
        "n_sell": 1,
        "sum_sq_qty": "13",
        "buy_usd": None,
        "sell_usd": None,
        "size_buckets": None,
        "complete": True,
    }
    assert row["notional_reason"] == "HISTORICAL_QUOTE_USD_RATE_UNAVAILABLE"
    assert all(row["null_reasons"][name] == "INCOMPLETE" for name in ("buy_usd", "sell_usd", "size_buckets"))


@pytest.mark.parametrize("field", ["buy_usd", "sell_usd", "size_buckets"])
@pytest.mark.parametrize("reason", [None, "", " ", "made up", {"reason": "INCOMPLETE"}])
async def test_missing_usd_requires_its_own_valid_reason(native_flow_repo, field, reason):
    row = native_bar()
    row["null_reasons"][field] = reason
    with pytest.raises(RequiredFieldError) as failure:
        await native_flow_repo.put("mkt.flow_bars_1m", new_id("invalid-native-flow"), row)
    assert failure.value.constraint == "required_" + field


@pytest.mark.parametrize("field", ["buy_qty", "sell_qty", "n_buy", "n_sell", "sum_sq_qty", "complete"])
async def test_usd_reason_does_not_make_native_fields_optional(native_flow_repo, field):
    row = native_bar()
    row[field] = None
    row["null_reasons"][field] = "INCOMPLETE"
    with pytest.raises(RequiredFieldError) as failure:
        await native_flow_repo.put("mkt.flow_bars_1m", new_id("invalid-native-flow"), row)
    assert failure.value.constraint == "required_" + field


async def test_null_buckets_cannot_bypass_missing_reason(native_flow_repo):
    repo = native_flow_repo
    row = native_bar()
    key = new_id("null-buckets")
    await repo.put("mkt.flow_bars_1m", key, row)
    broken = dict(
        row,
        size_buckets=None,
        null_reasons={k: v for k, v in row["null_reasons"].items() if k != "size_buckets"},
    )
    with pytest.raises(RequiredFieldError) as failure:
        await repo.put("mkt.flow_bars_1m", key, broken)
    assert failure.value.constraint == "required_size_buckets"
    persisted = await repo.get("mkt.flow_bars_1m", key)
    assert {field: persisted[field] for field in row} == row
