import asyncio
import contextlib
import hashlib
import json
import logging
import os
import tempfile
from pathlib import Path

import yaml

from tank import storage
from tank.bootstrap import validate_registry
from tank.settings import Settings, configured_values, resolve_versions
from tank.sources import rate_limits

SETTINGS = "internal/config/testdata/golden/settings.jsonl.gz"
RESOLVE = "internal/config/testdata/golden/resolve.jsonl.gz"
REGISTRY = "internal/config/testdata/golden/registry.jsonl.gz"
DELAY = "internal/workloop/testdata/golden/delay.jsonl.gz"
WINDOW = "internal/ratebudget/testdata/golden/window.jsonl.gz"

FIELDS = (
    "data_dir",
    "config_dir",
    "database_url",
    "clickhouse_url",
    "tank_db_password",
    "codex_gateway_host",
    "codex_gateway_port",
    "codex_gateway_key",
    "codex_auth_path",
    "foundry_endpoint",
    "foundry_deployment",
    "foundry_api_key",
    "telegram_token",
    "telegram_alerts_chat",
    "telegram_ops_chat",
    "token_context_enabled",
    "ops_progress_enabled",
    "ops_progress_delay_s",
    "etherscan_api_key",
    "user_agent",
    "apify_api_token",
    "build_sha",
    "replay",
    "retention_hour_utc",
    "shutdown_grace_s",
)


@contextlib.contextmanager
def environment(values):
    before = dict(os.environ)
    os.environ.clear()
    os.environ.update({"HOME": "/home/tester", **values})
    try:
        yield
    finally:
        os.environ.clear()
        os.environ.update(before)


def scratch():
    return tempfile.TemporaryDirectory(prefix="tankgo-config-")


def load_settings(env, dotenv):
    messages = []
    handler = logging.Handler()
    handler.emit = lambda row: messages.append(row.getMessage())
    logger = logging.getLogger("tank.settings")
    propagate, logger.propagate = logger.propagate, False
    logger.addHandler(handler)
    try:
        with scratch() as directory, environment(env):
            path = Path(directory) / "env"
            if dotenv is not None:
                path.write_bytes(dotenv.encode())
            try:
                settings = Settings(_env_file=path)
            except ValueError:
                return {"invalid": True}
    finally:
        logger.removeHandler(handler)
        logger.propagate = propagate
    out = {}
    for name in FIELDS:
        value = getattr(settings, name)
        out[name] = str(value) if isinstance(value, Path) else value
    out["warnings"] = messages
    return out


def resolve(files, build_sha):
    with scratch() as directory, environment({}):
        root = Path(directory)
        for name, content in files.items():
            path = root / "config" / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(content.encode())
        settings = Settings(
            _env_file=None, config_dir=root / "config", data_dir=root / "data", build_sha=build_sha
        )
        try:
            frozen = resolve_versions(settings)
        except ValueError as error:
            return {"error": str(error).replace(str(root), "")}
        yaml_files = [name for name in files if name.endswith((".yaml", ".yml")) and frozen.has_config(name)]
        parsed = {name: frozen.load_config(name) for name in yaml_files}
        return {
            "config_version": frozen.config_version,
            "configured": configured_values(frozen),
            "parsed": json.dumps(parsed, ensure_ascii=False),
        }


def ordered_digest(text):
    value = yaml.safe_load(text)
    return hashlib.sha256(json.dumps(value, ensure_ascii=False).encode()).hexdigest()


def admissions(capacity, window, requests):
    budgets = rate_limits.SharedRequestBudgets()
    clock = rate_limits.time
    rate_limits.time = SimpleClock()
    try:
        return asyncio.run(waits(budgets, capacity, window, requests))
    finally:
        rate_limits.time = clock


class SimpleClock:
    now = 0.0

    def monotonic(self):
        return self.now


