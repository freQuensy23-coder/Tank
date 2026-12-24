import hashlib
import json

import market_rows

IDENTITY = ("instrument_id", "token_id", "venue")
KLINE = ("o", "h", "l", "c", "volume_native", "quote_usd_rate", "complete")
FLOW = (
    "buy_qty",
    "sell_qty",
    "buy_usd",
    "sell_usd",
    "n_buy",
    "n_sell",
    "sum_sq_qty",
    "h",
    "l",
    "c",
    "size_buckets",
    "boundary_segments",
    "reference_points",
    "last_trade",
    "first_trade_id",
    "last_trade_id",
    "complete",
    "gap_reason",
)
BOOK = (
    "mid",
    "spread_bps",
    "depth",
    "range_covered_pct",
    "quote_usd_rate",
    "integrity_ok",
    "second_path_confirmed",
    "independent_rest",
)
ENCODED = {
    "size_buckets",
    "boundary_segments",
    "reference_points",
    "last_trade",
    "depth",
    "range_covered_pct",
    "independent_rest",
}
FUNDING = {"SETTLED": "FUNDING_SETTLED", "CURRENT_ESTIMATE": "FUNDING_ESTIMATE"}
FIELDS = {"MARK": "mark_price", "INDEX": "index_price", "VOLUME_24H": "volume_native"}


def text(value):
    if value is None or isinstance(value, bool | int):
        return value
    return str(value)


def encoded(name, value):
    if name in ENCODED and value is not None and not isinstance(value, str):
        return json.dumps(value, ensure_ascii=False, separators=(",", ":"), sort_keys=True)
    return text(value)


def when(value):
    return market_rows.shown(market_rows.moment(str(value).replace(" ", "T")))


def owned(record, *names):
    venue = record.get("venue") or record["instrument_id"].partition(":")[0]
    found = {
        "instrument_id": record["instrument_id"],
        "token_id": record.get("token_id") or "",
        "venue": venue,
    }
    return found | {name: encoded(name, record.get(name)) for name in names}


def kline(record):
    if (record.get("interval_s") or market_rows.PERIOD) != market_rows.PERIOD:
        raise ValueError("The candle is not one minute long")
    found = owned(record, *KLINE)
    found["complete"] = bool(record.get("complete"))
    yield (
        "KLINE",
        found
        | {
            "open_time": when(record["open_time"]),
            "volume_usd": text(record.get("quote_volume_usd")),
        },
    )


def flow_bar(record):
    found = owned(record, *FLOW)
    found["complete"] = bool(record.get("complete"))
    yield "FLOW_BAR", found | {"minute_start": when(record["minute_start"])}


def book(record):
    found = owned(record, *BOOK)
    for name in ("integrity_ok", "second_path_confirmed"):
        found[name] = bool(record.get(name))
    yield "BOOK", found | {"exchange_ts": when(record["exchange_ts"])}


def liquidation(record):
    found = owned(record, "side", "price", "qty_native", "notional_usd") | {"ts": when(record["ts"])}
    parts = (record["instrument_id"], found["ts"], found["side"], found["price"], found["qty_native"])
    identity = "|".join("" if part is None else str(part) for part in parts)
    found["complete_feed"] = record.get("coverage") == "COMPLETE"
    yield "LIQUIDATION", found | {"event_hash": hashlib.sha256(identity.encode()).hexdigest()}


def source_of(path, origin, key, precision):
    parts = (path or "").split(":")
    if len(parts) == 3:
        prefix, key = "ws" if parts[1] == "websocket" else "rest", f"{parts[0]}.{parts[2]}"
    elif path and path.startswith(("ws:", "rest:")):
        return path
    else:
        prefix = "ws" if origin == "WEBSOCKET" else "rest"
    known = precision in (None, "", "EXACT")
    return f"{prefix}:{key}" + ("" if known else "@received")


def reading(record, metric, value, source, at, **more):
    found = owned(record) | {"metric": metric, "ts": at, "source": source, "value": text(value)}
    return "READING", found | {name: text(given) for name, given in more.items() if given is not None}


