import contextlib
import json
import logging
import random
from copy import deepcopy
from datetime import UTC, datetime, timedelta
from decimal import Decimal
from pathlib import Path
from types import SimpleNamespace
from urllib.parse import urlencode

REGISTRY = "internal/market/testdata/golden/registry.jsonl.gz"
SNAPSHOTS = "internal/market/testdata/golden/snapshots.jsonl.gz"
SUPPLY = "internal/supply/testdata/golden/supply.jsonl.gz"
NOW = datetime(2026, 12, 24, tzinfo=UTC)
KEY = "FAKE-etherscan-key"
A, B, C = ("0x" + digit * 40 for digit in "123")
W1, W2, W3 = ("0x" + digit * 40 for digit in "4ab")
OUTSIDE = "0x" + "5" * 40


class Unpaced(dict):
    def get(self, key, default=None):
        return None


class Lines(logging.Handler):
    def __init__(self):
        super().__init__()
        self.lines = []

    def emit(self, record):
        self.lines.append(record.levelname + " " + record.getMessage())


def fake_settings(documents, **fields):
    def load_config(name):
        if name not in documents:
            raise FileNotFoundError(name)
        return deepcopy(documents[name])

    return SimpleNamespace(
        load_config=load_config,
        user_agent="x",
        config_version="config",
        code_version="code",
        replay=False,
        **fields,
    )


@contextlib.contextmanager
def moving_clock():
    from tank import util
    from tank.market import service, supply
    from tank.sources import rate_limits

    moment = SimpleNamespace(now=NOW, mono=1000.0)
    clock = SimpleNamespace(monotonic=lambda: moment.mono)
    changes = [
        (util, "utcnow", lambda: moment.now),
        (supply, "utcnow", lambda: moment.now),
        (service, "utcnow", lambda: moment.now),
        (supply, "time", clock),
        (rate_limits, "time", clock),
        (rate_limits, "shared_request_budgets", rate_limits.SharedRequestBudgets()),
    ]
    before = [(module, name, getattr(module, name)) for module, name, _ in changes]
    for module, name, value in changes:
        setattr(module, name, value)
    try:
        yield moment
    finally:
        for module, name, value in before:
            setattr(module, name, value)


def stored(row):
    hidden = ("ts", "received_ts", "recorded_at", "config_version", "code_version")
    row = {k: v for k, v in row.items() if not k.startswith(hidden)}
    available, reason, chain = row.pop("available"), row.pop("reason", None), row.pop("chain", "")
    return {
        "token_id": row.pop("token_id"),
        "kind": {"INVENTORY": "EXCHANGE_INVENTORY"}.get(row["kind"], row["kind"]),
        "chain": chain,
        "reason": None if available else reason or "INCOMPLETE",
        "payload": {k: v for k, v in row.items() if k != "kind"},
    }


async def supply_passes(documents, answers, passes, key=KEY):
    import httpx

    from tank.market.service import MarketService
    from tank.market.supply import SupplyCapture
    from tank.storage import MemoryRepository

    asked, rows = [], []

    def respond(request):
        params = sorted((k, v) for k, v in request.url.params.multi_items() if k != "apikey")
        asked.append(str(request.url.copy_with(query=None)) + ("?" + urlencode(params) if params else ""))
        status, body = answers.get(asked[-1], [404, "absent"])
        if status == 0:
            raise httpx.ConnectError("down", request=request)
        return httpx.Response(status, text=body, headers={"Retry-After": "1"} if status == 429 else None)

    async def put(collection, key, row, **_):
        if collection == "mkt.supply_obs":
            from tank.util import jsonable

            rows.append(stored(market.provenance(jsonable(row))))

    log, lines = logging.getLogger("tank.market.supply"), Lines()
    log.addHandler(lines)
    log.setLevel(logging.INFO)
    results = []
    try:
        with moving_clock() as moment:
            async with httpx.AsyncClient(transport=httpx.MockTransport(respond)) as http:
                market = MarketService(
                    MemoryRepository(), fake_settings(documents, etherscan_api_key=key), http=http
                )
                market._last_request = Unpaced()
                market._put = put
                market._supply_refresh_resumed = True
                capture = SupplyCapture(market)
                for step in passes:
                    moment.now += timedelta(seconds=step["after_s"])
                    moment.mono += step["after_s"]
                    await capture.poll(set(step["hot"]))
                    results.append(
                        {"asked": asked[:], "rows": rows[:], "log": lines.lines[:]}
                        | {
                            "refreshed": sorted(
                                [token, kind, at.isoformat()]
                                for (token, kind), at in market._supply_refresh.items()
                            )
                        }
                    )
                    asked.clear()
                    rows.clear()
                    lines.lines.clear()
    finally:
        log.removeHandler(lines)
    return results


def refresh_due_table(rows):
    from tank.market.supply import refresh_due

    return [refresh_due(*row) for row in rows]


