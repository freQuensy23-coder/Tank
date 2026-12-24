import gzip
import json
import random
from datetime import timedelta
from decimal import Decimal

import cases_capture_rows_projection as project
from record import ROOT

from tank.market import normalize
from tank.market.books import OrderBook
from tank.market.flow import FlowAccumulator
from tank.util import iso, parse_time

HOME = "capture/internal"
RECORDS = f"{HOME}/normalize/testdata/golden/records.jsonl.gz"
SUMMARIES = f"{HOME}/books/testdata/golden/summaries.jsonl.gz"
BARS = f"{HOME}/flow/testdata/golden/bars.jsonl.gz"
TICKERS = f"{HOME}/points/testdata/golden/tickers.jsonl.gz"
FRAMES = f"{HOME}/parity/testdata/golden/frames.jsonl.gz"

TS = 1781654400000
RATE = "0.9995"
SAMPLE = 40
STATS_RATE = "0.99878"


def load(path):
    return json.loads(gzip.decompress((ROOT / path).read_bytes()))


def parsed(raw):
    return json.loads(raw, parse_float=Decimal)


def instrument(venue, market="SPOT", **known):
    return {
        "instrument_id": f"{venue}:{market.lower()}:ABC",
        "token_id": "test:ABC",
        "venue": venue,
        "market_type": market,
        "venue_symbol": "ABCUSDT",
        "quote_asset": "USDT",
        "quote_usd_rate": "1.00001",
        "contract_multiplier": "2",
        **known,
    }


def without(found, *fields):
    return {name: value for name, value in found.items() if name not in fields}


def kline(instrument, raw, now, samples):
    normalize.QUOTE_USD_HISTORY.clear()
    if samples:
        normalize.remember_quote_usd("USDT", samples)
    try:
        return project.kline(normalize.kline(instrument, parsed(raw), now=now))
    finally:
        normalize.QUOTE_USD_HISTORY.clear()


def oi(instrument, raw, options):
    return project.oi(normalize.oi(instrument, parsed(raw), **options))


def next_funding(instrument, raw):
    venue = instrument["venue"]
    found = raw.get("fundingTime") if venue == "okx" else raw.get("nextFundingTime")
    if venue == "binance" and found is None:
        found = raw.get("T")
    return found if found and int(found) else None


def funding(instrument, raw, kind, interval_h, received_ts):
    values = parsed(raw)
    row = normalize.funding(instrument, values, kind=kind, interval_h=interval_h, received_ts=received_ts)
    return project.funding(row, funding_time=next_funding(instrument, values))


def liquidation(instrument, raw):
    return project.liquidation(normalize.liquidation(instrument, parsed(raw)))


def summary(instrument, bids, asks, ts):
    book = OrderBook(instrument)
    book.snapshot(bids, asks, sequence=1, ts=ts)
    multiplier = Decimal(instrument["contract_multiplier"] or 1) if instrument["venue"] == "okx" else 1
    held = sorted((Decimal(price), Decimal(size) * multiplier) for price, size in asks if Decimal(size))
    return project.book(book.summary(received_ts=ts), asks=held)


def covered(accumulator, key):
    minute = parse_time(key[1])
    ranges = accumulator.bars[key]["_coverage"]
    return accumulator.covered(minute, minute + timedelta(minutes=1), ranges)


def flow_bars(instrument, steps):
    accumulator, name = FlowAccumulator(), instrument["instrument_id"]
    for step in steps:
        kind, *values = step
        if kind == "trade":
            accumulator.add(normalize.trade(instrument, parsed(values[0])))
        elif kind == "prove":
            start, end, complete, reason = values
            accumulator.prove_range(name, start, end, complete=complete, source="GOLDEN", reason=reason)
        elif kind == "empty":
            accumulator.empty_minute(instrument, values[0])
        elif kind == "boundary":
            accumulator.register_boundaries(name, values)
        elif kind == "gap":
            accumulator.mark_gap(name, *values)
        elif kind == "reference":
            boundary, trade_id, price, ts = values
            accumulator.references[(name, boundary)] = {
                "boundary": boundary,
                "last_trade": {"trade_id": trade_id, "price": price, "ts": ts},
                "complete": True,
                "coverage_reason": None,
                "source": "GOLDEN_REST",
                "observed_at": project.OBSERVED,
            }
    return [
        project.flow_bar(accumulator.record(key, complete=covered(accumulator, key)))
        for key in sorted(accumulator.bars)
    ]