def interest(record):
    precision, size = record.get("ts_prec") or "EXACT", record.get("ts_bucket_size_s")
    if precision.startswith("BUCKET(") and record.get("ts_bucket_anchor") != "END":
        raise ValueError("The venue did not say which edge of the interval the time is")
    known = "EXACT" if precision.startswith("BUCKET(") else precision
    source, at = source_of(None, "PUBLIC_REST", record["metric_key"], known), when(record["ts"])
    size = int(float(size)) if size else None
    yield reading(
        record, "OI", record["oi_native"], source, at, value_usd=record.get("oi_usd"), ts_bucket_s=size
    )
    for metric in ("MARK", "INDEX"):
        if record.get(FIELDS[metric]) is not None:
            yield reading(record, metric, record[FIELDS[metric]], source, at)


def ticker(record):
    kept, venue = parsed(record.get("field_sources")), ".".join(record["instrument_id"].split(":")[:2])
    at = when(record["ts"])
    for metric, name in FIELDS.items():
        if record.get(name) is None:
            continue
        own = kept.get(name) or {}
        origin = own.get("capture_source") or own.get("legacy_capture_source") or record.get("capture_source")
        precision = own.get("as_of_prec") or record.get("ts_prec")
        source = source_of(own.get("source_path"), origin, f"{venue}.unrecorded", precision)
        dollars = record.get("volume_usd") if metric == "VOLUME_24H" else None
        yield reading(record, metric, record[name], source, at, value_usd=dollars)


def parsed(value):
    return json.loads(value) if isinstance(value, str) and value else value or {}


def funding(record):
    observations, kind = parsed(record.get("source_observations")), record["kind"]
    if kind not in FUNDING:
        raise ValueError("The kind of funding is unknown")
    main = record.get("primary_source") or record.get("capture_source") or "PUBLIC_REST"
    key = record.get("metric_key") or record["instrument_id"].partition(":")[0] + ".funding"
    given = [(name, row) for name, row in observations.items() if row.get("rate") is not None]
    given.sort(key=lambda entry: (entry[0] != main, entry[0]))
    given.append((main, record))
    seen, at = set(), when(record["as_of"])
    for origin, row in given:
        source = source_of(row.get("source_path"), origin, key, row.get("as_of_prec"))
        if source in seen:
            continue
        seen.add(source)
        settled = row.get("funding_time")
        yield reading(
            record,
            FUNDING[kind],
            row["rate"],
            source,
            at,
            interval_h=row.get("interval_h") or record.get("interval_h"),
            funding_time=when(settled) if settled else None,
        )


CHANGES = {
    "mkt.klines_1m": kline,
    "mkt.flow_bars_1m": flow_bar,
    "mkt.book_summaries": book,
    "mkt.liq_obs": liquidation,
    "mkt.oi_obs": interest,
    "mkt.tickers_24h": ticker,
    "mkt.funding_obs": funding,
}


def entries(collection, record, known_at):
    for series, row in CHANGES[collection](record):
        yield {"series": series, "known_at": known_at, "row": row}


def supply(record, known_at):
    outside = {"token_id", "kind", "chain", "ts", "available", "reason", "code_version", "config_version"}
    outside |= {"received_ts", "recorded_at", "storage_key", "_version", "semantic_fingerprint"}
    payload = {
        name: value
        for name, value in record.items()
        if name not in outside and not name.endswith(("_prec", "_prec_reason")) and value is not None
    }
    row = {
        "token_id": record["token_id"],
        "kind": record["kind"],
        "chain": record.get("chain") or "",
        "ts": when(record["ts"]),
        "available": record.get("available", True) is not False,
        "payload": payload,
    }
    if record.get("reason"):
        row["reason"] = record["reason"]
    return {"known_at": known_at, "row": row}


def schedules(unlocks):
    groups = {}
    for known_at, record in unlocks:
        key = (record["token_id"], known_at, record.get("schedule_as_of"))
        groups.setdefault(key, []).append(record)
    for (token, known_at, as_of), points in sorted(groups.items(), key=str):
        payload = {"unlocks": [point(row) for row in sorted(points, key=lambda row: str(row["date"]))]}
        if as_of:
            payload["schedule_as_of"] = as_of
            payload["schedule_as_of_prec"] = points[0].get("schedule_as_of_prec")
        seen = min(when(row.get("observed_at") or known_at) for row in points)
        row = {"token_id": token, "kind": "UNLOCKS", "chain": "", "ts": seen, "available": True}
        yield {"known_at": known_at, "row": row | {"payload": payload}}


def point(record):
    names = ("date", "date_prec", "label", "qty", "kind", "sale_inferred")
    return {name: text(record[name]) for name in names if record.get(name) is not None}