def cadences():
    from tank.market.supply import supply_cadences

    return [supply_cadences(False), supply_cadences(True)]


def unlock_dates(payload, now):
    from tank.market.supply import unlock_schedule

    return unlock_schedule(json.loads(payload, parse_float=Decimal), now=now)


def scan(chain, action, **params):
    module = "proxy" if action == "eth_call" else "account"
    fields = {"chainid": chain, "module": module, "action": action, **params}
    return "https://api.etherscan.io/v2/api?" + urlencode(sorted((k, str(v)) for k, v in fields.items()))


def decimals(chain, contract):
    return scan(chain, "eth_call", to=contract, data="0x313ce567", tag="latest")


def balance(chain, contract, wallet):
    return scan(chain, "tokenbalance", contractaddress=contract, address=wallet, tag="latest")


def transfers(chain, contract, wallet, page=1):
    return scan(
        chain, "tokentx", contractaddress=contract, address=wallet, page=page, offset=100, sort="desc"
    )


def ok(value):
    return [200, value if isinstance(value, str) else json.dumps(value)]


def scanned(result, status="1", message="OK"):
    return ok({"status": status, "message": message, "result": result})


NONE_FOUND = scanned([], "0", "No transactions found")


def move(number, *, age_s=60, source=OUTSIDE, target=W1, value="1500000", places="6", **fields):
    return {
        "hash": f"0x{number:064x}",
        "logIndex": str(number),
        "from": source,
        "to": target,
        "timeStamp": str(int(NOW.timestamp()) - age_s),
        "value": value,
        "tokenDecimal": places,
        **fields,
    }


def documents(tokens, *, wallets=(("one", [W1]),), per_day=None, catalog=None):
    limits = [{"provider": "other"}]
    if per_day is not None:
        limits.append({"provider": "etherscan", "tank_max_requests_per_day": per_day})
    return {
        "registry": {
            "tokens": tokens,
            "instruments": [],
            **({"lending_pool_catalog": catalog} if catalog else {}),
        },
        "semantics": {"metrics": []},
        "exchange_addresses": {
            "wallet_lists": [
                {"venue": venue, "commit": "commit-" + venue, "addresses": addresses}
                for venue, addresses in wallets
            ]
        },
        "api_limits": {"limits": limits},
    }


def evm(name="test:T", contracts=((1, A, 6),), **fields):
    chains = {1: "Ethereum", 8453: "Base", 56: "BNB Chain", 480: "World Chain"}
    return {
        "token_id": name,
        "contracts": [
            {
                "chain": chains[chain],
                "chain_id": chain,
                "address": address,
                **({"decimals": places} if places is not None else {}),
            }
            for chain, address, places in contracts
        ],
        "fundamentals_status": "NOT_SUPPORTED",
        "defillama_chain_name": "Ethereum",
        **fields,
    }


QUIET = {
    "https://yields.llama.fi/lendBorrow": ok([]),
    "https://stablecoins.llama.fi/stablecoincharts/Ethereum": ok([]),
}
ONCE = [{"after_s": 0, "hot": []}]


def inventory_cases():
    held = balance(1, A, W1)
    sent = transfers(1, A, W1)
    full = [move(i) for i in range(100)]
    yield (
        "plain",
        evm(),
        {held: scanned("2000000"), sent: scanned([move(1), move(2, source=W1.upper().replace("X", "x"))])},
    )
    yield "duplicate-rows", evm(), {held: scanned("1"), sent: scanned([move(1), move(2), move(1)])}
    yield "old-rows", evm(), {held: scanned("0"), sent: scanned([move(1, age_s=86400), move(2, age_s=86401)])}
    yield (
        "second-page",
        evm(),
        {
            held: scanned("12345678901234567890123456789"),
            sent: scanned(full),
            transfers(1, A, W1, 2): NONE_FOUND,
        },
    )
    yield "failed-transfers", evm(), {held: scanned("0"), sent: scanned("Query unavailable", "0", "NOTOK")}
    yield "failed-balance", evm(), {held: [500, "x" * 300], sent: NONE_FOUND}
    yield "limited-balance", evm(), {held: [429, ""], sent: NONE_FOUND}
    yield "down", evm(), {held: [0, ""], sent: [0, ""]}
    yield "not-a-number", evm(), {held: scanned("abc"), sent: NONE_FOUND}
    yield "no-result", evm(), {held: ok({"status": "1"}), sent: NONE_FOUND}
    yield "proxy-error", evm(), {held: ok({"error": {"code": 1}}), sent: NONE_FOUND}
    yield "not-json", evm(), {held: ok("<html>"), sent: NONE_FOUND}
    yield "a-list", evm(), {held: ok([1]), sent: NONE_FOUND}
    yield "odd-transfers", evm(), {held: scanned("5"), sent: scanned("text")}
    yield "broken-row", evm(), {held: scanned("5"), sent: scanned([move(1), move(2, tokenDecimal="")])}
    yield (
        "row-without-value",
        evm(),
        {
            held: scanned("5"),
            sent: scanned([{"timeStamp": move(1)["timeStamp"], "from": A, "to": B, "hash": "h"}]),
        },
    )
    yield (
        "large-scale",
        evm(contracts=((1, A, 77),)),
        {held: scanned("123"), sent: scanned([move(1, places="30", value="7")])},
    )
    yield "echoed-key", evm(), {held: scanned("bad key " + KEY, "0", "NOTOK"), sent: NONE_FOUND}
    for name, value in [
        ("found", "0x" + "0" * 62 + "12"),
        ("empty", "0x"),
        ("large", "0x100"),
        ("text", "0xzz"),
        ("number", 6),
    ]:
        yield (
            "decimals-" + name,
            evm(contracts=((1, A, None), (8453, B, 6))),
            {
                decimals(1, A): ok({"result": value}),
                held: scanned("1000000000000000000"),
                sent: NONE_FOUND,
                balance(8453, B, W1): scanned("7"),
                transfers(8453, B, W1): NONE_FOUND,
            },
        )
    unknown = evm(contracts=((1, A, 6),))
    unknown["contracts"].append({"chain": "Solana", "address": "So1"})
    unknown["contracts"].append({"chain": "Polygon", "address": C, "decimals": 0})
    yield "chains", unknown, {held: scanned("5"), sent: NONE_FOUND, balance(137, C, W1): scanned("9")}
    yield "native", evm(contracts=()), {}


