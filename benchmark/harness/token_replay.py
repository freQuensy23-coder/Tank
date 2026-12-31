#!/usr/bin/env python3
"""Let an invented token trade like a real one did.

    token_replay.py fetch      reads the market of TRUMP around the launch of MELANIA and keeps it in benchmark/bin/names

On 19 January 2025 at 21:13:09 UTC Melania Trump announced a second token of the family. A case of the pack `names`
tells the same story with other people. Its first token follows the real minutes of TRUMP: the times are moved to the
day of the run, the price is scaled, amounts of tokens are scaled the other way, and dollar amounts stay as they were.
The mirror case, where the second token helps the first, follows a calm rising stretch of the same day.
"""

import argparse
import concurrent.futures
import gzip
import json
import re
import threading
from collections import defaultdict
from datetime import UTC, datetime, timedelta
from typing import Any

import httpx
import yaml
from market_seeder import MarketWorld, ch_insert, ts_ch, ts_iso
from real_market import CANDLES, MINUTE, ROOT, Row, Web, binance_trades, flow, turnover

STORE = ROOT / "bin" / "names" / "market.jsonl.gz"
POST = datetime(2025, 1, 19, 21, 13, 9, tzinfo=UTC)
BEFORE_H, AFTER_H, FLOW_BEFORE_H, FLOW_AFTER_H = 36, 3, 8.3, 1.25
SYMBOLS = {"binance": "TRUMPUSDT", "bybit": "TRUMPUSDT", "okx": "TRUMP-USDT"}
PRICES = {"o", "h", "l", "c", "price"}
AMOUNTS = {"volume_native", "buy_qty", "sell_qty", "qty_native"}
WRITTEN = re.compile(r"\d{4}-\d\d-\d\d[ T]\d\d:\d\d:\d\d\.\d{6}Z?")


def markets(token_id: str) -> list[Row]:
    """Name the markets of the token."""
    made = []
    for venue, symbol in SYMBOLS.items():
        for kind, short in (("SPOT", "spot"), ("PERP_LINEAR", "perp_linear")):
            name = f"{symbol}-SWAP" if venue == "okx" and kind != "SPOT" else symbol
            made.append(
                {
                    "instrument_id": f"{venue}:{short}:{name}",
                    "token_id": token_id,
                    "venue": venue,
                    "market_type": kind,
                    "venue_symbol": name,
                }
            )
    return made


