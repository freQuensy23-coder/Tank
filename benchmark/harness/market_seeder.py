#!/usr/bin/env python3
"""
Market & Supply Seeder + Live Market Ticker for Tank LLM Benchmark.

Populates ClickHouse (mkt.*) and PostgreSQL (tank.token_sheets, tank.supply_obs,
tank.items) with realistic 9-day historical + event-window market data so Tank's
real deterministic Market Truth and Decision Engine run with full fidelity.
"""

from __future__ import annotations

import hashlib
import json
import math
import os
import random
import threading
import time
from datetime import datetime, timedelta, timezone
from pathlib import Path
from typing import Any

import httpx
import psycopg
import yaml

# Realistic Nov/Dec 2026 baseline prices & daily spot volume (USD) grounded in tank-token-research/*.claims.md
TOKEN_DEFAULTS: dict[str, dict[str, float]] = {
    "bitcoin:BTC": {"price": 76400.0, "daily_vol_usd": 18_500_000_000.0, "oi_usd": 12_000_000_000.0},
    "ethereum:ETH": {"price": 2061.43, "daily_vol_usd": 11_050_000_000.0, "oi_usd": 6_100_000_000.0},
    "uniswap:UNI": {"price": 7.05, "daily_vol_usd": 240_000_000.0, "oi_usd": 310_000_000.0},
    "pancakeswap:CAKE": {"price": 1.84, "daily_vol_usd": 85_000_000.0, "oi_usd": 75_000_000.0},
    "aerodrome:AERO": {"price": 0.56, "daily_vol_usd": 72_000_000.0, "oi_usd": 68_000_000.0},
    "curve:CRV": {"price": 0.44, "daily_vol_usd": 115_000_000.0, "oi_usd": 150_000_000.0},
    "1inch:1INCH": {"price": 0.0765, "daily_vol_usd": 18_500_000.0, "oi_usd": 22_000_000.0},
    "0x:ZRX": {"price": 0.0885, "daily_vol_usd": 16_000_000.0, "oi_usd": 18_000_000.0},
    "cow:COW": {"price": 0.112, "daily_vol_usd": 4_200_000.0, "oi_usd": 6_800_000.0},
    "hyperliquid:HYPE": {"price": 24.80, "daily_vol_usd": 580_000_000.0, "oi_usd": 890_000_000.0},
    "lighter:LIT": {"price": 1.92, "daily_vol_usd": 95_000_000.0, "oi_usd": 120_000_000.0},
    "aave:AAVE": {"price": 128.50, "daily_vol_usd": 230_000_000.0, "oi_usd": 340_000_000.0},
    "morpho:MORPHO": {"price": 2.08, "daily_vol_usd": 74_000_000.0, "oi_usd": 88_000_000.0},
    "euler:EUL": {"price": 0.92, "daily_vol_usd": 4_500_000.0, "oi_usd": 5_200_000.0},
    "ondo:ONDO": {"price": 0.62, "daily_vol_usd": 175_000_000.0, "oi_usd": 215_000_000.0},
    "layerzero:ZRO": {"price": 1.62, "daily_vol_usd": 115_000_000.0, "oi_usd": 145_000_000.0},
    "quant:QNT": {"price": 78.50, "daily_vol_usd": 52_000_000.0, "oi_usd": 58_000_000.0},
    "avalanche:AVAX": {"price": 8.65, "daily_vol_usd": 415_000_000.0, "oi_usd": 490_000_000.0},
    "near:NEAR": {"price": 2.75, "daily_vol_usd": 245_000_000.0, "oi_usd": 290_000_000.0},
    "plasma:XPL": {"price": 0.0536, "daily_vol_usd": 24_000_000.0, "oi_usd": 28_000_000.0},
    "ethena:ENA": {"price": 0.162, "daily_vol_usd": 280_000_000.0, "oi_usd": 390_000_000.0},
    "world:WLD": {"price": 0.88, "daily_vol_usd": 260_000_000.0, "oi_usd": 310_000_000.0},
}

VENUE_SHARES = {
    "binance": 0.42,
    "coinbase": 0.22,
    "okx": 0.16,
    "bybit": 0.12,
    "kraken": 0.08,
    "hyperliquid": 0.25,
}

OI_SOURCES = {
    "binance": "rest:/fapi/v1/openInterest",
    "okx": "rest:/api/v5/public/open-interest",
    "bybit": "rest:/v5/market/open-interest",
    "hyperliquid": "rest:/info:metaAndAssetCtxs",
}

FUNDING_SETTLED_SOURCES = {
    "binance": ("rest:/fapi/v1/fundingRate", 8),
    "okx": ("rest:/api/v5/public/funding-rate-history", 8),
    "bybit": ("rest:/v5/market/funding/history", 8),
    "hyperliquid": ("rest:/info:fundingHistory", 1),
}

FUNDING_EST_SOURCES = {
    "binance": ("ws:markPrice", 8),
    "okx": ("ws:funding-rate", 8),
    "bybit": ("ws:tickers", 8),
    "hyperliquid": ("ws:activeAssetCtx", 1),
}

MARK_SOURCES = {
    "binance": "rest:/fapi/v1/premiumIndex",
    "okx": "ws:mark-price",
    "bybit": "ws:tickers",
    "hyperliquid": "ws:activeAssetCtx",
}


def ts_ch(dt: datetime) -> str:
    return dt.astimezone(timezone.utc).strftime("%Y-%m-%d %H:%M:%S.%f")


def ts_iso(dt: datetime) -> str:
    return dt.astimezone(timezone.utc).strftime("%Y-%m-%dT%H:%M:%S.%fZ")


def dec_str(v: float, places: int = 8) -> str:
    if not math.isfinite(v):
        v = 0.0
    return f"{v:.{places}f}"


def load_registry(registry_path: Path) -> dict[str, Any]:
    with open(registry_path, "r", encoding="utf-8") as f:
        return yaml.safe_load(f)


def token_instruments(registry: dict[str, Any], token_id: str) -> list[dict[str, Any]]:
    return [
        i
        for i in registry.get("instruments", [])
        if i.get("token_id") == token_id and i.get("active", True)
    ]


def ch_insert(ch_url: str, table: str, rows: list[dict[str, Any]], chunk_size: int = 25000) -> None:
    if not rows:
        return
    with httpx.Client(timeout=120.0) as client:
        for i in range(0, len(rows), chunk_size):
            batch = rows[i : i + chunk_size]
            payload = "\n".join(json.dumps(r, separators=(",", ":")) for r in batch) + "\n"
            resp = client.post(
                ch_url,
                params={
                    "query": f"INSERT INTO {table} FORMAT JSONEachRow",
                    "input_format_null_as_default": "0",
                },
                content=payload.encode("utf-8"),
                headers={"Content-Type": "application/x-ndjson"},
            )
            if resp.status_code >= 300:
                raise RuntimeError(f"ClickHouse insert into {table} failed ({resp.status_code}): {resp.text[:500]}")


