import argparse
import csv
import hashlib
import json
import math
import random
from datetime import UTC, datetime, timedelta
from decimal import Decimal
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[2]
MINUTE, SECOND = timedelta(minutes=1), timedelta(seconds=1)
HISTORY = timedelta(days=9)
FLOW = timedelta(hours=30)
CONFIG = ("thresholds", "semantics", "dependency_map", "sources")
AMOUNTS = (1_000, 3_000, 10_000, 30_000, 100_000, 250_000, 500_000, 1_000_000, 2_500_000, 5_000_000)
TETHER = Decimal("0.9997")
INTEREST = {
    "binance": "binance.usdm.openInterest",
    "bybit": "bybit.linear.open-interest",
    "okx": "okx.swap.open-interest",
    "hyperliquid": "hyperliquid.perp.ctx",
}
RATES = {
    "binance": "binance.usdm.funding",
    "bybit": "bybit.linear.funding",
    "okx": "okx.swap.funding",
    "hyperliquid": "hyperliquid.perp.funding",
}
SPOT = ("binance:spot:{0}USDT", "coinbase:spot:{0}-USD", "okx:spot:{0}-USDT")
PERP = ("binance:perp_linear:{0}USDT", "bybit:perp_linear:{0}USDT", "okx:perp_linear:{0}-USDT-SWAP")
SPOT_SHARES, PERP_SHARES = (1, 0.25, 0.4, 0.3, 0.1), (2.5, 1.1, 0.8, 0.5)
MORE_SPOT = ("bybit:spot:{0}USDT", "kraken:spot:{0}/USD")
MORE_PERP = ("hyperliquid:perp_linear:{0}",)
DOLLARS = ("-USD", "/USD")


def shown(at):
    return at.strftime("%Y-%m-%dT%H:%M:%S.%f") + "Z"


def text(value, places):
    return f"{value:.{places}f}"


def config():
    documents = {
        name: yaml.safe_load((ROOT / "config" / f"{name}.yaml").read_text()) for name in (*CONFIG, "registry")
    }
    return documents.pop("registry"), documents


def candles(path):
    found = {}
    with open(path, newline="") as file:
        for pair, at, *values in csv.reader(file):
            start = datetime.fromtimestamp(int(at), UTC)
            found.setdefault(pair, {})[start] = tuple(float(value) for value in values)
    return found


