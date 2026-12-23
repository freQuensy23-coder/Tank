"""Exchange market series and prints in ClickHouse (HLD §7.1): schema, reads and writes.

tank-capture writes these tables in production (capture/internal/store). Core reads them
through the repository methods; every collection of MARKET_TABLES is served here
(`repo.clickhouse`), rows decoded by market_storage.decode. A repository without a
ClickHouse client keeps them only in memory (tests and replay without TANK_CLICKHOUSE_URL).

Tables are ReplacingMergeTree on the collection's identity, the newest `_version` wins, and
every read of row values selects FINAL, so a row reads as its last write. FINAL disables the
skip indexes, so lookups by storage_key or recorded_at first bound the instruments and times
without FINAL (_narrow). Numbers are stored as their exact decimal text (some carry 100
digits), timestamps as DateTime64(6, UTC), JSON as text.
"""

import asyncio
import json
import re
import time
import uuid
from datetime import UTC, datetime, timedelta
from decimal import Decimal
from urllib.parse import urlsplit, urlunsplit

import httpx

from tank.market_schema import MARKET_ALIASES, MARKET_COLUMNS, MARKET_IDENTITIES
from tank.util import canonical_json, iso, parse_time

MARKET_TABLES = {
    "mkt.klines_1m": "open_time",
    "mkt.flow_bars_1m": "minute_start",
    "mkt.book_summaries": "exchange_ts",
    "mkt.oi_obs": "ts",
    "mkt.funding_obs": "as_of",
    "mkt.liq_obs": "ts",
    "mkt.tickers_24h": "ts",
}

TRADES = "mkt.trades"
TRADE_COLUMNS = {
    "instrument_id": "String",
    "trade_id": "String",
    "ts": "DateTime64(6, 'UTC')",
    "token_id": "LowCardinality(String)",
    "venue": "LowCardinality(String)",
    "market_type": "LowCardinality(String)",
    "venue_symbol": "LowCardinality(String)",
    "side": "LowCardinality(String)",
    "price": "Decimal(38, 18)",
    "qty_native": "Decimal(38, 18)",
    "quote_notional": "Nullable(Decimal(38, 18))",
    "notional_usd": "Nullable(Decimal(38, 18))",
    "quote_asset": "LowCardinality(String)",
    "usd_reason": "LowCardinality(Nullable(String))",
    "metric_key": "LowCardinality(String)",
    "trade_aggregation": "LowCardinality(String)",
    "raw_first_id": "Nullable(String)",
    "raw_last_id": "Nullable(String)",
    "sequence": "Nullable(String)",
    "sequence_semantics": "LowCardinality(Nullable(String))",
    "capture_source": "LowCardinality(String)",
    "ts_prec": "LowCardinality(Nullable(String))",
    "ts_prec_reason": "LowCardinality(Nullable(String))",
    "received_ts": "Nullable(DateTime64(6, 'UTC'))",
    "received_ts_prec": "LowCardinality(Nullable(String))",
    "received_ts_prec_reason": "LowCardinality(Nullable(String))",
    "code_version": "LowCardinality(String)",
    "config_version": "LowCardinality(String)",
}
TYPES = {
    "text": "String",
    "numeric": "String",
    "timestamptz": "DateTime64(6, 'UTC')",
    "jsonb": "String",
    "boolean": "Bool",
    "bigint": "Int64",
    "text[]": "Array(String)",
}

ZSTD = "CODEC(ZSTD(3))"
TIME_CODEC = "CODEC(DoubleDelta, ZSTD(3))"
VERSION_CODEC = "CODEC(Delta, ZSTD(3))"
CODECS = {"timestamptz": TIME_CODEC, "boolean": "", "bigint": "CODEC(Delta, ZSTD(3))"}

PRESERVED_DAYS = "mkt.preserved_days"
PRESERVED_SOURCE = "postgresql(tank_postgres, schema = 'evt', `table` = 'preserved_market_days')"
PRESERVED_REFRESH = "5 MINUTE"
PRESERVED_MAX_AGE_HOURS = 1
PRESERVED_FRESH = f"max(checked_at) > now() - toIntervalHour({PRESERVED_MAX_AGE_HOURS})"
BOOKS = "mkt.book_summaries"


def ddl():
    """Idempotent statements creating the mkt database and its tables, without retention:
    replay and test databases hold historical timestamps (apply_retention adds the TTLs)."""
    statements = ["CREATE DATABASE IF NOT EXISTS mkt"]
    for collection, part in MARKET_TABLES.items():
        identity = MARKET_IDENTITIES[collection]
        columns = ["`storage_key` String"]
        for name, kind in MARKET_COLUMNS[collection].items():
            ch = TYPES[kind]
            if name not in identity and kind != "text[]":
                ch = f"Nullable({ch})"
            columns.append(f"`{name}` {ch} {CODECS.get(kind, ZSTD)}")
        columns.append(f"`_version` UInt64 {VERSION_CODEC}")
        columns.append("INDEX storage_key_bf storage_key TYPE bloom_filter GRANULARITY 4")
        columns.append("INDEX recorded_at_mm recorded_at TYPE minmax GRANULARITY 1")
        order = ", ".join(f"`{n}`" for n in identity)
        statements.append(
            f"CREATE TABLE IF NOT EXISTS {collection} ({', '.join(columns)}) "
            f"ENGINE = ReplacingMergeTree(_version) PARTITION BY toYYYYMMDD(`{part}`) ORDER BY ({order})"
        )
    columns = [
        f"`{name}` {kind} {TIME_CODEC if 'DateTime64' in kind else '' if 'LowCardinality' in kind else ZSTD}"
        for name, kind in TRADE_COLUMNS.items()
    ] + [f"`_version` UInt64 {VERSION_CODEC}"]
    statements.append(
        f"CREATE TABLE IF NOT EXISTS {TRADES} ({', '.join(columns)}) ENGINE = ReplacingMergeTree(_version) "
        "PARTITION BY toYYYYMMDD(ts) ORDER BY (instrument_id, ts, trade_id)"
    )
    return statements