def pool(iid, token=A, **fields):
    return {
        "pool": iid,
        "underlyingTokens": [token.upper().replace("X", "x")],
        "totalSupplyUsd": 100.5,
        "totalBorrowUsd": 33,
        "apyBaseBorrow": 2.125,
        **fields,
    }


def catalog():
    known = [
        ("allowed", "morpho-blue", "Ethereum"),
        ("other-chain", "aave-v3", "Base"),
        ("other-project", "compound-v3", "Ethereum"),
        ("empty", "euler", "Ethereum"),
    ]
    return {
        "source_url": "https://yields.llama.fi/pools",
        "captured_at": "2026-10-20T00:00:00+00:00",
        "source_sha256": "digest",
        "pools": [
            {"pool_id": iid, "project": project, "chain": chain, "underlying_tokens": [A]}
            for iid, project, chain in known
        ],
    }


def lending_cases():
    listed = [pool(iid) for iid in ("allowed", "other-chain", "other-project", "z-unknown", "a-unknown")]
    yield "pools", ok(listed)
    yield (
        "long-numbers",
        ok(
            '[{"pool":"allowed","underlyingTokens":["'
            + A
            + '"],"totalSupplyUsd":3e2,"totalBorrowUsd":100.10,"apyBaseBorrow":null}]'
        ),
    )
    yield (
        "zero-supply",
        ok([pool("empty", totalSupplyUsd=0), pool("allowed", totalBorrowUsd=None), pool("allowed", B)]),
    )
    yield "no-tokens", ok([pool("allowed", underlyingTokens=None)])
    yield "schema", ok({"data": []})
    yield "failure", [503, "maintenance"]


def day(days, seconds=0):
    return int((NOW - timedelta(days=days)).timestamp()) + seconds


def chart_cases():
    yield (
        "values",
        ok(
            [
                {"date": str(day(7)), "totalCirculatingUSD": {"peggedUSD": 7, "peggedEUR": 3.10}},
                {"date": str(day(1)), "totalCirculatingUSD": {"peggedUSD": 123456789012345.123}},
                {"date": str(day(0)), "totalCirculatingUSD": {}},
                {"date": str(day(0)), "totalCirculatingUSD": 5},
            ]
        ),
    )
    yield "empty", ok([])
    yield "schema", ok({})
    yield "missing-date", ok([{"totalCirculatingUSD": {"a": 1}}])
    yield "failure", [404, '{"error":"not found"}']


def fees(slug, kind):
    return f"https://api.llama.fi/summary/fees/{slug}?dataType={kind}"


KINDS = ("dailyFees", "dailyRevenue", "dailyHoldersRevenue")


