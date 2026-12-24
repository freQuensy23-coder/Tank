import json
from datetime import UTC, datetime, timedelta
from decimal import Decimal
from itertools import groupby

KNOWN_FROM_THE_START = datetime(2000, 1, 1, tzinfo=UTC)
ASK_AMOUNTS = (1_000, 3_000, 10_000, 30_000, 100_000, 250_000, 500_000, 1_000_000, 2_500_000, 5_000_000)
MICROSECOND = timedelta(microseconds=1)
DROPPED = {
    "reference_prices": (
        "last_close_prec",
        "last_close_prec_reason",
        "hourly_close_prec",
        "hourly_close_prec_reason",
    ),
    "book_liquidity": ("latest_prec", "latest_prec_reason"),
}


def moment(text):
    return None if text is None else datetime.fromisoformat(text).replace(tzinfo=UTC)


def venue(row):
    return row["instrument_id"].split(":")[0]


def common(row):
    known = [moment(row[name]) for name in ("recorded_at", "received_ts") if row.get(name)]
    return {
        "instrument_id": row["instrument_id"],
        "token_id": row.get("token_id") or "",
        "venue": venue(row),
        "recorded_at": max(known, default=KNOWN_FROM_THE_START),
        "_version": row["_version"],
    }


def bar(row):
    return common(row) | {
        "open_time": moment(row["open_time"]),
        "o": row.get("o") or "0",
        "h": row.get("h") or "0",
        "l": row.get("l") or "0",
        "c": row["c"],
        "volume_native": row.get("volume_native") or "0",
        "volume_usd": row.get("quote_volume_usd"),
        "complete": bool(row.get("complete")),
    }


def flow_bar(row):
    names = ("size_buckets", "boundary_segments", "reference_points", "last_trade", "gap_reason")
    return (
        common(row)
        | {
            "minute_start": moment(row["minute_start"]),
            "buy_qty": row.get("buy_qty") or "0",
            "sell_qty": row.get("sell_qty") or "0",
            "sum_sq_qty": row.get("sum_sq_qty") or "0",
            "n_buy": row.get("n_buy") or 0,
            "n_sell": row.get("n_sell") or 0,
            "complete": bool(row.get("complete")),
        }
        | {name: row.get(name) for name in ("buy_usd", "sell_usd", "h", "l", "c", *names)}
    )


def ladder(row):
    levels = json.loads(row.get("asks") or "[]")
    rate = 1.0 if row.get("quote_asset") == "USD" else float(row.get("quote_usd_rate") or 0)
    middle = float(row.get("mid") or 0)
    if not levels or not rate or not middle:
        return None
    levels = [
        (float(level["price"]), float(level["qty"]))
        if isinstance(level, dict)
        else (float(level[0]), float(level[1]))
        for level in levels
    ]
    return [{"usd": usd, "impact_bps": walk(levels, usd / rate, middle)} for usd in ASK_AMOUNTS]


def walk(levels, notional, middle):
    spent = filled = 0.0
    for price, quantity in levels:
        if spent + price * quantity >= notional - 1e-8:
            filled += (notional - spent) / price
            return repr((notional / filled / middle - 1) * 10000)
        spent += price * quantity
        filled += quantity
    return None


def book(row):
    steps = ladder(row)
    return common(row) | {
        "exchange_ts": moment(row["exchange_ts"]),
        "mid": row.get("mid") or "0",
        "spread_bps": row["spread_bps"],
        "depth": row.get("depth"),
        "range_covered_pct": row.get("range_covered_pct"),
        "ask_impact": None if steps is None else json.dumps(steps),
        "quote_usd_rate": row.get("quote_usd_rate"),
        "integrity_ok": bool(row.get("integrity_ok")),
        "second_path_confirmed": bool(row.get("second_path_confirmed")),
        "independent_rest": row.get("independent_rest"),
    }


def reading(row, metric, at, source, value, **more):
    empty = dict.fromkeys(("value_usd", "interval_h", "ts_bucket_s"))
    return common(row) | empty | {"metric": metric, "ts": at, "source": source, "value": value} | more


def path(prefix, name, precision):
    return f"{prefix}:{name}" + ("@received" if precision == "COLLECTION_ONLY" else "")


def prices(row, at, source):
    return [
        reading(row, metric, at, source, row[name])
        for metric, name in (("MARK", "mark_price"), ("INDEX", "index_price"))
        if row.get(name) is not None
    ]


def open_interest(row):
    at = moment(row["ts"])
    source = path("rest", row["metric_key"], row.get("ts_prec"))
    found = prices(row, at, source)
    if row.get("oi_native") is not None:
        size = row.get("ts_bucket_size_s")
        size = None if size is None else int(Decimal(size))
        source = path("ws" if at.minute % 2 else "rest", row["metric_key"], row.get("ts_prec"))
        found.append(
            reading(row, "OI", at, source, row["oi_native"], value_usd=row.get("oi_usd"), ts_bucket_s=size)
        )
    return found


def ticker(row):
    at = moment(row["ts"])
    prefix = "rest" if row.get("capture_source") == "PUBLIC_REST" else "ws"
    source = path(prefix, venue(row) + ".ticker", row.get("ts_prec"))
    found = prices(row, at, source)
    if row.get("volume_native") is not None:
        found.append(reading(row, "VOLUME_24H", at, source, row["volume_native"]))
    return found


def funding(row):
    if row.get("rate") is None:
        return []
    if row["kind"] == "SETTLED":
        return [settlement(row)]
    entries = json.loads(row.get("source_observations") or "{}").values()
    own = {
        "capture_source": row.get("capture_source") or "WEBSOCKET",
        "as_of": row["as_of"],
        "rate": row["rate"],
    }
    return [estimate(row, entry) for entry in entries or [own]]


