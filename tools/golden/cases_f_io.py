"""Vectors of the foundation packages clickhouse, condexpr, eventtime, httpx, ratebudget and rawfiles."""

import re
import tempfile
from datetime import UTC, datetime, timedelta
from decimal import Decimal
from pathlib import Path
from types import SimpleNamespace

import httpx

from tank.clickhouse_market import Query, _literal
from tank.event_tools import (
    AGENT_WATCH_METRICS,
    CATEGORICAL_WATCH_METRICS,
    EventToolService,
    known_at,
    write_evidence_bundle,
)
from tank.market.capture import event_anchor, t0_pending
from tank.scheduler import Scheduler, compare
from tank.sources import parsers
from tank.sources.capture_fetch import is_exchange_url
from tank.sources.raw_store import raw_item_path
from tank.util import iso, parse_time

CONDEXPR = "internal/condexpr/testdata/golden/condexpr.jsonl.gz"
EVENTTIME = "internal/eventtime/testdata/golden/eventtime.jsonl.gz"
CLICKHOUSE = "internal/clickhouse/testdata/golden/clickhouse.jsonl.gz"
HTTPX = "internal/httpx/testdata/golden/httpx.jsonl.gz"
RATEBUDGET = "internal/ratebudget/testdata/golden/ratebudget.jsonl.gz"
RAWFILES = "internal/rawfiles/testdata/golden/rawfiles.jsonl.gz"

T0 = "2026-10-30T06:00:00Z"
T1 = "2026-10-27T13:00:00Z"
NOW = "2026-12-24T00:00:00Z"


def metrics():
    return {"supported": sorted(AGENT_WATCH_METRICS), "categorical": sorted(CATEGORICAL_WATCH_METRICS)}


def requirements(expression):
    return [[row["metric"], row["window"]] for row in Scheduler.condition_requirements(expression)]


def anchor(event, at):
    return event_anchor(event, at)


def known(row):
    value = known_at(row)
    return None if value is None else iso(value)


def literal(value, kind):
    return _literal(typed(value, kind))


def typed(value, kind):
    if kind.startswith("DateTime64"):
        return parse_time(value)
    if kind == "Decimal":
        return Decimal(value)
    return value


def predicate(parameters):
    query = Query()
    for clause, value, kind in parameters:
        query.where(clause + " " + query.param(typed(value, kind), kind))
    return {
        "predicate": query.predicate(),
        "params": {name: value for name, (value, _) in query.params.items()},
    }


def rewrite(statement, database):
    return statement if database == "mkt" else re.sub(r"\bmkt\b", database, statement)


def status_error(status, url, headers):
    response = httpx.Response(status, headers=headers, request=httpx.Request("GET", url))
    try:
        response.raise_for_status()
    except httpx.HTTPStatusError as error:
        return str(error)
    return None


def retry_after(header):
    try:
        value = float(header)
        return None if value != value else value
    except ValueError:
        moment = parsers.published(header)
        return None if moment is None else (parse_time(moment) - parse_time(NOW)).total_seconds()


def fetch_url(url):
    tools = SimpleNamespace(settings=SimpleNamespace())
    tools.validate_evidence_url = lambda value: EventToolService.validate_evidence_url(tools, value)
    EventToolService.validate_fetch_url(tools, url)


def bucket_name(key, capacity, window_s):
    return f"{key}|{float(window_s)!r}|{float(capacity)!r}"


def item_path(source_id, item_id, observed_at):
    root = Path("/data")
    return str(raw_item_path(root, source_id, item_id, observed_at).relative_to(root))


def bundle(value):
    with tempfile.TemporaryDirectory() as root:
        digest, path = write_evidence_bundle(value, root)
        return {"digest": digest, "name": Path(path).name, "bundle": value}


def comparisons():
    majority = {"kind": "EXACT_STRICT_MAJORITY", "value": 0.5, "strict_majority": True}
    values = [
        None,
        True,
        False,
        0,
        1,
        -1,
        0.5,
        0.6,
        1e16,
        1e-7,
        "0.6",
        "0.60",
        " 1 ",
        "1_0",
        "_1",
        "1__0",
        "1e0",
        "+1",
        "-0",
        ".5",
        "5.",
        "0.5",
        "1e999999999",
        "1e99999999999999999999",
        "1e-400",
        "NaN",
        "nan",
        "sNaN",
        "nan12",
        "nanx",
        "Infinity",
        "-inf",
        "\u0661\u0662",
        "\u00a01\u2003",
        "\x1c1\x1f",
        "",
        "e5",
        "1e",
        "BUY",
        "SELL",
        [],
        [1],
        ["BUY", "SELL"],
        ["1", 0.6, True, None],
        {"a": 1},
        majority,
        {**majority, "strict_majority": False},
        {**majority, "value": None},
        {"kind": "EXACT_STRICT_MAJORITY", "value": 0.7},
        {"kind": "OTHER", "value": 0.7},
        123456789012345678901234567890,
        "123456789012345678901234567890.000",
        "0.3333333333333333333333333333333333333333333334",
        0.3333333333333333,
    ]
    for operator, step in (
        (">", 1),
        (">=", 4),
        ("<", 4),
        ("<=", 3),
        ("==", 1),
        ("!=", 4),
        ("in", 2),
        ("~", 9),
    ):
        for actual in values:
            for target in values[::step]:
                yield [actual, operator, target]


