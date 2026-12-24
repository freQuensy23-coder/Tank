import json
from datetime import UTC, datetime
from decimal import Decimal

PERIOD = 60
TICKERS = {"VOLUME_24H": "volume_native", "MARK": "mark_price", "INDEX": "index_price"}
ORIGINS = {"rest": "PUBLIC_REST", "ws": "WEBSOCKET"}
TABLES = {
    "KLINE": "mkt.klines_1m",
    "FLOW_BAR": "mkt.flow_bars_1m",
    "BOOK": "mkt.book_summaries",
    "LIQUIDATION": "mkt.liq_obs",
}
TIMES = {"KLINE": "open_time", "FLOW_BAR": "minute_start", "BOOK": "exchange_ts", "LIQUIDATION": "ts"}


def moment(text):
    found = datetime.fromisoformat(text.replace("Z", "+00:00"))
    return found.astimezone(UTC) if found.tzinfo else found.replace(tzinfo=UTC)


def stored(text):
    return moment(text).strftime("%Y-%m-%d %H:%M:%S.%f")


def quotes(registry):
    return {row["instrument_id"]: row["quote_asset"] for row in registry["instruments"]}


def identity(row, known_at, *parts):
    return {
        "storage_key": ":".join((row["instrument_id"], *parts)),
        "instrument_id": row["instrument_id"],
        "token_id": row.get("token_id"),
        "received_ts": stored(known_at),
        "recorded_at": stored(known_at),
        "_version": 1,
    }


def bar(entry, quote):
    row, known = dict(entry["row"]), entry["known_at"]
    usd = row.pop("volume_usd", None)
    at = stored(row["open_time"])
    return (
        row
        | identity(row, known, at)
        | {
            "open_time": at,
            "open_time_prec": "BUCKET(60s)",
            "interval_s": PERIOD,
            "quote_asset": quote,
            "quote_volume_usd": usd,
        }
    )


def flow_bar(entry, quote):
    row, at = entry["row"], stored(entry["row"]["minute_start"])
    return (
        row
        | identity(row, entry["known_at"], at)
        | {
            "minute_start": at,
            "minute_start_prec": "BUCKET(60s)",
            "quote_asset": quote,
        }
    )


def book(entry, quote):
    row, at = dict(entry["row"]), stored(entry["row"]["exchange_ts"])
    row.pop("ask_impact", None)
    venue = row.pop("venue")
    market = "spot" if ":spot:" in row["instrument_id"] else "usdm"
    return (
        row
        | identity(row, entry["known_at"], at)
        | {
            "exchange_ts": at,
            "exchange_ts_prec": "EXACT",
            "quote_asset": quote,
            "metric_key": f"{venue}.{market}.book.depth",
        }
    )


def liquidation(entry, quote):
    del quote
    row, at = dict(entry["row"]), stored(entry["row"]["ts"])
    key = row.pop("event_hash")
    del row["venue"]
    found = row | identity(row, entry["known_at"], at) | {"storage_key": key, "ts": at, "ts_prec": "EXACT"}
    return found | {"coverage": "COMPLETE" if found.pop("complete_feed") else "SAMPLED"}


CHANGES = {"KLINE": bar, "FLOW_BAR": flow_bar, "BOOK": book, "LIQUIDATION": liquidation}


def path(source):
    prefix, name = source.split(":", 1)
    key, _, received = name.partition("@")
    return ORIGINS[prefix], key, "COLLECTION_ONLY" if received else "EXACT"


def readings(entries):
    groups, funding = {}, {}
    for entry in entries:
        row = entry["row"]
        if row["metric"].startswith("FUNDING_"):
            key = (row["instrument_id"], row["metric"], row["ts"], path(row["source"])[1])
            funding.setdefault(key, []).append(entry)
        else:
            groups.setdefault((row["instrument_id"], row["ts"], row["source"]), {})[row["metric"]] = entry
    for group in groups.values():
        yield interest(group) if "OI" in group else ticker(group)
    for group in funding.values():
        yield from settled(group) if group[0]["row"]["metric"] == "FUNDING_SETTLED" else [estimate(group)]


def prices(group):
    return {
        name: group[metric]["row"]["value"]
        for metric, name in (("MARK", "mark_price"), ("INDEX", "index_price"))
        if metric in group
    }


