"""Typed market encoding and batched SQL writes (§14)."""

import asyncio
import hashlib
import json
from datetime import timedelta
from decimal import Decimal

from tank.market_schema import MARKET_ALIASES, MARKET_COLUMNS, MARKET_IDENTITIES
from tank.util import iso, jsonable, parse_time, utcnow


def encode(collection, record):
    from tank.time_precision import propagate_timestamp

    record = jsonable(record)
    columns = MARKET_COLUMNS[collection]
    aliases = MARKET_ALIASES.get(collection, {})
    timestamps = {name for name, kind in columns.items() if kind == "timestamptz"}
    time_aliases = {name: target for name, target in aliases.items() if target in timestamps}
    precision_names = {field + "_precision": field for field in timestamps}
    precision_names.update({alias + "_precision": target for alias, target in time_aliases.items()})
    result = {}
    for key, value in record.items():
        if key in precision_names or key.removesuffix("_reason") in precision_names:
            continue
        target = aliases.get(key, key)
        if target not in columns:
            raise ValueError(f"Unknown typed market field {collection}.{key}")
        if target in timestamps and value is not None:
            if isinstance(value, dict):
                value = value.get("value", value.get("ts"))
            value = parse_time(value) if value is not None else None
        if target in result and result[target] != value:
            if target.endswith("_prec"):
                continue
            raise ValueError(f"Conflicting market aliases {collection}.{key}")
        result[target] = value
    for field in timestamps:
        associated = [alias for alias, target in time_aliases.items() if target == field]
        precision_aliases = [name for alias in associated for name in (alias + "_prec", alias + "_precision")]
        if collection == "mkt.oi_obs" and field == "ts":
            precision_aliases.append("timestamp_precision")
        declared = field in result or any(
            record.get(name) is not None
            for name in (field + "_prec", field + "_precision", *precision_aliases)
        )
        if declared:
            selected = dict(record)
            selected[field] = record.get(
                field, next((record[alias] for alias in associated if alias in record), result.get(field))
            )
            stamp = propagate_timestamp(selected, field, precision_aliases=precision_aliases)
            result.update(stamp.fields(field))
    for name, value in list(result.items()):
        if value is None:
            continue
        kind = columns[name]
        if kind == "timestamptz":
            result[name] = parse_time(value)
        elif kind == "numeric":
            result[name] = Decimal(str(value))
        elif kind == "text" and not isinstance(value, str):
            raise ValueError(f"{collection}.{name} requires text")
    return result


def decode(collection, row):
    result = {}
    for key, kind in MARKET_COLUMNS[collection].items():
        value = row.get(key)
        if value is None:
            result[key] = None
            continue
        if kind == "timestamptz":
            value = iso(value)
        elif kind == "numeric":
            value = str(value)
        result[key] = value
    for alias, target in MARKET_ALIASES.get(collection, {}).items():
        if target in result:
            result[alias] = result[target]
    return result


FINGERPRINT_EXCLUDED = {"mkt.book_summaries": frozenset({"bids", "asks"})}


def semantic_fingerprint(record, collection=None):
    excluded = FINGERPRINT_EXCLUDED.get(collection, frozenset())
    if excluded:
        record = {k: v for k, v in record.items() if k not in excluded}

    def strip(value):
        if isinstance(value, dict):
            return {
                k: strip(v)
                for k, v in value.items()
                if v is not None
                and not k.startswith(("received_ts", "recorded_at", "updated_at", "observed_at"))
                and k not in ("code_version", "config_version", "semantic_fingerprint")
            }
        if isinstance(value, list):
            return [strip(v) for v in value]
        return value

    return hashlib.sha256(
        json.dumps(strip(jsonable(record)), sort_keys=True, separators=(",", ":")).encode()
    ).hexdigest()