def expressions():
    leaf = {"metric": "spot.cohort.direction", "window": "W4H", "op": "==", "value": "BUY"}
    bare = {"metric": "liq.spread_ratio", "op": ">", "value": 2}
    event = {"metric": "event.state", "op": "==", "value": "EXECUTED"}
    outcome = {"metric": "milestone.outcome", "op": "==", "value": "PASSED"}
    persistent = {**leaf, "persist": {"count": 3, "unit": "consecutive_windows"}}
    yield from (
        leaf,
        bare,
        event,
        outcome,
        persistent,
        {"all": []},
        {"all": [leaf, event, bare]},
        {"all": [leaf, {"all": [bare, persistent]}, outcome]},
        {"review_at": T0, "review_question": "Did it ship?"},
        {"review_at": T0},
        {"window": "W1H", "op": "==", "value": 1},
        {"milestone": {"kind": "launch"}, **leaf},
    )


def events():
    base = {"public_at": T1, "public_at_prec": "EXACT", "state_verified": True}
    yield from (
        {**base, "event_time": T0, "event_time_prec": "EXACT"},
        {**base, "event_time": T0, "event_time_precision": "EXACT"},
        {**base, "event_time": T0, "event_time_prec": None, "event_time_precision": "EXACT"},
        {**base, "event_time": T0, "event_time_prec": "EXACT", "state_verified": False},
        {**base, "event_time": T0, "event_time_prec": "BUCKET(1d)"},
        {**base, "event_time": T0, "event_time_prec": "EXACT", "event_time_precision": "BUCKET(1h)"},
        {**base, "event_time": T0},
        {**base, "event_time": {"value": T0, "precision": "EXACT"}},
        {**base, "event_time": {"ts": T0, "prec": "EXACT"}},
        {**base, "event_time": {"value": T0, "precision": None, "prec": "EXACT"}},
        {**base, "event_time": {"value": None, "precision": "EXACT"}},
        {**base, "event_time": {}, "event_time_prec": "EXACT"},
        {"public_at": T1, "public_at_prec": "BUCKET(1h)", "public_at_bucket_anchor": "END"},
        {"public_at": T1},
        {"public_at": None, "known_to_us_at": T1, "known_to_us_at_prec": "COLLECTION_ONLY"},
        {"public_at": {"value": None}, "known_to_us_at": T1},
        {"known_to_us_at": "2026-10-27T13:00:00.250000+03:00"},
        {"event_time": T0, "event_time_prec": "EXACT"},
        {},
    )


def facts():
    late = {"evidence_mode": "HISTORICAL_RECONSTRUCTION", "observed_at": NOW, "schedule_as_of": T1}
    yield from (
        {},
        {"observed_at": T1, "captured_at": T0},
        {"captured_at": T0},
        {"observed_at": "", "captured_at": T0},
        late,
        {**late, "schedule_as_of_prec": "EXACT"},
        {**late, "schedule_as_of_prec": "BUCKET(1d)"},
        {**late, "schedule_as_of_prec": "BUCKET(1d)", "schedule_as_of_bucket_anchor": "END"},
        {**late, "schedule_as_of_prec": "BUCKET(1d)", "schedule_as_of_bucket_anchor": "UNSPECIFIED"},
        {**late, "observed_at": None},
        {**late, "schedule_as_of": None},
        {**late, "evidence_mode": "LIVE"},
    )


def literals():
    yield from (
        ["2026-10-27T13:00:00Z", "DateTime64(6, 'UTC')"],
        ["2026-10-27T13:00:00.25+03:00", "DateTime64(6, 'UTC')"],
        [True, "Bool"],
        [False, "Bool"],
        ["a'b\\c", "String"],
        ["\u20ac\n", "String"],
        ["1.50", "Decimal"],
        ["1E+5", "Decimal"],
        [7, "Int64"],
        [0.1, "Float64"],
        [1e16, "Float64"],
        [1e-7, "Float64"],
        [[], "Array(String)"],
        [["a", "b'c", "d\\e"], "Array(String)"],
        [["a", 1, True, 2.0], "Array(String)"],
    )


def urls():
    yield from (
        "https://e.org/a?b=1",
        "http://e.org/a",
        "https://user:pw@e.org/",
        "https://user@e.org/",
        "https://@e.org/",
        "https://e.org/?api_key=x",
        "https://e.org/?API_KEY=",
        "https://e.org/?a=1&Access_Token=x",
        "https://e.org/?api%5Fkey=x",
        "https://e.org/?api+key=x",
        "http://e.org/?apikey=x",
        "https://e.org/100%/x",
        "https://e.org/?q=apikey",
        "ftp://e.org/",
        "HTTPS://E.org/",
        "https://e.org/#api_key=x",
        "https://127.0.0.1/",
    )