class ClickHouse:
    """A small async client of the ClickHouse HTTP interface (server-side parameters)."""

    def __init__(self, url, *, password=None, http=None, database="mkt"):
        self.database = database
        parts = urlsplit(url)
        self.user = parts.username or "default"
        self.password = password if password is not None else (parts.password or "")
        netloc = parts.hostname + (f":{parts.port}" if parts.port else "")
        self.base = urlunsplit((parts.scheme or "http", netloc, "/", "", ""))
        self.http = http or httpx.AsyncClient(timeout=httpx.Timeout(120, connect=10))

    async def close(self):
        await self.http.aclose()

    async def _post(self, query, params):
        request = {
            "date_time_output_format": "iso",
            "output_format_json_quote_64bit_integers": "0",
            "output_format_json_quote_decimals": "0",
            "do_not_merge_across_partitions_select_final": "1",
            "use_skip_indexes_if_final": "0",
            "max_query_size": str(256 << 20),
        }
        for name, (value, _) in (params or {}).items():
            request["param_" + name] = value
        response = await self.http.post(
            self.base,
            params=request,
            content=(query if self.database == "mkt" else re.sub(r"\bmkt\b", self.database, query)).encode(),
            headers={"X-ClickHouse-User": self.user, "X-ClickHouse-Key": self.password},
        )
        if response.status_code != 200:
            raise RuntimeError(f"ClickHouse {response.status_code}: {response.text[:500]}")
        return response.content

    async def rows(self, query, params=None):
        body = await self._post(query + " FORMAT JSONEachRow", params)
        if len(body) > 1_000_000:
            return await asyncio.to_thread(_json_lines, body)
        return _json_lines(body)

    async def execute(self, query, params=None):
        await self._post(query, params)

    async def insert(self, table, rows):
        if rows:
            body = "\n".join(json.dumps(row) for row in rows)
            await self._post(f"INSERT INTO {table} FORMAT JSONEachRow\n{body}", None)


def _json_lines(body):
    return [json.loads(line) for line in body.splitlines() if line]


def _literal(value):
    """A value as ClickHouse parameter text."""
    if isinstance(value, datetime):
        return value.astimezone(UTC).strftime("%Y-%m-%d %H:%M:%S.%f")
    if isinstance(value, bool):
        return "true" if value else "false"
    if isinstance(value, (list, tuple)):
        return (
            "[" + ",".join("'" + str(v).replace("\\", "\\\\").replace("'", "\\'") + "'" for v in value) + "]"
        )
    return str(value)


class Query:
    """Clauses and server-side parameters of one statement."""

    def __init__(self):
        self.clauses, self.params = [], {}

    def param(self, value, kind):
        if isinstance(value, (list, tuple)):
            return "(" + (_literal(value)[1:-1] or "NULL") + ")"
        name = f"p{len(self.params)}"
        self.params[name] = (_literal(value), kind)
        return "{" + name + ":" + kind + "}"

    def where(self, clause):
        self.clauses.append(clause)

    def predicate(self):
        return " AND ".join(self.clauses) if self.clauses else "1"


DT = "DateTime64(6, 'UTC')"


def _column(collection, name):
    name = MARKET_ALIASES.get(collection, {}).get(name, name)
    if name != "storage_key" and name not in MARKET_COLUMNS[collection]:
        raise ValueError(f"Unknown typed market filter {collection}.{name}")
    return name


def _filters(q, collection, filters):
    """_exact_predicate: typed equality, None as IS NULL."""
    for key, value in (filters or {}).items():
        name = _column(collection, key)
        kind = "text" if name == "storage_key" else MARKET_COLUMNS[collection][name]
        if value is None:
            q.where(f"`{name}` IS NULL")
        elif kind == "timestamptz":
            q.where(f"`{name}` = {q.param(parse_time(value), DT)}")
        elif kind == "jsonb":
            q.where(f"`{name}` = {q.param(canonical_json(value), 'String')}")
        elif kind == "numeric":
            q.where(f"toDecimal256OrNull(`{name}`, 30) = toDecimal256({q.param(value, 'String')}, 30)")
        else:
            q.where(f"`{name}` = {q.param(value, TYPES[kind])}")