def fundamentals_cases():
    chart = [[day(3), 10], [day(2), 11.50], [day(1), None]]
    good = ok({"total24h": 12.5, "total30d": 300, "totalDataChart": chart, "name": "x"})
    evidence = {"metrics": {"dailyHoldersRevenue": "NOT_SUPPORTED"}, "summary_id": "x"}
    one = {"fundamentals_status": "SUPPORTED", "defillama_protocol_slug": "one"}
    two = {"fundamentals_status": "SUPPORTED", "defillama_protocol_slugs": ["one", "two"]}
    yield "one", one, {fees("one", kind): good for kind in KINDS}
    yield "two", two, {fees(slug, kind): good for kind in KINDS for slug in ("one", "two")}
    yield (
        "partial",
        two | {"fundamentals_inference_limits": ["L"], "defillama_fee_scope": "S"},
        {
            fees("one", "dailyFees"): good,
            fees("two", "dailyFees"): ok({"total24h": 0, "totalDataChart": [[day(2), 1], [day(4), 2.25]]}),
            fees("one", "dailyRevenue"): ok({"totalDataChart": [[day(1), 3]]}),
            fees("two", "dailyRevenue"): [500, "oops"],
        },
    )
    yield "not-supported-metric", one | {"fundamentals_evidence": evidence}, {fees("one", "dailyFees"): good}
    yield "nothing", one, {fees("one", kind): ok({}) for kind in KINDS}
    yield "a-list", one, {fees("one", kind): ok([]) for kind in KINDS}
    yield "bad-total", one, {fees("one", kind): ok({"total24h": "x"}) for kind in KINDS}
    yield "no-slug", {"fundamentals_status": None, "fundamentals_evidence": evidence}, {}
    yield "unsupported", {"fundamentals_evidence": evidence}, {}


def unlock_payloads():
    points = [
        {"timestamp": day(5), "unlocked": 10},
        {"timestamp": day(-20), "unlocked": 99.5},
        {"timestamp": day(-3), "unlocked": 12.50},
        {"timestamp": day(-14), "unlocked": 20},
        {"timestamp": day(0), "unlocked": 11},
        {"timestamp": day(-7), "unlocked": 12.5},
        {"timestamp": day(-8), "unlocked": 12},
    ]
    yield (
        "mixed",
        {
            "documentedData": {
                "data": [{"label": "Team", "data": points}, {"label": "Investors", "data": points[:4]}]
            }
        },
    )
    yield "empty", {"documentedData": {"data": []}}
    yield "absent", {"documentedData": {}}
    yield "no-section", {}
    yield "one-point", {"documentedData": {"data": [{"label": "Team", "data": points[2:3]}]}}
    yield "missing-amount", {"documentedData": {"data": [{"label": "Team", "data": [{"timestamp": 1}]}]}}
    yield (
        "fractional-stamp",
        {
            "documentedData": {
                "data": [
                    {
                        "label": "T",
                        "data": [
                            {"timestamp": 1, "unlocked": "1"},
                            {
                                "timestamp": day(-1) + 0.5,
                                "unlocked": "1.000000000000000000000000000000000001",
                            },
                        ],
                    }
                ]
            }
        },
    )


def budget_scenario(seed):
    rng = random.Random(seed)
    tokens = [
        evm(
            f"evm:T{i}",
            contracts=[
                (chain, f"0x{i * 10 + chain % 7:040x}", rng.choice([6, 6, None]))
                for chain in rng.sample([1, 8453], rng.randint(1, 2))
            ],
        )
        for i in range(rng.randint(2, 5))
    ]
    wallets = [("one", [W1, W2]), ("two", [W3])][: rng.randint(1, 2)]
    answers = dict(QUIET)
    limit = scanned("Max daily rate limit reached. 100000 (100%) of 100000 day/limit", "0", "NOTOK")
    for token in tokens:
        for row in token["contracts"]:
            chain, address = row["chain_id"], row["address"]
            answers[decimals(chain, address)] = ok({"result": "0x06"})
            for _, listed in wallets:
                for wallet in listed:
                    pages = rng.choice([0, 0, 0, 1, 2])
                    answers[balance(chain, address, wallet)] = rng.choice(
                        [scanned(str(rng.randint(0, 10**9)))] * 9 + [limit]
                    )
                    for page in range(1, pages + 1):
                        rows = [move(page * 1000 + i, target=wallet) for i in range(100)]
                        answers[transfers(chain, address, wallet, page)] = scanned(
                            rows[: 100 if page < 3 else 3]
                        )
                    answers[transfers(chain, address, wallet, pages + 1)] = NONE_FOUND
    names = [token["token_id"] for token in tokens]
    return {
        "documents": documents(
            tokens, wallets=wallets, per_day=24 * rng.choice([6, 8, 15, 40]) if rng.random() < 0.8 else None
        ),
        "answers": answers,
        "passes": [
            {
                "after_s": rng.choice([0, 60, 600, 900, 3600, 21600, 86400]),
                "hot": rng.sample(names, rng.randint(0, 2)),
            }
            for _ in range(5)
        ],
    }


async def market_of(documents):
    from tank.market.service import MarketService
    from tank.storage import MemoryRepository

    async def put(collection, key, row, **_):
        await market.repo.put(collection, str(key), {"config_version": "config", **row})

    market = MarketService(MemoryRepository(), fake_settings(documents, data_dir="absent"), http=object())
    market._put = put
    return market