class Market:
    def __init__(self, candles, seed, end, start, complete=False, depth=1, moves=()):
        self.candles, self.chance, self.end = candles, random.Random(seed), end
        self.complete, self.depth, self.rows = complete, depth, []
        self.moves = [(start + first * MINUTE, start + last * MINUTE, *move) for first, last, *move in moves]

    def planted(self, at):
        shift, lean = 0, None
        for first, last, drift, leaning in self.moves:
            shift += drift * max(0, (min(at, last) - first) / MINUTE)
            lean = leaning if first <= at < last else lean
        return math.exp(shift), lean

    def add(self, series, known, **row):
        self.rows.append({"series": series, "known_at": shown(known), "row": row})

    def minutes(self, symbol, instrument, scale):
        chance = random.Random(hashlib.sha256(f"{instrument}{scale}".encode()).digest())
        at = (self.end - HISTORY).replace(minute=0, second=0, microsecond=0)
        while at < self.end:
            opened, high, low, closed, volume = self.candles[symbol + "USDT"][at]
            corners = [opened, low, high, closed] if closed >= opened else [opened, high, low, closed]
            weights = [chance.expovariate(1) for _ in range(30)]
            for n in range(30):
                first, last = (path(corners, (n + part) / 30) for part in (0, 1))
                yield at + n * MINUTE, first, last, volume * weights[n] / sum(weights) * scale
            at += 30 * MINUTE

    def bars(self, token, symbol, instrument, scale, places, flow):
        venue = instrument.split(":")[0]
        rate = Decimal(1) if instrument.endswith(DOLLARS) else TETHER
        common = {"instrument_id": instrument, "token_id": token, "venue": venue}
        closes = {}
        for at, first, last, volume in self.minutes(symbol, instrument, scale):
            if at + MINUTE > self.end:
                break
            shift = self.chance.uniform(-0.0002, 0.0002)
            (before, lean), (after, _) = self.planted(at), self.planted(at + MINUTE)
            first, last = first * (1 + shift) * before, last * (1 + shift) * after
            native = text(volume, 2)
            closing = text(last, places)
            prices = {
                "o": text(first, places),
                "h": text(max(first, last) * 1.0002, places),
                "l": text(min(first, last) * 0.9998, places),
                "c": closing,
            }
            known = at + 62 * SECOND
            usd = str(Decimal(native) * Decimal(closing) * rate)
            self.add(
                "KLINE",
                known,
                **common,
                open_time=shown(at),
                **prices,
                volume_native=native,
                volume_usd=usd,
                quote_usd_rate=str(rate),
                complete=True,
            )
            closes[at] = last
            if flow and at >= self.end - FLOW:
                self.flow(common, at, first, last, volume, places, rate, known, lean)
        return closes

    def flow(self, common, at, first, last, volume, places, rate, known, lean):
        chance, pieces, whole = self.chance, [], empty()
        lean = lean or min(max(0.5 + (last / first - 1) * 60, 0.1), 0.9)
        trades = []
        for start, end in ((0, 23), (23, 60)):
            share = volume * (end - start) / 60
            buy = Decimal(text(share * min(max(chance.gauss(lean, 0.12), 0.02), 0.98), 2))
            sell = Decimal(text(share, 2)) - buy
            price = Decimal(text(first + (last - first) * end / 60, places))
            piece = empty()
            fill(piece, buy, sell, price * rate, chance)
            join(whole, piece)
            trades.append(trade(at + (end - 1) * SECOND, price, buy, len(trades) + 1))
            pieces.append(segment(at + start * SECOND, at + end * SECOND, piece, known - SECOND))
        point = {"boundary": shown(at + 23 * SECOND), "complete": True, "observed_at": shown(known - SECOND)}
        numbers = {
            name: str(whole[name]) for name in ("buy_qty", "sell_qty", "buy_usd", "sell_usd", "sum_sq_qty")
        }
        self.add(
            "FLOW_BAR",
            known,
            **common,
            minute_start=shown(at),
            **numbers,
            n_buy=whole["n_buy"],
            n_sell=whole["n_sell"],
            h=text(max(first, last) * 1.0002, places),
            l=text(min(first, last) * 0.9998, places),
            c=trades[-1]["price"],
            size_buckets=json.dumps(sizes(whole)),
            boundary_segments=json.dumps(pieces),
            reference_points=json.dumps([{**point, "last_trade": trades[0]}]),
            last_trade=json.dumps(trades[-1]),
            first_trade_id="1",
            last_trade_id="2",
            complete=True,
            gap_reason=None,
        )

    def books(self, token, instrument, closes, places):
        chance, base = self.chance, chance_base(instrument) * self.depth
        rate = Decimal(1) if instrument.endswith(DOLLARS) else TETHER
        for minute in range(26 * 60, 0, -1):
            at = self.end - minute * MINUTE + 55 * SECOND
            price = closes[(at - MINUTE).replace(second=0, microsecond=0)]
            middle, half = Decimal(text(price, places + 1)), chance.uniform(0.5, 4)
            depth = {}
            for side in ("bid", "ask"):
                size = base * chance.uniform(0.7, 1.3)
                depth[side] = {
                    name: {"usd": repr(size * part), "native": repr(size * part / price)}
                    for name, part in (("p0_5", 0.45), ("p1", 1.0), ("p2", 1.9))
                }
            whole = size * 1.9
            steps = [
                {"usd": usd, "impact_bps": repr(half + usd / whole * 100) if usd < whole else None}
                for usd in AMOUNTS
            ]
            check = {
                "source": "PUBLIC_REST",
                "ts": shown(at),
                "received_ts": shown(at + SECOND),
                "mid": str(middle),
                "spread_bps": repr(half * 2),
            }
            self.add(
                "BOOK",
                at + SECOND,
                instrument_id=instrument,
                token_id=token,
                venue=instrument.split(":")[0],
                exchange_ts=shown(at),
                mid=str(middle),
                spread_bps=repr(half * 2),
                depth=json.dumps(depth),
                range_covered_pct=json.dumps({"bid": "2.5", "ask": "2.5"}),
                ask_impact=json.dumps(steps),
                quote_usd_rate=str(rate),
                integrity_ok=True,
                second_path_confirmed=True,
                independent_rest=json.dumps(check),
            )

    def reading(self, token, instrument, metric, at, source, value, **more):
        self.add(
            "READING",
            at + SECOND,
            instrument_id=instrument,
            token_id=token,
            venue=instrument.split(":")[0],
            metric=metric,
            ts=shown(at),
            source=source,
            value=value,
            **more,
        )

    def derivatives(self, token, instrument, closes, places):
        chance, venue = self.chance, instrument.split(":")[0]
        interest, source = 2e7 * chance.uniform(0.8, 1.2), "rest:" + INTEREST[venue]
        at, funding = self.end - HISTORY + timedelta(hours=2, seconds=7), "rest:" + RATES[venue]
        while at < self.end:
            interest *= math.exp(chance.gauss(0, 0.001))
            price = closes[(at - 2 * MINUTE).replace(second=0, microsecond=0)]
            mark, native = text(price * (1 + chance.gauss(0, 0.0004)), places), text(interest, 1)
            usd = str(Decimal(native) * Decimal(mark))
            self.reading(token, instrument, "OI", at, source, native, value_usd=usd)
            self.reading(token, instrument, "MARK", at, source, mark)
            self.reading(token, instrument, "INDEX", at, source, text(price, places))
            at += 5 * MINUTE if at < self.end - timedelta(hours=27) else MINUTE
        at = self.end.replace(hour=0, minute=0) - timedelta(days=30)
        while at < self.end:
            rate = text(chance.gauss(0.00008, 0.0001), 8)
            self.reading(token, instrument, "FUNDING_SETTLED", at, funding, rate, interval_h="8")
            at += timedelta(hours=8)
        for minute in range(480, 0, -1):
            rate = text(chance.gauss(0.0001, 0.00001), 8)
            at = self.end - minute * MINUTE + 11 * SECOND
            self.reading(token, instrument, "FUNDING_ESTIMATE", at, funding, rate, interval_h="8")
        self.volumes(token, instrument, f"{RATES[venue].rpartition('.')[0]}.ticker", closes)

    def volumes(self, token, instrument, key, closes):
        for minute in range(960, 0, -4):
            at = self.end - minute * MINUTE + 20 * SECOND
            total = text(3e7 * self.chance.uniform(0.9, 1.1), 1)
            dollars = {}
            if not instrument.startswith("okx"):
                price = closes[(at - 2 * MINUTE).replace(second=0, microsecond=0)]
                dollars["value_usd"] = text(float(total) * price, 2)
            self.reading(token, instrument, "VOLUME_24H", at, "rest:" + key, total, **dollars)

    def liquidations(self, token, instrument, closes, places):
        for n in range(40):
            at = self.end - timedelta(seconds=self.chance.uniform(60, 86400))
            price = Decimal(text(closes[(at - MINUTE).replace(second=0, microsecond=0)], places))
            size = Decimal(text(self.chance.expovariate(1 / 4000), 1))
            self.add(
                "LIQUIDATION",
                at + SECOND,
                instrument_id=instrument,
                token_id=token,
                venue=instrument.split(":")[0],
                ts=shown(at),
                event_hash=f"{instrument}:{n}",
                side=self.chance.choice(("LONG_LIQ", "SHORT_LIQ")),
                price=str(price),
                qty_native=str(size),
                notional_usd=str(size * price),
                complete_feed=instrument.startswith("bybit"),
            )

    def token(self, token, symbol, places):
        spot, perp = SPOT, PERP
        if self.complete:
            spot, perp = SPOT + MORE_SPOT, PERP + MORE_PERP
        for template, share in zip(spot, SPOT_SHARES, strict=False):
            instrument = template.format(symbol)
            closes = self.bars(token, symbol, instrument, share, places, True)
            self.books(token, instrument, closes, places)
            self.volumes(token, instrument, f"{instrument.split(':')[0]}.spot.ticker", closes)
        for template, share in zip(perp, PERP_SHARES, strict=False):
            instrument = template.format(symbol)
            closes = self.bars(token, symbol, instrument, share, places, True)
            self.derivatives(token, instrument, closes, places)
            if not self.complete:
                self.liquidations(token, instrument, closes, places)


