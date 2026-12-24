import gzip
import hashlib
import json
import random
from datetime import UTC, datetime, timedelta
from decimal import ROUND_HALF_EVEN, Context, Decimal
from pathlib import Path

PACKAGE = "internal/cutover/ch/testdata"
SCHEMA = f"{PACKAGE}/golden/schema.jsonl.gz"
ROWS = f"{PACKAGE}/golden/rows.jsonl.gz"
NUMBERS = f"{PACKAGE}/golden/numbers.jsonl.gz"
CAPTURED = Path(__file__).resolve().parents[2] / PACKAGE / "captured.jsonl.gz"
WIDE = Context(prec=2000, Emax=999999, Emin=-999999)
NEW_METRICS = {"SETTLED": "FUNDING_SETTLED", "CURRENT_ESTIMATE": "FUNDING_ESTIMATE"}


class Recorder:
    database = "mkt"

    def __init__(self):
        self.statements = []

    async def rows(self, query, params=None):
        return [{"result": 0}] if query.startswith("EXISTS") else []

    async def execute(self, query, params=None):
        self.statements.append(query)


def ddl():
    from tank.clickhouse_market import ddl

    return ddl()


async def retention(base_days, trades_days, book_hours, source):
    from tank.clickhouse_market import apply_retention

    client = Recorder()
    await apply_retention(
        client, base_days=base_days, trades_days=trades_days, book_hours=book_hours, source=source
    )
    return client.statements


def rounded(value, places=18):
    if value is None:
        return None
    number = Decimal(value).quantize(Decimal(1).scaleb(-places), ROUND_HALF_EVEN, context=WIDE)
    text = format(number, "f")
    text = text.rstrip("0").rstrip(".")
    return "0" if text in ("-0", "") else text


def moment(value):
    from tank.util import parse_time

    return None if value is None else parse_time(value).astimezone(UTC).strftime("%Y-%m-%d %H:%M:%S.%f")


def compact(value):
    from tank.util import canonical_json

    return None if value is None else canonical_json(value)


def identity(row):
    return {
        "instrument_id": row["instrument_id"],
        "token_id": row["token_id"],
        "venue": row["instrument_id"].split(":")[0],
    }


def written(row, version):
    return {"recorded_at": moment(row["recorded_at"]), "_version": version}


def candle(row, version):
    return [
        {
            **identity(row),
            "open_time": moment(row["open_time"]),
            **{name: rounded(row[name]) for name in ("o", "h", "l", "c", "volume_native")},
            "volume_usd": rounded(row.get("quote_volume_usd")),
            "quote_usd_rate": rounded(row.get("quote_usd_rate")),
            "complete": row["complete"],
            **written(row, version),
        }
    ]


def flow(row, version):
    numbers = ("buy_qty", "sell_qty", "buy_usd", "sell_usd", "h", "l", "c")
    documents = ("size_buckets", "boundary_segments", "reference_points", "last_trade")
    plain = ("n_buy", "n_sell", "first_trade_id", "last_trade_id", "complete", "gap_reason")
    return [
        {
            **identity(row),
            "minute_start": moment(row["minute_start"]),
            **{name: rounded(row.get(name)) for name in numbers},
            "sum_sq_qty": rounded(row["sum_sq_qty"], 36),
            **{name: compact(row.get(name)) for name in documents},
            **{name: row.get(name) for name in plain},
            **written(row, version),
        }
    ]


def liquidations(rows):
    seen, found = {}, []
    for version, row in rows:
        same = (
            row["instrument_id"],
            moment(row["ts"]),
            row["side"],
            rounded(row["price"]),
            rounded(row["qty_native"]),
        )
        seen[same] = seen.get(same, 0) + 1
        found.append(
            {
                **identity(row),
                "ts": moment(row["ts"]),
                "event_hash": hashlib.sha256("|".join([*same, str(seen[same])]).encode()).hexdigest(),
                "side": row["side"],
                "price": rounded(row["price"]),
                "qty_native": rounded(row["qty_native"]),
                "notional_usd": rounded(row["notional_usd"]),
                "complete_feed": row["coverage"] == "COMPLETE",
                **written(row, version),
            }
        )
    return found