def merge_point(collection, old, incoming):
    """Memory-test parity for the named server-side point mergers."""
    import copy

    merged = copy.deepcopy(old)
    merged.update({k: v for k, v in incoming.items() if v is not None})
    if collection == "mkt.funding_obs":
        sources = copy.deepcopy(old.get("source_observations") or {})
        for key, value in (incoming.get("source_observations") or {}).items():
            if semantic_fingerprint(sources.get(key)) != semantic_fingerprint(value):
                sources[key] = copy.deepcopy(value)
        merged["source_observations"] = sources
        preferred = "PUBLIC_REST" if merged.get("kind") == "SETTLED" else "WEBSOCKET"
        preferred = preferred if preferred in sources else incoming.get("capture_source")
        if preferred in sources:
            chosen = sources[preferred]
            for field in (
                "rate",
                "interval_h",
                "rate_8h_eq",
                "as_of",
                "as_of_prec",
                "as_of_prec_reason",
                "funding_time",
                "funding_time_prec",
                "funding_time_prec_reason",
                "received_ts",
                "received_ts_prec",
                "received_ts_prec_reason",
                "recorded_at",
                "recorded_at_prec",
                "recorded_at_prec_reason",
                "source_path",
            ):
                if field in chosen:
                    merged[field] = chosen[field]
            merged["capture_source"] = preferred
            merged["primary_source"] = preferred
        merged["source_disagreement"] = {
            "present": len(
                {str(v["rate_8h_eq"]) for v in sources.values() if v.get("rate_8h_eq") is not None}
            )
            > 1,
            "values": {
                k: {f: v.get(f) for f in ("rate", "interval_h", "rate_8h_eq")} for k, v in sources.items()
            },
        }
    elif collection == "mkt.tickers_24h":
        sources = copy.deepcopy(old.get("field_sources") or {})
        for field, meta in (incoming.get("field_sources") or {}).items():
            prior = sources.get(field)
            if (
                prior is None
                or meta.get("as_of")
                and (not prior.get("as_of") or parse_time(meta["as_of"]) >= parse_time(prior["as_of"]))
            ):
                sources[field] = copy.deepcopy(meta)
            elif field in old:
                merged[field] = old[field]
        for field in old.get("field_sources") or {}:
            if field not in (incoming.get("field_sources") or {}) and field in old:
                merged[field] = old[field]
        merged["field_sources"] = sources
        merged["capture_sources"] = sorted(
            {m["capture_source"] for m in sources.values() if m.get("capture_source")}
        )
        for prefix in ("mark", "index"):
            meta = sources.get(prefix + "_price")
            if meta:
                for suffix in ("as_of", "as_of_prec", "as_of_prec_reason"):
                    merged[prefix + "_" + suffix] = meta.get(suffix)
        merged["unclocked_components"] = (old.get("unclocked_components") or {}) | (
            incoming.get("unclocked_components") or {}
        )
    merged["semantic_fingerprint"] = semantic_fingerprint(merged)
    return merged


async def put_market_batch(self, collection, records, *, keys=None):
    records = list(records)
    keys = None if keys is None else list(keys)
    from tank import clickhouse_market as chm

    if (ch := chm.client(self, collection)) is not None:
        changed = []
        for at in range(0, len(records), WRITE_CHUNK):
            part = None if keys is None else keys[at : at + WRITE_CHUNK]
            changed += await chm.put_batch(ch, collection, records[at : at + WRITE_CHUNK], part)
        _note_writes(self, collection, changed)
        return changed
    if not hasattr(self, "_conn") or len(records) <= WRITE_CHUNK:
        return await _put_market_batch(self, collection, records, keys=keys)

    changed = []
    for at in range(0, len(records), WRITE_CHUNK):
        part = None if keys is None else keys[at : at + WRITE_CHUNK]
        changed += await _put_market_batch(self, collection, records[at : at + WRITE_CHUNK], keys=part)
    return changed


UNPROVEN = "STREAM_COVERAGE_UNPROVEN"


def _unproves(collection, old, new):
    return (
        collection == "mkt.flow_bars_1m"
        and old.get("complete") is True
        and new.get("complete") is not True
        and (new.get("gap_reason") or UNPROVEN) == UNPROVEN
    )


WRITE_CHUNK = 500


def _note_writes(self, collection, rows):
    """When rows of a scope last changed: a dependency head that saw every row recorded by
    its assembly clock stays valid for a later clock until its scope is written again."""
    if not rows:
        return
    clock = self.__dict__.setdefault("_market_write_clock", {})
    now = utcnow()
    clock[collection, None, None] = now
    for row in rows:
        for scope in ("instrument_id", "token_id"):
            if row.get(scope) is not None:
                clock[collection, scope, row[scope]] = now