def fetch() -> None:
    """Read the real market once."""
    web, rows = Web(), []
    cfg_dir = ROOT / "tank" / "config" if (ROOT / "tank" / "config").exists() else ROOT.parent / "config"
    thresholds = yaml.safe_load((cfg_dir / "thresholds.yaml").read_text(encoding="utf-8"))
    moment = int(POST.timestamp() * 1000)
    start, end = ((moment + int(h * 3_600_000)) // MINUTE * MINUTE for h in (-BEFORE_H, AFTER_H))
    with concurrent.futures.ThreadPoolExecutor(6) as pool:
        for part in pool.map(lambda i: list(CANDLES[i["venue"]](web, i, start, end)), markets("TRUMP")):
            rows += part
    rows += list(turnover(rows))
    begin, until = ((moment + int(h * 3_600_000)) // MINUTE * MINUTE for h in (-FLOW_BEFORE_H, FLOW_AFTER_H))
    spot = markets("TRUMP")[0]
    rows += list(
        flow(spot, binance_trades(web, spot, begin, until), begin, until, thresholds["size_buckets_usd"])
    )
    rows.sort(key=lambda one: one[1])
    STORE.parent.mkdir(parents=True, exist_ok=True)
    part = STORE.with_suffix(".part")
    with gzip.open(part, "wt", encoding="utf-8", compresslevel=5) as out:
        for row in rows:
            out.write(json.dumps(row, separators=(",", ":")) + "\n")
    part.rename(STORE)
    print(len(rows), "rows,", web.asked, "questions")


def moved(text: str, by: timedelta) -> str:
    """Move every time inside a text."""

    def one(found: re.Match[str]) -> str:
        at = datetime.fromisoformat(found[0].replace(" ", "T").removesuffix("Z") + "+00:00") + by
        return ts_iso(at) if found[0].endswith("Z") else ts_ch(at)

    return WRITTEN.sub(one, text)


def scaled(value: Any, factor: float) -> Any:
    """Multiply a number that is written as text."""
    return value if value is None else f"{float(value) * factor:.10f}"


def renamed(symbol: str, ticker: str) -> str:
    """Put the ticker of the case into the name of a market."""
    return symbol.replace("TRUMP", ticker)


def retold(row: Row, table: str, by: timedelta, scale: float, token_id: str) -> Row:
    """Turn a row of the real token into one of the invented token."""
    told = dict(row, token_id=token_id, instrument_id=renamed(row["instrument_id"], token_id.split(":")[1]))
    for name, value in row.items():
        if name in PRICES:
            told[name] = scaled(value, scale)
        elif name in AMOUNTS:
            told[name] = scaled(value, 1 / scale)
        elif name == "sum_sq_qty":
            told[name] = scaled(value, 1 / scale**2)
        elif name == "value" and table == "mkt.readings" and not row["metric"].startswith("FUNDING"):
            told[name] = scaled(value, scale if row["metric"] in ("MARK", "INDEX") else 1 / scale)
        elif name in ("size_buckets", "reference_points", "last_trade") and value:
            told[name] = json.dumps(inside(json.loads(value), by, scale))
        elif isinstance(value, str) and WRITTEN.fullmatch(value):
            told[name] = moved(value, by)
    return told


def inside(value: Any, by: timedelta, scale: float) -> Any:
    """Do the same inside a JSON column."""
    if isinstance(value, list):
        return [inside(one, by, scale) for one in value]
    if not isinstance(value, dict):
        return moved(value, by) if isinstance(value, str) else value
    return {
        k: scaled(v, scale)
        if k in PRICES and v
        else scaled(v, 1 / scale)
        if k in AMOUNTS
        else inside(v, by, scale)
        for k, v in value.items()
    }


class TokenReplay(MarketWorld):
    """Add the invented token with real minutes to the synthetic market of the stand."""

    def __init__(self, *args: Any, news_at: float, **kwargs: Any) -> None:
        super().__init__(*args, **kwargs)
        given = self.spec["replayed_token"]
        self.replayed, self.scale = given["token_id"], float(given["scale"])
        posted = datetime.fromtimestamp(news_at, UTC) - timedelta(seconds=given["news_after_post_s"])
        self.by = posted - datetime.fromisoformat(given["real_moment"])
        self.later: list[tuple[str, float, Row]] = []

    def seed_token(self, token_id: str, cutoff: datetime, full: bool = True) -> None:
        """Leave the replayed token to its real minutes."""
        if token_id != self.replayed:
            super().seed_token(token_id, cutoff, full)

    def seed_initial_market(self) -> list[dict[str, str]]:
        """Load what is known at the start and keep the rest for its time."""
        active = super().seed_initial_market()
        now, ready = self.now().timestamp(), defaultdict(list)
        with gzip.open(STORE, "rt", encoding="utf-8") as lines:
            for line in lines:
                table, at, row = json.loads(line)
                at += self.by.total_seconds()
                told = retold(row, table, self.by, self.scale, self.replayed)
                if at <= now:
                    ready[table].append(told)
                else:
                    self.later.append((table, at, told))
        for table, rows in ready.items():
            ch_insert(self.ch_url, table, rows)
        return active

    def _live_market_ticker(self) -> None:
        """Tick the synthetic market and add the replayed rows whose time has come."""
        threading.Thread(target=self.release, daemon=True).start()
        super()._live_market_ticker()

    def release(self) -> None:
        """Add the replayed rows as the clock goes on."""
        while not self.stop_event.wait(3.0):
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
                    print(f"[token replay] {table}: {error}", flush=True)


def main() -> None:
    """Fetch the real market."""
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    parser.add_argument("command", choices=("fetch",))
    parser.parse_args()
    fetch()


if __name__ == "__main__":
    main()