def chance_base(instrument):
    return {"binance": 900_000, "coinbase": 420_000}.get(instrument.split(":")[0], 260_000)


def path(corners, part):
    place = min(part * 3, 2.999999)
    left = int(place)
    return corners[left] + (corners[left + 1] - corners[left]) * (place - left)


def empty():
    numbers = dict.fromkeys(("buy_qty", "sell_qty", "buy_usd", "sell_usd", "sum_sq_qty"), Decimal(0))
    names = ("buy_qty", "sell_qty", "buy_notional", "sell_notional")
    return (
        numbers
        | {"n_buy": 0, "n_sell": 0}
        | {"sizes": {f"B{n}": dict.fromkeys(names, Decimal(0)) | {"n": 0} for n in range(1, 6)}}
    )


def fill(piece, buy, sell, price, chance):
    for side, quantity in (("buy", buy), ("sell", sell)):
        left = quantity
        for name, part in (
            ("B1", 0.05),
            ("B2", 0.2),
            ("B3", 0.3),
            ("B4", chance.uniform(0.1, 0.4)),
            ("B5", 1),
        ):
            size = (
                left if name == "B5" else min(left, (quantity * Decimal(str(part))).quantize(Decimal("0.01")))
            )
            left -= size
            bucket = piece["sizes"][name]
            bucket[side + "_qty"] += size
            bucket[side + "_notional"] += size * price
            bucket["n"] += 1
            piece["sum_sq_qty"] += size * size
            piece["n_" + side] += 1
        piece[side + "_qty"] += quantity
        piece[side + "_usd"] += quantity * price