async def registry_views(documents, tokens):
    from tank.market.normalize import venue_key

    market, views = await market_of(documents), {}
    for token in tokens:
        own = [row for row in market.instruments.values() if row["token_id"] == token]
        peers = market._peer_instruments(token)
        views[token] = {
            "own": [[row["instrument_id"], venue_key(row)] for row in own],
            "peers": [row["instrument_id"] for row in peers],
            "semantics": market._instrument_semantics([*own, *peers]),
        }
        if len(tokens) > 5:
            views[token]["semantics"] = [
                [row["instrument_id"], row["metric_key"]] for row in views[token]["semantics"]
            ]
    return views


async def follow_orders(market, orders, moment):
    from tank.util import parse_time

    spans = [
        (parse_time(row["active_from"]), row["expires_at"] and parse_time(row["expires_at"]), row)
        for row in orders
    ]
    changes = {at for start, end, _ in spans for at in (start, end) if at is not None}
    tokens = {row["token_id"] for row in orders}
    for at in [NOW - timedelta(days=3000), *sorted(changes)]:
        moment.now = at
        for start, end, row in spans:
            key = row["token_id"] + ":" + row["event_id"]
            if start <= at and (end is None or end > at):
                hot = {"since": row["active_from"], "priority": 1, "expires_at": row["expires_at"]}
                await market.repo.put(
                    "mkt.hot_tokens", key, {"token_id": row["token_id"], "event_id": row["event_id"], **hot}
                )
            else:
                await market.repo.delete("mkt.hot_tokens", key)
        for token in market.tokens:
            hot = token in tokens and await market.repo.list("mkt.hot_tokens", filters={"token_id": token})
            await market._record_capture_tier(token, "HOT" if hot else "BASE", "x")
    moment.now = NOW


def known_tier(metadata):
    started = (NOW - timedelta(days=3000)).isoformat().replace("+00:00", "Z")
    if metadata["tier_effective_at"] == started:
        metadata["tier_effective_at"] = None
    return metadata


def stated_rows(result):
    stored = ("recorded_at", "config_version", "code_version", "semantic_fingerprint", "observed_at")
    if "supply" in result:
        listed = [
            {
                name: value
                for name, value in row.items()
                if (value is not None or name.endswith("ts_prec_reason")) and not name.startswith(stored)
            }
            for row in result["supply"]
        ]
        result["supply"] = sorted(listed, key=lambda row: (row["kind"], row.get("chain", ""), row["ts"]))
    if "backfill_runs" in result:
        kept = ("event_id", "token_id", "anchor", "status", "reason", "finished_at")
        result["backfill_runs"] = [{name: row[name] for name in kept} for row in result["backfill_runs"]]
    return result


async def capture_views(documents, orders, streams, asked):
    with moving_clock() as moment:
        market = await market_of(documents)
        await follow_orders(market, orders, moment)
        for index, row in enumerate(streams):
            await market.repo.put("mkt.capture_streams", str(index), row)
        return [known_tier(await market._capture_metadata(token, cutoff)) for token, cutoff in asked]


async def snapshots(documents, orders, streams, klines, supply, runs, asked):
    from tank.market import service
    from tank.time_precision import collection_clock

    before = service.time
    service.time = SimpleNamespace(monotonic=lambda: 1000.0)
    try:
        with moving_clock() as moment:
            market = await market_of(documents)
            await follow_orders(market, orders, moment)
            for index, row in enumerate(streams):
                await market.repo.put("mkt.capture_streams", str(index), row)
            for index, row in enumerate(klines):
                await market.repo.put("mkt.klines_1m", str(index), {"interval_s": 60, **row})
            for index, row in enumerate(supply):
                stamps = {
                    name: value
                    for field in ("ts", "received_ts")
                    for name, value in collection_clock(row["ts"]).fields(field).items()
                }
                await market.repo.put(
                    "mkt.supply_obs", str(index), {**row, **stamps, "recorded_at": stamps["ts"]}
                )
            for index, row in enumerate(runs):
                await market.repo.put(
                    "mkt.backfill_runs",
                    f"BF-{index}",
                    {**row, "backfill_id": f"BF-{index}", "started_at": row["anchor"]},
                )
            results = []
            for step in asked:
                if step["do"] == "wait":
                    result = await market.wait_capture(step["event_id"], step["token_id"], timeout_s=0)
                elif step["do"] == "condition":
                    result = await market.condition_snapshot(
                        step["token_id"],
                        step["cutoff"],
                        anchor=step["anchor"],
                        requirements=[{"metric": metric} for metric in step["metrics"]],
                    )
                else:
                    result = await market.snapshot(step["token_id"], step["cutoff"], step["anchor"])
                if "capture_metadata" in result:
                    known_tier(result["capture_metadata"])
                results.append(stated_rows(result))
            return results
    finally:
        service.time = before