class MarketWorld:
    """Seeds and continuously ticks synthetic ClickHouse & PostgreSQL market state."""

    def __init__(
        self,
        pg_url: str,
        ch_url: str,
        registry_path: Path,
        token_research_dir: Path,
        scenario_spec: dict[str, Any],
        clock_shift: timedelta = timedelta(0),
    ) -> None:
        self.clock_shift = clock_shift
        self.pg_url = pg_url
        self.ch_url = ch_url
        self.registry = load_registry(registry_path)
        self.token_research_dir = token_research_dir
        self.spec = scenario_spec
        self.lock = threading.Lock()
        self.stop_event = threading.Event()
        self.version = 100
        self.phase = 0
        self.seeded_tokens: set[str] = set()
        self.token_profiles: dict[str, dict[str, Any]] = {}
        self.token_last_price: dict[str, float] = {}
        self.token_last_oi: dict[str, float] = {}
        self.anchor_time = self.now().replace(second=0, microsecond=0) - timedelta(minutes=4)
        self.threads: list[threading.Thread] = []

        # Build profile map from scenario spec
        for mp in scenario_spec.get("market_profiles", []):
            self.token_profiles[mp["token_id"]] = mp

    def now(self) -> datetime:
        """The present inside the world of the case."""
        return datetime.now(timezone.utc) + self.clock_shift

    def _next_ver(self) -> int:
        with self.lock:
            self.version += 1
            return self.version

    def set_phase(self, phase: int) -> None:
        with self.lock:
            self.phase = phase

    def seed_postgres(self) -> None:
        """Seed token_sheets (all 22 real token research docs), supply_obs, and historical items."""
        now = self.now()
        symbol_to_tid = {t["symbol"]: t["token_id"] for t in self.registry["tokens"]}

        with psycopg.connect(self.pg_url) as conn:
            with conn.cursor() as cur:
                # 1. Seed all 22 real token context sheets from /home/private/tank-token-research/*.claims.md
                for sym, tid in symbol_to_tid.items():
                    md_path = self.token_research_dir / f"{sym}.claims.md"
                    if md_path.exists():
                        md = md_path.read_text(encoding="utf-8")
                    else:
                        md = f"# {sym} ({tid}) — Token context\n"
                    # Allow scenario overrides/additions to a token sheet if needed
                    for ov in self.spec.get("token_sheet_append", []):
                        if ov.get("token_id") == tid:
                            md = md + "\n\n" + ov["markdown"]
                    cur.execute(
                        """
                        INSERT INTO tank.token_sheets
                            (token_id, revision, base_revision, status, markdown, reason, created_at, decided_at, decided_by)
                        VALUES (%s, 1, 0, 'APPROVED', %s, 'Initial verified token sheet', %s, %s, 1)
                        ON CONFLICT DO NOTHING
                        """,
                        (tid, md, now - timedelta(days=5), now - timedelta(days=5)),
                    )

                # 2. Seed supply_obs (fundamentals, unlocks, exchange_inventory, wallet_flows, lending, chain_liquidity)
                for sobs in self.spec.get("supply_obs", []):
                    tid = sobs["token_id"]
                    kind = sobs["kind"]
                    chain = sobs.get("chain", "")
                    ts_offset_min = sobs.get("ts_offset_min", -15)
                    obs_ts = now + timedelta(minutes=ts_offset_min)
                    payload = self._resolve_supply_dates(sobs["payload"], now)
                    cur.execute(
                        """
                        INSERT INTO tank.supply_obs (token_id, kind, chain, ts, reason, payload)
                        VALUES (%s, %s, %s, %s, %s, %s::jsonb)
                        ON CONFLICT (token_id, kind, chain, ts) DO UPDATE SET payload = EXCLUDED.payload
                        """,
                        (tid, kind, chain, obs_ts, sobs.get("reason"), json.dumps(payload)),
                    )

                # 3. Seed historical Tank items (e.g. for stale/recycled news tests or prior context)
                for idx, hitem in enumerate(self.spec.get("historical_items", [])):
                    obs_at = hitem.get("observed_at") or now + timedelta(minutes=hitem.get("observed_offset_min", -8640))
                    pub_at = hitem.get("published_at") or now + timedelta(minutes=hitem.get("published_offset_min", -8650))
                    body = hitem.get("body", "")
                    chash = hashlib.sha256(body.encode("utf-8")).hexdigest()
                    item_id = hitem.get("item_id", f"ITM-HIST-{idx+1:04d}")
                    cur.execute(
                        """
                        INSERT INTO tank.items
                            (item_id, source_id, external_id, feed, url, title, body, content_hash, meta,
                             published_at, published_precision, observed_at, status, outcome, priority, next_attempt_at)
                        VALUES (%s, %s, %s, %s, %s, %s, %s, %s, %s::jsonb, %s, 'EXACT', %s, 'DONE', 'HISTORICAL', 1, %s)
                        ON CONFLICT (item_id) DO NOTHING
                        """,
                        (
                            item_id,
                            hitem.get("source_id", "S33"),
                            hitem.get("external_id", item_id),
                            hitem.get("feed", "rss"),
                            hitem.get("url", ""),
                            hitem.get("title", ""),
                            body,
                            chash,
                            json.dumps(hitem.get("meta", {})),
                            pub_at,
                            obs_at,
                            obs_at,
                        ),
                    )
            conn.commit()

    def _resolve_supply_dates(self, obj: Any, now: datetime) -> Any:
        """Replace relative date placeholders like __PLUS_6D__ or __MINUS_4H__ with ISO timestamps."""
        if isinstance(obj, dict):
            return {k: self._resolve_supply_dates(v, now) for k, v in obj.items()}
        if isinstance(obj, list):
            return [self._resolve_supply_dates(v, now) for v in obj]
        if isinstance(obj, str):
            if obj.startswith("__PLUS_") and obj.endswith("D__"):
                days = int(obj[len("__PLUS_") : -len("D__")])
                return (now + timedelta(days=days)).strftime("%Y-%m-%dT00:00:00Z")
            if obj.startswith("__MINUS_") and obj.endswith("D__"):
                days = int(obj[len("__MINUS_") : -len("D__")])
                return (now - timedelta(days=days)).strftime("%Y-%m-%dT00:00:00Z")
            if obj.startswith("__MINUS_") and obj.endswith("H__"):
                hrs = int(obj[len("__MINUS_") : -len("H__")])
                return (now - timedelta(hours=hrs)).strftime("%Y-%m-%dT%H:%M:%SZ")
        return obj

    def seed_initial_market(self) -> list[dict[str, str]]:
        """Seed ClickHouse for BTC, ETH, scenario tokens, and their sector peers."""
        tokens_to_seed: list[str] = ["bitcoin:BTC", "ethereum:ETH"]
        for tid in self.spec.get("active_tokens", []):
            if tid not in tokens_to_seed:
                tokens_to_seed.append(tid)
        for tid in self.token_profiles:
            if tid not in tokens_to_seed:
                tokens_to_seed.append(tid)

        # Also add sector peers (klines only for speed) for sector relative return calculation
        sector_by_token = {t["token_id"]: t["sector"] for t in self.registry["tokens"]}
        needed_sectors = {sector_by_token.get(t) for t in tokens_to_seed if sector_by_token.get(t) not in (None, "BENCHMARK", "IDENTITY_PAYMENTS")}
        peer_tokens: list[str] = []
        for t in self.registry["tokens"]:
            tid = t["token_id"]
            if tid not in tokens_to_seed and t["sector"] in needed_sectors:
                peer_tokens.append(tid)

        now = self.now()
        cutoff = now.replace(second=0, microsecond=0)
        self.anchor_time = cutoff - timedelta(minutes=3)

        active_instruments: list[dict[str, str]] = []
        for tid in tokens_to_seed:
            self.seed_token(tid, cutoff, full=True)
            for inst in token_instruments(self.registry, tid):
                active_instruments.append(
                    {
                        "instrument_id": inst["instrument_id"],
                        "token_id": tid,
                        "venue": inst["venue"],
                        "market_type": inst["market_type"],
                    }
                )
        for tid in peer_tokens:
            self.seed_token(tid, cutoff, full=False)

        return active_instruments

    def seed_token(self, token_id: str, cutoff: datetime, full: bool = True) -> None:
        with self.lock:
            if token_id in self.seeded_tokens and not full:
                return
            self.seeded_tokens.add(token_id)

        profile = self.token_profiles.get(token_id, {"regime": "flat_quiet"})
        regime = profile.get("regime", "flat_quiet")
        defaults = TOKEN_DEFAULTS.get(token_id, {"price": 10.0, "daily_vol_usd": 100_000_000.0, "oi_usd": 100_000_000.0})
        base_price = float(profile.get("base_price", defaults["price"]))
        daily_vol_usd = float(profile.get("daily_vol_usd", defaults["daily_vol_usd"]))
        base_oi_usd = float(profile.get("oi_usd", defaults["oi_usd"]))
        base_oi_native = base_oi_usd / base_price

        insts = token_instruments(self.registry, token_id)
        if not insts:
            return

        rng = random.Random(hash(token_id + regime) & 0xFFFFFFFF)
        klines_rows: list[dict[str, Any]] = []
        flow_rows: list[dict[str, Any]] = []
        book_rows: list[dict[str, Any]] = []
        reading_rows: list[dict[str, Any]] = []
        liq_rows: list[dict[str, Any]] = []
        trade_rows: list[dict[str, Any]] = []

        # 8.5 days of 1m klines (12240 minutes) so 7-day normal-range quantiles work!
        hist_minutes = 8 * 24 * 60 + 12 * 60 if full else 8 * 24 * 60
        start_time = cutoff - timedelta(minutes=hist_minutes)
        flow_start = cutoff - timedelta(hours=25)
        event_start = self.anchor_time

        # Per-token deterministic phase offset so BTC-adjusted 7d normal ranges are realistic (not 0.00%)
        tok_phase = (hash(token_id) % 1000) / 150.0
        tok_freq = 1.0 + ((hash(token_id + "f") % 40) - 20) / 200.0

        # Precompute minute-by-minute price & regime curves
        def wave_at(idx: float) -> float:
            # Realistic crypto altcoin volatility over 8d history:
            # ~±9-10% 24h Q97.5, ~±4.5-5.5% 4h/event Q97.5, ~±1.6-2.0% Q75
            return (
                1.0
                + 0.036 * math.sin(idx / (420.0 * tok_freq) + tok_phase)
                + 0.022 * math.cos(idx / (90.0 * tok_freq) + tok_phase * 1.7)
                + 0.014 * math.sin(idx / 18.0 + tok_phase * 3.1)
            )

        event_m_idx = (event_start - start_time).total_seconds() / 60.0
        pre_event_p = base_price * wave_at(event_m_idx - 250.0)

        def price_and_flow_at(m_idx: int, dt: datetime) -> tuple[float, float, float, float, float, float]:
            """Returns (price, spot_buy_frac, perp_buy_frac, vol_mult, oi_native_mult, funding_8h)."""
            mins_since_event = (dt - event_start).total_seconds() / 60.0
            # Quiet pre-news consolidation from T-4h onward so BTC/ETH stay calm and event-window
            # returns match target_ret accurately without wave-phase distortion
            if mins_since_event >= -250.0:
                p = pre_event_p * (1.0 + 0.0015 * math.sin(m_idx / 17.0 + tok_phase))
            else:
                p = base_price * wave_at(m_idx)
            spot_bf = 0.50 + 0.03 * math.sin(m_idx / 29.0)
            perp_bf = 0.50 + 0.03 * math.cos(m_idx / 31.0)
            vol_m = 1.0 + 0.25 * abs(math.sin(m_idx / 180.0))
            oi_m = 1.0 + 0.02 * math.sin(m_idx / 600.0)
            fund = 0.0001  # 0.01% per 8h baseline

            if regime == "spot_led_accumulation" and mins_since_event >= -10:
                prog = min(max((mins_since_event + 10) / 15.0, 0.0), 1.0)
                target_ret = float(profile.get("event_return_pct", 3.4)) / 100.0
                p = pre_event_p * (1.0 + target_ret * prog)
                spot_bf = 0.72
                perp_bf = 0.52
                vol_m = 2.4
                # True spot-led accumulation: native OI stays strictly WITHIN its normal range!
                fund = 0.0001

            elif regime == "perp_led_chase" and mins_since_event >= -45:
                prog = min(max((mins_since_event + 45) / 48.0, 0.0), 1.0)
                target_ret = float(profile.get("event_return_pct", 26.5)) / 100.0
                p = pre_event_p * (1.0 + target_ret * prog)
                spot_bf = 0.46  # Spot slightly selling / flat while perps chase!
                perp_bf = 0.84
                vol_m = 6.5
                oi_m = 1.0 + 0.38 * prog
                fund = 0.0014  # Extreme funding spike!

            elif regime == "oi_price_markup" and mins_since_event >= -30:
                prog = min(max((mins_since_event + 30) / 33.0, 0.0), 1.0)
                target_ret = float(profile.get("event_return_pct", 11.2)) / 100.0
                p = pre_event_p * (1.0 + target_ret * prog)
                spot_bf = 0.57
                perp_bf = 0.58
                vol_m = 2.4
                oi_m = 1.0 + 0.005 * prog  # Native OI flat (+0.5%), USD OI jumps +12% from price!
                fund = 0.00015

            elif regime == "passive_absorption" and mins_since_event >= -60:
                prog = min(max((mins_since_event + 60) / 63.0, 0.0), 1.0)
                target_ret = float(profile.get("event_return_pct", 6.5)) / 100.0
                p = pre_event_p * (1.0 + target_ret * prog)
                spot_bf = 0.24  # Aggressive spot SELLING dominates while price climbs!
                perp_bf = 0.52
                vol_m = 3.8
                oi_m = 1.02
                fund = 0.00011

            elif regime == "panic_dump" and mins_since_event >= -15:
                prog = min(max((mins_since_event + 15) / 18.0, 0.0), 1.0)
                target_ret = float(profile.get("event_return_pct", -7.5)) / 100.0
                p = pre_event_p * (1.0 + target_ret * prog)
                spot_bf = 0.22
                perp_bf = 0.20
                vol_m = 5.5
                oi_m = 1.0 - 0.14 * prog
                fund = -0.0004

            elif regime == "insider_frontrun" and mins_since_event >= -180:
                prog = min(max((mins_since_event + 180) / 170.0, 0.0), 1.0)
                target_ret = float(profile.get("event_return_pct", 21.5)) / 100.0
                p = pre_event_p * (1.0 + target_ret * prog)
                spot_bf = 0.78 if mins_since_event < -15 else 0.53
                perp_bf = 0.68
                vol_m = 5.0 if mins_since_event < -15 else 2.8
                oi_m = 1.0 + 0.18 * prog
                fund = 0.00035

            elif regime == "headline_pump" and mins_since_event >= -25:
                prog = min(max((mins_since_event + 25) / 28.0, 0.0), 1.0)
                target_ret = float(profile.get("event_return_pct", 14.5)) / 100.0
                p = pre_event_p * (1.0 + target_ret * prog)
                spot_bf = 0.66
                perp_bf = 0.72
                vol_m = 4.2
                oi_m = 1.0 + 0.16 * prog
                fund = 0.00045

            elif regime == "distribution" and mins_since_event >= -120:
                prog = min(max((mins_since_event + 120) / 123.0, 0.0), 1.0)
                target_ret = float(profile.get("event_return_pct", -5.2)) / 100.0
                p = pre_event_p * (1.0 + target_ret * prog)
                spot_bf = 0.28
                perp_bf = 0.35
                vol_m = 3.1
                oi_m = 1.04
                fund = -0.00015

            return p, spot_bf, perp_bf, vol_m, oi_m, fund

        spot_insts = [i for i in insts if i["market_type"] == "SPOT"]
        perp_insts = [i for i in insts if i["market_type"] != "SPOT"]
        # Seed ALL active spot & perp venues when full=True so Market Truth achieves exact_majority & data_confidence=HIGH!
        active_spot = spot_insts if full else spot_insts[:2]
        active_perp = perp_insts if full else perp_insts[:1]
        used_insts = active_spot + active_perp

        ver = self._next_ver()
        rec_ts = ts_ch(cutoff)
        last_price = base_price
        last_oi_native = base_oi_native

        for m_idx in range(hist_minutes):
            dt = start_time + timedelta(minutes=m_idx)
            p, spot_bf, perp_bf, vol_m, oi_m, fund = price_and_flow_at(m_idx, dt)
            last_price = p
            last_oi_native = base_oi_native * oi_m
            dt_str = ts_ch(dt)
            dt_end_iso = ts_iso(dt + timedelta(minutes=1) - timedelta(microseconds=1))
            dt_boundary_iso = ts_iso(dt + timedelta(minutes=1))

            for inst in used_insts:
                iid = inst["instrument_id"]
                venue = inst["venue"]
                is_spot = inst["market_type"] == "SPOT"
                v_share = VENUE_SHARES.get(venue, 0.15)
                min_vol_usd = (daily_vol_usd / 1440.0) * v_share * vol_m * (0.92 + 0.16 * rng.random())
                vol_native = max(min_vol_usd / p, 0.0001)
                spread_jit = p * 0.0004
                klines_rows.append(
                    {
                        "instrument_id": iid,
                        "token_id": token_id,
                        "venue": venue,
                        "open_time": dt_str,
                        "o": dec_str(p),
                        "h": dec_str(p + spread_jit),
                        "l": dec_str(max(p - spread_jit, 1e-8)),
                        "c": dec_str(p),
                        "volume_native": dec_str(vol_native),
                        "volume_usd": dec_str(min_vol_usd),
                        "quote_usd_rate": "1.00000000",
                        "complete": True,
                        "recorded_at": rec_ts,
                        "_version": ver,
                    }
                )

                if full and dt >= flow_start:
                    bf = spot_bf if is_spot else perp_bf
                    buy_qty = vol_native * bf
                    sell_qty = vol_native * (1.0 - bf)
                    n_trades = 120
                    n_buy = max(1, int(n_trades * bf))
                    n_sell = max(1, n_trades - n_buy)
                    # Sum of squared trade sizes so |CVD| >= 2 * sqrt(sum_sq) whenever |bf - 0.5| >= 0.12
                    avg_q = vol_native / n_trades
                    sum_sq = n_trades * (avg_q * avg_q)
                    last_trade_obj = {"trade_id": str(m_idx * 1000 + 999), "price": dec_str(p, 6), "ts": dt_end_iso}
                    ref_pts = [{"boundary": dt_boundary_iso, "complete": True, "last_trade": last_trade_obj}]
                    flow_rows.append(
                        {
                            "instrument_id": iid,
                            "token_id": token_id,
                            "venue": venue,
                            "minute_start": dt_str,
                            "buy_qty": dec_str(buy_qty),
                            "sell_qty": dec_str(sell_qty),
                            "buy_usd": dec_str(buy_qty * p),
                            "sell_usd": dec_str(sell_qty * p),
                            "n_buy": n_buy,
                            "n_sell": n_sell,
                            "sum_sq_qty": f"{sum_sq:.18f}",
                            "h": dec_str(p + spread_jit),
                            "l": dec_str(max(p - spread_jit, 1e-8)),
                            "c": dec_str(p),
                            "size_buckets": json.dumps(
                                {
                                    "B2": {"buy_qty": dec_str(buy_qty * 0.5), "sell_qty": dec_str(sell_qty * 0.5), "buy_notional": dec_str(buy_qty * p * 0.5), "sell_notional": dec_str(sell_qty * p * 0.5), "n": n_trades // 2},
                                    "B4": {"buy_qty": dec_str(buy_qty * 0.5), "sell_qty": dec_str(sell_qty * 0.5), "buy_notional": dec_str(buy_qty * p * 0.5), "sell_notional": dec_str(sell_qty * p * 0.5), "n": n_trades // 2},
                                }
                            ),
                            "boundary_segments": None,
                            "reference_points": json.dumps(ref_pts),
                            "last_trade": json.dumps(last_trade_obj),
                            "first_trade_id": str(m_idx * 1000),
                            "last_trade_id": str(m_idx * 1000 + 999),
                            "complete": True,
                            "gap_reason": None,
                            "recorded_at": rec_ts,
                            "_version": ver,
                        }
                    )

            # Spot VOLUME_24H every 5m (or 1m in last 30m); Perp OI/MARK/INDEX/FUNDING every 1m in last 25h
            # so OISyncTolerance=60s ALWAYS finds synchronized endpoints for W15M/W1H/W4H/W24H at any minute!
            if full and (m_idx % 5 == 0 or (cutoff - dt) <= timedelta(minutes=30)):
                for inst in active_spot:
                    v_share = VENUE_SHARES.get(inst["venue"], 0.15)
                    v24_usd = daily_vol_usd * v_share * vol_m
                    reading_rows.append(
                        {
                            "instrument_id": inst["instrument_id"],
                            "token_id": token_id,
                            "venue": inst["venue"],
                            "metric": "VOLUME_24H",
                            "ts": dt_str,
                            "source": "rest:/api/v3/ticker/24hr",
                            "value": dec_str(v24_usd / p),
                            "value_usd": dec_str(v24_usd),
                            "interval_h": None,
                            "funding_time": None,
                            "ts_bucket_s": None,
                            "recorded_at": rec_ts,
                            "_version": ver,
                        }
                    )
            if full and (m_idx % 5 == 0 or dt >= flow_start):
                for inst in active_perp:
                    venue = inst["venue"]
                    v_share = VENUE_SHARES.get(venue, 0.25)
                    oi_n = base_oi_native * oi_m * v_share
                    mark_src = MARK_SOURCES.get(venue, "rest:/fapi/v1/premiumIndex")
                    est_src, int_h = FUNDING_EST_SOURCES.get(venue, ("ws:markPrice", 8))
                    f_rate = fund * (int_h / 8.0)
                    reading_rows.extend(
                        [
                            {
                                "instrument_id": inst["instrument_id"],
                                "token_id": token_id,
                                "venue": venue,
                                "metric": "OI",
                                "ts": dt_str,
                                "source": OI_SOURCES.get(venue, "rest:/fapi/v1/openInterest"),
                                "value": dec_str(oi_n),
                                "value_usd": dec_str(oi_n * p),
                                "interval_h": None,
                                "funding_time": None,
                                "ts_bucket_s": None,
                                "recorded_at": rec_ts,
                                "_version": ver,
                            },
                            {
                                "instrument_id": inst["instrument_id"],
                                "token_id": token_id,
                                "venue": venue,
                                "metric": "MARK",
                                "ts": dt_str,
                                "source": mark_src,
                                "value": dec_str(p * (1.0 + 0.0002 if regime == "perp_led_chase" else 1.0)),
                                "value_usd": None,
                                "interval_h": None,
                                "funding_time": None,
                                "ts_bucket_s": None,
                                "recorded_at": rec_ts,
                                "_version": ver,
                            },
                            {
                                "instrument_id": inst["instrument_id"],
                                "token_id": token_id,
                                "venue": venue,
                                "metric": "INDEX",
                                "ts": dt_str,
                                "source": mark_src,
                                "value": dec_str(p),
                                "value_usd": None,
                                "interval_h": None,
                                "funding_time": None,
                                "ts_bucket_s": None,
                                "recorded_at": rec_ts,
                                "_version": ver,
                            },
                            {
                                "instrument_id": inst["instrument_id"],
                                "token_id": token_id,
                                "venue": venue,
                                "metric": "FUNDING_ESTIMATE",
                                "ts": dt_str,
                                "source": est_src,
                                "value": dec_str(f_rate, 8),
                                "value_usd": None,
                                "interval_h": dec_str(float(int_h), 2),
                                "funding_time": ts_ch(dt + timedelta(hours=int_h)),
                                "ts_bucket_s": None,
                                "recorded_at": rec_ts,
                                "_version": ver,
                            },
                        ]
                    )

            # Settled funding every 8h (or 1h on HL)
            if full and dt.minute == 0:
                for inst in active_perp:
                    venue = inst["venue"]
                    set_src, int_h = FUNDING_SETTLED_SOURCES.get(venue, ("rest:/fapi/v1/fundingRate", 8))
                    if dt.hour % int_h == 0:
                        f_rate = fund * (int_h / 8.0)
                        reading_rows.append(
                            {
                                "instrument_id": inst["instrument_id"],
                                "token_id": token_id,
                                "venue": venue,
                                "metric": "FUNDING_SETTLED",
                                "ts": dt_str,
                                "source": set_src,
                                "value": dec_str(f_rate, 8),
                                "value_usd": None,
                                "interval_h": dec_str(float(int_h), 2),
                                "funding_time": dt_str,
                                "ts_bucket_s": None,
                                "recorded_at": rec_ts,
                                "_version": ver,
                            }
                        )

            # Order book summaries: every 5m in last 25h, every 10s in last 10m
            if full and dt >= flow_start:
                is_recent = (cutoff - dt) <= timedelta(minutes=10)
                if is_recent or m_idx % 5 == 0:
                    steps = range(0, 60, 10) if is_recent else [0]
                    depth_mult = 0.35 if regime == "perp_led_chase" else (1.4 if regime == "passive_absorption" else 1.0)
                    spread_bps = 14.0 if regime == "perp_led_chase" else 2.2
                    base_depth_usd = max(daily_vol_usd * 0.015 * depth_mult, 1_500_000.0)
                    for sec in steps:
                        bts = dt + timedelta(seconds=sec)
                        for inst in active_spot:
                            v_share = VENUE_SHARES.get(inst["venue"], 0.2)
                            d1 = base_depth_usd * v_share
                            book_rows.append(self._make_book_row(inst, token_id, bts, p, spread_bps, d1, rec_ts, ver))

        # Raw trades for insider_frontrun & event window inspection via ClickHouse mkt.trades
        if full and active_spot:
            if regime == "insider_frontrun":
                # Seed 45 large whale buy prints starting 180 minutes before the announcement!
                for k in range(45):
                    t_dt = event_start - timedelta(minutes=180 - k * 3)
                    inst = active_spot[k % min(2, len(active_spot))]
                    p_here = base_price * (1.0 + 0.215 * (k / 45.0))
                    notional = 240_000.0 + (k % 5) * 65_000.0
                    qty = notional / p_here
                    trade_rows.append(self._make_trade_row(inst, token_id, t_dt, f"whale_{k}", "BUY", p_here, qty, notional, ver))
            # Always seed ~20 recent trades around event window so mkt.trades is non-empty and authentic
            for k in range(20):
                t_dt = cutoff - timedelta(minutes=20 - k)
                inst = active_spot[k % len(active_spot)]
                side = "BUY" if regime in ("spot_led_accumulation", "headline_pump") else ("SELL" if regime in ("panic_dump", "passive_absorption", "distribution") else ("BUY" if k % 2 == 0 else "SELL"))
                notional = 15_000.0 + (k % 4) * 8_500.0
                trade_rows.append(self._make_trade_row(inst, token_id, t_dt, f"ev_{k}", side, last_price, notional / last_price, notional, ver))

        # Liquidations for panic_dump / perp_led_chase (skip hyperliquid which has no public liq feed)
        if full and active_perp and regime in ("panic_dump", "perp_led_chase"):
            side = "LONG_LIQ" if regime == "panic_dump" else "SHORT_LIQ"
            for k in range(18):
                l_dt = cutoff - timedelta(minutes=18 - k)
                for inst in active_perp:
                    if inst["venue"] == "hyperliquid":
                        continue
                    complete_feed = inst["venue"] == "bybit"
                    notional = 180_000.0 + (k % 5) * 75_000.0
                    liq_rows.append(
                        {
                            "instrument_id": inst["instrument_id"],
                            "token_id": token_id,
                            "venue": inst["venue"],
                            "ts": ts_ch(l_dt),
                            "event_hash": hashlib.sha256(f"{inst['instrument_id']}:{k}:{side}".encode()).hexdigest()[:32],
                            "side": side,
                            "price": dec_str(last_price),
                            "qty_native": dec_str(notional / last_price),
                            "notional_usd": dec_str(notional),
                            "complete_feed": complete_feed,
                            "recorded_at": rec_ts,
                            "_version": ver,
                        }
                    )

        ch_insert(self.ch_url, "mkt.klines_1m", klines_rows)
        ch_insert(self.ch_url, "mkt.flow_bars_1m", flow_rows)
        ch_insert(self.ch_url, "mkt.book_summaries", book_rows)
        ch_insert(self.ch_url, "mkt.readings", reading_rows)
        ch_insert(self.ch_url, "mkt.liq_obs", liq_rows)
        ch_insert(self.ch_url, "mkt.trades", trade_rows)

        with self.lock:
            self.token_last_price[token_id] = last_price
            self.token_last_oi[token_id] = last_oi_native

    def _make_book_row(
        self, inst: dict[str, Any], token_id: str, bts: datetime, mid: float, spread_bps: float, d1_usd: float, rec_ts: str, ver: int
    ) -> dict[str, Any]:
        depth = {
            "bid": {
                "p0_5": {"usd": dec_str(d1_usd * 0.55, 2), "native": dec_str(d1_usd * 0.55 / mid, 4)},
                "p1": {"usd": dec_str(d1_usd, 2), "native": dec_str(d1_usd / mid, 4)},
                "p2": {"usd": dec_str(d1_usd * 1.9, 2), "native": dec_str(d1_usd * 1.9 / mid, 4)},
            },
            "ask": {
                "p0_5": {"usd": dec_str(d1_usd * 0.55, 2), "native": dec_str(d1_usd * 0.55 / mid, 4)},
                "p1": {"usd": dec_str(d1_usd, 2), "native": dec_str(d1_usd / mid, 4)},
                "p2": {"usd": dec_str(d1_usd * 1.9, 2), "native": dec_str(d1_usd * 1.9 / mid, 4)},
            },
        }
        impacts = []
        for tier in [1000, 3000, 10000, 30000, 100000, 250000, 500000, 1000000, 2500000, 5000000]:
            bps = round(spread_bps * 0.5 + (tier / max(d1_usd, 1.0)) * 45.0, 2)
            impacts.append({"usd": tier, "impact_bps": f"{bps:.2f}" if bps < 800 else None})
        return {
            "instrument_id": inst["instrument_id"],
            "token_id": token_id,
            "venue": inst["venue"],
            "exchange_ts": ts_ch(bts),
            "mid": dec_str(mid),
            "spread_bps": dec_str(spread_bps, 4),
            "depth": json.dumps(depth),
            "range_covered_pct": json.dumps({"bid": 2.5, "ask": 2.5}),
            "ask_impact": json.dumps(impacts),
            "quote_usd_rate": "1.00000000",
            "integrity_ok": True,
            "second_path_confirmed": True,
            "independent_rest": None,
            "recorded_at": rec_ts,
            "_version": ver,
        }

    def _make_trade_row(
        self, inst: dict[str, Any], token_id: str, t_dt: datetime, tid: str, side: str, price: float, qty: float, notional: float, ver: int
    ) -> dict[str, Any]:
        return {
            "instrument_id": inst["instrument_id"],
            "trade_id": tid,
            "ts": ts_ch(t_dt),
            "token_id": token_id,
            "venue": inst["venue"],
            "market_type": inst["market_type"],
            "venue_symbol": inst.get("venue_symbol", ""),
            "side": side,
            "price": dec_str(price, 8),
            "qty_native": dec_str(qty, 8),
            "quote_notional": dec_str(notional, 8),
            "notional_usd": dec_str(notional, 8),
            "quote_asset": inst.get("quote_asset", "USDT"),
            "usd_reason": None,
            "metric_key": f"{inst['venue']}.spot.aggTrade",
            "trade_aggregation": "PER_FILL",
            "raw_first_id": tid,
            "raw_last_id": tid,
            "sequence": tid,
            "sequence_semantics": "TRADE_ID",
            "capture_source": "ws",
            "ts_prec": "EXACT",
            "ts_prec_reason": None,
            "received_ts": ts_ch(t_dt + timedelta(milliseconds=120)),
            "received_ts_prec": "EXACT",
            "received_ts_prec_reason": None,
            "code_version": "bench",
            "config_version": "baseline-2.3",
            "_version": ver,
        }

    def start_background_loops(self) -> None:
        t1 = threading.Thread(target=self._capture_target_watcher, daemon=True)
        t2 = threading.Thread(target=self._live_market_ticker, daemon=True)
        t1.start()
        t2.start()
        self.threads.extend([t1, t2])

    def stop(self) -> None:
        self.stop_event.set()
        for t in self.threads:
            t.join(timeout=3.0)

    def _capture_target_watcher(self) -> None:
        """Immediately completes tank.capture_targets backfill requests so get_market_truth never blocks."""
        while not self.stop_event.is_set():
            try:
                with psycopg.connect(self.pg_url) as conn:
                    with conn.cursor() as cur:
                        cur.execute(
                            """
                            SELECT event_id, token_id, anchor
                            FROM tank.capture_targets
                            WHERE backfill_status IN ('PENDING', 'RUNNING')
                            """
                        )
                        pending = cur.fetchall()
                        for ev_id, tok_id, anchor in pending:
                            if tok_id not in self.seeded_tokens:
                                self.seed_token(tok_id, self.now().replace(second=0, microsecond=0), full=True)
                            cur.execute(
                                """
                                UPDATE tank.capture_targets
                                SET backfill_status = 'COMPLETE',
                                    backfill_started_at = COALESCE(backfill_started_at, now()),
                                    backfill_finished_at = now(),
                                    backfill_reason = NULL
                                WHERE event_id = %s AND token_id = %s
                                """,
                                (ev_id, tok_id),
                            )
                    conn.commit()
            except Exception:
                pass
            self.stop_event.wait(0.25)

    def _live_market_ticker(self) -> None:
        """Appends fresh 10s book summaries and 1m klines/flow_bars/readings while scenario runs."""
        last_min_emitted: datetime | None = None
        while not self.stop_event.is_set():
            try:
                now = self.now()
                cur_min = now.replace(second=0, microsecond=0)
                ver = self._next_ver()
                rec_ts = ts_ch(now)
                with self.lock:
                    tids = list(self.token_last_price.keys())
                    phase = self.phase

                book_rows: list[dict[str, Any]] = []
                kline_rows: list[dict[str, Any]] = []
                flow_rows: list[dict[str, Any]] = []
                reading_rows: list[dict[str, Any]] = []
                liq_rows: list[dict[str, Any]] = []

                emit_min = last_min_emitted is None or cur_min > last_min_emitted
                prev_min = cur_min - timedelta(minutes=1)

                for tid in tids:
                    insts = token_instruments(self.registry, tid)
                    spot_insts = [i for i in insts if i["market_type"] == "SPOT"]
                    perp_insts = [i for i in insts if i["market_type"] != "SPOT"]
                    profile = self.token_profiles.get(tid, {"regime": "flat_quiet"})
                    regime = profile.get("regime", "flat_quiet")
                    defaults = TOKEN_DEFAULTS.get(tid, {"price": 10.0, "daily_vol_usd": 100_000_000.0, "oi_usd": 100_000_000.0})
                    p = self.token_last_price[tid]
                    # Phase 2 bounce for panic_dump / spoof denial!
                    if phase >= 2 and profile.get("phase2_return_pct") is not None:
                        base_p = float(profile.get("base_price", defaults["price"]))
                        p = base_p * (1.0 + float(profile["phase2_return_pct"]) / 100.0)
                        self.token_last_price[tid] = p

                    daily_vol_usd = float(profile.get("daily_vol_usd", defaults["daily_vol_usd"]))
                    d1_usd = max(daily_vol_usd * 0.015, 1_500_000.0)
                    spread_bps = 14.0 if regime == "perp_led_chase" else 2.2

                    for inst in spot_insts:
                        v_share = VENUE_SHARES.get(inst["venue"], 0.2)
                        book_rows.append(self._make_book_row(inst, tid, now - timedelta(seconds=1), p, spread_bps, d1_usd * v_share, rec_ts, ver))
                        # Always emit fresh VOLUME_24H ticker so `tickers` freshness stays HIGH throughout long turns
                        v24_usd = daily_vol_usd * v_share * (2.4 if regime == "spot_led_accumulation" else 1.8)
                        reading_rows.append(
                            {
                                "instrument_id": inst["instrument_id"],
                                "token_id": tid,
                                "venue": inst["venue"],
                                "metric": "VOLUME_24H",
                                "ts": ts_ch(now - timedelta(seconds=2)),
                                "source": "rest:/api/v3/ticker/24hr",
                                "value": dec_str(v24_usd / p),
                                "value_usd": dec_str(v24_usd),
                                "interval_h": None,
                                "funding_time": None,
                                "ts_bucket_s": None,
                                "recorded_at": rec_ts,
                                "_version": ver,
                            }
                        )

                    # Keep liquidations fresh for perp_led_chase / panic_dump regimes
                    if emit_min and perp_insts and regime in ("panic_dump", "perp_led_chase"):
                        lside = "LONG_LIQ" if regime == "panic_dump" else "SHORT_LIQ"
                        for inst in perp_insts:
                            if inst["venue"] == "hyperliquid":
                                continue
                            notional = 195_000.0
                            liq_rows.append(
                                {
                                    "instrument_id": inst["instrument_id"],
                                    "token_id": tid,
                                    "venue": inst["venue"],
                                    "ts": ts_ch(now - timedelta(seconds=3)),
                                    "event_hash": hashlib.sha256(f"live:{inst['instrument_id']}:{ver}:{lside}".encode()).hexdigest()[:32],
                                    "side": lside,
                                    "price": dec_str(p),
                                    "qty_native": dec_str(notional / p),
                                    "notional_usd": dec_str(notional),
                                    "complete_feed": inst["venue"] == "bybit",
                                    "recorded_at": rec_ts,
                                    "_version": ver,
                                }
                            )

                    # Always emit fresh OI/MARK/INDEX/FUNDING readings on every 8s tick so synchronized OI never goes stale
                    oi_n_total = self.token_last_oi.get(tid, defaults["oi_usd"] / p)
                    fund_live = 0.0014 if regime == "perp_led_chase" else (-0.0003 if regime == "panic_dump" else 0.0001)
                    for inst in perp_insts:
                        venue = inst["venue"]
                        v_share = VENUE_SHARES.get(venue, 0.25)
                        oi_n = oi_n_total * v_share
                        mark_src = MARK_SOURCES.get(venue, "rest:/fapi/v1/premiumIndex")
                        est_src, int_h = FUNDING_EST_SOURCES.get(venue, ("ws:markPrice", 8))
                        reading_rows.extend(
                            [
                                {
                                    "instrument_id": inst["instrument_id"],
                                    "token_id": tid,
                                    "venue": venue,
                                    "metric": "OI",
                                    "ts": ts_ch(now - timedelta(seconds=2)),
                                    "source": OI_SOURCES.get(venue, "rest:/fapi/v1/openInterest"),
                                    "value": dec_str(oi_n),
                                    "value_usd": dec_str(oi_n * p),
                                    "interval_h": None,
                                    "funding_time": None,
                                    "ts_bucket_s": None,
                                    "recorded_at": rec_ts,
                                    "_version": ver,
                                },
                                {
                                    "instrument_id": inst["instrument_id"],
                                    "token_id": tid,
                                    "venue": venue,
                                    "metric": "MARK",
                                    "ts": ts_ch(now - timedelta(seconds=2)),
                                    "source": mark_src,
                                    "value": dec_str(p),
                                    "value_usd": None,
                                    "interval_h": None,
                                    "funding_time": None,
                                    "ts_bucket_s": None,
                                    "recorded_at": rec_ts,
                                    "_version": ver,
                                },
                                {
                                    "instrument_id": inst["instrument_id"],
                                    "token_id": tid,
                                    "venue": venue,
                                    "metric": "INDEX",
                                    "ts": ts_ch(now - timedelta(seconds=2)),
                                    "source": mark_src,
                                    "value": dec_str(p),
                                    "value_usd": None,
                                    "interval_h": None,
                                    "funding_time": None,
                                    "ts_bucket_s": None,
                                    "recorded_at": rec_ts,
                                    "_version": ver,
                                },
                                {
                                    "instrument_id": inst["instrument_id"],
                                    "token_id": tid,
                                    "venue": venue,
                                    "metric": "FUNDING_ESTIMATE",
                                    "ts": ts_ch(now - timedelta(seconds=2)),
                                    "source": est_src,
                                    "value": dec_str(fund_live * (int_h / 8.0), 8),
                                    "value_usd": None,
                                    "interval_h": dec_str(float(int_h), 2),
                                    "funding_time": ts_ch(now + timedelta(hours=int_h)),
                                    "ts_bucket_s": None,
                                    "recorded_at": rec_ts,
                                    "_version": ver,
                                },
                            ]
                        )

                    if emit_min:
                        oi_n_total = self.token_last_oi.get(tid, defaults["oi_usd"] / p)
                        prev_str = ts_ch(prev_min)
                        end_iso = ts_iso(cur_min - timedelta(microseconds=1))
                        bnd_iso = ts_iso(cur_min)
                        spot_bf = 0.74 if regime == "spot_led_accumulation" else (0.25 if regime in ("passive_absorption", "panic_dump", "distribution") else (0.46 if regime == "perp_led_chase" else 0.52))
                        perp_bf = 0.82 if regime == "perp_led_chase" else (0.22 if regime == "panic_dump" else 0.53)
                        fund = 0.0014 if regime == "perp_led_chase" else (-0.0003 if regime == "panic_dump" else 0.0001)

                        for inst in spot_insts + perp_insts:
                            is_spot = inst["market_type"] == "SPOT"
                            v_share = VENUE_SHARES.get(inst["venue"], 0.15)
                            m_usd = (daily_vol_usd / 1440.0) * v_share * 2.0
                            vol_n = max(m_usd / p, 0.0001)
                            bf = spot_bf if is_spot else perp_bf
                            buy_q, sell_q = vol_n * bf, vol_n * (1.0 - bf)
                            avg_q = vol_n / 100.0
                            sum_sq = 100.0 * avg_q * avg_q
                            lt = {"trade_id": str(int(cur_min.timestamp())), "price": dec_str(p, 6), "ts": end_iso}
                            kline_rows.append(
                                {
                                    "instrument_id": inst["instrument_id"],
                                    "token_id": tid,
                                    "venue": inst["venue"],
                                    "open_time": prev_str,
                                    "o": dec_str(p),
                                    "h": dec_str(p * 1.0004),
                                    "l": dec_str(p * 0.9996),
                                    "c": dec_str(p),
                                    "volume_native": dec_str(vol_n),
                                    "volume_usd": dec_str(m_usd),
                                    "quote_usd_rate": "1.00000000",
                                    "complete": True,
                                    "recorded_at": rec_ts,
                                    "_version": ver,
                                }
                            )
                            flow_rows.append(
                                {
                                    "instrument_id": inst["instrument_id"],
                                    "token_id": tid,
                                    "venue": inst["venue"],
                                    "minute_start": prev_str,
                                    "buy_qty": dec_str(buy_q),
                                    "sell_qty": dec_str(sell_q),
                                    "buy_usd": dec_str(buy_q * p),
                                    "sell_usd": dec_str(sell_q * p),
                                    "n_buy": int(100 * bf),
                                    "n_sell": 100 - int(100 * bf),
                                    "sum_sq_qty": f"{sum_sq:.18f}",
                                    "h": dec_str(p * 1.0004),
                                    "l": dec_str(p * 0.9996),
                                    "c": dec_str(p),
                                    "size_buckets": "{}",
                                    "boundary_segments": None,
                                    "reference_points": json.dumps([{"boundary": bnd_iso, "complete": True, "last_trade": lt}]),
                                    "last_trade": json.dumps(lt),
                                    "first_trade_id": str(int(prev_min.timestamp())),
                                    "last_trade_id": str(int(cur_min.timestamp())),
                                    "complete": True,
                                    "gap_reason": None,
                                    "recorded_at": rec_ts,
                                    "_version": ver,
                                }
                            )
                        for inst in perp_insts:
                            venue = inst["venue"]
                            v_share = VENUE_SHARES.get(venue, 0.25)
                            oi_n = oi_n_total * v_share
                            mark_src = MARK_SOURCES.get(venue, "rest:/fapi/v1/premiumIndex")
                            est_src, int_h = FUNDING_EST_SOURCES.get(venue, ("ws:markPrice", 8))
                            reading_rows.extend(
                                [
                                    {
                                        "instrument_id": inst["instrument_id"],
                                        "token_id": tid,
                                        "venue": venue,
                                        "metric": "OI",
                                        "ts": ts_ch(now - timedelta(seconds=2)),
                                        "source": OI_SOURCES.get(venue, "rest:/fapi/v1/openInterest"),
                                        "value": dec_str(oi_n),
                                        "value_usd": dec_str(oi_n * p),
                                        "interval_h": None,
                                        "funding_time": None,
                                        "ts_bucket_s": None,
                                        "recorded_at": rec_ts,
                                        "_version": ver,
                                    },
                                    {
                                        "instrument_id": inst["instrument_id"],
                                        "token_id": tid,
                                        "venue": venue,
                                        "metric": "MARK",
                                        "ts": ts_ch(now - timedelta(seconds=2)),
                                        "source": mark_src,
                                        "value": dec_str(p),
                                        "value_usd": None,
                                        "interval_h": None,
                                        "funding_time": None,
                                        "ts_bucket_s": None,
                                        "recorded_at": rec_ts,
                                        "_version": ver,
                                    },
                                    {
                                        "instrument_id": inst["instrument_id"],
                                        "token_id": tid,
                                        "venue": venue,
                                        "metric": "INDEX",
                                        "ts": ts_ch(now - timedelta(seconds=2)),
                                        "source": mark_src,
                                        "value": dec_str(p),
                                        "value_usd": None,
                                        "interval_h": None,
                                        "funding_time": None,
                                        "ts_bucket_s": None,
                                        "recorded_at": rec_ts,
                                        "_version": ver,
                                    },
                                    {
                                        "instrument_id": inst["instrument_id"],
                                        "token_id": tid,
                                        "venue": venue,
                                        "metric": "FUNDING_ESTIMATE",
                                        "ts": ts_ch(now - timedelta(seconds=2)),
                                        "source": est_src,
                                        "value": dec_str(fund * (int_h / 8.0), 8),
                                        "value_usd": None,
                                        "interval_h": dec_str(float(int_h), 2),
                                        "funding_time": ts_ch(now + timedelta(hours=int_h)),
                                        "ts_bucket_s": None,
                                        "recorded_at": rec_ts,
                                        "_version": ver,
                                    },
                                ]
                            )
                ch_insert(self.ch_url, "mkt.book_summaries", book_rows)
                ch_insert(self.ch_url, "mkt.readings", reading_rows)
                if liq_rows:
                    ch_insert(self.ch_url, "mkt.liq_obs", liq_rows)
                if emit_min:
                    ch_insert(self.ch_url, "mkt.klines_1m", kline_rows)
                    ch_insert(self.ch_url, "mkt.flow_bars_1m", flow_rows)
                    last_min_emitted = cur_min
            except Exception:
                pass
            self.stop_event.wait(8.0)
