import dataclasses
import types
import typing
from datetime import UTC, datetime
from decimal import Decimal

from tank.analysis import truth_sql
from tank.util import iso, jsonable

EVIDENCE = {
    "relative": (truth_sql.RelativeEvidence, "relative_sql"),
    "funding": (truth_sql.FundingEvidence, "funding_sql"),
    "flow": (truth_sql.FlowEvidence, "flow_sql"),
    "liquidity": (truth_sql.LiquidityEvidence, "liquidity_sql"),
    "supply": (truth_sql.SupplyEvidence, "supply_sql"),
    "series": (truth_sql.SeriesEvidence, "series_sql"),
}
FLAGS = {
    truth_sql.FlowWindow: ("previous", "boundary_ok"),
    truth_sql.FlowFlip: ("boundary_ok",),
    truth_sql.BookPair: ("persistent", "closed", "confirmed"),
    truth_sql.LeadLagBars: ("usable",),
    truth_sql.BookLiquidity: ("ask_building", "burst_replenished", "burst_resilient"),
}
STORED_ELSEWHERE = {
    truth_sql.ReferencePrice: (
        "last_close_prec",
        "last_close_prec_reason",
        "hourly_close_prec",
        "hourly_close_prec_reason",
    ),
    truth_sql.BookLiquidity: ("latest_prec", "latest_prec_reason"),
    truth_sql.BookTier: ("levels",),
    truth_sql.FundingVenue: (
        "settled_at_prec",
        "settled_at_prec_reason",
        "estimate_at_prec",
        "estimate_at_prec_reason",
        "start_at_prec",
        "start_at_prec_reason",
    ),
    truth_sql.SupplyChain: ("available",),
    truth_sql.SeriesHealth: (
        "last_interval_s",
        "last_prec",
        "last_prec_reason",
        "last_timestamp_precision",
        "last_bucket_size_s",
        "last_bucket_anchor",
    ),
}
SNAPSHOT = (
    "token_id",
    "cutoff",
    "assembled_at",
    "anchor",
    "expected_direction",
    "instruments",
    "tokens",
    "sector_baskets",
    "semantics",
    "series_coverage_counts",
    "supply",
    "capture_metadata",
    "capture_tier",
)
BARS = ("klines", "flow_bars")
BAR = "BUCKET(60s)"


def flag(value):
    if isinstance(value, (list, tuple)):
        return [flag(item) for item in value]
    return None if value is None else bool(value)


def plain(value):
    if isinstance(value, datetime):
        return iso(value)
    if isinstance(value, Decimal):
        return str(value)
    if isinstance(value, (list, tuple)):
        return [plain(item) for item in value]
    if isinstance(value, dict):
        return {key: plain(item) for key, item in value.items()}
    return value


def normalised(record):
    kind = type(record)
    return kind.decode({field.name: getattr(record, field.name) for field in dataclasses.fields(kind)})


def stored(record):
    kind = type(record)
    try:
        record = normalised(record)
    except (TypeError, ValueError):
        return None
    row = {
        field.name: getattr(record, field.name)
        for field in dataclasses.fields(kind)
        if field.name not in STORED_ELSEWHERE.get(kind, ())
    }
    for name in FLAGS.get(kind, ()):
        row[name] = flag(row[name])
    if kind is truth_sql.SupplyChain:
        row["chain"] = row["chain"] or ""
        row["reason"] = None if record.available is not False else record.reason or "SOURCE_FAILED"
    if kind is truth_sql.SeriesHealth:
        size = record.last_bucket_size_s
        row["metric_key"] = (row["metric_key"] or "") if record.series in ("oi", "funding") else ""
        row["kind"] = row["kind"] or ""
        row["last_exact"] = record.last_prec not in (None, "COLLECTION_ONLY")
        row["last_ts_bucket_s"] = None if size is None or record.series in BARS else int(size)
    return plain(row)


def stored_evidence(name, evidence):
    if evidence is None:
        return None
    out = {}
    for field in dataclasses.fields(evidence):
        value = getattr(evidence, field.name)
        if value and dataclasses.is_dataclass(value[0]):
            value = [row for row in map(stored, value) if row is not None]
        out[field.name] = plain(value)
    return out


def given_snapshot(snapshot, end, *extra):
    row = {
        name: jsonable(snapshot[name])
        for name in (*SNAPSHOT, *extra)
        if name in snapshot and (snapshot[name] is not None or name == "expected_direction")
    }
    return row | {"cutoff": iso(end)}


def required(kind):
    return not isinstance(kind, types.UnionType) and typing.get_origin(kind) is not tuple


def missing_value(kind):
    if typing.get_origin(kind) is tuple:
        return ()
    if not required(kind):
        return None
    return {str: "", int: 0, float: 0.0, bool: False}.get(kind)


def health_precision(row):
    size = row.pop("last_ts_bucket_s", None)
    exact = row.pop("last_exact", True)
    precision = "EXACT" if exact else "COLLECTION_ONLY"
    if row["series"] in BARS:
        precision = BAR
    elif size:
        precision = f"BUCKET({size}s)"
    bucketed = bool(size) and row["series"] not in BARS
    return row | {
        "metric_key": row.get("metric_key") or None,
        "kind": row.get("kind") or None,
        "last_interval_s": 60,
        "last_prec": precision,
        "last_bucket_size_s": size if bucketed else None,
        "last_bucket_anchor": "END" if bucketed else None,
    }


def revived(kind, row):
    row = dict(row)
    if kind is truth_sql.ReferencePrice:
        row |= {"last_close_prec": BAR, "hourly_close_prec": BAR}
    elif kind is truth_sql.BookLiquidity:
        row["latest_prec"] = "EXACT"
    elif kind is truth_sql.SupplyChain:
        row["available"] = row.get("reason") is None
    elif kind is truth_sql.SeriesHealth:
        row = health_precision(row)
    defaults = {field.name: missing_value(field.type) for field in dataclasses.fields(kind)}
    return kind.decode(defaults | row)


def revived_evidence(name, rows):
    kind, _ = EVIDENCE[name]
    values = {}
    for field in dataclasses.fields(kind):
        value = (rows or {}).get(field.name)
        if value is None:
            continue
        item = typing.get_args(field.type)[0] if typing.get_origin(field.type) is tuple else None
        if dataclasses.is_dataclass(item):
            value = tuple(revived(item, row) for row in value)
        elif field.name == "tier_usd":
            value = tuple((window, tuple(sizes)) for window, sizes in value)
        elif isinstance(value, list):
            value = tuple(value)
        values[field.name] = value
    return kind(**values)


def with_evidence(snapshot, evidence):
    found = {EVIDENCE[name][1]: revived_evidence(name, rows) for name, rows in evidence.items()}
    return snapshot | found


def instant(text):
    return None if text is None else datetime.fromisoformat(text.replace("Z", "+00:00")).astimezone(UTC)