def _after(q, *keys):
    """Rows after a keyset cursor, spelled out per column: ClickHouse prunes by the sort key on
    this form and reads the whole range again for every page on a tuple comparison."""
    q.where(_after_clause(q, *keys))


def _after_clause(q, *keys):
    column, value, kind = keys[0]
    here = q.param(value, kind)
    if len(keys) == 1:
        return f"{column} > {here}"
    return f"({column} > {here} OR ({column} = {here} AND {_after_clause(q, *keys[1:])}))"


def _ids(q, instrument_ids):
    q.where(f"instrument_id IN {q.param(list(instrument_ids), 'Array(String)')}")


def _record(collection, row):
    """A ClickHouse row as the typed values a PostgreSQL row carries (then decode)."""
    from tank.market_storage import decode

    out = {}
    for name, kind in MARKET_COLUMNS[collection].items():
        value = row.get(name)
        if value is None:
            out[name] = None
        elif kind == "timestamptz":
            out[name] = parse_time(value)
        elif kind == "jsonb":
            out[name] = json.loads(value)
        elif kind == "text[]":
            out[name] = list(value) or None
        elif kind == "numeric":
            out[name] = Decimal(value)
        else:
            out[name] = value
    return decode(collection, out)


def _records(collection, rows):
    return [_record(collection, r) for r in rows]


async def _decode(collection, rows):
    if len(rows) > 1000:
        return await asyncio.to_thread(_records, collection, rows)
    return _records(collection, rows)


def _table(collection):
    return f"{collection} FINAL"


async def _select(ch, collection, q, order, tail="", selected="*"):
    day = MARKET_TABLES[collection]
    keys = await ch.rows(
        f"SELECT storage_key, instrument_id, `{day}` AS _day FROM {_table(collection)} "
        f"WHERE {q.predicate()} ORDER BY {order} {tail}",
        q.params,
    )
    if not keys:
        return []
    days = [parse_time(r["_day"]) for r in keys]
    k = Query()
    k.where(f"instrument_id IN {k.param(sorted({r['instrument_id'] for r in keys}), 'Array(String)')}")
    k.where(f"`{day}` >= {k.param(min(days), DT)}")
    k.where(f"`{day}` <= {k.param(max(days), DT)}")
    k.where(f"storage_key IN {k.param([r['storage_key'] for r in keys], 'Array(String)')}")
    return await ch.rows(
        f"SELECT {selected} FROM {_table(collection)} WHERE {k.predicate()} ORDER BY {order}", k.params
    )


async def _narrow(ch, collection, q, time_field):
    """Bound q to each instrument's time span among the stored rows that match it.

    Reads without FINAL, so skip indexes prune by storage_key and recorded_at; the FINAL read
    that follows then prunes by partition and sort key. Every row FINAL returns is one of the
    stored versions matching q, so the bounds keep all of them. False when nothing matches."""
    found = await ch.rows(
        f"SELECT instrument_id, min(`{time_field}`) AS lo, max(`{time_field}`) AS hi "
        f"FROM {collection} WHERE {q.predicate()} GROUP BY instrument_id ORDER BY instrument_id",
        q.params,
    )
    if not found:
        return False
    spans = [
        f"(instrument_id = {q.param(row['instrument_id'], 'String')}"
        f" AND `{time_field}` >= {q.param(parse_time(row['lo']), DT)}"
        f" AND `{time_field}` <= {q.param(parse_time(row['hi']), DT)})"
        for row in found
    ]
    q.where("(" + " OR ".join(spans) + ")")
    return True


async def get(ch, collection, key):
    q = Query()
    q.where(f"storage_key = {q.param(str(key), 'String')}")
    if not await _narrow(ch, collection, q, MARKET_TABLES[collection]):
        return None
    rows = await _select(ch, collection, q, "storage_key", "LIMIT 1")
    return _record(collection, rows[0]) if rows else None


async def range_page(
    ch, collection, time_field, *, start=None, end=None, filters=None, limit=1000, after=None
):
    time_field = _column(collection, time_field)
    q = Query()
    q.where(f"`{time_field}` IS NOT NULL")
    if start:
        q.where(f"`{time_field}` >= {q.param(parse_time(start), DT)}")
    if end:
        q.where(f"`{time_field}` < {q.param(parse_time(end), DT)}")
    if after is not None:
        _after(q, (f"`{time_field}`", parse_time(after[0]), DT), ("storage_key", str(after[1]), "String"))
    _filters(q, collection, filters)
    rows = await _select(ch, collection, q, f"`{time_field}`, storage_key", f"LIMIT {int(limit)}")
    records = await _decode(collection, rows)
    return [(rec, (rec[time_field], row["storage_key"])) for rec, row in zip(records, rows, strict=True)]


async def latest_before(ch, collection, time_field, cutoff, *, filters=None):
    time_field = _column(collection, time_field)
    q = Query()
    q.where(f"`{time_field}` < {q.param(parse_time(cutoff), DT)}")
    _filters(q, collection, filters)
    rows = await _select(ch, collection, q, f"`{time_field}` DESC, storage_key DESC", "LIMIT 1")
    return _record(collection, rows[0]) if rows else None


