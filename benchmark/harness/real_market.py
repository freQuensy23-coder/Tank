#!/usr/bin/env python3
"""Give a replayed case the real market of its day.

    real_market.py fetch [CASE ...]    reads candles, trades, open interest and funding from the public interfaces of
                                       the exchanges and keeps them in benchmark/bin/real/market

Binance, Bybit, OKX and Coinbase still answer for past days. Kraken and Hyperliquid do not, so their markets are absent.
Single trades with the side of the aggressor are read from the spot market of Binance only. Its futures give the bought
and sold amount of a minute, without single trades, so those minutes are marked as not complete. Flow of the other
venues is absent. Nothing is estimated.
"""

import argparse
import bisect
import concurrent.futures
import gzip
import json
import threading
import time
from collections import defaultdict
from collections.abc import Callable, Iterator
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Any

import httpx
import yaml
from market_seeder import MarketWorld, ch_insert, token_instruments, ts_ch, ts_iso

ROOT = Path(__file__).resolve().parent.parent
STORE = ROOT / "bin" / "real" / "market"
CASES = ROOT / "scenarios" / "real"
MINUTE = 60_000
HISTORY_H = 8.5 * 24
SHORT_H = 27
AFTER_H = 1.5
LARGE = {"bitcoin:BTC", "ethereum:ETH"}
FLOW_HOURS = 25.5
LARGE_FLOW_HOURS = 2.0
RAW_TRADES_H = 1.0
PAUSE = {
    "fapi.binance.com": 0.5,
    "data-api.binance.vision": 0.06,
    "api.bybit.com": 0.12,
    "www.okx.com": 0.13,
    "api.exchange.coinbase.com": 0.16,
}
Row = dict[str, Any]


class Web:
    """Ask public interfaces politely: one pace per host, and patience when a host asks for it."""

    def __init__(self) -> None:
        self.client = httpx.Client(
            timeout=25.0, headers={"User-Agent": "Mozilla/5.0"}, limits=httpx.Limits(max_connections=24)
        )
        self.locks: dict[str, threading.Lock] = defaultdict(threading.Lock)
        self.ready: dict[str, float] = defaultdict(float)
        self.asked = 0

    def get(self, url: str, **params: Any) -> Any:
        """Read one JSON answer."""
        host = httpx.URL(url).host
        for attempt in range(7):
            with self.locks[host]:
                wait = self.ready[host] - time.monotonic()
                self.ready[host] = max(time.monotonic(), self.ready[host]) + PAUSE.get(host, 0.2)
            if wait > 0:
                time.sleep(wait)
            try:
                answer = self.client.get(url, params=params)
            except httpx.HTTPError:
                time.sleep(1.5 * (attempt + 1))
                continue
            self.asked += 1
            if answer.status_code in (418, 429) or answer.status_code >= 500:
                time.sleep(float(answer.headers.get("Retry-After") or 0) + 4 * (attempt + 1))
                continue
            if answer.status_code >= 400:
                return None
            return answer.json()
        return None


def candle(inst: Row, open_ms: int, prices: list[str], native: str, quote: str) -> tuple[str, float, Row]:
    """Make a row of klines_1m, known one minute after its opening."""
    opened = datetime.fromtimestamp(open_ms / 1000, UTC)
    row = {
        "instrument_id": inst["instrument_id"],
        "token_id": inst["token_id"],
        "venue": inst["venue"],
        "open_time": ts_ch(opened),
        **dict(zip("ohlc", prices, strict=True)),
        "volume_native": native,
        "volume_usd": quote,
        "quote_usd_rate": "1",
        "complete": True,
        "recorded_at": ts_ch(opened + timedelta(seconds=61)),
        "_version": 1,
    }
    return "mkt.klines_1m", open_ms / 1000 + 60, row