def reading(row, version, metric, value, source, **extra):
    return {
        **identity(row),
        "metric": metric,
        "ts": moment(row.get("ts") or row.get("as_of")),
        "source": source,
        "value": rounded(value),
        "value_usd": None,
        "interval_h": None,
        "funding_time": None,
        "ts_bucket_s": None,
        **written(row, version),
        **extra,
    }


def open_interest(row, version):
    source = "rest:" + row["metric_key"]
    own = "" if row["ts_prec"].startswith(("EXACT", "BUCKET")) else "@received"
    found = [
        reading(
            row,
            version,
            "OI",
            row["oi_native"],
            source + own,
            value_usd=rounded(row["oi_usd"]),
            ts_bucket_s=row["ts_bucket_size_s"] and int(row["ts_bucket_size_s"]),
        )
    ]
    for metric, prefix in (("MARK", "mark"), ("INDEX", "index")):
        if row.get(prefix + "_price") is not None:
            late = row.get(prefix + "_as_of_prec", "EXACT") != "EXACT"
            found.append(
                reading(row, version, metric, row[prefix + "_price"], source + ("@received" if late else own))
            )
    return found


def path(text):
    venue, kind, rest = text.split(":")
    return {"rest": "rest:", "websocket": "ws:"}[kind] + venue + "." + rest


def ticker(row, version):
    found = []
    for metric, field in (("MARK", "mark_price"), ("INDEX", "index_price"), ("VOLUME_24H", "volume_native")):
        if row.get(field) is None:
            continue
        origin = row["field_sources"][field]
        late = origin["as_of_prec"] != "EXACT" or moment(row["ts"]) == moment(row["received_ts"])
        extra = {"value_usd": rounded(row.get("volume_usd"))} if metric == "VOLUME_24H" else {}
        found.append(
            reading(
                row,
                version,
                metric,
                row[field],
                path(origin["source_path"]) + ("@received" if late else ""),
                **extra,
            )
        )
    return found


def funding(row, version):
    found = []
    for origin in row["source_observations"].values():
        late = origin["as_of_prec"] != "EXACT"
        found.append(
            reading(
                row,
                version,
                NEW_METRICS[row["kind"]],
                origin["rate"],
                path(origin["source_path"]) + ("@received" if late else ""),
                interval_h=rounded(origin["interval_h"]),
                funding_time=moment(origin.get("funding_time")),
                recorded_at=moment(origin["recorded_at"]),
            )
        )
    return found


CONVERT = {
    "mkt.klines_1m": candle,
    "mkt.flow_bars_1m": flow,
    "mkt.oi_obs": open_interest,
    "mkt.tickers_24h": ticker,
    "mkt.funding_obs": funding,
    "mkt.book_summaries": lambda row, version: [],
}


def rows(collection, records, keys):
    from tank.clickhouse_market import _row
    from tank.market_schema import MARKET_COLUMNS
    from tank.market_storage import _prepare_records, decode

    prepared = _prepare_records(collection, records, keys, MARKET_COLUMNS[collection], False)
    stored = [(version, decode(collection, row)) for version, row in enumerate(prepared.values(), 1)]
    old = [_row(collection, row, key, version) for key, (version, row) in zip(prepared, stored, strict=True)]
    if collection == "mkt.liq_obs":
        return {"old": old, "new": liquidations(stored)}
    return {"old": old, "new": [new for version, row in stored for new in CONVERT[collection](row, version)]}


