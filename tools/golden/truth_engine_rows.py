import dataclasses

from cases_truth_context_rows import given_snapshot, normalised, plain, stored_evidence, with_evidence
from truth_flow_rows import new_endpoint, new_funding, old_endpoint, old_funding

from tank.analysis import truth_sql

SHARED = ("relative", "flow", "liquidity", "supply", "series")
STAMPED = ("cutoff", "requested_cutoff", "assembled_at", "event_public_at")
EXTRA = (
    "event_id",
    "requested_cutoff",
    "event_public_at",
    "capture_status",
    "config_version",
    "code_version",
    *(name + suffix for name in STAMPED for suffix in ("_prec", "_prec_reason", "_bucket_anchor")),
)
VERSIONS = ("config_version", "code_version")
RUN = ("status", "started_at", "finished_at", "anchor")


def rows_of(records):
    return [dataclasses.asdict(record) for record in records]


def stored(snapshot):
    funding = snapshot.get("funding_sql") or truth_sql.NO_FUNDING
    volume = snapshot.get("volume_sql") or truth_sql.NO_VOLUME
    oi = snapshot.get("oi_sql") or truth_sql.NO_OI
    found = {name: stored_evidence(name, snapshot.get(name + "_sql")) for name in SHARED}
    found["funding"] = {
        "venues": [new_funding(normalised(record)) for record in funding.venues],
        "dispersion": rows_of(funding.dispersion),
        "confirmations": rows_of(funding.confirmations),
        "liquidations": rows_of(funding.liquidations),
    }
    found["volume"] = {
        "instruments": list(volume.instruments),
        "windows": rows_of(volume.windows),
        "normals": rows_of(volume.normals),
        "buckets": rows_of(volume.buckets),
    }
    found["oi"] = {
        "endpoints": [new_endpoint(normalised(record)) for record in oi.endpoints],
        "history": rows_of(oi.history),
    }
    return plain({name: rows for name, rows in found.items() if rows is not None})


def decoded(kind, rows):
    defaults = {field.name: None for field in dataclasses.fields(kind)}
    return tuple(kind.decode(defaults | row) for row in rows)


def revived(snapshot, evidence):
    oi, funding, volume = evidence["oi"], evidence["funding"], evidence["volume"]
    shared = {name: rows for name, rows in evidence.items() if name in SHARED}
    return with_evidence(snapshot, shared) | {
        "oi_sql": truth_sql.OiEvidence(
            endpoints=tuple(normalised(old_endpoint(row)) for row in oi["endpoints"]),
            history=decoded(truth_sql.OiHistory, oi["history"]),
        ),
        "funding_sql": truth_sql.FundingEvidence(
            venues=tuple(normalised(old_funding(row)) for row in funding["venues"]),
            dispersion=decoded(truth_sql.FundingDispersion, funding["dispersion"]),
            confirmations=decoded(truth_sql.FundingConfirmation, funding["confirmations"]),
            liquidations=decoded(truth_sql.LiquidationWindow, funding["liquidations"]),
        ),
        "volume_sql": truth_sql.VolumeEvidence(
            instruments=tuple(volume["instruments"]),
            windows=decoded(truth_sql.WindowVolume, volume["windows"]),
            normals=decoded(truth_sql.VolumeNormal, volume["normals"]),
            buckets=decoded(truth_sql.VolumeBucket, volume["buckets"]),
        ),
    }


def given(snapshot, config):
    row = given_snapshot(snapshot, snapshot["cutoff"], *EXTRA)
    row |= {name: config[name] for name in VERSIONS if name in config}
    if "backfill_runs" in snapshot:
        row["backfill_runs"] = [{name: run.get(name) for name in RUN} for run in snapshot["backfill_runs"]]
    return row


def thresholds(config):
    return plain({name: value for name, value in (config or {}).items() if name not in VERSIONS})