def cases():
    yield CONDEXPR, "metrics", metrics, []
    for index, args in enumerate(comparisons()):
        yield CONDEXPR, f"compare-{index}", compare, args
    for index, expression in enumerate(expressions()):
        yield CONDEXPR, f"requirements-{index}", requirements, [expression]

    moments = [None, "2026-10-27T13:35:00Z", T0, "2026-10-30T06:01:00Z"]
    for index, event in enumerate(events()):
        for position, at in enumerate(moments):
            yield EVENTTIME, f"anchor-{index}-{position}", anchor, [event, at]
            if at is not None:
                yield EVENTTIME, f"pending-{index}-{position}", t0_pending, [event, at]
    for index, row in enumerate(facts()):
        yield EVENTTIME, f"known-{index}", known, [row]

    for index, args in enumerate(literals()):
        yield CLICKHOUSE, f"literal-{index}", literal, args
    yield CLICKHOUSE, "predicate-empty", predicate, [[]]
    yield (
        CLICKHOUSE,
        "predicate-mixed",
        predicate,
        [
            [
                ["`ts` >=", T1, "DateTime64(6, 'UTC')"],
                ["instrument_id IN", ["a", "b'c"], "Array(String)"],
                ["`closed` =", True, "Bool"],
                ["storage_key IN", [], "Array(String)"],
                ["storage_key >", "k", "String"],
            ]
        ],
    )
    for index, statement in enumerate(
        (
            "SELECT * FROM mkt.trades WHERE database = 'mkt'",
            "DROP DATABASE IF EXISTS mkt",
            "mkt_x xmkt mktmkt mkt",
            "\u044fmkt mkt\u044f (mkt) \u20acmkt",
            "",
        )
    ):
        for database in ("mkt", "replay_ab12"):
            yield CLICKHOUSE, f"rewrite-{index}-{database}", rewrite, [statement, database]

    for status in (100, 200, 204, 301, 304, 400, 403, 404, 418, 422, 429, 500, 503, 600):
        yield HTTPX, f"status-{status}", status_error, [status, "https://e.org/a?b=c%20d", {}]
    yield HTTPX, "status-redirect", status_error, [302, "https://e.org", {"Location": "/z"}]
    for index, header in enumerate(
        (
            "5",
            " 2.5 ",
            "-3",
            "1e3",
            "nan",
            "soon",
            "Thu, 24 Dec 2026 00:01:30 GMT",
            "Thu, 24 Dec 2026 03:01:30 +0300",
            "Wednesday, 23-Dec-26 23:59:00 GMT",
            "2026-12-24T00:00:10+00:00",
            "Thu Dec 24 00:01:30 2026",
        )
    ):
        yield HTTPX, f"retry-{index}", retry_after, [header]
    for index, url in enumerate(urls()):
        yield HTTPX, f"fetch-url-{index}", fetch_url, [url]
    for index, host in enumerate(
        (
            "api.binance.com",
            "FAPI.binance.com",
            "www.binance.com",
            "data.binance.vision",
            "api.exchange.coinbase.com",
            "api.kraken.com",
            "www.okx.com",
            "openapi.okx.com",
            "api.bybit.com",
            "api.hyperliquid.xyz",
            "okx.com",
            "api.binance.com.example.org",
            "sec.gov",
        )
    ):
        yield HTTPX, f"exchange-{index}", is_exchange_url, [f"https://{host}/x"]

    for index, args in enumerate(
        (
            ["sec.gov", 5, 1],
            ["www.sec.gov", 300, 60],
            ["api.etherscan.io", 50000 / 24, 3600],
            ["api.etherscan.io", 50000, 86400],
            ["a", 0.1, 1e16],
        )
    ):
        yield RATEBUDGET, f"name-{index}", bucket_name, args

    offset = (datetime(2026, 10, 18, 0, 30, tzinfo=UTC) - timedelta(hours=3)).isoformat()
    for index, args in enumerate(
        (
            ["S01", "ITM_example", offset],
            ["S01", "ITM-1", "2026-01-02T23:59:59.999999Z"],
            ["../escape", "ITM_example", T1],
            ["S01", "", T1],
            ["S01", "a\n", T1],
            ["S01", "a.b", T1],
            ["\u0421", "a", T1],
        )
    ):
        yield RAWFILES, f"path-{index}", item_path, args
    for index, value in enumerate(
        (
            {},
            {"rows": [{"b": 2}, {"a": 1}, {"b": 1.0}], "text": "\u20ac<&>\u2028", "none": None},
            {"plain": [3, 1, 2], "mixed": [{"z": 1}, 5, "a"], "nested": {"rows": [{"b": 1}, {"a": 1}]}},
        )
    ):
        yield RAWFILES, f"bundle-{index}", bundle, [value]