def interest(group):
    entry = group["OI"]
    row, size = entry["row"], entry["row"].get("ts_bucket_s")
    _, key, precision = path(row["source"])
    precision = f"BUCKET({size}s)" if size else precision
    found = identity(row, entry["known_at"], key, stored(row["ts"])) | prices(group)
    found |= {
        "ts": stored(row["ts"]),
        "ts_prec": precision,
        "timestamp_precision": precision,
        "metric_key": key,
    }
    found |= {"oi_native": row["value"], "oi_usd": row.get("value_usd")}
    if size:
        found |= {"ts_bucket_size_s": str(size), "ts_bucket_anchor": "END"}
    return "mkt.oi_obs", found


def ticker(group):
    entry = next(iter(group.values()))
    row = entry["row"]
    origin, key, precision = path(row["source"])
    kind = "MARK_PRICE" if "MARK" in group and "VOLUME_24H" not in group else None
    found = identity(row, entry["known_at"], key, stored(row["ts"])) | prices(group)
    found |= {"ts": stored(row["ts"]), "ts_prec": precision, "capture_source": origin, "kind": kind}
    if "VOLUME_24H" in group:
        volume = group["VOLUME_24H"]["row"]
        found |= {"volume_native": volume["value"], "volume_usd": volume.get("value_usd")}
        found["usd_reason"] = None if volume.get("value_usd") else "QUOTE_USD_RATE_UNAVAILABLE"
    return "mkt.tickers_24h", found


def rate_row(entry, kind):
    row = entry["row"]
    origin, key, precision = path(row["source"])
    hours = row.get("interval_h")
    found = identity(row, entry["known_at"], key, kind, stored(row["ts"]))
    found |= {"as_of": stored(row["ts"]), "as_of_prec": precision, "metric_key": key, "kind": kind}
    found |= {
        "rate": row["value"],
        "interval_h": hours,
        "capture_source": origin,
        "source_path": row["source"],
    }
    found["rate_8h_eq"] = str(Decimal(row["value"]) * 8 / Decimal(hours)) if hours else None
    if row.get("funding_time"):
        found |= {"funding_time": stored(row["funding_time"]), "funding_time_prec": "EXACT"}
    return found


def settled(group):
    chosen = min(group, key=lambda entry: entry["row"]["source"])
    yield "mkt.funding_obs", rate_row(chosen, "SETTLED")


def estimate(group):
    group = sorted(group, key=lambda entry: entry["row"]["source"])
    observations = {}
    for entry in group:
        one = rate_row(entry, "CURRENT_ESTIMATE")
        observations[one["capture_source"]] = {
            "capture_source": one["capture_source"],
            "kind": "CURRENT_ESTIMATE",
            "as_of": entry["row"]["ts"],
            "received_ts": entry["known_at"],
            "source_path": one["source_path"],
            "rate": one["rate"],
            "rate_8h_eq": one["rate_8h_eq"],
        }
    return "mkt.funding_obs", one | {"source_observations": json.dumps(observations, sort_keys=True)}


def old_rows(market, registry):
    known, tables, read = quotes(registry), {}, []
    for entry in market:
        series = entry["series"]
        if series == "READING":
            read.append(entry)
        elif series != "TRADE":
            row = CHANGES[series](entry, known.get(entry["row"]["instrument_id"]))
            tables.setdefault(TABLES[series], []).append(row)
    for table, row in readings(read):
        tables.setdefault(table, []).append(row)
    return tables


def supply_row(entry):
    row, known = entry["row"], entry["known_at"]
    found = {**(row.get("payload") or {}), "token_id": row["token_id"], "kind": row["kind"], "ts": row["ts"]}
    found |= {"ts_prec": "COLLECTION_ONLY", "received_ts": known, "received_ts_prec": "COLLECTION_ONLY"}
    found["available"] = row.get("available", True)
    if row.get("chain"):
        found["chain"] = row["chain"]
    if not found["available"]:
        found["reason"] = row.get("reason") or "UNAVAILABLE"
    return found


def unlock_rows(entry):
    row = entry["row"]
    if row["kind"] != "UNLOCKS" or row.get("available") is False:
        return
    for point in (row.get("payload") or {}).get("unlocks", []):
        key = ":".join((row["token_id"], point["date"], point["label"]))
        yield key, {"token_id": row["token_id"], "observed_at": entry["known_at"], **point}


def shown(at):
    return at.strftime("%Y-%m-%dT%H:%M:%S.%f") + "Z"