async def waits(budgets, capacity, window, requests):
    out = []
    for at, weight in requests:
        rate_limits.time.now = at
        out.append(await budgets.try_acquire("k", capacity, window, weight=weight))
    return out


def retry_delay(kind, attempts):
    return storage.retry_delay(kind, attempts)


def registry(documents):
    with scratch() as directory, environment({}):
        root = Path(directory)
        for name in ("sources", "registry", "dependency_map", "semantics", "exchange_addresses"):
            (root / f"{name}.yaml").write_text(documents.get(name, "{}"))
        validate_registry(Settings(_env_file=None, config_dir=root))
    return "valid"


def live_registry():
    root = Path(__file__).resolve().parents[2] / "config"
    with environment({}):
        validate_registry(Settings(_env_file=None, config_dir=root))
    return "valid"


BOOLEANS = [
    "true",
    "1",
    "YES",
    "on",
    "t",
    "y",
    "Y",
    "off",
    "N",
    "no",
    "f",
    "FALSE",
    "0",
    "",
    "True ",
    " 1",
    "2",
    "yess",
    "null",
]
INTEGERS = [
    "8",
    "8.0",
    "8.5",
    "+8",
    "-8",
    "0x8",
    " 8 ",
    "08",
    "1_0",
    "",
    "8.",
    "8.0_0",
    ".0",
    "-0",
    "--1",
    "1__0",
    "_1",
    "1_",
    "+ 8",
    "8.00",
    "8.000001",
    "1e2",
    "\u0663",
    "8.0_",
    "0b1",
    "-8.0",
    "+8.0",
    "00",
    "0_1",
    "\u00a08",
    " 8.0 ",
    "1_000.0",
    "8\n",
    "\x0b8",
    "\x1c8",
    "+-1",
    "-_1",
    "0.0",
    "-",
    "+",
    " ",
    "text",
]
FLOATS = [
    "0",
    "60",
    "60.1",
    "60.0000001",
    "-1",
    "nan",
    "inf",
    "Infinity",
    "1e1",
    " 5 ",
    "1_0",
    "",
    "1_0.5",
    "1__0",
    "_1",
    "1_",
    ".5",
    "5.",
    "+5",
    "1E+1",
    "0x1p1",
    "\u0663",
    "1e-400",
    "5\n",
    "\u00a05",
    "5 5",
    "1_e1",
    "1e1_0",
    "1._5",
    "5f",
    "\x0b5",
    "\x1c5",
    "1e0_0",
    "+.5",
    "+ 5",
    ".",
    "e1",
    "0.25",
    "15.000001",
]
DOTENVS = [
    "export TANK_RETENTION_HOUR_UTC=3 # c\nTANK_FOUNDRY_DEPLOYMENT='a b'\nTANK_USER_AGENT=zz\nTANK_BUILD_SHA\nFOO=1\n",
    "\ufeffTANK_RETENTION_HOUR_UTC=4\r\nTANK_FOUNDRY_DEPLOYMENT=x\r\n",
    "TANK_FOUNDRY_DEPLOYMENT=\"a\\n\\t\\\"b\\\\ \\q\"\nTANK_BUILD_SHA='it\\'s \\n \\\\'\n",
    "TANK_FOUNDRY_DEPLOYMENT=a#b #c\nTANK_BUILD_SHA=#novalue\n",
    "TANK_FOUNDRY_DEPLOYMENT= # comment\nTANK_BUILD_SHA=  spaced value  \t\n",
    "A=one\nTANK_FOUNDRY_DEPLOYMENT=${A}-${B:-two}-${MISSING}-$A-${OUTER}\nTANK_BUILD_SHA='${A}'\n",
    "OUTER=file\nTANK_FOUNDRY_DEPLOYMENT=${OUTER}\n",
    "TANK_FOUNDRY_DEPLOYMENT=${LATER}\nLATER=x\nTANK_FOUNDRY_DEPLOYMENT=${LATER}y\n",
    'TANK_FOUNDRY_DEPLOYMENT="unterminated\nTANK_BUILD_SHA=after\n',
    "TANK_FOUNDRY_DEPLOYMENT='x' junk\nTANK_BUILD_SHA=after\n",
    'TANK_FOUNDRY_DEPLOYMENT="two\nlines" # c\nTANK_BUILD_SHA=after',
    "=x\n'TANK_BUILD_SHA' = quoted\n  # note\n\n\nTANK_RETENTION_HOUR_UTC : 5\n",
    "TANK_BUILD_SHA=one\nTANK_BUILD_SHA\n",
    "tank_build_sha=lower\nexport\tTANK_FOUNDRY_DEPLOYMENT\t=\ttab\n",
    "exportTANK_BUILD_SHA=x\nTANK_BUILD_SHA=a\u00a0#b\n",
    'TANK_FOUNDRY_DEPLOYMENT=\nTANK_BUILD_SHA=""\n',
    "TANK_FOUNDRY_DEPLOYMENT=${A:-${B}}\nTANK_BUILD_SHA=${A:b}\n",
    "TANK_FOUNDRY_DEPLOYMENT=a\x0b#b\nTANK_BUILD_SHA=\u043f\u0440\u0438\u0432\u0435\u0442 \u043c\u0438\u0440\n",
]
ENVIRONMENTS = [
    {},
    {"tank_retention_hour_utc": "9"},
    {"TANK_TELEGRAM_TOKEN": "a", "TELEGRAM_BOT_TOKEN": "b"},
    {"TANK_TELEGRAM_TOKEN": "", "TELEGRAM_BOT_TOKEN": "b"},
    {"telegram_token": "low"},
    {"FOUNDRY_API_KEY": "raw"},
    {"FOUNDRY_API_KEY": "raw", "TANK_FOUNDRY_API_KEY": "prefixed"},
    {"CODEX_GATEWAY_KEY": "g", "ETHERSCAN_API_KEY": "e", "APIFY_API_TOKEN": "p"},
    {"codex_gateway_key": "g", "etherscan_api_key": "e", "apify_api_token": "p", "foundry_api_key": "f"},
    {"TANK_DB_PASSWORD": "p@ s/~\u00e9+"},
    {"TANK_DB_PASSWORD": " x\n"},
    {"TANK_DB_PASSWORD": ""},
    {"TANK_DB_PASSWORD": "p", "TANK_DATABASE_URL": ""},
    {"TANK_DB_PASSWORD": "p", "TANK_DATABASE_URL": "postgresql://explicit/x"},
    {"TANK_DATA_DIR": "", "TANK_CLICKHOUSE_URL": ""},
    {"TANK_DATA_DIR": "/a//b/./c/../d/", "TANK_CONFIG_DIR": "./x/"},
    {"TANK_DATA_DIR": "//m//n", "TANK_CONFIG_DIR": "//"},
    {"TANK_DATA_DIR": "///a", "TANK_CONFIG_DIR": "/"},
    {"TANK_CODEX_AUTH_PATH": "~/x"},
    {"CODEX_HOME": ""},
    {"CODEX_HOME": "~/cc"},
    {"CODEX_HOME": "~"},
    {"CODEX_HOME": "/custom/codex/"},
    {"CODEX_HOME": "relative"},
    {"HOME": ""},
    {"HOME": "/other/"},
    {"TANK_CODEX_GATEWAY_PORT": "99999", "TANK_CODEX_GATEWAY_HOST": "127.0.0.1"},
    {"TANK_USER_AGENT": "u", "TANK_TELEGRAM_ALERTS_CHAT": "c", "TANK_TELEGRAM_OPS_CHAT": "d"},
    {"TANK_TELEGRAM_OPS_CHAT": "d", "TANK_USER_AGENT": ""},
    {"TANK_RETENTION_HOUR_UTC": "5", "TANK_SHUTDOWN_GRACE_S": "30", "TANK_BUILD_SHA": "abc"},
    {"TANK_FOUNDRY_ENDPOINT": "https://e", "TANK_FOUNDRY_DEPLOYMENT": "", "TANK_UNKNOWN": "x"},
]
TREES = [
    ({"thresholds.yaml": "filter_cutoff: 0.71\n", "schema.json": '{"enum":["OLD"]}'}, None),
    ({"rules.yaml": "value: 1\n"}, "a" * 40),
    ({"rules.yaml": "value: 1\n"}, "A" * 40),
    ({"rules.yaml": "value: 1\n"}, "a" * 39),
    ({"rules.yaml": "- 1\n"}, None),
    ({"rules.yml": ""}, None),
    ({"rules.txt": "x"}, None),
    (
        {
            "\u044f.yaml": "\u043a: \u0437\n",
            "z/a.md": "text",
            ".hidden/b.md": "no",
            "__pycache__/c.json": "bad",
        },
        None,
    ),
    (
        {
            "delivery.yaml": "alerts_chat_id: -1001\nops_chat_id: '-1002'\n",
            "sources.yaml": "contact_email: a@b.c\n",
        },
        None,
    ),
    ({"delivery.yaml": "alerts_chat_id: null\n", "sources.yaml": "contact_email: ''\n"}, None),
    ({"delivery.yaml": "alerts_chat_id: 1.0\nops_chat_id: true\n"}, None),
    (
        {
            "a.yaml": "z: 1\na: {y: 2, x: [3, {c: 1, b: 2}]}\nm: 08:00\no: 012\ns: on\nn: ~\nf: 1e3\ng: 1.5e+3\nt: 1:30\n"
        },
        None,
    ),
    (
        {
            "a.yaml": "b: &b {x: 1, y: 2}\nc: &c {y: 3, z: 4}\nd: {w: 0, <<: [*b, *c], x: 9}\ne:\n  <<: *c\n  q: 1\n"
        },
        None,
    ),
    ({"a.yaml": "k: 1\nj: 2\nk: 3\n1: one\n"}, None),
    (
        {"a.yaml": "s: |\n  text\n  more\nf: >-\n  a\n  b\nq: \"\\u00e9\\t\"\nb: !!str 12\ni: !!int '7'\n"},
        None,
    ),
    ({"a.yaml": "n: 1_000\nh: 0x1F\nneg: -5\ninf: 1.0\nbig: 9007199254740993\n"}, None),
]
ENTITY = "entities: [{entity_id: example, %s}]"
CLOCK = "sources: [{source_id: S01, %s}]"
REGISTRIES = [
    {},
    {"sources": "sources: [{source_id: S01}, {source_id: S01}]"},
    {"sources": "sources: [{source_id: 1}, {source_id: '1'}]"},
    {"sources": "sources: [{source_id: 1}, {source_id: 1}]"},
    {"sources": "sources: [{name: x}]"},
    {"registry": "tokens: [{token_id: a}, {token_id: b}, {token_id: a}]"},
    {"registry": "tokens: [{name: a}]"},
    {"registry": "instruments: [{instrument_id: i}, {instrument_id: i}]"},
    {"registry": "instruments: [{token_id: i}]"},
    {"registry": "entities: [{entity_id: e, names: [E]}, {entity_id: e}]"},
    {"registry": "entities: [{names: [E]}]"},
    {"registry": ENTITY % "aliases: display"},
    {"registry": ENTITY % "aliases: null"},
    {"registry": ENTITY % "aliases: ['']"},
    {"registry": ENTITY % "aliases: ['\\u00a0\\u2003']".replace("'", '"')},
    {"registry": ENTITY % "aliases: [1]"},
    {"registry": ENTITY % "aliases: [A, B, A]"},
    {"registry": ENTITY % "qualified_aliases: {}"},
    {"registry": ENTITY % "qualified_aliases: null"},
    {"registry": ENTITY % "qualified_aliases: [{alias: Lighter, requires_any: []}]"},
    {"registry": ENTITY % "qualified_aliases: [{alias: '', requires_any: [LIT]}]"},
    {"registry": ENTITY % "qualified_aliases: [{alias: Lighter, requires_any: [1]}]"},
    {"registry": ENTITY % "qualified_aliases: [{alias: Lighter, requires_any: LIT}]"},
    {"registry": ENTITY % "qualified_aliases: [{alias: Lighter}]"},
    {"registry": ENTITY % "qualified_aliases: [{requires_any: [A], other: 1}]"},
    {"registry": ENTITY % "qualified_aliases: [{alias: Lighter, requires_any: [LIT], other: 1}]"},
    {"registry": ENTITY % "qualified_aliases: [Lighter]"},
    {"registry": ENTITY % "aliases: [A], qualified_aliases: [{alias: B, requires_any: [LIT]}]"},
    {"registry": ENTITY % "aliases: [A], qualified_aliases: [{alias: A, requires_any: [LIT]}]"},
    {"registry": ENTITY % "aliases: [\u0416\\], qualified_aliases: [{alias: \u0416\\, requires_any: [x]}]"},
    {"registry": "entities: [{entity_id: a, aliases: [X]}, {entity_id: b, aliases: [X]}]"},
    {"registry": "sector_baskets: [{sector: AI}, {basket_id: AI}]"},
    {"registry": "sector_baskets: [{basket_id: '', sector: AI}, {sector: L1}]"},
    {"registry": "sector_baskets: [{name: AI}]"},
    {"dependency_map": "edges: [{edge_id: z}, {edge_id: z}, {edge_id: b}, {edge_id: b}]"},
    {"dependency_map": "edges: [{entity_id: e, token_id: t}, {entity_id: e, token_id: t, edge_id: null}]"},
    {"dependency_map": "edges: [{entity_id: e}, {entity_id: e}]"},
    {"dependency_map": "edges: [{entity_id: e}, {entity_id: e, token_id: t}]"},
    {"dependency_map": "edges: [{token_id: t}]"},
    {"semantics": "metrics: [{metric_key: m}, {metric_key: m}]"},
    {"semantics": "metrics: [{name: m}]"},
    {"dependency_map": "edges: [{edge_id: z}, {edge_id: z}]", "semantics": "metrics: [{name: m}]"},
    {"exchange_addresses": "wallet_lists: [{venue: okx, addresses: ['0x1', '0x2', '0x1']}]"},
    {"exchange_addresses": "wallet_lists: [{venue: a, addresses: ['0x1']}, {venue: b, addresses: ['0x1']}]"},
    {
        "exchange_addresses": "wallet_lists: [{venue: a, chain: x, addresses: [k]}, {venue: a, addresses: [k]}]"
    },
    {"exchange_addresses": "wallet_lists: [{addresses: ['0x1']}]"},
    {"exchange_addresses": "wallet_lists: [{addresses: []}, {}]"},
    {"exchange_addresses": "wallet_lists: [{venue: a, addresses: [k], verified_at: never}]"},
    {
        "sources": CLOCK
        % "checked_at: '2026-10-17T12:00:00Z', checked_at_prec: EXACT, checked_at_precision: BUCKET(1d)"
    },
    {"sources": CLOCK % "checked_at: '2026-10-17T12:00:00+00:00', checked_at_precision: COLLECTION_ONLY"},
    {"sources": CLOCK % "evidence: [{verified_at: {value: '2026-10-15T00:00:00Z', precision: BUCKET(1d)}}]"},
    {"sources": CLOCK % "evidence: [{verified_at: '2026-10-16'}, {verified_at: '2026-13-16'}]"},
    {"sources": CLOCK % "resolved_at: null"},
    {"sources": CLOCK % "resolved_at: '2026-10-16', resolved_at_prec: SOMETIMES"},
    {
        "registry": "tokens: [{token_id: t, identity_reviewed_at: '2026-10-18', "
        "identity_reviewed_at_prec: BUCKET, identity_reviewed_at_bucket_size_s: 86400}]"
    },
    {"sources": "sources: [{source_id: a}, {source_id: a}]", "registry": ENTITY % "aliases: 1"},
    {"dependency_map": "edges: [{edge_id: 1}, {edge_id: '1'}]"},
    {"semantics": "metrics: [{metric_key: 1}, {metric_key: '1'}]"},
    {"semantics": "metrics: [{metric_key: 1}, {metric_key: 1.0}]"},
    {"sources": "sources: [{source_id: 1}, {source_id: 1.0}]"},
    {"sources": "sources: [{source_id: 1}, {source_id: true}]"},
    {"sources": "sources: [{source_id: null}, {source_id: 'None'}]"},
    {"dependency_map": "edges: [{edge_id: 10}, {edge_id: 10}, {edge_id: 9}, {edge_id: 9}]"},
    {"registry": "{tokens: {}, instruments: ''}"},
]
WINDOWS = [
    (3, 3600, [(0, 2), (0, 2), (0, 1), (1, 1), (3599.5, 1), (3600, 2), (3600, 1), (3600.25, 1)]),
    (3, 1, [(0, 1), (0.125, 1), (0.25, 1), (0.5, 1), (0.5, 3), (1, 1), (1.0625, 2), (1.25, 2)]),
    (2.5, 60, [(0, 0.5), (10, 2), (59.75, 0.5), (60, 0.5), (60, 0.25), (69.998046875, 2), (70, 2)]),
    (1, 60, [(0, 1), (59.9995, 1), (59.99975, 1), (60, 1)]),
    (3, 60, [(0, 4)]),
    (3, 60, [(0, -1)]),
    (0, 60, [(0, 1)]),
]