async def all_page(ch, collection, *, filters=None, after=None, limit=1000):
    q = Query()
    _filters(q, collection, filters)
    if after is not None:
        q.where(f"storage_key > {q.param(str(after), 'String')}")
    rows = await _select(ch, collection, q, "storage_key", f"LIMIT {int(limit)}")
    records = await _decode(collection, rows)
    return [(row["storage_key"], rec) for row, rec in zip(rows, records, strict=True)]


async def list_latest(ch, collection, time_field, *, filters=None, limit=100, start=None, end=None):
    time_field = _column(collection, time_field)
    q = Query()
    _filters(q, collection, filters)
    q.where(f"`{time_field}` IS NOT NULL")
    if start is not None:
        q.where(f"`{time_field}` >= {q.param(parse_time(start), DT)}")
    if end is not None:
        q.where(f"`{time_field}` < {q.param(parse_time(end), DT)}")
    rows = await _select(ch, collection, q, f"`{time_field}` DESC, storage_key DESC", f"LIMIT {int(limit)}")
    return await _decode(collection, rows)


async def late_page(
    ch, collection, arrival_field, market_field, *, since, end, market_end, filters, after, limit
):
    q = Query()
    _filters(q, collection, filters)
    q.where(f"`{arrival_field}` IS NOT NULL")
    q.where(f"`{market_field}` <= {q.param(market_end, DT)}")
    if since is not None:
        q.where(f"`{arrival_field}` >= {q.param(since, DT)}")
    if end is not None:
        q.where(f"`{arrival_field}` < {q.param(end, DT)}")
    if after is not None:
        _after(q, (f"`{arrival_field}`", after[0], DT), ("storage_key", str(after[1]), "String"))
    if not await _narrow(ch, collection, q, MARKET_TABLES[collection]):
        return []
    rows = await _select(ch, collection, q, f"`{arrival_field}`, storage_key", f"LIMIT {int(limit)}")
    records = await _decode(collection, rows)
    return [
        (rec, (parse_time(rec[arrival_field]), row["storage_key"]))
        for rec, row in zip(records, rows, strict=True)
    ]


RECENT_LATEST = timedelta(days=1)


async def latest_market_records(
    ch, collection, *, group_by, time_field, filters, cutoff, assembled_at, start, instrument_ids
):
    """Latest row per group. Grouped by instrument alone, the day before the cutoff is read first
    and only instruments without a row there read the rest of the range: the same rows, without
    merging months of every instrument under FINAL for the last minute of each."""
    groups = ", ".join(f"`{g}`" for g in group_by)

    async def latest(lo, below, ids):
        q = Query()
        _filters(q, collection, filters)
        if lo is not None:
            q.where(f"`{time_field}` >= {q.param(lo, DT)}")
        if below is not None:
            q.where(f"`{time_field}` < {q.param(below, DT)}")
        if cutoff is not None:
            q.where(f"`{time_field}` <= {q.param(cutoff, DT)}")
        if assembled_at is not None:
            q.where(f"(recorded_at IS NULL OR recorded_at <= {q.param(assembled_at, DT)})")
        if ids is not None:
            _ids(q, ids)
        return await _select(
            ch,
            collection,
            q,
            f"{groups}, `{time_field}` DESC NULLS LAST, storage_key DESC",
            f"LIMIT 1 BY {groups}",
        )

    recent = None if cutoff is None else parse_time(cutoff) - RECENT_LATEST
    if (
        tuple(group_by) != ("instrument_id",)
        or instrument_ids is None
        or recent is None
        or (start is not None and parse_time(start) >= recent)
    ):
        return await _decode(collection, await latest(start, None, instrument_ids))
    rows = await latest(recent, None, instrument_ids)
    found = {row["instrument_id"] for row in rows}
    rest = [i for i in instrument_ids if i not in found]
    if rest:
        rows += await latest(start, recent, rest)
        rows.sort(key=lambda row: row["instrument_id"])
    return await _decode(collection, rows)


async def market_dependency_head(
    ch, collection, semantic_field, cutoff, *, start, filters, instrument_ids, assembled_at, wanted
):
    q = Query()
    _filters(q, collection, filters)
    q.where("recorded_at IS NOT NULL")
    q.where(f"`{semantic_field}` <= {q.param(cutoff, DT)}")
    if start is not None:
        q.where(f"`{semantic_field}` >= {q.param(start, DT)}")
    if assembled_at is not None:
        q.where(f"recorded_at <= {q.param(assembled_at, DT)}")
    if instrument_ids is not None:
        _ids(q, instrument_ids)
    picks = {
        "availability": "argMax",
        "semantic_latest": "argMax",
        "semantic_earliest": "argMin",
    }
    row = f"tuple(storage_key, recorded_at, semantic_fingerprint, `{semantic_field}`)"
    heads = ", ".join(
        f"{picks[order]}({row}, tuple({'recorded_at' if order == 'availability' else f'`{semantic_field}`'}, "
        f"storage_key)) AS `{order}`"
        for order in wanted
    )
    rows = await ch.rows(
        f"SELECT count() AS n, {heads} FROM {_table(collection)} WHERE {q.predicate()}", q.params
    )
    if not wanted or not rows or not int(rows[0]["n"]):
        return {}
    found = {}
    for order in wanted:
        key, recorded, fingerprint, semantic = rows[0][order]
        found[order] = {
            "storage_key": key,
            "recorded_at": iso(parse_time(recorded)),
            "semantic_fingerprint": fingerprint,
            semantic_field: iso(parse_time(semantic)),
        }
    return found


