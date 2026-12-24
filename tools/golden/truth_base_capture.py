import functools
import inspect
import json
import os
from contextlib import suppress

import pytest
from record import encode

from tank import clickhouse_market, storage
from tank.analysis import truth, truth_sql

EVIDENCE = (
    "relative_evidence",
    "volume_evidence",
    "oi_evidence",
    "funding_evidence",
    "flow_evidence",
    "liquidity_evidence",
    "supply_evidence",
    "series_evidence",
)
SNAPSHOT = (
    "token_id",
    "cutoff",
    "assembled_at",
    "anchor",
    "instruments",
    "semantics",
    "tokens",
    "sector_baskets",
    "series_coverage_counts",
    "relative_sql",
    "volume_sql",
    "flow_sql",
)
LOG = []


def logged(kind, **values):
    LOG.append({"kind": kind, **encode(values)})


def real(source):
    return isinstance(source, (clickhouse_market.ClickHouse, storage.PostgresRepository))


def watched_insert(original):
    @functools.wraps(original)
    async def insert(self, table, rows):
        rows = list(rows)
        await original(self, table, rows)
        logged("insert", table=table, rows=rows)

    return insert


def watched_supply(original):
    @functools.wraps(original)
    async def put(self, collection, records, *args, **kwargs):
        records = list(records)
        result = await original(self, collection, records, *args, **kwargs)
        logged("insert", table=collection, rows=records)
        return result

    return put


def watched_fetch(original):
    @functools.wraps(original)
    async def fetch(source, record, **values):
        rows = await original(source, record, **values)
        if real(source):
            logged("call", statement=record.statement, values=values, rows=rows)
        return rows

    return fetch


def watched_evidence(name, original):
    signature = inspect.signature(original)

    @functools.wraps(original)
    async def evidence(source, snapshot, *args, **kwargs):
        first = len(LOG)
        result = await original(source, snapshot, *args, **kwargs)
        if real(source):
            bound = signature.bind(source, snapshot, *args, **kwargs)
            bound.apply_defaults()
            given = {k: v for k, v in bound.arguments.items() if k not in ("ch", "repo", "snapshot")}
            shown = {k: snapshot[k] for k in SNAPSHOT if snapshot.get(k) is not None}
            with suppress(TypeError):
                logged("evidence", name=name, first=first, snapshot=shown, given=given)
        return result

    return evidence


clickhouse_market.ClickHouse.insert = watched_insert(clickhouse_market.ClickHouse.insert)
storage.PostgresRepository.put_market_batch = watched_supply(storage.PostgresRepository.put_market_batch)
truth_sql.fetch = watched_fetch(truth_sql.fetch)
truth_sql.fetch_postgres = watched_fetch(truth_sql.fetch_postgres)
for _name in EVIDENCE:
    setattr(truth, _name, watched_evidence(_name, getattr(truth, _name)))


@pytest.hookimpl(hookwrapper=True)
def pytest_runtest_call(item):
    LOG.clear()
    outcome = yield
    if outcome.excinfo is None and any(entry["kind"] == "call" for entry in LOG):
        with open(os.environ["TRUTH_BASE_CAPTURE"], "a") as out:
            name = item.nodeid.split("/")[-1].removesuffix("[asyncio]")
            out.write(json.dumps({"test": name, "log": LOG}) + "\n")