def appended(found, key, row):
    rows = found.setdefault(key, [])
    if not rows or rows[-1] != row:
        rows.append(row)


def frame_rows(fixture):
    recorded, found = load(f"scripts/capture/goldens/{fixture}.json.gz"), {}
    for item in recorded["rows"]:
        row = item["row"]
        if item["collection"] == "mkt.book_summaries":
            appended(found, f"book|{row['instrument_id']}|{row['exchange_ts']}", project.book(row))
        elif item["collection"] == "mkt.oi_obs":
            appended(found, f"oi|{row['instrument_id']}|{row['ts']}", project.oi(row, "ws"))
        elif item["collection"] == "mkt.funding_obs":
            value = without(project.funding(row, "ws"), "funding_time")
            appended(found, f"funding|{row['kind']}|{row['instrument_id']}|{row['as_of']}", value)
        elif item["collection"] == "mkt.tickers_24h":
            for value in project.marks(row):
                appended(found, f"{value['metric']}|{row['instrument_id']}|{row['ts']}", value)
        else:
            raise ValueError(item["collection"])
    return {"rows": found, "bars": [project.flow_bar(bar) for bar in recorded["bars"]]}


def frame_cases():
    for path in sorted((ROOT / "capture/testdata/frames").glob("*.jsonl.gz")):
        fixture = path.name.removesuffix(".jsonl.gz")
        yield FRAMES, fixture, frame_rows, [fixture]


def rest_rows(venue, url, body):
    data = parsed(body)
    if venue in ("okx", "bybit"):
        data = data["data"] if venue == "okx" else data["result"]
        return data["list"] if venue == "bybit" else data
    if venue == "kraken" and "/OHLC" in url:
        return next(value for name, value in data["result"].items() if name != "last")
    if venue == "hyperliquid" and isinstance(data[0], dict) and "universe" in data[0]:
        coins = [coin["name"] for coin in data[0]["universe"]]
        return [data[1][coins.index("ONDO")], data[1][coins.index("ZRO")]]
    return data if isinstance(data, list) else [data]


