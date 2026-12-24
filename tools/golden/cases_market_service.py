import contextlib
import json
import logging
import random
from copy import deepcopy
from datetime import UTC, datetime, timedelta
from decimal import Decimal
from types import SimpleNamespace
from urllib.parse import urlencode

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


def cases():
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