def _prepare_records(collection, records, keys, columns, migration_target):
    """Encoded, de-duplicated and fingerprinted batch records by storage key (no I/O)."""
    encoded = [encode(collection, r) for r in records]
    if migration_target:
        for row in encoded:
            unsupported = [name for name, value in row.items() if name not in columns and value is not None]
            if unsupported:
                raise ValueError(f"Non-null fields unavailable in migration target: {unsupported}")
    if keys is None:
        keys = [":".join(str(r.get(k, "")) for k in MARKET_IDENTITIES[collection]) for r in encoded]
    keys = list(keys)
    if len(keys) != len(records):
        raise ValueError("keys and records must have equal lengths")
    unique = {}
    identity_keys = {}
    for key, record in zip(keys, encoded, strict=True):
        identity = tuple(
            str(key) if name == "storage_key" else record.get(name) for name in MARKET_IDENTITIES[collection]
        )
        if any(value is None or value == "" for value in identity):
            raise ValueError(f"Missing typed market identity {collection}: {MARKET_IDENTITIES[collection]}")
        previous_key = identity_keys.get(identity)
        if previous_key is not None:
            previous_record = unique.pop(previous_key)
            if collection in ("mkt.funding_obs", "mkt.tickers_24h"):
                record = encode(collection, merge_point(collection, previous_record, record))
        identity_keys[identity] = str(key)
        record["semantic_fingerprint"] = semantic_fingerprint(record, collection)
        unique[str(key)] = record
    return unique


def _json_as_text(cursor):
    """A cursor whose json/jsonb columns arrive as text, to be parsed off the event loop."""
    from psycopg.types.string import TextLoader

    for name in ("json", "jsonb"):
        cursor.adapters.register_loader(name, TextLoader)
    return cursor


def _load_json(collection, row):
    """Worker thread: parse the jsonb columns of a row read through _json_as_text."""
    for name, kind in MARKET_COLUMNS[collection].items():
        if kind == "jsonb" and isinstance(row.get(name), str):
            row[name] = json.loads(row[name])
    return row


async def _put_market_batch(self, collection, records, *, keys=None, _columns=None):

    columns = MARKET_COLUMNS[collection] if _columns is None else _columns
    from psycopg import sql

    records = list(records)
    if not records:
        return []
    if not hasattr(self, "_conn"):
        unique = _prepare_records(collection, records, keys, columns, _columns is not None)
        changed = []
        async with self.transaction():
            rows = self._data.setdefault(collection, {})
            for key, row in unique.items():
                value = decode(collection, row)
                previous = key if key in rows else None
                if key not in rows:
                    identity = tuple(value.get(n) for n in MARKET_IDENTITIES[collection])
                    previous = (
                        next(
                            (
                                k
                                for k, v in rows.items()
                                if tuple(v.get(n) for n in MARKET_IDENTITIES[collection]) == identity
                            ),
                            None,
                        )
                        if "storage_key" not in MARKET_IDENTITIES[collection]
                        else None
                    )
                old = rows.get(previous, {})
                if old and collection in ("mkt.funding_obs", "mkt.tickers_24h"):
                    value = merge_point(collection, old, value)
                if old.get("semantic_fingerprint") != value["semantic_fingerprint"] and not _unproves(
                    collection, old, value
                ):
                    if previous is not None and previous != key:
                        rows.pop(previous)
                    rows[key] = value
                    changed.append(value.copy())
        _note_writes(self, collection, changed)
        return changed
    names = ["storage_key", *columns]

    def prepare():

        unique = _prepare_records(collection, records, keys, columns, _columns is not None)
        arrays = []
        for name in names:
            kind = "text" if name == "storage_key" else columns[name]
            values = []
            for key, row in unique.items():
                value = key if name == "storage_key" else row.get(name)
                values.append(
                    json.dumps(value) if kind in ("jsonb", "text[]") and value is not None else value
                )
            arrays.append(values)
        return arrays

    arrays = await asyncio.to_thread(prepare)
    selection = sql.SQL(",").join(
        sql.SQL(
            "CASE WHEN u.{} IS NULL THEN NULL ELSE ARRAY(SELECT jsonb_array_elements_text(u.{})) END"
        ).format(sql.Identifier(n), sql.Identifier(n))
        if columns.get(n) == "text[]"
        else sql.SQL("u.{}").format(sql.Identifier(n))
        for n in names
    )
    unnest_args = sql.SQL(",").join(
        sql.SQL("%s::{}[]").format(
            sql.SQL("jsonb" if columns.get(n) == "text[]" else "text" if n == "storage_key" else columns[n])
        )
        for n in names
    )
    source = sql.SQL("SELECT {} FROM unnest({}) AS u({})").format(
        selection, unnest_args, sql.SQL(",").join(map(sql.Identifier, names))
    )
    table = sql.Identifier(*collection.split("."))
    identity = MARKET_IDENTITIES[collection]
    assignments = sql.SQL(",").join(
        sql.SQL("{}=EXCLUDED.{}").format(sql.Identifier(n), sql.Identifier(n))
        for n in names
        if n not in identity
    )
    query = sql.SQL(
        "INSERT INTO {} AS current ({}) {} ON CONFLICT ({}) DO UPDATE SET {} WHERE current.semantic_fingerprint IS DISTINCT FROM EXCLUDED.semantic_fingerprint RETURNING *"
    ).format(
        table,
        sql.SQL(",").join(map(sql.Identifier, names)),
        source,
        sql.SQL(",").join(map(sql.Identifier, identity)),
        assignments,
    )
    async with self.transaction():
        cursor = _json_as_text(self._conn().cursor())
        await cursor.execute(query, arrays)
        rows = await cursor.fetchall()
    changed = await asyncio.to_thread(lambda: [decode(collection, _load_json(collection, r)) for r in rows])
    _note_writes(self, collection, changed)
    return changed