async def projection_page(
    ch, collection, selected, time_field, *, start, end, filters, instrument_ids, assembled_at, after, limit
):
    q = Query()
    _filters(q, collection, filters)
    q.where(f"`{time_field}` IS NOT NULL")
    if start is not None:
        q.where(f"`{time_field}` >= {q.param(start, DT)}")
    if end is not None:
        q.where(f"`{time_field}` < {q.param(end, DT)}")
    if assembled_at is not None:
        q.where(f"(recorded_at IS NULL OR recorded_at <= {q.param(assembled_at, DT)})")
    if instrument_ids is not None:
        _ids(q, instrument_ids)
    if after is not None:
        _after(q, (f"`{time_field}`", after[0], DT), ("storage_key", str(after[1]), "String"))
    expressions = ", ".join(f"`{field}` AS `{requested}`" for requested, field in selected.items())
    rows = await ch.rows(
        f"SELECT {expressions}, `{time_field}` AS _cursor_time, storage_key AS _cursor_key "
        f"FROM {_table(collection)} WHERE {q.predicate()} ORDER BY `{time_field}`, storage_key LIMIT {int(limit)}",
        q.params,
    )
    columns = MARKET_COLUMNS[collection]

    def convert():
        page = []
        for row in rows:
            result = {}
            for requested, field in selected.items():
                value = row[requested]
                kind = columns.get(field)
                if value is not None and kind == "timestamptz":
                    value = iso(parse_time(value))
                elif value is not None and kind == "jsonb":
                    value = json.loads(value)
                elif value is not None and kind == "numeric":
                    value = str(Decimal(value))
                elif kind == "text[]":
                    value = list(value) or None
                result[requested] = value
            page.append((parse_time(row["_cursor_time"]), row["_cursor_key"], result))
        return page

    return await asyncio.to_thread(convert) if len(rows) > 1000 else convert()


CLOSE_OK = "isFinite(toFloat64OrNull(c)) AND toFloat64OrNull(c) > 0"


async def market_series_counts(ch, instrument_ids, start, cutoff, assembled_at):
    q = Query()
    _ids(q, instrument_ids)
    q.where(f"open_time >= {q.param(start, DT)}")
    q.where(f"open_time < {q.param(cutoff, DT)}")
    q.where(f"open_time + INTERVAL 60 SECOND <= {q.param(cutoff, DT)}")
    q.where("interval_s = 60 AND complete = true AND " + CLOSE_OK)
    if assembled_at is not None:
        q.where(f"(recorded_at IS NULL OR recorded_at <= {q.param(assembled_at, DT)})")
    rows = await ch.rows(
        f"SELECT instrument_id, count() AS n FROM {_table('mkt.klines_1m')} WHERE {q.predicate()} GROUP BY instrument_id",
        q.params,
    )
    return {row["instrument_id"]: int(row["n"]) for row in rows}


async def latest_market_trades(ch, instrument_ids, start):
    q = Query()
    _ids(q, instrument_ids)
    q.where(f"minute_start >= {q.param(start, DT)}")
    q.where("last_trade IS NOT NULL")
    rows = await ch.rows(
        f"SELECT instrument_id, last_trade FROM {_table('mkt.flow_bars_1m')} WHERE {q.predicate()} "
        "ORDER BY instrument_id, minute_start DESC LIMIT 1 BY instrument_id",
        q.params,
    )
    return [{"instrument_id": r["instrument_id"], "last_trade": json.loads(r["last_trade"])} for r in rows]


async def market_series_day_counts(ch, instrument_ids, start, end, assembled_at):
    q = Query()
    _ids(q, instrument_ids)
    q.where(f"open_time >= {q.param(start, DT)}")
    q.where(f"open_time < {q.param(end, DT)}")
    q.where("interval_s = 60 AND complete = true AND " + CLOSE_OK)
    if assembled_at is not None:
        q.where(f"(recorded_at IS NULL OR recorded_at <= {q.param(assembled_at, DT)})")
    rows = await ch.rows(
        f"SELECT instrument_id, toString(toDate(open_time)) AS day, count() AS n "
        f"FROM {_table('mkt.klines_1m')} WHERE {q.predicate()} GROUP BY instrument_id, day",
        q.params,
    )
    return {(r["instrument_id"], _day(r["day"])): int(r["n"]) for r in rows}


def _day(text):
    return datetime.strptime(text, "%Y-%m-%d").replace(tzinfo=UTC)


async def market_kline_days_recorded_since(ch, since, end):
    """Instrument days with a kline recorded since `since`, read without FINAL.

    Every version of a kline shares its instrument and day, so a replaced version can at most
    name a day once more, which only evicts one cached count. Without FINAL the recorded_at
    skip index prunes the scan to recent writes instead of merging every partition."""
    q = Query()
    q.where(f"recorded_at >= {q.param(since, DT)}")
    q.where(f"open_time < {q.param(end, DT)}")
    rows = await ch.rows(
        "SELECT DISTINCT instrument_id, toString(toDate(open_time)) AS day FROM mkt.klines_1m "
        f"WHERE {q.predicate()}",
        q.params,
    )
    return {(r["instrument_id"], _day(r["day"])) for r in rows}