def join(whole, piece):
    for name, value in piece.items():
        if name != "sizes":
            whole[name] += value
    for bucket, values in piece["sizes"].items():
        for name, value in values.items():
            whole["sizes"][bucket][name] += value


def sizes(piece):
    return {
        bucket: {name: value if name == "n" else str(value) for name, value in values.items()}
        for bucket, values in piece["sizes"].items()
    }


def segment(start, end, piece, known):
    return {
        "start": shown(start),
        "end": shown(end),
        "complete": True,
        "observed_at": shown(known),
        "buy_qty": str(piece["buy_qty"]),
        "sell_qty": str(piece["sell_qty"]),
        "sum_sq_qty": str(piece["sum_sq_qty"]),
        "buy_notional": str(piece["buy_usd"]),
        "sell_notional": str(piece["sell_usd"]),
        "n_buy": piece["n_buy"],
        "n_sell": piece["n_sell"],
        "size_buckets": sizes(piece),
        "coverage_reason": None,
    }


def trade(at, price, quantity, number):
    return {
        "trade_id": str(number),
        "ts": shown(at),
        "price": str(price),
        "qty_native": str(quantity),
        "side": "buy",
    }


def thinned(market, end):
    keep = []
    for entry in market:
        row = entry["row"]
        if entry["known_at"] > shown(end):
            continue
        old = entry["series"] == "KLINE" and row["open_time"] < shown(end - timedelta(days=8))
        if old and row["instrument_id"].split(":")[0] == "okx":
            continue
        keep.append(entry)
    return keep