def totals(inst: Row, k: list[Any]) -> tuple[str, float, Row]:
    """Make a minute of flow from the totals of a candle; the single trades behind it are not known."""
    opened = datetime.fromtimestamp(k[0] / 1000, UTC)
    row = {"instrument_id": inst["instrument_id"], "token_id": inst["token_id"], "venue": inst["venue"]}
    row |= {"minute_start": ts_ch(opened), "buy_qty": k[9], "sell_qty": f"{float(k[5]) - float(k[9]):.8f}"}
    row |= {
        "buy_usd": k[10],
        "sell_usd": f"{float(k[7]) - float(k[10]):.8f}",
        "n_buy": 0,
        "n_sell": 0,
        "sum_sq_qty": "0",
    }
    row |= {
        "h": k[2],
        "l": k[3],
        "c": k[4],
        "size_buckets": None,
        "boundary_segments": None,
        "reference_points": None,
    }
    row |= {"last_trade": None, "first_trade_id": None, "last_trade_id": None, "complete": False}
    row |= {
        "gap_reason": "ONLY_TOTALS_OF_THE_CANDLE",
        "recorded_at": ts_ch(opened + timedelta(seconds=61)),
        "_version": 1,
    }
    return "mkt.flow_bars_1m", k[0] / 1000 + 61, row


def reading(
    inst: Row, metric: str, at_ms: int, source: str, value: str, **more: Any
) -> tuple[str, float, Row]:
    """Make a row of readings."""
    at = datetime.fromtimestamp(at_ms / 1000, UTC)
    row = {
        "instrument_id": inst["instrument_id"],
        "token_id": inst["token_id"],
        "venue": inst["venue"],
        "metric": metric,
    }
    row |= {
        "ts": ts_ch(at),
        "source": source,
        "value": value,
        "value_usd": None,
        "interval_h": None,
        "funding_time": None,
    }
    row |= {"ts_bucket_s": None, "recorded_at": ts_ch(at), "_version": 1}
    return "mkt.readings", at_ms / 1000, row | more


def spans(start: int, end: int, step: int) -> Iterator[tuple[int, int]]:
    """Cut a period into pieces."""
    while start < end:
        yield start, min(start + step, end)
        start += step


def binance_candles(web: Web, inst: Row, start: int, end: int) -> Iterator[tuple[str, float, Row]]:
    """Read candles of Binance, and mark and index prices of its futures."""
    spot = inst["market_type"] == "SPOT"
    base = "https://data-api.binance.vision/api/v3" if spot else "https://fapi.binance.com/fapi/v1"
    symbol = inst["venue_symbol"]
    for a, b in spans(start, end, 1000 * MINUTE):
        for k in (
            web.get(f"{base}/klines", symbol=symbol, interval="1m", startTime=a, endTime=b - 1, limit=1000)
            or []
        ):
            yield candle(inst, k[0], k[1:5], k[5], k[7])
            if not spot and k[0] >= end - int((SHORT_H + AFTER_H) * 60) * MINUTE:
                yield totals(inst, k)
    if spot:
        return
    recent = max(start, end - int((SHORT_H + AFTER_H) * 60) * MINUTE)
    for metric, path, name in (("MARK", "markPriceKlines", "symbol"), ("INDEX", "indexPriceKlines", "pair")):
        for a, b in spans(recent, end, 1000 * MINUTE):
            for k in (
                web.get(
                    f"{base}/{path}", **{name: symbol}, interval="1m", startTime=a, endTime=b - 1, limit=1000
                )
                or []
            ):
                yield reading(inst, metric, k[0] + MINUTE, "rest:/fapi/v1/premiumIndex", k[4])
    for a, b in spans(recent, end, 500 * 5 * MINUTE):
        url = "https://fapi.binance.com/futures/data/openInterestHist"
        for o in web.get(url, symbol=symbol, period="5m", startTime=a, endTime=b, limit=500) or []:
            yield reading(
                inst,
                "OI",
                int(o["timestamp"]),
                "rest:/fapi/v1/openInterest",
                o["sumOpenInterest"],
                value_usd=o["sumOpenInterestValue"],
            )
    paid = web.get(f"{base}/fundingRate", symbol=symbol, startTime=start, endTime=end, limit=1000) or []
    yield from settled(
        inst, [(int(f["fundingTime"]), f["fundingRate"]) for f in paid], "rest:/fapi/v1/fundingRate"
    )