async def market_rows_recorded_since(ch, collection, time_field, instrument_ids, since, start, end, filters):
    q = Query()
    _ids(q, instrument_ids)
    q.where(f"recorded_at >= {q.param(since, DT)}")
    q.where(f"`{time_field}` >= {q.param(start, DT)}")
    q.where(f"`{time_field}` < {q.param(end, DT)}")
    _filters(q, collection, filters)
    rows = await _select(ch, collection, q, f"instrument_id, `{time_field}`, storage_key")
    records = await _decode(collection, rows)
    return [(row["instrument_id"], rec, row["storage_key"]) for row, rec in zip(rows, records, strict=True)]


async def sampled_market_history(
    ch, collection, time_field, group_fields, instrument_ids, start, end, bucket_s
):
    q = Query()
    _ids(q, instrument_ids)
    q.where(f"`{time_field}` >= {q.param(start, DT)}")
    q.where(f"`{time_field}` < {q.param(end, DT)}")
    groups = ", ".join(["instrument_id", *(f"`{g}`" for g in group_fields)])
    bucket = f"intDiv(toUnixTimestamp(`{time_field}`), {int(bucket_s)})"
    rows = await _select(
        ch,
        collection,
        q,
        f"{groups}, {bucket}, `{time_field}` DESC, storage_key DESC",
        f"LIMIT 1 BY {groups}, {bucket}",
    )
    records = await _decode(collection, rows)
    return sorted(records, key=lambda r: r[time_field])


async def range_by_instrument_page(
    ch, collection, time_field, instrument_ids, start, end, filters, after, limit, levels
):
    q = Query()
    q.where(f"`{time_field}` IS NOT NULL")
    _ids(q, instrument_ids)
    if start is not None:
        q.where(f"`{time_field}` >= {q.param(parse_time(start), DT)}")
    if end is not None:
        q.where(f"`{time_field}` < {q.param(parse_time(end), DT)}")
    _filters(q, collection, filters)
    if after is not None:
        _after(
            q,
            ("instrument_id", after[0], "String"),
            (f"`{time_field}`", after[1], DT),
            ("storage_key", after[2], "String"),
        )
    selected = "*" if levels else "* EXCEPT (bids, asks)" if collection == "mkt.book_summaries" else "*"
    rows = await _select(
        ch, collection, q, f"instrument_id, `{time_field}`, storage_key", f"LIMIT {int(limit)}", selected
    )
    records = await _decode(collection, rows)
    return [
        (row["instrument_id"], rec, row["storage_key"], parse_time(row[time_field]))
        for row, rec in zip(rows, records, strict=True)
    ]


def retention_ttls(*, base_days, trades_days, book_hours):
    """The TTL of every table: a UTC day expires as a whole, once its last moment is old enough.

    Book summaries have no exception. For the others ClickHouse evaluates the expression again
    when it is about to delete, so a day that joined the preserved list after its rows were
    written is kept; its new expiry is stored in the part, which is then never rewritten for TTL
    again. The WHERE clause deletes nothing while the list is empty or was not refreshed lately."""
    ttls = {}
    for table, column in {**MARKET_TABLES, TRADES: "ts"}.items():
        hours = int(book_hours) if table == BOOKS else 24 * int(trades_days if table == TRADES else base_days)
        expiry = f"toDateTime(toStartOfDay(`{column}`)) + toIntervalHour({hours + 24})"
        if table != BOOKS:
            expiry = (
                f"if(toDate(`{column}`) IN (SELECT day FROM {PRESERVED_DAYS}), "
                f"toDateTime('2100-01-01 00:00:00', 'UTC'), {expiry}) "
                f"WHERE 1 IN (SELECT {PRESERVED_FRESH} FROM {PRESERVED_DAYS})"
            )
        ttls[table] = expiry
    return ttls


async def preserved_days_state(ch):
    """Whether the table TTLs may delete now, by their own condition, and the last refresh of the list."""
    rows = await ch.rows(
        f"SELECT {PRESERVED_FRESH} AS fresh, count() AS days, toString(max(checked_at)) AS refreshed_at "
        f"FROM {PRESERVED_DAYS}"
    )
    return bool(rows[0]["fresh"]), rows[0]["refreshed_at"] if int(rows[0]["days"]) else None