def liquidation_records():
    from tank.market.normalize import liquidation

    start = datetime(2026, 10, 21, 9, 54, 50, 123000, tzinfo=UTC)
    stamp = int(start.timestamp() * 1000)
    binance = {
        "instrument_id": "binance:perp_linear:ONDOUSDT",
        "venue": "binance",
        "market_type": "perp_linear",
    }
    bybit = {"instrument_id": "bybit:perp_linear:ONDOUSDT", "venue": "bybit", "market_type": "perp_linear"}
    okx = {"instrument_id": "okx:perp_linear:ONDO-USDT-SWAP", "venue": "okx", "market_type": "perp_linear"}
    shared = {"token_id": "ondo:ONDO", "quote_asset": "USDT", "quote_usd_rate": "0.99987"}
    messages = [
        ({**binance, **shared}, {"o": {"S": "SELL", "z": "1520.50", "q": "1", "ap": "0.45610", "T": stamp}}),
        ({**binance, **shared}, {"o": {"S": "BUY", "z": "", "q": "33", "ap": "0.457", "T": stamp}}),
        ({**bybit, **shared}, {"S": "Buy", "v": "100.0", "p": "0.4560", "T": stamp}),
        ({**bybit, **shared}, {"S": "Buy", "v": "100", "p": "0.456", "T": stamp}),
        ({**bybit, **shared}, {"S": "Sell", "v": "100", "p": "0.456", "T": stamp}),
        (
            {**okx, **shared, "contract_multiplier": "10"},
            {"posSide": "long", "sz": "12.5", "bkPx": "0.4502", "ts": str(stamp + 1)},
        ),
    ]
    records = []
    for index, (instrument, raw) in enumerate(messages):
        received = start + timedelta(seconds=index + 1)
        record = liquidation(instrument, raw, received_ts=received)
        records.append({**record, "metric_key": "liquidations", "recorded_at": received.isoformat()})
    return records


def number_texts():
    chance = random.Random("cutover-ch")
    texts = [
        "0",
        "-0",
        "0.0",
        "0E-18",
        "0E+3",
        "1.50",
        "+1",
        ".5",
        "5.",
        "1E-7",
        "1E+3",
        "-2.5E-18",
        "1e18",
        "1E-400",
        "0E-400",
        "0.0000000000000000005",
        "0.0000000000000000015",
        "0.0000000000000000025",
        "-0.0000000000000000015",
        "0.00000000000000000050000000000001",
        "0.9999999999999999995",
        "9.9999999999999999994999",
        "123456789012345678E-30",
        "580.606481535000000000000000",
        "1234567890123456789012345678901234567890.123456789",
        "-1E-19",
        "-6E-19",
    ]
    for _ in range(400):
        digits = "".join(chance.choice("0123456789") for _ in range(chance.randint(1, 40)))
        cut = chance.randint(0, len(digits))
        text = (digits[:cut] or "0") + ("." + digits[cut:] if cut < len(digits) else "")
        if chance.random() < 0.3:
            text = text[: cut + 19] + chance.choice(["5", "50", "500", "5001", "4999"])
        if chance.random() < 0.3:
            text += f"E{chance.randint(-45, 12):+d}"
        texts.append(chance.choice(["", "", "-"]) + text)
    return sorted(set(texts))


def roundings(texts):
    return [[rounded(text), rounded(text, 36)] for text in texts]


def cases():
    yield SCHEMA, "ddl", ddl, []
    yield SCHEMA, "retention", retention, [90, 30, 72, "source"]
    yield NUMBERS, "rounded", roundings, [number_texts()]
    grouped = {}
    for line in gzip.decompress(CAPTURED.read_bytes()).splitlines():
        captured = json.loads(line)
        grouped.setdefault(captured["collection"], []).append(captured)
    for collection, captured in sorted(grouped.items()):
        yield ROWS, collection, rows, [collection, [c["row"] for c in captured], [c["key"] for c in captured]]
    records = liquidation_records()
    yield (
        ROWS,
        "mkt.liq_obs",
        rows,
        ["mkt.liq_obs", records, [f"liquidation:{n}" for n in range(len(records))]],
    )