def supply(token, end, known):
    before = end - timedelta(hours=3)
    chains = [
        {"ts": shown(before - timedelta(days=day)), "supply_usd": str(1_500_000_000 - day * 4_000_000)}
        for day in range(9, -1, -1)
    ]
    unlocks = [
        {
            "date": (end + timedelta(days=day)).strftime("%Y-%m-%dT00:00:00Z"),
            "date_prec": "BUCKET(1d)",
            "qty": quantity,
            "label": label,
            "kind": "POTENTIAL_SUPPLY",
            "sale_inferred": False,
        }
        for day, label, quantity in (
            (1, "Team", "1000000.0"),
            (6, "Investors", "2500000.0"),
            (12, "Fund", "500000.0"),
        )
    ]
    rows = [
        {"kind": "CHAIN_LIQUIDITY", "chain": "Ethereum", "payload": {"series": chains}},
        {
            "kind": "UNLOCKS",
            "payload": {"unlocks": unlocks, "inference_limits": ["POTENTIAL_SUPPLY_IS_NOT_A_SALE"]},
        },
        {
            "kind": "WALLET_FLOWS",
            "available": False,
            "reason": "ETHERSCAN_API_KEY_UNCONFIGURED",
            "payload": {},
        },
    ]
    at = shown(known)
    return [{"known_at": at, "row": {"token_id": token, "ts": at, **row}} for row in rows]


def items(path, wanted, known):
    found = {}
    for line in Path(path).read_text().splitlines():
        row = json.loads(line)
        if row["url"] in wanted:
            found[row["url"]] = row
    result = []
    for number, (url, at) in enumerate(zip(wanted, known, strict=True), 1):
        row = found[url]
        meta = {
            "source_class": row["source_class"],
            "source_name": row["source_name"],
            "author": row["author"],
        }
        published = row["published_at"] and row["published_at"] <= shown(at)
        result.append(
            {
                "ref": f"i{number}",
                "known_at": shown(at),
                "source_id": row["source_id"],
                "external_id": row["external_id"],
                "feed": row["feed"],
                "url": url,
                "title": row["title"],
                "body": row["text"],
                "meta": meta,
                "observed_at": shown(at),
                "published_at": row["published_at"] if published else None,
                "published_precision": "EXACT" if published else None,
            }
        )
    return result


def main():
    from scripts import CASES

    parser = argparse.ArgumentParser(
        description="Build comparison cases from stored news and stored candles."
    )
    parser.add_argument("candles", help="CSV: pair, start of the half hour, open, high, low, close, volume")
    parser.add_argument("items", help="the raw index of the supplementary captures")
    parser.add_argument("folder", type=Path)
    options = parser.parse_args()
    registry, documents = config()
    prices = candles(options.candles)
    options.folder.mkdir(parents=True, exist_ok=True)
    for name, given in CASES.items():
        start, end = given["start"], given["market_end"]
        market = Market(prices, name, end, start, **given.get("planted", {}))
        for token, symbol, places in given["tokens"]:
            market.token(token, symbol, places)
        market.moves = []
        for token, symbol, places in (("bitcoin:BTC", "BTC", 2), ("ethereum:ETH", "ETH", 2)):
            market.bars(token, symbol, SPOT[0].format(symbol), 1, places, False)
        case = {
            "version": 1,
            "case_id": name,
            "cutoff": shown(given.get("cutoff", end)),
            "quiet_after": shown(given["quiet_after"]) if "quiet_after" in given else None,
            "registry": registry,
            "config": documents,
            "sheets": given["sheets"],
            "items": items(options.items, given["news"], [start + at for at in given["seen"]]),
            "market": thinned(market.rows, end),
            "supply": [
                row for token, *_ in given["tokens"] for row in supply(token, end, start - 90 * MINUTE)
            ],
            "steps": [{**step, "at": shown(start + step["at"])} for step in given["steps"]],
        }
        target = options.folder / f"{name}.json"
        target.write_text(json.dumps(case, ensure_ascii=False, separators=(",", ":")))
        print(target, len(case["market"]), target.stat().st_size)


if __name__ == "__main__":
    main()