async def apply_retention(
    ch, *, base_days, trades_days, book_hours, source=PRESERVED_SOURCE, refresh=PRESERVED_REFRESH
):
    """Set the table TTLs (idempotent); return the tables whose stored expiry is being computed.

    ClickHouse itself reads the preserved days from PostgreSQL into mkt.preserved_days, which only
    grows. The view is created only once, because creating it needs PostgreSQL and a later start
    must not. Parts written without this TTL get their expiry in a background mutation that hard-links
    the data files; on a table that already has the TTL and no such part nothing is executed."""
    await ch.execute(
        f"CREATE TABLE IF NOT EXISTS {PRESERVED_DAYS} (day Date, checked_at DateTime('UTC')) "
        "ENGINE = ReplacingMergeTree(checked_at) ORDER BY day"
    )
    exists = await ch.rows(f"EXISTS TABLE {PRESERVED_DAYS}_refresh")
    if not exists[0]["result"]:
        await ch.execute(
            f"CREATE MATERIALIZED VIEW IF NOT EXISTS {PRESERVED_DAYS}_refresh REFRESH EVERY {refresh} "
            f"APPEND TO {PRESERVED_DAYS} AS SELECT assumeNotNull(day) AS day, now('UTC') AS checked_at FROM {source} "
            "WHERE day BETWEEN '1970-01-01' AND '2149-06-06'"
        )
    started, waited = [], False
    ttls = retention_ttls(base_days=base_days, trades_days=trades_days, book_hours=book_hours)
    for table, ttl in ttls.items():
        if not await _ttl_is_set(ch, table, ttl):
            if not waited:
                await ch.execute(f"SYSTEM WAIT VIEW {PRESERVED_DAYS}_refresh")
                waited = True
            await ch.execute(f"ALTER TABLE {table} MODIFY SETTING materialize_ttl_recalculate_only = 1")
            await ch.execute(
                f"ALTER TABLE {table} MODIFY TTL {ttl} SETTINGS materialize_ttl_after_modify = 1, mutations_sync = 0"
            )
        elif await _parts_without_ttl(ch, table):
            await ch.execute(f"ALTER TABLE {table} MATERIALIZE TTL SETTINGS mutations_sync = 0")
        else:
            continue
        started.append(table)
    return started


async def _ttl_is_set(ch, table, ttl):
    """Whether the table definition holds exactly this TTL, compared as ClickHouse formats it."""
    q = Query()
    q.where(f"database = {q.param(ch.database, 'String')}")
    q.where(f"name = {q.param(table.removeprefix('mkt.'), 'String')}")
    statement = f"$ttl$CREATE TABLE t (a Int8) ENGINE = MergeTree ORDER BY a TTL {ttl}$ttl$"
    wanted = f"splitByString(' ORDER BY a ', formatQuerySingleLine({statement}))[2]"
    rows = await ch.rows(
        f"SELECT position(concat(engine_full, ' SETTINGS '), concat({wanted}, ' SETTINGS ')) > 0 AS same "
        f"FROM system.tables WHERE {q.predicate()}",
        q.params,
    )
    return bool(rows and rows[0]["same"])


async def _parts_without_ttl(ch, table):
    """Whether some part has no stored expiry and no mutation is computing it."""
    q = Query()
    q.where(f"database = {q.param(ch.database, 'String')}")
    q.where(f"table = {q.param(table.removeprefix('mkt.'), 'String')}")
    missing = "delete_ttl_info_max = toDateTime(0)" if table == BOOKS else "empty(rows_where_ttl_info.max)"
    rows = await ch.rows(
        f"SELECT (SELECT count() FROM system.parts WHERE {q.predicate()} AND active AND rows > 0 AND {missing}) > 0 "
        f"AND (SELECT count() FROM system.mutations WHERE {q.predicate()} AND NOT is_done "
        "AND command LIKE '%MATERIALIZE TTL%') = 0 AS missing",
        q.params,
    )
    return bool(rows[0]["missing"])


async def apply_schema(ch, settings):
    """Create the production tables and set their retention (config/thresholds.yaml)."""
    await create_database(ch)
    if ch.database != "mkt":
        return []
    from tank.settings import threshold

    return await apply_retention(
        ch,
        base_days=threshold(settings, "base_retention_days", 90),
        trades_days=threshold(settings, "trades_retention_days", 30),
        book_hours=threshold(settings, "book_summary_retention_hours", 72),
    )


def install(repo, settings):
    """Give a repository its ClickHouse client: the production database, or for a replay a
    database of its own that the replay creates (create_database) and drops (drop_database),
    never the production one."""
    url = getattr(settings, "clickhouse_url", None)
    if not url:
        return None
    database = "mkt_replay_" + uuid.uuid4().hex if getattr(settings, "replay", False) else "mkt"
    repo.clickhouse = ClickHouse(url, password=getattr(settings, "tank_db_password", None), database=database)
    return repo.clickhouse


async def create_database(ch):
    """The mkt tables in the client's database."""
    for statement in ddl():
        await ch.execute(statement)


async def drop_database(ch):
    """Drop the client's database; the production one is never dropped."""
    if ch.database == "mkt":
        raise ValueError("The production database is not dropped")
    await ch.execute("DROP DATABASE IF EXISTS mkt")


def client(repo, collection):
    """The ClickHouse client serving `collection` for this repository, else None.

    A database repository has no other store for the exchange series."""
    if collection not in MARKET_TABLES:
        return None
    ch = getattr(repo, "clickhouse", None)
    if ch is None and hasattr(repo, "_conn"):
        raise RuntimeError(f"{collection} is stored in ClickHouse only; TANK_CLICKHOUSE_URL is not set")
    return ch


