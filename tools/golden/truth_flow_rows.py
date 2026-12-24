import dataclasses
from decimal import Decimal

from tank.analysis import truth, truth_sql

CONFIG = (
    "significant_flow_sigma",
    "min_spot_venues",
    "large_ticket_usd",
    "size_buckets_usd",
    "history_min_days",
)
INSTRUMENT = ("instrument_id", "token_id", "venue", "market_type", "liq_coverage")
SEMANTIC = ("venue", "trade_aggregation")
SIDES = ("start", "end")
FUNDING_TIMES = ("settled", "estimate", "start")


def chosen(row, names):
    return {name: row[name] for name in names if name in row}


def parameters(config):
    return chosen(config, CONFIG)


def exact(precision):
    return precision != "COLLECTION_ONLY"


def new_endpoint(record):
    if record is None:
        return None
    row = dataclasses.asdict(record)
    for side in SIDES:
        precision = row.pop(f"{side}_ts_prec") or row.pop(f"{side}_timestamp_precision", None)
        size = row.pop(f"{side}_ts_bucket_size_s")
        row.pop(f"{side}_timestamp_precision", None)
        if size is None and (precision or "").startswith("BUCKET("):
            size = float(precision.removeprefix("BUCKET(").removesuffix("s)"))
        seen = row[f"{side}_observed_at"] is not None
        row[f"{side}_exact"] = exact(precision) if seen else None
        row[f"{side}_ts_bucket_s"] = int(size) if seen and size is not None else None
    return {name: value for name, value in row.items() if not name.startswith("excluded")}


def old_endpoint(row):
    if row is None:
        return None
    row = dict(row)
    for side in SIDES:
        known, size = row.pop(f"{side}_exact"), row.pop(f"{side}_ts_bucket_s")
        row[f"{side}_ts_prec"] = (
            None if known is None else f"BUCKET({size}s)" if size else "EXACT" if known else "COLLECTION_ONLY"
        )
        row[f"{side}_timestamp_precision"] = None
        row[f"{side}_ts_bucket_size_s"] = None if size is None else float(size)
    gone = ("at", "oi_native", "oi_usd", "ts_prec", "timestamp_precision", "ts_bucket_size_s")
    row |= {f"excluded_{name}": None for name in (*gone, "ts_bucket_anchor")}
    return truth_sql.OiEndpoint(excluded=0, **row)


def new_funding(record):
    row = dataclasses.asdict(record)
    for name in FUNDING_TIMES:
        precision = row.pop(f"{name}_at_prec")
        row.pop(f"{name}_at_prec_reason")
        row[f"{name}_exact"] = None if row[f"{name}_at"] is None else exact(precision)
    return row


def old_funding(row):
    row = dict(row)
    for name in FUNDING_TIMES:
        known = row.pop(f"{name}_exact")
        row[f"{name}_at_prec"] = None if known is None else "EXACT" if known else "COLLECTION_ONLY"
        row[f"{name}_at_prec_reason"] = None
    return truth_sql.FundingVenue(**row)


def old_flow(row):
    lists = ("reasons", "left_pieces", "right_pieces")
    return truth_sql.FlowWindow(
        **{name: tuple(value) if name in lists else value for name, value in row.items()}
    )


def plain(records):
    return [dataclasses.asdict(record) for record in records]


def in_window(records, window):
    return [record for record in records if window is None or record.window == window]


def watermarks(snapshot):
    found = ((snapshot.get("capture_metadata") or {}).get("collections") or {}).get("liquidations", {})
    kept = {name: found.get(name) or {} for name in ("coverage_start", "observed_through")}
    return {"collections": {"liquidations": kept}}


def new_snapshot(snapshot, window=None):
    funding = snapshot.get("funding_sql") or truth_sql.NO_FUNDING
    volume = snapshot.get("volume_sql") or truth_sql.NO_VOLUME
    oi = snapshot.get("oi_sql") or truth_sql.NO_OI
    return {
        "token_id": snapshot.get("token_id"),
        "instruments": [chosen(row, INSTRUMENT) for row in snapshot.get("instruments", [])],
        "semantics": [chosen(row, SEMANTIC) for row in snapshot.get("semantics", [])],
        "capture_metadata": watermarks(snapshot),
        "endpoints": [new_endpoint(record) for record in in_window(oi.endpoints, window)],
        "history": plain(in_window(oi.history, window)),
        "funding": [new_funding(record) for record in in_window(funding.venues, window)],
        "liquidations": plain(in_window(funding.liquidations, window)),
        "volume_instruments": list(volume.instruments),
        "volumes": plain(in_window(volume.windows, window)),
    }


def old_snapshot(snapshot):
    flow = truth_sql.FlowEvidence(
        spot=tuple(old_flow(row) for row in snapshot.get("spot", [])),
        perp=tuple(old_flow(row) for row in snapshot.get("perp", [])),
        flips=tuple(truth_sql.FlowFlip(**row) for row in snapshot.get("flips", [])),
    )
    funding = truth_sql.FundingEvidence(
        venues=tuple(old_funding(row) for row in snapshot["funding"]),
        dispersion=tuple(truth_sql.FundingDispersion(**row) for row in snapshot.get("dispersion", [])),
        confirmations=tuple(
            truth_sql.FundingConfirmation(**row) for row in snapshot.get("confirmations", [])
        ),
        liquidations=tuple(truth_sql.LiquidationWindow(**row) for row in snapshot["liquidations"]),
    )
    return {
        "token_id": snapshot["token_id"],
        "instruments": snapshot["instruments"],
        "semantics": snapshot["semantics"],
        "capture_metadata": snapshot["capture_metadata"],
        "flow_sql": flow,
        "funding_sql": funding,
        "oi_sql": truth_sql.OiEvidence(
            endpoints=tuple(old_endpoint(row) for row in snapshot["endpoints"]),
            history=tuple(truth_sql.OiHistory(**row) for row in snapshot["history"]),
        ),
        "volume_sql": truth_sql.VolumeEvidence(
            instruments=tuple(snapshot["volume_instruments"]),
            windows=tuple(truth_sql.WindowVolume(**row) for row in snapshot["volumes"]),
        ),
        "series_sql": truth_sql.SeriesEvidence(
            tickers=tuple(truth_sql.TickerVolume(**row) for row in snapshot.get("tickers", []))
        ),
    }


def new_spot(config, rows, volumes, start, end):
    volumes = {venue: truth.decimal(volume) for venue, volume in volumes.items()}
    return [parameters(config), plain(rows), volumes, start, end]


def new_change(config, endpoint, history, length):
    return [
        parameters(config),
        new_endpoint(endpoint),
        None if history is None else dataclasses.asdict(history),
        Decimal(str(length.total_seconds())),
    ]


def new_derivatives(config, snapshot, start, end):
    window = snapshot.get("_primary")
    return [parameters(config), new_snapshot(snapshot, window), window, start, end]


def new_graph(config, snapshot, start, end, anchor):
    flow = snapshot.get("flow_sql") or truth_sql.NO_FLOW
    funding = snapshot.get("funding_sql") or truth_sql.NO_FUNDING
    series = snapshot.get("series_sql") or truth_sql.NO_SERIES
    more = {
        "spot": plain(flow.spot),
        "perp": plain(flow.perp),
        "flips": plain(flow.flips),
        "dispersion": plain(funding.dispersion),
        "confirmations": plain(funding.confirmations),
        "tickers": plain(series.tickers),
    }
    return [parameters(config), new_snapshot(snapshot) | more, start, end, bool(anchor)]