async def latest_market_records(
    self,
    collection,
    *,
    group_by=("instrument_id",),
    time_field="ts",
    filters=None,
    cutoff=None,
    assembled_at=None,
    start=None,
    instrument_ids=None,
):
    """Latest point per typed group after applying semantic/availability bounds.

    Unknown legacy recorded_at remains visible for consumers to classify as unknown/stale;
    this read does not invent historical availability or precision.
    """
    from psycopg import sql

    from tank.storage import _exact_predicate

    columns = MARKET_COLUMNS.get(collection)
    if columns is None or not group_by:
        raise ValueError("Latest market records require a market collection and typed grouping")
    for field in (*group_by, time_field):
        if field not in columns:
            raise ValueError(f"Unknown market column {field}")
    if columns[time_field] != "timestamptz":
        raise ValueError("Latest market time_field must be a typed timestamp")
    if instrument_ids is not None:
        if isinstance(instrument_ids, (str, bytes)) or "instrument_id" not in columns:
            raise ValueError("instrument_ids requires a typed instrument scope")
        instrument_ids = list(instrument_ids)
        if any(not isinstance(value, str) for value in instrument_ids):
            raise ValueError("instrument_ids must contain instrument identifier strings")
        instrument_ids = sorted(set(instrument_ids))
        if not instrument_ids:
            return []
    cutoff = parse_time(cutoff) if cutoff is not None else None
    start = parse_time(start) if start is not None else None
    assembled_at = parse_time(assembled_at) if assembled_at is not None else None
    from tank import clickhouse_market as chm

    if (ch := chm.client(self, collection)) is not None:
        return await chm.latest_market_records(
            ch,
            collection,
            group_by=group_by,
            time_field=time_field,
            filters=filters,
            cutoff=cutoff,
            assembled_at=assembled_at,
            start=start,
            instrument_ids=instrument_ids,
        )
    clauses, args = _exact_predicate(collection, filters)
    for bound, operator in ((start, ">="), (cutoff, "<=")):
        if bound is not None:
            clauses.append(sql.SQL("{} " + operator + " %s").format(sql.Identifier(time_field)))
            args.append(bound)
    if assembled_at is not None:
        clauses.append(sql.SQL("(recorded_at IS NULL OR recorded_at<=%s)"))
        args.append(assembled_at)
    if not hasattr(self, "_conn"):
        grouped = {}
        async for row in self.iter_all(collection, filters=filters):
            if instrument_ids is not None and row.get("instrument_id") not in instrument_ids:
                continue
            at = parse_time(row[time_field]) if row.get(time_field) is not None else None
            arrival = parse_time(row["recorded_at"]) if row.get("recorded_at") is not None else None
            if (
                cutoff is not None
                and (at is None or at > cutoff)
                or start is not None
                and (at is None or at < start)
                or assembled_at is not None
                and arrival is not None
                and arrival > assembled_at
            ):
                continue
            key = tuple(row.get(k) for k in group_by)
            previous = grouped.get(key)

            if (
                previous is None
                or (
                    at is not None
                    and (previous.get(time_field) is None or at >= parse_time(previous[time_field]))
                )
                or at is None
                and previous.get(time_field) is None
            ):
                grouped[key] = row
        return list(grouped.values())
    groups = sql.SQL(",").join(map(sql.Identifier, group_by))
    if instrument_ids is not None and tuple(group_by) == ("instrument_id",):
        clauses.append(sql.SQL("instrument_id = scope.instrument_id"))
        bounded = start is not None or cutoff is not None
        unique_time = bounded and set(MARKET_IDENTITIES[collection]) <= {*group_by, time_field}
        tie_breaker = sql.SQL("") if unique_time else sql.SQL(",storage_key DESC")
        query = sql.SQL(
            "SELECT point.* FROM unnest(%s::text[]) AS scope(instrument_id) "
            "CROSS JOIN LATERAL (SELECT * FROM {} WHERE {} "
            "ORDER BY {} {}{} LIMIT 1) AS point"
        ).format(
            sql.Identifier(*collection.split(".")),
            sql.SQL(" AND ").join(clauses),
            sql.Identifier(time_field),
            sql.SQL("DESC" if bounded else "DESC NULLS LAST"),
            tie_breaker,
        )
        args.insert(0, instrument_ids)
    else:
        if instrument_ids is not None:
            clauses.append(sql.SQL("instrument_id = ANY(%s::text[])"))
            args.append(instrument_ids)
        query = sql.SQL(
            "SELECT DISTINCT ON ({}) * FROM {} WHERE {} ORDER BY {},{} DESC NULLS LAST,storage_key DESC"
        ).format(
            groups,
            sql.Identifier(*collection.split(".")),
            sql.SQL(" AND ").join(clauses) if clauses else sql.SQL("TRUE"),
            groups,
            sql.Identifier(time_field),
        )
    async with self.transaction():
        rows = await (await self._conn().execute(query, args)).fetchall()
    return [decode(collection, row) for row in rows]