def settlement(row):
    prefix = "ws" if row.get("capture_source") == "WEBSOCKET" else "rest"
    source, at = path(prefix, row["metric_key"], row.get("as_of_prec")), moment(row["as_of"])
    return reading(row, "FUNDING_SETTLED", at, source, row["rate"], interval_h=row.get("interval_h"))


def estimate(row, entry):
    prefix = {"WEBSOCKET": "ws", "PUBLIC_REST": "rest"}[entry["capture_source"]]
    rate = entry.get("rate")
    if rate is None:
        rate = str(Decimal(entry["rate_8h_eq"]) * Decimal(row["interval_h"]) / 8)
    found = reading(
        row,
        "FUNDING_ESTIMATE",
        moment(entry["as_of"]),
        path(prefix, row["metric_key"], row.get("as_of_prec")),
        rate,
        interval_h=row.get("interval_h"),
    )
    if entry.get("received_ts"):
        found["recorded_at"] = max(found["recorded_at"], moment(entry["received_ts"]))
    return found


def liquidation(row):
    if row.get("qty_native") is None:
        return []
    return [
        common(row)
        | {
            "ts": moment(row["ts"]),
            "event_hash": row["storage_key"],
            "side": row["side"],
            "price": row.get("price"),
            "qty_native": row["qty_native"],
            "notional_usd": row.get("notional_usd"),
            "complete_feed": venue(row) == "bybit",
        }
    ]


def supply(rows):
    known = {}
    for row in rows:
        meta = ("token_id", "kind", "ts", "recorded_at", "received_ts", "available", "reason", "chain")
        chain = row.get("chain") or ""
        known[row["token_id"], row["kind"], chain, row["ts"]] = {
            "token_id": row["token_id"],
            "kind": row["kind"],
            "chain": chain,
            "ts": datetime.fromisoformat(row["ts"]),
            "reason": failure(row),
            "payload": {name: value for name, value in row.items() if name not in meta},
        }
    return list(known.values())


def failure(row):
    return None if row.get("available") else row.get("reason") or "SOURCE_FAILED"


NEW_TABLES = {
    "mkt.klines_1m": ("mkt.klines_1m", lambda row: [bar(row)]),
    "mkt.flow_bars_1m": ("mkt.flow_bars_1m", lambda row: [flow_bar(row)]),
    "mkt.book_summaries": ("mkt.book_summaries", lambda row: [book(row)] if row.get("spread_bps") else []),
    "mkt.oi_obs": ("mkt.readings", open_interest),
    "mkt.tickers_24h": ("mkt.readings", ticker),
    "mkt.funding_obs": ("mkt.readings", funding),
    "mkt.liq_obs": ("mkt.liq_obs", liquidation),
}


def new_rows(table, rows):
    if table == "mkt.supply_obs":
        return "tank.supply_obs", supply(rows)
    target, change = NEW_TABLES[table]
    return target, [new for row in rows for new in change(row)]


def packed(rows):
    return {"count": len(rows), "columns": {name: column([row[name] for row in rows]) for name in rows[0]}}


def column(values):
    if all(value == values[0] and type(value) is type(values[0]) for value in values):
        return {"all": values[0]}
    if all(isinstance(value, datetime) for value in values):
        steps = [(after - before) // MICROSECOND for before, after in zip(values, values[1:], strict=False)]
        return {"from": values[0], "steps": [[len(list(same)), step] for step, same in groupby(steps)]}
    return {"each": values}


def exact(precision):
    return None if precision is None else precision == "EXACT" or precision.startswith("BUCKET")


def whole(value):
    return None if value is None else int(value)


def rounded(value):
    if isinstance(value, float):
        return float(f"{value:.13g}")
    if isinstance(value, list):
        return [rounded(item) for item in value]
    return value


def new_records(statement, rows):
    found = [{name: rounded(value) for name, value in new_record(statement, row).items()} for row in rows]
    if statement == "series_health":
        found.sort(key=lambda row: (row["series"], row["instrument_id"], row["metric_key"], row["kind"]))
    return found


def new_record(statement, row):
    row = {name: value for name, value in row.items() if name not in DROPPED.get(statement, ())}
    if statement == "oi_endpoints":
        for side in ("start", "end"):
            precision, size = row.pop(f"{side}_ts_prec"), row.pop(f"{side}_ts_bucket_size_s")
            row.pop(f"{side}_timestamp_precision")
            row[f"{side}_exact"], row[f"{side}_ts_bucket_s"] = exact(precision), whole(size)
        row = {name: value for name, value in row.items() if not name.startswith("excluded")}
    elif statement == "funding":
        for name in ("settled", "estimate", "start"):
            precision = row.pop(f"{name}_at_prec")
            row.pop(f"{name}_at_prec_reason")
            row[f"{name}_exact"] = None if row[f"{name}_at"] is None else precision != "COLLECTION_ONLY"
    elif statement == "flow_windows":
        for name in ("left_pieces", "right_pieces"):
            row[name] = sorted(row[name])
    elif statement == "supply_chains":
        row["chain"] = row["chain"] or ""
        row["reason"] = failure(row)
        del row["available"]
    elif statement == "series_health":
        for name in ("last_interval_s", "last_prec_reason", "last_timestamp_precision", "last_bucket_anchor"):
            del row[name]
        row["last_exact"] = row.pop("last_prec") != "COLLECTION_ONLY"
        row["last_ts_bucket_s"] = whole(row.pop("last_bucket_size_s"))
        row["metric_key"] = row["metric_key"] if row["series"] in {"oi", "funding"} else ""
        row["kind"] = row["kind"] or ""
    return row