def _row(collection, record, key, version):
    row = {"storage_key": key, "_version": version}
    for name, kind in MARKET_COLUMNS[collection].items():
        value = record.get(name)
        if value is None:
            if kind == "text[]":
                row[name] = []
            continue
        if kind == "timestamptz":
            row[name] = parse_time(value).astimezone(UTC).strftime("%Y-%m-%d %H:%M:%S.%f")
        elif kind == "jsonb":
            row[name] = canonical_json(value)
        elif kind == "numeric":
            row[name] = str(value)
        elif kind == "text[]":
            row[name] = list(value)
        else:
            row[name] = value
    return row


def snapshot_rows(snapshot):
    """The rows of every series a snapshot dictionary carries, as the table rows tank-capture writes.

    Missing storage keys come from the identity columns and the row position, `_version` from the
    position (a later duplicate wins), an absent `recorded_at` stays NULL."""
    from tank.market.service import COLLECTIONS
    from tank.market_storage import encode

    tables = {}
    for name, (collection, _) in COLLECTIONS.items():
        if collection not in MARKET_TABLES:
            continue
        identity = MARKET_IDENTITIES[collection]
        rows = []
        for position, record in enumerate(snapshot.get(name) or [], 1):
            value = encode(collection, record)
            parts = [value.get(column) for column in identity if column != "storage_key"]
            if "storage_key" in identity:
                parts = [value.get("instrument_id"), *parts, position]
            key = ":".join(iso(part) if isinstance(part, datetime) else str(part) for part in parts)
            rows.append(_row(collection, value, key, position))
        if rows:
            tables[collection] = rows
    return tables


async def load_snapshot(ch, snapshot):
    """Write the series of a snapshot dictionary into the client's database (tests and replay)."""
    for collection, rows in snapshot_rows(snapshot).items():
        await ch.insert(collection, rows)


NULL_REASONS = frozenset(
    {
        "NOT_SUPPORTED",
        "SOURCE_FAILED",
        "INCOMPLETE",
        "UNVERIFIED_SEMANTICS",
        "NOT_APPLICABLE",
        "NOT_ESTIMABLE",
        "PENDING",
    }
)
REASONED = {"mkt.flow_bars_1m": ("buy_usd", "sell_usd", "size_buckets")}


class RequiredFieldError(ValueError):
    def __init__(self, collection, field):
        super().__init__(f"{collection}: required_{field}")
        self.constraint = "required_" + field


def _check_required(collection, value):
    """Every required field is set; a missing USD conversion carries its own valid reason."""
    from tank.market_schema import MARKET_REQUIRED

    for field in MARKET_REQUIRED.get(collection, ()):
        if value.get(field) is None:
            raise RequiredFieldError(collection, field)
    reasons = value.get("null_reasons") or {}
    for field in REASONED.get(collection, ()):
        if value.get(field) is None and (
            not isinstance(reasons.get(field), str) or reasons[field] not in NULL_REASONS
        ):
            raise RequiredFieldError(collection, field)


async def put_batch(ch, collection, records, keys=None):
    """Write typed rows the way tank-capture does; return the rows that changed.

    A complete flow bar is never replaced by an unproven one, funding and ticker points
    merge into the stored row, and an unchanged fingerprint is not written again."""
    from tank.market_storage import _prepare_records, _unproves, decode, merge_point

    unique = _prepare_records(collection, records, keys, MARKET_COLUMNS[collection], False)
    if not unique:
        return []
    identity = MARKET_IDENTITIES[collection]
    values = {key: decode(collection, prepared) for key, prepared in unique.items()}

    def ident(key, value):
        return tuple(key if name == "storage_key" else value.get(name) for name in identity)

    def literal(name, value):
        if name != "storage_key" and MARKET_COLUMNS[collection][name] == "timestamptz":
            return f"toDateTime64('{_literal(parse_time(value))}', 6, 'UTC')"
        return _literal([value])[1:-1]

    tuples = ",".join(
        "("
        + ",".join(literal(name, part) for name, part in zip(identity, ident(key, value), strict=True))
        + ")"
        for key, value in values.items()
    )
    q = Query()
    q.where(f"({','.join(f'`{name}`' for name in identity)}) IN ({tuples})")
    stored = {}
    for row in await _select(ch, collection, q, "storage_key"):
        record = _record(collection, row)
        stored[ident(row["storage_key"], record)] = record
    changed, rows = [], []
    version = time.time_ns()
    for value in values.values():
        _check_required(collection, value)
    for key, value in values.items():
        old = stored.get(ident(key, value), {})
        if old and collection in ("mkt.funding_obs", "mkt.tickers_24h"):
            value = merge_point(collection, old, value)
        if old.get("semantic_fingerprint") == value["semantic_fingerprint"] or _unproves(
            collection, old, value
        ):
            continue
        changed.append(value)
        rows.append(_row(collection, value, key, version))
    await ch.insert(collection, rows)
    return changed


async def delete(ch, collection, key):
    q = Query()
    q.where(f"storage_key = {q.param(str(key), 'String')}")
    await ch.execute(f"DELETE FROM {collection} WHERE {q.predicate()}", q.params)