async def _memory_closes(repo, instrument_ids, start, end, assembled_at):
    """(instrument, open time) of the complete finite positive 1m closes in [start, end) that a
    repository without ClickHouse holds in memory."""
    found = []
    async with repo.transaction():
        for row in repo._data.get("mkt.klines_1m", {}).values():
            if row["instrument_id"] not in instrument_ids or row["complete"] is not True:
                continue
            if row["interval_s"] != 60 or row["open_time"] is None or row["c"] is None:
                continue
            opened, close, recorded_at = parse_time(row["open_time"]), Decimal(row["c"]), row["recorded_at"]
            if not start <= opened < end or not close.is_finite() or close <= 0:
                continue
            if assembled_at is None or recorded_at is None or parse_time(recorded_at) <= assembled_at:
                found.append((row["instrument_id"], opened))
    return found


async def market_series_counts(self, instrument_ids, start, cutoff, assembled_at=None):
    """Count complete finite positive closes of closed native 1m bars per instrument."""
    if isinstance(instrument_ids, (str, bytes)):
        raise TypeError("instrument_ids must be identifiers")
    instrument_ids = list(instrument_ids)
    if any(not isinstance(value, str) for value in instrument_ids):
        raise TypeError("instrument_ids must be identifiers")
    instrument_ids = sorted(set(instrument_ids))
    counts = dict.fromkeys(instrument_ids, 0)
    if not counts:
        return counts
    start, cutoff = parse_time(start), parse_time(cutoff)
    assembled_at = parse_time(assembled_at) if assembled_at is not None else None
    from tank import clickhouse_market as chm

    if (ch := chm.client(self, "mkt.klines_1m")) is not None:
        counts.update(await chm.market_series_counts(ch, instrument_ids, start, cutoff, assembled_at))
        return counts
    for iid, opened in await _memory_closes(self, instrument_ids, start, cutoff, assembled_at):
        if opened + timedelta(seconds=60) <= cutoff:
            counts[iid] += 1
    return counts


async def market_series_day_counts(repo, instrument_ids, start, end, assembled_at=None):
    """Complete finite positive 1m closes per (instrument, UTC day) for whole days in [start, end)."""
    instrument_ids = sorted(set(instrument_ids))
    start, end = parse_time(start), parse_time(end)
    counts = {}
    if not instrument_ids or start >= end:
        return counts
    from tank import clickhouse_market as chm

    assembled_at = parse_time(assembled_at) if assembled_at is not None else None
    if (ch := chm.client(repo, "mkt.klines_1m")) is not None:
        return await chm.market_series_day_counts(ch, instrument_ids, start, end, assembled_at)
    for iid, opened in await _memory_closes(repo, instrument_ids, start, end, assembled_at):
        day = opened.replace(hour=0, minute=0, second=0, microsecond=0)
        counts[iid, day] = counts.get((iid, day), 0) + 1
    return counts


async def market_kline_days_recorded_since(repo, since, end):
    """(instrument, UTC day) of every 1m kline in [.., end) recorded at or after `since`."""
    since, end = parse_time(since), parse_time(end)
    days = set()
    from tank import clickhouse_market as chm

    if (ch := chm.client(repo, "mkt.klines_1m")) is not None:
        return await chm.market_kline_days_recorded_since(ch, since, end)
    async for row in repo.iter_late_arrivals(
        "mkt.klines_1m", "recorded_at", "open_time", since=since, market_end=end
    ):
        opened = parse_time(row["open_time"])
        if opened < end:
            days.add((row["instrument_id"], opened.replace(hour=0, minute=0, second=0, microsecond=0)))
    return days
