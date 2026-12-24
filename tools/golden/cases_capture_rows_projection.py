import hashlib
import json
from decimal import ROUND_HALF_EVEN, Decimal, localcontext
from fractions import Fraction

from tank.util import parse_time

SCALE = 18
SQUARE_SCALE = 36
WIDE = 200
IMPACT_DIGITS = 12
AMOUNTS = (1_000, 3_000, 10_000, 30_000, 100_000, 250_000, 500_000, 1_000_000, 2_500_000, 5_000_000)
OBSERVED = "2026-12-24T00:00:00Z"


def number(value, places=SCALE):
    if value is None:
        return None
    with localcontext() as context:
        context.prec = WIDE
        rounded = Decimal(str(value))
        if rounded.as_tuple().exponent < -places:
            rounded = rounded.quantize(Decimal(1).scaleb(-places), rounding=ROUND_HALF_EVEN)
        text = format(rounded, "f")
    if "." in text:
        text = text.rstrip("0").rstrip(".")
    return "0" if text in ("-0", "") else text


def amount(value):
    return number(value, WIDE)


def moment(value):
    return None if value is None else parse_time(value).strftime("%Y-%m-%d %H:%M:%S.%f")


def place(row):
    return {
        "instrument_id": row["instrument_id"],
        "token_id": row["token_id"],
        "venue": row["instrument_id"].split(":")[0],
    }


def venue_path(row):
    venue, market, _ = row["instrument_id"].split(":", 2)
    kind = {"okx": "swap", "binance": "usdm", "bybit": "linear", "hyperliquid": "perp"}
    return f"{venue}.{'spot' if market.lower() == 'spot' else kind[venue]}"


def reading(row, metric, ts, source, value, **known):
    empty = {"value_usd": None, "interval_h": None, "funding_time": None, "ts_bucket_s": None}
    return {
        **place(row),
        "metric": metric,
        "ts": moment(ts),
        "source": source,
        "value": number(value),
        **empty,
        **known,
    }


def source(path, transport, received):
    return f"{transport}:{path}{'@received' if received else ''}"


def oi(row, transport="rest"):
    return reading(
        row,
        "OI",
        row["ts"],
        source(row["metric_key"], transport, row["ts_prec"] == "COLLECTION_ONLY"),
        row["oi_native"],
        value_usd=number(row["oi_usd"]),
        ts_bucket_s=row["ts_bucket_size_s"],
    )


def funding(row, transport="rest", funding_time=None):
    settled = row["kind"] == "SETTLED"
    return reading(
        row,
        "FUNDING_SETTLED" if settled else "FUNDING_ESTIMATE",
        row["as_of"],
        source(row["metric_key"], transport, row["as_of_prec"] == "COLLECTION_ONLY"),
        row["rate"],
        interval_h=number(row["interval_h"]),
        funding_time=moment(row["funding_time"] if settled else funding_time),
    )


def marks(row):
    key = venue_path(row)
    path = source(f"{key}.mark_context", "ws", key == "hyperliquid.perp")
    found = [reading(row, "MARK", row["ts"], path, row["mark_price"])]
    if row.get("index_price") is not None:
        found.append(reading(row, "INDEX", row["ts"], path, row["index_price"]))
    return found


def kline(row):
    return {
        **place(row),
        "open_time": moment(row["open_time"]),
        **{field: number(row[field]) for field in ("o", "h", "l", "c", "volume_native")},
        "volume_usd": number(row["quote_volume_usd"]),
        "quote_usd_rate": number(row["quote_usd_rate"]),
        "complete": row["complete"],
    }


def liquidation(row):
    found = {
        **place(row),
        "ts": moment(row["ts"]),
        "side": row["side"],
        "price": number(row["price"]),
        "qty_native": number(row["qty_native"]),
        "notional_usd": number(row["notional_usd"]),
        "complete_feed": row["coverage"] == "COMPLETE",
    }
    parts = (row["instrument_id"], found["ts"], found["side"], found["price"], found["qty_native"], "1")
    return {**found, "event_hash": hashlib.sha256("|".join(parts).encode()).hexdigest()}