def real_registry():
    import yaml

    root = Path(__file__).resolve().parents[2] / "config"
    registry = yaml.safe_load((root / "registry.yaml").read_text())
    return {
        "registry": {
            "tokens": [
                {name: row.get(name) for name in ("token_id", "symbol", "sector")}
                for row in registry["tokens"]
            ],
            "instruments": [
                {
                    name: row.get(name)
                    for name in ("instrument_id", "token_id", "venue", "market_type", "active")
                }
                for row in registry["instruments"]
            ],
            "sector_baskets": registry["sector_baskets"],
        },
        "semantics": yaml.safe_load((root / "semantics.yaml").read_text()),
    }


def small_registry():
    def listed(venue, market, base, **fields):
        token = {
            "BTC": "bitcoin:BTC",
            "ETH": "ethereum:ETH",
            "UNI": "uniswap:UNI",
            "CRV": "curve:CRV",
            "GRT": "graph:GRT",
        }[base]
        kind = "spot" if market == "SPOT" else "perp"
        return {
            "instrument_id": f"{venue}:{kind}:{base}",
            "token_id": token,
            "venue": venue,
            "market_type": market,
            "quote_asset": "USDT",
            "metadata_status": "LIVE_VERIFIED",
            **fields,
        }

    metric = {"semantic_confidence": "UNKNOWN", "confidence": 1, "critical": True, "cadence_s": 60}
    return {
        "registry": {
            "tokens": [
                {"token_id": "bitcoin:BTC", "symbol": "BTC", "sector": "BENCHMARK"},
                {"token_id": "ethereum:ETH", "symbol": "ETH", "sector": "BENCHMARK"},
                {"token_id": "uniswap:UNI", "symbol": "UNI", "sector": "DEX_EXECUTION"},
                {"token_id": "curve:CRV", "symbol": "CRV", "sector": "DEX_EXECUTION"},
                {"token_id": "graph:GRT", "symbol": "GRT", "sector": None},
            ],
            "instruments": [
                listed("binance", "SPOT", "BTC"),
                listed("binance", "SPOT", "ETH", active=False),
                listed("binance", "PERP_LINEAR", "UNI"),
                listed("okx", "PERP_LINEAR", "UNI", active=True),
                listed("bybit", "PERP_LINEAR", "UNI"),
                listed("hyperliquid", "PERP_LINEAR", "UNI"),
                listed("binance", "SPOT", "UNI"),
                listed("coinbase", "SPOT", "UNI"),
                listed("kraken", "SPOT", "CRV"),
                listed("binance.usdm", "SPOT", "GRT"),
                {"instrument_id": "kraken.pro:GRT", "token_id": "graph:GRT", "venue": "Kraken.Pro"},
            ],
            "sector_baskets": [
                {
                    "sector": "DEX_EXECUTION",
                    "constituents": ["uniswap:UNI", "curve:CRV"],
                    "weighting": "EQUAL",
                },
                {"sector": "BENCHMARK", "constituents": ["bitcoin:BTC", "ethereum:ETH"]},
                {"sector": None, "constituents": ["graph:GRT"]},
            ],
        },
        "semantics": {
            "metrics": [
                {"metric_key": key, **metric}
                for key in (
                    "binance.spot.aggTrade",
                    "binance.usdm.openInterest",
                    "binance.usdm.openInterestHist",
                    "bybit.linear.open-interest",
                    "kraken.spot.trade",
                    "hyperliquid.perp.ctx",
                    "okx.swap.open-interest",
                )
            ]
        },
        "thresholds": {
            "base_oi_funding_interval_s": 300,
            "hot_ticker_interval_s": 300,
            "book_interval_s": 10,
        },
    }


def iso_text(at):
    return at.isoformat().replace("+00:00", "Z")


def some_streams(rng, documents):
    rows = []
    for instrument in documents["registry"]["instruments"]:
        if rng.random() < 0.15:
            continue
        since = NOW - timedelta(seconds=rng.choice([30, 600, 7200, 90000]))
        seen = NOW - timedelta(seconds=rng.choice([0, 5, 400, 100000]))
        common = {"instrument_id": instrument["instrument_id"], "token_id": instrument["token_id"]}
        rows.append(
            {
                **common,
                "stream": "WS",
                "state": rng.choice(["CONNECTED", "CONNECTED", "CONNECTED", "DISCONNECTED"]),
                "updated_at": iso_text(NOW - timedelta(seconds=rng.choice([0, 30, 31]))),
                "connected_since": iso_text(since) if rng.random() < 0.9 else None,
                "watermark_ts": iso_text(seen) if rng.random() < 0.8 else None,
                "last_trade_ts": iso_text(seen) if rng.random() < 0.8 else None,
            }
        )
        polls = [iso_text(NOW - timedelta(seconds=60 * n)) for n in range(rng.randint(0, 5), -1, -1)]
        rows.append(
            {
                **common,
                "stream": "KLINES_POLL",
                "state": "CONNECTED",
                "updated_at": iso_text(NOW),
                "recent_polls": polls,
            }
        )
    return rows