def settled(inst: Row, paid: list[tuple[int, str]], source: str) -> Iterator[tuple[str, float, Row]]:
    """Make rows of paid funding with the hours between two payments."""
    paid.sort()
    for n, (at, rate) in enumerate(paid):
        near = paid[n - 1][0] if n else (paid[1][0] if len(paid) > 1 else at + 8 * 3_600_000)
        hours = max(1, round(abs(at - near) / 3_600_000))
        yield reading(
            inst,
            "FUNDING_SETTLED",
            at,
            source,
            rate,
            interval_h=str(hours),
            funding_time=ts_ch(datetime.fromtimestamp(at / 1000, UTC)),
        )


def bybit_candles(web: Web, inst: Row, start: int, end: int) -> Iterator[tuple[str, float, Row]]:
    """Read candles, open interest and funding of Bybit."""
    category = "spot" if inst["market_type"] == "SPOT" else "linear"
    base, symbol = "https://api.bybit.com/v5/market", inst["venue_symbol"]

    def rows(path: str, **params: Any) -> list[Any]:
        answer = web.get(f"{base}/{path}", category=category, symbol=symbol, **params) or {}
        return (answer.get("result") or {}).get("list") or []

    for a, b in spans(start, end, 1000 * MINUTE):
        for k in rows("kline", interval="1", start=a, end=b - 1, limit=1000):
            yield candle(inst, int(k[0]), k[1:5], k[5], k[6])
    if category == "spot":
        return
    recent = max(start, end - int((SHORT_H + AFTER_H) * 60) * MINUTE)
    for a, b in spans(recent, end, 200 * 5 * MINUTE):
        for o in rows("open-interest", intervalTime="5min", startTime=a, endTime=b, limit=200):
            yield reading(inst, "OI", int(o["timestamp"]), "rest:/v5/market/open-interest", o["openInterest"])
    paid = [
        (int(f["fundingRateTimestamp"]), f["fundingRate"])
        for f in rows("funding/history", startTime=start, endTime=end, limit=200)
    ]
    yield from settled(inst, paid, "rest:/v5/market/funding/history")


def okx_candles(web: Web, inst: Row, start: int, end: int) -> Iterator[tuple[str, float, Row]]:
    """Read candles of OKX; a contract counts in its native amount."""
    base, spot = "https://www.okx.com/api/v5/market/history-candles", inst["market_type"] == "SPOT"
    for a, b in spans(max(start, end - int((SHORT_H + AFTER_H) * 60) * MINUTE), end, 300 * MINUTE):
        answer = web.get(base, instId=inst["venue_symbol"], bar="1m", after=b, before=a - 1, limit=300) or {}
        for k in answer.get("data") or []:
            yield candle(inst, int(k[0]), k[1:5], k[5] if spot else k[6], k[7])


def coinbase_candles(web: Web, inst: Row, start: int, end: int) -> Iterator[tuple[str, float, Row]]:
    """Read candles of Coinbase."""
    url = f"https://api.exchange.coinbase.com/products/{inst['venue_symbol']}/candles"
    for a, b in spans(start, end, 300 * MINUTE):
        limits = {
            "start": ts_iso(datetime.fromtimestamp(a / 1000, UTC)),
            "end": ts_iso(datetime.fromtimestamp((b - MINUTE) / 1000, UTC)),
        }
        for at, low, high, opened, closed, volume in web.get(url, granularity=60, **limits) or []:
            quote = f"{volume * (high + low) / 2:.6f}"
            yield candle(inst, at * 1000, [str(opened), str(high), str(low), str(closed)], str(volume), quote)


CANDLES: dict[str, Callable[[Web, Row, int, int], Iterator[tuple[str, float, Row]]]] = {
    "binance": binance_candles,
    "bybit": bybit_candles,
    "okx": okx_candles,
    "coinbase": coinbase_candles,
}


