import cases_capture_rows_projection as project
from cases_capture_rows import ROOT, appended, load, parsed, without

REST = "capture/internal/restparity/testdata/golden/polls.jsonl.gz"

MARK_PATHS = {
    "hyperliquid.perp": "metaAndAssetCtxs",
    "bybit.linear": "tickers",
    "binance.usdm": "premiumIndex",
}


def prices(row):
    key = project.venue_path(row)
    path = f"{key}.{MARK_PATHS.get(key, 'mark-price')}"
    for metric, field in (("MARK", "mark"), ("INDEX", "index")):
        if row.get(f"{field}_price") is None:
            continue
        received = row[f"{field}_as_of_prec"] == "COLLECTION_ONLY"
        source = project.source(path, "rest", received)
        yield project.reading(row, metric, row[f"{field}_as_of"], source, row[f"{field}_price"])


def base_volume(fixture, symbol):
    for exchange in load(f"capture/testdata/rest/{fixture}.json.gz")["exchanges"]:
        if (exchange["json"] or {}).get("type") == "metaAndAssetCtxs":
            meta, contexts = parsed(exchange["body"])
            return contexts[[coin["name"] for coin in meta["universe"]].index(symbol)]["dayBaseVlm"]
    return None


def day(row, fixture):
    clocked = row["field_sources"]["last"]["clock_basis"] != "COLLECTION_TIME"
    key, named = project.venue_path(row), {"hyperliquid": "metaAndAssetCtxs", "bybit": "tickers"}
    path = project.source(f"{key}.{named.get(key.split('.')[0], 'ticker')}", "rest", not clocked)
    usd = project.number(row.get("volume_usd"))
    native = row.get("volume_native") or base_volume(fixture, row["instrument_id"].split(":", 2)[2])
    yield project.reading(row, "VOLUME_24H", row["ts"], path, native, value_usd=usd)
    if row.get("mark_price") is not None:
        yield project.reading(row, "MARK", row["mark_as_of"], path, row["mark_price"])


def reading_key(value):
    return "|".join(value[field] for field in ("metric", "instrument_id", "ts", "source"))


def polled_rows(fixture):
    recorded, found = load(f"scripts/capture/goldens/rest-{fixture}.json.gz"), {}
    for item in recorded["rows"]:
        row, collection = item["row"], item["collection"]
        name = row["instrument_id"]
        if collection == "mkt.klines_1m":
            appended(found, f"kline|{name}|{row['open_time']}", project.kline(row))
        elif collection == "mkt.oi_obs":
            appended(found, reading_key(project.oi(row)), project.oi(row))
        elif collection == "mkt.funding_obs":
            value = project.funding(row)
            if row["kind"] != "SETTLED":
                value = without(value, "funding_time")
            appended(found, reading_key(value), value)
        elif collection == "mkt.tickers_24h":
            for value in day(row, fixture) if row.get("last") is not None else prices(row):
                appended(found, reading_key(value), value)
        else:
            raise ValueError(collection)
    gaps = [[name, kind, why if kind == "FUNDING_INTERVAL" else None] for name, kind, why in recorded["errors"]]
    return {"rows": found, "gaps": gaps}


def cases():
    for path in sorted((ROOT / "capture/testdata/rest").glob("*.json.gz")):
        fixture = path.name.removesuffix(".json.gz")
        yield REST, fixture, polled_rows, [fixture]