def some_orders(rng, tokens, events=3):
    rows = []
    for token in tokens:
        for event in rng.sample(range(events), rng.randint(0, events)):
            start = NOW - timedelta(seconds=rng.randint(1, 200000))
            end = rng.choice([None, start + timedelta(seconds=rng.randint(1, 300000))])
            rows.append(
                {
                    "event_id": f"E{event}",
                    "token_id": token,
                    "active_from": iso_text(start),
                    "expires_at": end and iso_text(end),
                }
            )
    return rows


def some_cutoffs(rng, orders):
    moments = [NOW, NOW - timedelta(seconds=90), NOW - timedelta(hours=rng.randint(1, 60))]
    moments += [datetime.fromisoformat(row["active_from"]) for row in orders]
    return [iso_text(at) for at in moments]


def some_market(rng, documents):
    klines = []
    for instrument in documents["registry"]["instruments"]:
        for _ in range(rng.randint(0, 12)):
            opened = NOW - timedelta(
                minutes=rng.choice([1, 2, 60, 1440, 90 * 1440 - 1, 90 * 1440, 90 * 1440 + 1])
            )
            row = {
                "instrument_id": instrument["instrument_id"],
                "token_id": instrument["token_id"],
                "venue": instrument["venue"],
                "open_time": iso_text(opened),
                "c": rng.choice(["1.5", "2", "0", "-1"]),
                "complete": rng.random() < 0.8,
                "recorded_at": iso_text(rng.choice([opened, NOW, NOW + timedelta(seconds=1)])),
            }
            if all(
                (row["instrument_id"], row["open_time"]) != (k["instrument_id"], k["open_time"])
                for k in klines
            ):
                klines.append(row)
    kinds = [("LENDING", ""), ("UNLOCKS", ""), ("CHAIN_LIQUIDITY", "Base"), ("CHAIN_LIQUIDITY", "Ethereum")]
    supply = []
    for kind, chain in kinds:
        for hours in rng.sample(range(-1, 12), rng.randint(0, 4)):
            available = rng.random() < 0.6
            supply.append(
                {
                    "token_id": "uniswap:UNI",
                    "kind": kind,
                    **({"chain": chain} if chain else {}),
                    "ts": iso_text(NOW - timedelta(hours=hours)),
                    "available": available,
                    **({} if available else {"reason": "SOURCE_FAILED"}),
                    {"LENDING": "pools", "UNLOCKS": "unlocks"}.get(kind, "series"): [
                        {"amount": "1.50", "n": hours}
                    ],
                }
            )
    return klines, supply


def snapshot_scenario(seed):
    rng = random.Random(seed)
    documents, token = small_registry(), "uniswap:UNI"
    klines, supply = some_market(rng, documents)
    anchor = iso_text(NOW - timedelta(hours=5))
    status = rng.choice(["PENDING", "RUNNING", "COMPLETE", "PARTIAL", "FAILED"])
    opened = status in ("PENDING", "RUNNING")
    finished = None if opened else iso_text(NOW - timedelta(hours=1))
    reason = {"PARTIAL": "INCOMPLETE_VENUE_WINDOWS_EXCLUDED", "FAILED": "broken", "COMPLETE": None}
    run = {
        "event_id": "E0",
        "token_id": token,
        "anchor": anchor,
        "status": status,
        "reason": reason.get(status, "PRE_EVENT_CAPTURE_PENDING"),
        "finished_at": finished,
    }
    orders = [row for row in some_orders(rng, [token]) if row["event_id"] != "E0"]
    held = {"event_id": "E0", "token_id": token, "active_from": anchor, "expires_at": None}
    kinds = [
        {"type": "T0", "ts": anchor, "ts_prec": "EXACT"},
        {"type": "T1", "ts": anchor, "ts_prec": None},
        {"type": "KNOWN_TO_US_AT", "ts": anchor, "ts_prec": "COLLECTION_ONLY"},
    ]
    other = {"type": "T0", "ts": iso_text(NOW - timedelta(hours=6)), "ts_prec": "EXACT"}
    late, early = iso_text(NOW), iso_text(NOW - timedelta(hours=3, seconds=17))
    asked = [
        {"do": "snapshot", "token_id": token, "cutoff": late, "anchor": rng.choice(kinds)},
        {"do": "snapshot", "token_id": token, "cutoff": early, "anchor": other},
        {"do": "snapshot", "token_id": token, "cutoff": early, "anchor": None},
        {"do": "wait", "event_id": "E0", "token_id": token, "anchor": anchor},
        {"do": "snapshot", "token_id": token, "cutoff": late, "anchor": kinds[0]},
        {
            "do": "snapshot",
            "token_id": rng.choice(["graph:GRT", "bitcoin:BTC"]),
            "cutoff": late,
            "anchor": kinds[1],
        },
        {"do": "condition", "token_id": token, "cutoff": early, "anchor": kinds[2], "metrics": ["dc.class"]},
        {"do": "condition", "token_id": token, "cutoff": late, "anchor": None, "metrics": ["deriv.oi"]},
    ]
    return {
        "documents": documents,
        "orders": [held, *orders],
        "streams": some_streams(rng, documents),
        "klines": klines,
        "supply": supply,
        "runs": [run],
        "asked": asked,
    }