def cases():
    for i, env in enumerate(ENVIRONMENTS):
        yield SETTINGS, f"environment-{i}", load_settings, [env, None]
    for name, values in (
        ("TANK_OPS_PROGRESS_ENABLED", BOOLEANS),
        ("TANK_CODEX_GATEWAY_PORT", INTEGERS),
        ("TANK_OPS_PROGRESS_DELAY_S", FLOATS),
    ):
        for i, value in enumerate(values):
            yield SETTINGS, f"{name}-{i}", load_settings, [{name: value}, None]
    for i, text in enumerate(DOTENVS):
        yield SETTINGS, f"dotenv-{i}", load_settings, [{"OUTER": "outer"}, text]
    yield (
        SETTINGS,
        "environment-beats-dotenv",
        load_settings,
        [
            {"TELEGRAM_BOT_TOKEN": "env"},
            "TANK_TELEGRAM_TOKEN=dot\nTANK_DB_PASSWORD=x\nTANK_DATABASE_URL=postgresql:///z\n",
        ],
    )
    for i, (files, build_sha) in enumerate(TREES):
        yield RESOLVE, f"tree-{i}", resolve, [files, build_sha]
    root = Path(__file__).resolve().parents[2] / "config"
    for path in sorted(root.glob("*.yaml")):
        yield RESOLVE, f"live-{path.stem}", ordered_digest, [path.read_text()]
    for i, documents in enumerate(REGISTRIES):
        yield REGISTRY, f"registry-{i}", registry, [documents]
    yield REGISTRY, "live", live_registry, []
    for kind in ("FILTER_ITEM", "ROUTE_ITEM", "DELIVER", "AGENT_MESSAGE"):
        for attempts in (1, 2, 3, 4, 5, 6, 7, 8, 30, 200):
            yield DELAY, f"{kind}-{attempts}", retry_delay, [kind, attempts]
    for i, (capacity, window, requests) in enumerate(WINDOWS):
        yield WINDOW, f"window-{i}", admissions, [capacity, window, requests]