def sampled(rows):
    return rows if len(rows) <= SAMPLE else rows[: SAMPLE // 2] + rows[-SAMPLE // 2 :]


def recorded_rest():
    for path in sorted((ROOT / "capture/testdata/rest").glob("*.json.gz")):
        found = load(path.relative_to(ROOT))
        recorded_at, wanted = found["recorded_at"], []
        for value in found["instruments"]:
            venue, _, symbol = value["instrument_id"].split(":", 2)
            known = {"venue": venue, "venue_symbol": symbol, "quote_asset": value.get("quote_asset") or "USD"}
            if known["quote_asset"] == "USDT":
                known["quote_usd_rate"] = RATE
            wanted.append({**value, **known})
        for number, exchange in enumerate(found["exchanges"]):
            request = json.dumps([exchange["params"], exchange["json"]]) + exchange["url"]
            named = [i for i in wanted if i["venue_symbol"] in request]
            if exchange["status"] == 200 and "stats" not in exchange["url"]:
                yield path.name.removesuffix(".json.gz"), number, exchange, (named or wanted)[0], recorded_at


def rest_kind(exchange):
    request = exchange["url"] + str((exchange["json"] or {}).get("type"))
    kinds = {
        "candleSnapshot": kline,
        "candles": kline,
        "kline": kline,
        "OHLC": kline,
        "fundingHistory": funding,
        "fundingRate": funding,
        "funding-rate": funding,
        "funding/history": funding,
        "openInterest": oi,
        "open-interest": oi,
        "premiumIndex": "estimate",
        "tickers": "estimate",
        "metaAndAssetCtxs": "estimate",
    }
    return next((kind for name, kind in kinds.items() if name in request), None)


def rest_cases():
    for fixture, number, exchange, market, now in recorded_rest():
        kind = rest_kind(exchange)
        if kind is None or fixture == "bybit-spot" and kind == "estimate":
            continue
        rows = sampled(rest_rows(market["venue"], exchange["url"], exchange["body"]))
        for index, row in enumerate(rows):
            raw, name = project.text(row), f"{fixture}-{number}-{index}"
            if kind is kline:
                samples = [[iso(parse_time(now) - timedelta(minutes=1, seconds=30)), "0.99878"]]
                yield RECORDS, f"kline-{name}", kline, [market, raw, now, samples if index % 2 else []]
            elif kind is oi:
                yield RECORDS, f"oi-{name}", oi, [market, raw, {"mark": "0.4561", "mark_ts": now}]
            elif kind is funding:
                current = exchange["url"].endswith("funding-rate")
                label = "CURRENT_ESTIMATE" if current else "SETTLED"
                yield RECORDS, f"funding-{name}", funding, [market, raw, label, "8", now]
            else:
                yield RECORDS, f"estimate-{name}", funding, [market, raw, "CURRENT_ESTIMATE", "4", now]
                if market["venue"] == "hyperliquid":
                    options = {"mark": row["markPx"], "mark_ts": now, "received_ts": now}
                    yield RECORDS, f"oi-{name}", oi, [market, raw, options]


def ticker(fixture, instrument, raw, now):
    row = next(
        item["row"]
        for item in load(f"scripts/capture/goldens/rest-{fixture}.json.gz")["rows"]
        if item["collection"] == "mkt.tickers_24h"
        and item["row"]["instrument_id"] == instrument["instrument_id"]
        and item["row"].get("last") is not None
    )
    values = parsed(raw)
    clocked = values.get("ts") is not None or values.get("closeTime") is not None
    key = project.venue_path(row)
    named = {"hyperliquid": "metaAndAssetCtxs", "bybit": "tickers"}
    path = project.source(f"{key}.{named.get(instrument['venue'], 'ticker')}", "rest", not clocked)
    native, usd = row.get("volume_native") or values.get("dayBaseVlm"), project.number(row.get("volume_usd"))
    found = [project.reading(row, "VOLUME_24H", row["ts"], path, native, value_usd=usd)]
    if row.get("mark_price") is not None:
        found.append(project.reading(row, "MARK", row["mark_as_of"], path, row["mark_price"]))
    return found


def ticker_cases():
    for path in sorted((ROOT / "capture/testdata/rest").glob("*.json.gz")):
        fixture, found = path.name.removesuffix(".json.gz"), load(path.relative_to(ROOT))
        for value in found["instruments"]:
            venue, _, symbol = value["instrument_id"].split(":", 2)
            quote = value.get("quote_asset") or "USD"
            known = {"venue": venue, "venue_symbol": symbol, "quote_asset": quote}
            if quote == "USDT":
                known["quote_usd_rate"] = STATS_RATE
            for exchange in found["exchanges"]:
                request = json.dumps([exchange["params"], exchange["url"]])
                if not any(name in request for name in ("icker", "/stats", "xyz/info")):
                    continue
                if venue != "hyperliquid" and symbol.replace("/", "") not in request:
                    continue
                rows = parsed(exchange["body"])
                if venue == "hyperliquid":
                    if (exchange["json"] or {}).get("type") != "metaAndAssetCtxs":
                        continue
                    rows = [rows[1][[coin["name"] for coin in rows[0]["universe"]].index(symbol)]]
                elif venue == "kraken":
                    rows = list(rows["result"].values())
                else:
                    rows = rest_rows(venue, exchange["url"], exchange["body"])
                args = [fixture, {**value, **known}, project.text(rows[0]), found["recorded_at"]]
                yield TICKERS, value["instrument_id"], ticker, args
                break


def kline_cases():
    minute = iso(TS)
    rows = {
        "binance": [TS, "1", "3", "0.5", "2", "10", TS + 59999, "20.5", 7, "1", "1", "0"],
        "coinbase": [TS // 1000, 1, 3, 2, 2.5, 4],
        "kraken": [TS // 1000, "2", "3", "1", "2.5", "2.123456789", "4.000000001", 9],
        "bybit": [str(TS), "1", "3", "0.5", "2", "10", "20.5"],
        "okx": [str(TS), "1", "3", "0.5", "2", "10", "11", "20.5", "1"],
    }
    for venue, row in rows.items():
        for market in ("SPOT", "PERP_LINEAR") if venue not in ("coinbase", "kraken") else ("SPOT",):
            for late in (30, 59, 60, 61):
                name = f"kline-{venue}-{market}-{late}"
                samples = [[minute, "0.999"], [iso(TS + 60000), "1.001"], [iso(TS + 61000), "7"]]
                args = [instrument(venue, market), project.text(row), iso(TS + late * 1000), samples]
                yield RECORDS, name, kline, args
    current = instrument("okx", "PERP_LINEAR", contract_multiplier=None)
    yield RECORDS, "kline-no-multiplier", kline, [current, project.text(rows["okx"]), minute, []]
    short = project.text(rows["okx"][:6])
    yield RECORDS, "kline-short", kline, [instrument("okx"), short, iso(TS + 90000), []]
    old = [[iso(TS - 6 * 3600 * 1000 + 59999), "0.999"]]
    unvalued = project.text(rows["bybit"])
    yield RECORDS, "kline-old-rate", kline, [instrument("bybit"), unvalued, iso(TS + 90000), old]
    dollars = instrument("kraken", quote_asset="USD", quote_usd_rate=None)
    yield RECORDS, "kline-dollars", kline, [dollars, project.text(rows["kraken"]), iso(TS + 90000), []]


def oi_cases():
    binance, bybit = instrument("binance", "PERP_LINEAR"), instrument("bybit", "PERP_LINEAR")
    okx, hyperliquid = instrument("okx", "PERP_LINEAR"), instrument("hyperliquid", "PERP_LINEAR")
    unvalued = instrument("bybit", "PERP_LINEAR", quote_usd_rate=None)
    single = {"openInterest": "200", "singleOpenInterest": "123.456", "timestamp": TS}
    history = {"sumOpenInterest": "123.456", "timestamp": TS}
    near = {"mark": "2.5", "mark_ts": TS + 60000}
    cases = [
        (bybit, {"openInterest": "200", "timestamp": TS}, {}),
        (bybit, single, {}),
        (bybit, single, near),
        (bybit, single, {"mark": "2.5", "mark_ts": TS + 60001}),
        (bybit, single, {"mark": "2.5", "mark_ts": TS - 60000}),
        (unvalued, single, near),
        (bybit, single, {"bucket_size_s": 3600}),
        (bybit, single, {"bucket_size_s": 7200}),
        (binance, history, {}),
        (binance, {**history, "sumOpenInterestValue": "9.75"}, near),
        (binance, {"openInterest": "1", "time": TS}, {}),
        (binance, {"openInterest": "1"}, {}),
        (binance, {"openInterest": "-1", "time": TS}, {}),
        (okx, {"oiCcy": "5", "oiUsd": "11.25", "ts": str(TS)}, near),
        (okx, {"oiCcy": "5", "ts": str(TS)}, near),
        (hyperliquid, {"openInterest": "10"}, {"received_ts": iso(TS)}),
        (hyperliquid, {"openInterest": "10"}, {}),
        (instrument("binance"), {"openInterest": "1"}, {}),
    ]
    cases += [(binance, history, {"bucket_size_s": size}) for size in (3600, 7200, 0, -300, 0.5, True, 301)]
    for number, (market, raw, options) in enumerate(cases):
        yield RECORDS, f"oi-{number}", oi, [market, project.text(raw), options]


def funding_cases():
    settled, estimate, at = "SETTLED", "CURRENT_ESTIMATE", iso(TS)
    cases = [
        ("bybit", {"fundingRate": "0.001"}, estimate, "8", at),
        ("bybit", {"fundingRate": "0.001", "nextFundingTime": str(TS + 3600000)}, estimate, "8", at),
        ("bybit", {"fundingRate": "0.001", "fundingRateTimestamp": str(TS)}, settled, "8", iso(TS + 12)),
        ("hyperliquid", {"funding": "0.0000125"}, estimate, "1", at),
        ("hyperliquid", {"fundingRate": "0.0000125", "time": TS}, settled, "1", None),
        ("binance", {"r": "0.0001", "E": TS, "T": TS + 3600000}, estimate, "8", None),
        ("binance", {"lastFundingRate": "0.0001", "nextFundingTime": 0, "time": TS}, estimate, "4", None),
        ("binance", {"fundingRate": "-0.0001", "fundingTime": TS}, settled, "8", None),
        ("binance", {"r": "0.0001"}, estimate, "8", None),
        ("okx", {"fundingRate": "0.1", "realizedRate": "", "fundingTime": str(TS)}, settled, "8", None),
        ("okx", {"fundingRate": "0.1", "realizedRate": "0.2", "fundingTime": str(TS)}, settled, "8", None),
        ("okx", {"fundingRate": "0.1", "fundingTime": str(TS), "ts": str(TS - 5)}, estimate, "8", None),
        ("okx", {"fundingRate": "0.1", "fundingTime": str(TS)}, estimate, "8", at),
        ("okx", {"fundingRate": "0.1", "fundingTime": str(TS)}, estimate, "0", at),
        ("okx", {"fundingRate": "0.1", "fundingTime": str(TS)}, estimate, "-8", at),
    ]
    for number, (venue, raw, kind, interval, received) in enumerate(cases):
        market = instrument(venue, "PERP_LINEAR")
        yield RECORDS, f"funding-{number}", funding, [market, project.text(raw), kind, interval, received]
    spot = [instrument("coinbase"), project.text({"fundingRate": "1"}), settled, "8", at]
    yield RECORDS, "funding-spot", funding, spot


def liquidation_cases():
    cases = [
        ("binance", {"o": {"S": "SELL", "q": "5", "z": "3", "ap": "2.10", "T": TS}}, {}),
        ("binance", {"S": "BUY", "q": "5", "z": "", "ap": "2", "T": TS + 1}, {}),
        ("binance", {"S": "BUY", "q": "5", "z": "0", "ap": "2", "T": TS + 1}, {}),
        ("binance", {"S": "UNKNOWN", "q": "1", "ap": "2", "T": TS}, {}),
        ("bybit", {"S": "Buy", "v": "3", "p": "2", "T": TS}, {}),
        ("bybit", {"S": "Sell", "v": "3.500", "p": "2", "T": TS}, {"quote_usd_rate": None}),
        ("bybit", {"S": "UNKNOWN", "v": "1", "p": "2", "T": TS}, {}),
        ("bybit", {"S": "Buy", "v": "-1", "p": "2", "T": TS}, {}),
        ("bybit", {"S": "Buy", "v": "1", "p": "0", "T": TS}, {}),
        ("okx", {"posSide": "long", "sz": "3", "bkPx": "2", "ts": str(TS)}, {"contract_multiplier": "0.1"}),
        ("okx", {"posSide": "short", "sz": "3", "bkPx": "2", "ts": str(TS)}, {"quote_asset": "USD"}),
        ("okx", {"posSide": "net", "sz": "3", "bkPx": "2", "ts": str(TS)}, {}),
        ("okx", {"posSide": "long", "sz": "3", "bkPx": "2", "ts": str(TS)}, {"contract_multiplier": None}),
        ("hyperliquid", {}, {}),
    ]
    for number, (venue, raw, known) in enumerate(cases):
        market = instrument(venue, "PERP_LINEAR", **known)
        yield RECORDS, f"liquidation-{number}", liquidation, [market, project.text(raw)]


def ladder(rng, start, step, count, size):
    price, found = Decimal(start), []
    for _ in range(count):
        found.append([str(price), str(Decimal(rng.randint(1, size)) / 100)])
        price += Decimal(step) * rng.randint(1, 4)
    return found


def summary_cases():
    rng = random.Random(7)
    markets = [
        instrument("binance"),
        instrument("okx", "PERP_LINEAR", contract_multiplier="0.1"),
        instrument("coinbase", quote_asset="USD", quote_usd_rate=None),
        instrument("bybit", quote_usd_rate=None),
        instrument("hyperliquid", "PERP_LINEAR", quote_usd_rate="1.0007"),
    ]
    for number in range(60):
        market = markets[number % len(markets)]
        count, size = rng.choice([(3, 10**4), (40, 10**6), (200, 10**7), (300, 10**9)])
        asks = ladder(rng, "2.0005", "0.0004", count, size)
        bids = ladder(rng, "2.0001", "-0.0004", count, size)
        yield SUMMARIES, f"ladder-{number}", summary, [market, bids, asks, iso(TS + number)]
    thin = [[["1.99", "10"]], [["2.01", "10"], ["2.02", "0"]], iso(TS)]
    yield SUMMARIES, "thin", summary, [markets[0], *thin]
    yield SUMMARIES, "crossed", summary, [markets[0], [["2.02", "10"]], [["2.01", "9999999"]], iso(TS)]
    yield (
        SUMMARIES,
        "exact-amount",
        summary,
        [
            markets[2],
            [["1", "10"]],
            [["2", "500"], ["4", "500"], ["5", "10000000"]],
            iso(TS),
        ],
    )
    empty = instrument("okx", "PERP_LINEAR", contract_multiplier=None)
    yield SUMMARIES, "no-multiplier", summary, [empty, *thin]
    yield SUMMARIES, "empty", summary, [markets[0], [["1", "1"]], [], iso(TS)]


def raw_trade(rng, venue, number, at):
    price, size = str(Decimal(rng.randint(9000, 11000)) / 100), str(Decimal(rng.randint(1, 10**6)) / 1000)
    buy = rng.random() < 0.5
    if venue == "binance":
        return {"a": number, "p": price, "q": size, "T": at, "m": not buy}
    if venue == "okx":
        return {
            "tradeId": str(number),
            "px": price,
            "sz": size,
            "ts": str(at),
            "side": "buy" if buy else "sell",
        }
    if venue == "bybit":
        side = "Buy" if buy else "Sell"
        return {"execId": f"x{number}", "price": price, "size": size, "time": at, "side": side, "seq": number}
    return {"tid": number, "px": price, "sz": size, "time": at, "side": "B" if buy else "A"}


def flow_scenario(seed):
    rng = random.Random(seed)
    venue = ("binance", "okx", "bybit", "hyperliquid")[seed % 4]
    market = instrument(venue, "PERP_LINEAR", quote_usd_rate=None if seed % 7 == 3 else "0.9995")
    steps, number = [], 1000
    if rng.random() < 0.6:
        steps.append(["prove", iso(TS), iso(TS + rng.randint(1, 240) * 1000), True, None])
    for _ in range(rng.randint(1, 4)):
        steps.append(["boundary", iso(TS + rng.choice([0, 60, 120, rng.randint(1, 239), 37.5]) * 1000)])
    clock = TS + rng.randint(0, 20000)
    for _ in range(rng.randint(3, 25)):
        number += 1 if rng.random() < 0.97 else 2
        clock += rng.randint(0, 15000)
        at = clock - (rng.randint(0, 4000) if rng.random() < 0.1 else 0)
        steps.append(["trade", project.text(raw_trade(rng, venue, number, at))])
        if rng.random() < 0.15:
            start = TS + rng.randint(0, 200) * 1000
            complete = rng.random() < 0.7
            reason = None if complete else "STREAM_MEMBER_GAP"
            steps.append(["prove", iso(start), iso(start + rng.randint(1, 120) * 1000), complete, reason])
    for minute in range(4):
        if rng.random() < 0.8:
            steps.append(["empty", iso(TS + minute * 60000)])
    if rng.random() < 0.3:
        start = TS + rng.randint(0, 200) * 1000
        steps.append(["gap", iso(start), iso(start + 30000), "STREAM_DISCONNECTED"])
    if rng.random() < 0.5:
        end = iso(TS + 60000 * rng.randint(1, 3))
        steps.append(["reference", end, "77", "101.50", iso(TS + rng.randint(-60, 100) * 1000)])
    return [market, steps]


def cases():
    yield from kline_cases()
    yield from oi_cases()
    yield from funding_cases()
    yield from liquidation_cases()
    yield from rest_cases()
    yield from ticker_cases()
    yield from summary_cases()
    for seed in range(120):
        yield BARS, f"scenario-{seed}", flow_bars, flow_scenario(seed)
    yield from frame_cases()