def market_cases():
    full, small = real_registry(), small_registry()
    yield (
        REGISTRY,
        "registry-of-the-service",
        registry_views,
        {
            "documents": full,
            "tokens": [row["token_id"] for row in full["registry"]["tokens"]],
        },
    )
    yield (
        REGISTRY,
        "registry-small",
        registry_views,
        {
            "documents": small,
            "tokens": [row["token_id"] for row in small["registry"]["tokens"]],
        },
    )
    for seed in range(60):
        rng = random.Random(seed)
        orders = some_orders(rng, ["uniswap:UNI", "bitcoin:BTC"])
        yield (
            REGISTRY,
            f"capture-{seed}",
            capture_views,
            {
                "documents": small if seed % 2 else {**small, "thresholds": {}},
                "orders": orders,
                "streams": some_streams(rng, small),
                "asked": [
                    [token, cutoff]
                    for cutoff in some_cutoffs(rng, orders)
                    for token in ("uniswap:UNI", "bitcoin:BTC", "graph:GRT")
                ],
            },
        )
    for seed in range(12):
        yield SNAPSHOTS, f"snapshot-{seed}", snapshots, snapshot_scenario(seed)


def cases():
    yield from market_cases()

    def one(token, answers, **fields):
        return {"documents": documents([token], **fields), "answers": QUIET | answers, "passes": ONCE}

    for name, token, answers in inventory_cases():
        yield SUPPLY, "inventory-" + name, supply_passes, one(token, answers, wallets=[("one", [W1])])
    two = evm(contracts=((1, A, 6),))
    found = {
        balance(1, A, W1): scanned("1"),
        balance(1, A, W2): scanned("2"),
        balance(1, A, W3): scanned("3"),
        transfers(1, A, W1): scanned([move(1), move(2, source=W2)]),
        transfers(1, A, W3): scanned([move(1, target=W3)]),
    }
    yield (
        SUPPLY,
        "inventory-groups",
        supply_passes,
        one(two, found, wallets=[("one", [W1, W2]), ("two", [W3])]),
    )
    yield SUPPLY, "inventory-no-key", supply_passes, one(two, found) | {"key": None}
    for name, answer in lending_cases():
        yield (
            SUPPLY,
            "lending-" + name,
            supply_passes,
            one(evm(), {"https://yields.llama.fi/lendBorrow": answer}, catalog=catalog()),
        )
    for name, answer in chart_cases():
        chart = {"https://stablecoins.llama.fi/stablecoincharts/BSC": answer}
        for label, fields in [
            ("listed", {"settlement_chains": ["BNB Chain", "Ethereum"]}),
            ("chains", {"defillama_chain_name": None, "chains": ["BNB Chain"]}),
            (
                "contracts",
                {
                    "defillama_chain_name": None,
                    "contracts": evm(contracts=((8453, B, 6), (56, A, 6)))["contracts"],
                },
            ),
        ]:
            yield SUPPLY, f"chain-{name}-{label}", supply_passes, one(evm() | fields, chart)
    yield SUPPLY, "chain-none", supply_passes, one(evm(defillama_chain_name=None, contracts=()), {})
    for name, fields, answers in fundamentals_cases():
        yield SUPPLY, "fundamentals-" + name, supply_passes, one(evm() | fields, answers)
    for name, payload in unlock_payloads():
        yield SUPPLY, "unlocks-" + name, unlock_dates, {"payload": json.dumps(payload), "now": NOW}
    yield SUPPLY, "unlocks-failure", supply_passes, one(evm(unlock_slug="slug"), {})
    for seed in range(40):
        yield SUPPLY, f"passes-{seed}", supply_passes, budget_scenario(seed)
    rng = random.Random(1)
    ages = [
        [
            rng.choice([0, 539, 540, 1439, 1440, 19439, 19440, rng.randint(0, 30000)]),
            rng.choice([900, 1800, 21600, 86400]),
            rng.choice([60, 180, 600, 4000]),
        ]
        for _ in range(300)
    ]
    yield SUPPLY, "refresh-due", refresh_due_table, {"rows": ages}
    yield SUPPLY, "cadences", cadences, {}
