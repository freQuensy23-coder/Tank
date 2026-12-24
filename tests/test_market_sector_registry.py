"""Actual MemoryRepository snapshot projections from the full configured registry."""

import copy
from datetime import timedelta
from pathlib import Path

import httpx
import pytest
import yaml

from tank.market.service import MarketService
from tank.util import iso, parse_time

registry = yaml.safe_load((Path(__file__).resolve().parents[1] / "config/registry.yaml").read_text())


@pytest.mark.asyncio
async def test_full_registry_baskets_and_optional_sector_peer_prices_reach_normal_snapshot(setup):
    repo, settings, _ = setup
    captured = copy.deepcopy(registry)
    for token in captured["tokens"]:
        token.pop("sector", None)
    (settings.config_dir / "registry.yaml").write_text(yaml.safe_dump(captured))
    cutoff = parse_time("2026-10-01T12:00:00Z")
    peer = next(
        i
        for i in captured["instruments"]
        if i["token_id"] == "uniswap:UNI" and i["venue"] == "binance" and i["market_type"] == "SPOT"
    )
    stamp = cutoff - timedelta(minutes=1)
    row = {
        "instrument_id": peer["instrument_id"],
        "token_id": peer["token_id"],
        "open_time": iso(stamp),
        "open_time_prec": "BUCKET(60s)",
        "interval_s": 60,
        **dict.fromkeys(("o", "h", "l", "c"), "1"),
        "volume_native": "2",
        "quote_volume": "2",
        "complete": True,
        "received_ts": iso(cutoff),
        "received_ts_prec": "COLLECTION_ONLY",
    }
    await repo.put_market_batch("mkt.klines_1m", [row], keys=["sector-peer"])
    async with httpx.AsyncClient() as http:
        service = MarketService(repo, settings, http=http)

        snap = await service.snapshot("0x:ZRX", cutoff)
        assert snap["sector_baskets"] == registry["sector_baskets"]
        assert len(snap["tokens"]) == 22 and all("sector" not in t for t in snap["tokens"])
        assert any(r["instrument_id"] == peer["instrument_id"] for r in snap["instruments"])
        assert "klines" not in snap
        snap["sector_baskets"][0]["constituents"].clear()
        assert service.sector_baskets == registry["sector_baskets"]
        conditional = await service.condition_snapshot(
            "0x:ZRX", cutoff, requirements=[{"metric": "mt.move_class", "window": "W4H"}]
        )
        assert conditional["sector_baskets"] == registry["sector_baskets"]
        assert peer["instrument_id"] in {i["instrument_id"] for i in conditional["instruments"]}
        assert "stat_price_series" not in conditional and "klines" not in conditional

        service.sector_baskets = copy.deepcopy(service.sector_baskets)
        service.sector_baskets[0]["constituents"].clear()
        changed = await service.condition_snapshot(
            "0x:ZRX", cutoff, requirements=[{"metric": "mt.move_class", "window": "W4H"}]
        )
        assert changed["sector_baskets"] != conditional["sector_baskets"]