def ask_impact(asks, mid, rate, whole):
    if rate is None:
        return [{"usd": usd, "impact_bps": None} for usd in AMOUNTS]
    levels = [(Fraction(price), Fraction(size)) for price, size in asks]
    held = sum(price * size for price, size in levels) * Fraction(rate)
    steps = []
    for usd in AMOUNTS:
        if held < usd:
            if whole:
                steps.append({"usd": usd, "impact_bps": None})
            continue
        left, bought = Fraction(usd) / Fraction(rate), Fraction(0)
        for price, size in levels:
            taken = min(size, left / price)
            bought += taken
            left -= taken * price
            if not left:
                break
        bps = (Fraction(usd) / Fraction(rate) / bought / Fraction(mid) - 1) * 10_000
        with localcontext() as context:
            context.prec = IMPACT_DIGITS
            value = Decimal(bps.numerator) / Decimal(bps.denominator)
        steps.append({"usd": usd, "impact_bps": format(value.normalize(), "f")})
    return steps


def book(row, asks=None):
    listed = row["asks"] if asks is None else asks
    return {
        **place(row),
        "exchange_ts": moment(row["exchange_ts"]),
        "mid": number(row["mid"]),
        "spread_bps": number(row["spread_bps"]),
        "depth": row["depth"],
        "range_covered_pct": row["range_covered_pct"],
        "ask_impact": ask_impact(listed, row["mid"], row["quote_usd_rate"], asks is not None),
        "quote_usd_rate": number(row["quote_usd_rate"]),
        "integrity_ok": row["integrity_ok"],
        "second_path_confirmed": False,
        "independent_rest": None,
    }


def trade_point(point):
    if point is None:
        return None
    return {"trade_id": point["trade_id"], "price": amount(point["price"]), "ts": point["ts"]}


def buckets(found):
    if found is None:
        return None
    return {
        name: {field: value if field == "n" else amount(value) for field, value in held.items()}
        for name, held in found.items()
    }


def segment(row):
    exact = ("buy_qty", "sell_qty", "sum_sq_qty", "buy_notional", "sell_notional", "high", "low")
    return {
        **{field: row[field] for field in ("start", "end", "complete", "coverage_reason", "n_buy", "n_sell")},
        **{field: amount(row[field]) for field in exact},
        "observed_at": row["observed_at"],
        "size_buckets": buckets(row["size_buckets"]),
        "last_trade": trade_point(row["last_trade"]),
    }


def reference(row):
    found = {
        **{field: row[field] for field in ("boundary", "complete", "coverage_reason", "observed_at")},
        "last_trade": trade_point(row["last_trade"]),
    }
    return {**found, "source": row["source"]} if row.get("source") else found


def flow_bar(row):
    return {
        **place(row),
        "minute_start": moment(row["minute_start"]),
        "buy_qty": number(row["buy_qty"]),
        "sell_qty": number(row["sell_qty"]),
        "buy_usd": number(row["buy_notional"]),
        "sell_usd": number(row["sell_notional"]),
        "n_buy": row["n_buy"],
        "n_sell": row["n_sell"],
        "sum_sq_qty": number(row["sum_sq_qty"], SQUARE_SCALE),
        "h": number(row["high"]),
        "l": number(row["low"]),
        "c": number(row["close"]),
        "size_buckets": buckets(row["size_buckets"]),
        "boundary_segments": [segment(part) for part in row["boundary_segments"]],
        "reference_points": [reference(point) for point in row["reference_points"]],
        "last_trade": trade_point(row["last_trade"]),
        "first_trade_id": row["first_trade_id"],
        "last_trade_id": row["last_trade_id"],
        "complete": row["complete"],
        "gap_reason": row["gap_reason"],
    }


def text(value):
    return json.dumps(value, separators=(",", ":"), default=str)