def binance_trades(web: Web, inst: Row, start: int, end: int) -> list[Row]:
    """Read every aggregated spot trade of a period; pieces of ten minutes are read side by side."""
    base = "https://data-api.binance.vision/api/v3"

    def piece(span: tuple[int, int]) -> list[Row]:
        a, b = span
        found = web.get(
            f"{base}/aggTrades", symbol=inst["venue_symbol"], startTime=a, endTime=b - 1, limit=1000
        )
        if found is None:
            raise RuntimeError(f"No trades of {inst['instrument_id']} at {a}")
        while len(found) % 1000 == 0 and found and found[-1]["T"] < b - 1:
            more = web.get(
                f"{base}/aggTrades", symbol=inst["venue_symbol"], fromId=found[-1]["a"] + 1, limit=1000
            )
            if more is None:
                raise RuntimeError(f"No trades of {inst['instrument_id']} after {found[-1]['a']}")
            found += more
            if len(more) < 1000:
                break
        return [t for t in found if a <= t["T"] < b]

    with concurrent.futures.ThreadPoolExecutor(6) as pool:
        return [t for part in pool.map(piece, spans(start, end, 10 * MINUTE)) for t in part]


def flow(
    inst: Row, trades: list[Row], start: int, end: int, limits: list[float]
) -> Iterator[tuple[str, float, Row]]:
    """Add the trades up to minutes."""
    minutes: dict[int, list[Row]] = defaultdict(list)
    for trade in trades:
        minutes[trade["T"] // MINUTE].append(trade)
    last: Row | None = None
    for minute in range(start // MINUTE, end // MINUTE):
        inside = minutes.get(minute, [])
        opened = datetime.fromtimestamp(minute * 60, UTC)
        sums, counts, squares = defaultdict(float), defaultdict(int), 0.0
        sizes: dict[str, Row] = {}
        for trade in inside:
            price, amount = float(trade["p"]), float(trade["q"])
            side = "sell" if trade["m"] else "buy"
            sums[f"{side}_qty"] += amount
            sums[f"{side}_usd"] += amount * price
            counts[side] += 1
            squares += amount * amount
            name = f"B{bisect.bisect_right(limits, amount * price) + 1}"
            bucket = sizes.setdefault(
                name, {"buy_qty": 0.0, "sell_qty": 0.0, "buy_notional": 0.0, "sell_notional": 0.0, "n": 0}
            )
            bucket[f"{side}_qty"] += amount
            bucket[f"{side}_notional"] += amount * price
            bucket["n"] += 1
        if inside:
            newest = inside[-1]
            last = {
                "trade_id": str(newest["a"]),
                "price": newest["p"],
                "ts": ts_iso(datetime.fromtimestamp(newest["T"] / 1000, UTC)),
            }
        prices = [float(t["p"]) for t in inside]
        texts = {k: {n: (v if n == "n" else f"{v:.8f}") for n, v in b.items()} for k, b in sizes.items()}
        yield (
            "mkt.flow_bars_1m",
            minute * 60 + 61,
            {
                "instrument_id": inst["instrument_id"],
                "token_id": inst["token_id"],
                "venue": inst["venue"],
                "minute_start": ts_ch(opened),
                **{
                    f"{side}_{what}": f"{sums[f'{side}_{what}']:.8f}"
                    for side in ("buy", "sell")
                    for what in ("qty", "usd")
                },
                "n_buy": counts["buy"],
                "n_sell": counts["sell"],
                "sum_sq_qty": f"{squares:.12f}",
                "h": str(max(prices)) if prices else None,
                "l": str(min(prices)) if prices else None,
                "c": inside[-1]["p"] if inside else None,
                "size_buckets": json.dumps(texts),
                "boundary_segments": None,
                "reference_points": json.dumps(
                    [
                        {
                            "boundary": ts_iso(opened + timedelta(minutes=1)),
                            "complete": True,
                            "last_trade": last,
                        }
                    ]
                )
                if last
                else None,
                "last_trade": json.dumps(last) if inside else None,
                "first_trade_id": str(inside[0]["a"]) if inside else None,
                "last_trade_id": str(inside[-1]["a"]) if inside else None,
                "complete": True,
                "gap_reason": None,
                "recorded_at": ts_ch(opened + timedelta(seconds=61)),
                "_version": 1,
            },
        )


def prints(inst: Row, trades: list[Row], start: int) -> Iterator[tuple[str, float, Row]]:
    """Keep the single trades around the news."""
    for trade in trades:
        if trade["T"] < start:
            continue
        at = datetime.fromtimestamp(trade["T"] / 1000, UTC)
        worth = f"{float(trade['p']) * float(trade['q']):.8f}"
        row = {
            "instrument_id": inst["instrument_id"],
            "trade_id": str(trade["a"]),
            "ts": ts_ch(at),
            "token_id": inst["token_id"],
        }
        row |= {
            "venue": inst["venue"],
            "market_type": inst["market_type"],
            "venue_symbol": inst["venue_symbol"],
        }
        row |= {
            "side": "SELL" if trade["m"] else "BUY",
            "price": trade["p"],
            "qty_native": trade["q"],
            "quote_notional": worth,
        }
        row |= {
            "notional_usd": worth,
            "quote_asset": "USDT",
            "usd_reason": None,
            "metric_key": "binance.aggTrade",
        }
        row |= {
            "trade_aggregation": "PER_FILL",
            "raw_first_id": str(trade["f"]),
            "raw_last_id": str(trade["l"]),
            "sequence": str(trade["a"]),
        }
        row |= {
            "sequence_semantics": "TRADE_ID",
            "capture_source": "rest",
            "ts_prec": "EXACT",
            "ts_prec_reason": None,
            "received_ts": ts_ch(at),
        }
        row |= {
            "received_ts_prec": "EXACT",
            "received_ts_prec_reason": None,
            "code_version": "public",
            "config_version": "public",
            "_version": 1,
        }
        yield "mkt.trades", trade["T"] / 1000, row


def turnover(rows: list[tuple[str, float, Row]]) -> Iterator[tuple[str, float, Row]]:
    """Add the trailing volume of 24 hours of every spot market, once in five minutes, from its own candles."""
    markets: dict[str, list[tuple[float, Row]]] = defaultdict(list)
    for table, at, row in rows:
        if table == "mkt.klines_1m" and ":spot:" in row["instrument_id"]:
            markets[row["instrument_id"]].append((at, row))
    for series in markets.values():
        series.sort(key=lambda one: one[0])
        native = usd = 0.0
        first = 0
        for at, row in series:
            native += float(row["volume_native"])
            usd += float(row["volume_usd"])
            while series[first][0] <= at - 86400:
                native -= float(series[first][1]["volume_native"])
                usd -= float(series[first][1]["volume_usd"])
                first += 1
            if first and at % 300 == 0:
                yield reading(
                    row,
                    "VOLUME_24H",
                    int(at * 1000),
                    "rest:/api/v3/ticker/24hr",
                    f"{native:.8f}",
                    value_usd=f"{usd:.8f}",
                )


def fetch(case: Row, registry: Row, thresholds: Row) -> None:
    """Read the market of one case and keep it."""
    target = STORE / f"{case['scenario_id']}.jsonl.gz"
    if target.exists():
        print(f"{case['scenario_id']}: already here", flush=True)
        return
    web, began = Web(), time.monotonic()
    news = datetime.fromisoformat(case["live"]["cutoff"])
    end = int((news + timedelta(hours=AFTER_H)).timestamp() * 1000) // MINUTE * MINUTE
    start = int((news - timedelta(hours=HISTORY_H)).timestamp() * 1000) // MINUTE * MINUTE
    tokens = list(dict.fromkeys(["bitcoin:BTC", "ethereum:ETH", *case["active_tokens"]]))
    markets = [i for t in tokens for i in token_instruments(registry, t) if i["venue"] in CANDLES]
    rows: list[tuple[str, float, Row]] = []
    with concurrent.futures.ThreadPoolExecutor(8) as pool:
        for part in pool.map(lambda i: list(CANDLES[i["venue"]](web, i, start, end)), markets):
            rows += part
    rows += list(turnover(rows))
    moment = int(news.timestamp() * 1000)
    for inst in markets:
        if (
            inst["venue"] != "binance"
            or inst["market_type"] != "SPOT"
            or inst["token_id"] not in case["active_tokens"]
        ):
            continue
        hours = LARGE_FLOW_HOURS if inst["token_id"] in LARGE else FLOW_HOURS
        begin = (moment - int(hours * 3_600_000)) // MINUTE * MINUTE
        until = min(end, moment + 45 * MINUTE)
        trades = binance_trades(web, inst, begin, until)
        rows += list(flow(inst, trades, begin, until, thresholds["size_buckets_usd"]))
        if inst["token_id"] not in LARGE:
            rows += list(prints(inst, trades, moment - int(RAW_TRADES_H * 3_600_000)))
    rows.sort(key=lambda one: one[1])
    STORE.mkdir(parents=True, exist_ok=True)
    part_file = target.with_suffix(".part")
    with gzip.open(part_file, "wt", encoding="utf-8", compresslevel=5) as out:
        for table, at, row in rows:
            out.write(json.dumps([table, at, row], separators=(",", ":")) + "\n")
    part_file.rename(target)
    kinds: dict[str, int] = defaultdict(int)
    for table, _, _ in rows:
        kinds[table] += 1
    size = target.stat().st_size / 1e6
    print(
        f"{case['scenario_id']}: {dict(kinds)}, {web.asked} questions, {time.monotonic() - began:.0f} s, {size:.0f} MB",
        flush=True,
    )


class RealMarket(MarketWorld):
    """Put the kept market into the database: at once what was known, and the rest as the clock of the world goes on."""

    def __init__(self, *args: Any, **kwargs: Any) -> None:
        super().__init__(*args, **kwargs)
        self.later: list[tuple[str, float, Row]] = []

    def seed_token(self, token_id: str, cutoff: datetime, full: bool = True) -> None:
        """Invent nothing for a token that the case does not hold."""

    def seed_initial_market(self) -> list[dict[str, str]]:
        """Load everything known at the present of the world and name the markets that have data."""
        now = self.now().timestamp()
        ready: dict[str, list[Row]] = defaultdict(list)
        with gzip.open(STORE / f"{self.spec['scenario_id']}.jsonl.gz", "rt", encoding="utf-8") as lines:
            for line in lines:
                table, at, row = json.loads(line)
                if at <= now:
                    ready[table].append(row)
                else:
                    self.later.append((table, at, row))
        for table, rows in ready.items():
            ch_insert(self.ch_url, table, rows)
        seen = {row["instrument_id"] for row in ready["mkt.klines_1m"]}
        return [
            {
                "instrument_id": i["instrument_id"],
                "token_id": i["token_id"],
                "venue": i["venue"],
                "market_type": i["market_type"],
            }
            for i in self.registry["instruments"]
            if i["instrument_id"] in seen
        ]

    def _live_market_ticker(self) -> None:
        """Add the rows whose time has come."""
        while not self.stop_event.wait(4.0):
            now = self.now().timestamp()
            count = next((n for n, (_, at, _) in enumerate(self.later) if at > now), len(self.later))
            due, self.later = self.later[:count], self.later[count:]
            tables: dict[str, list[Row]] = defaultdict(list)
            for table, _, row in due:
                tables[table].append(row)
            for table, rows in tables.items():
                try:
                    ch_insert(self.ch_url, table, rows)
                except (httpx.HTTPError, RuntimeError) as error:
                    print(f"[real market] {table}: {error}", flush=True)


def main() -> None:
    """Fetch the market of the given cases, or of all."""
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    parser.add_argument("command", choices=("fetch",))
    parser.add_argument("cases", nargs="*")
    args = parser.parse_args()
    cfg_dir = ROOT / "tank" / "config" if (ROOT / "tank" / "config").exists() else ROOT.parent / "config"
    registry = yaml.safe_load((cfg_dir / "registry.yaml").read_text(encoding="utf-8"))
    thresholds = yaml.safe_load((cfg_dir / "thresholds.yaml").read_text(encoding="utf-8"))
    for path in sorted(CASES.glob("R*.json")):
        if not args.cases or any(path.name.startswith(name) for name in args.cases):
            fetch(json.loads(path.read_text(encoding="utf-8")), registry, thresholds)


if __name__ == "__main__":
    main()
