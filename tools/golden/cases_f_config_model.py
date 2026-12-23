import base64
import contextlib
import hashlib
import json
import logging
import os
import tempfile
from pathlib import Path
from types import SimpleNamespace

import yaml

from tank.agents.security import redact_tool_arguments
from tank.logging import redact_text
from tank.models import (
    APPEND_ONLY,
    LEAN_DOCUMENTS,
    SERIAL_TABLES,
    TABLE_COLUMNS,
    TIMESTAMP_PRECISION_FIELDS,
)
from tank.settings import Settings, configured_values, resolve_versions

FIELDS = (
    "data_dir",
    "config_dir",
    "replay_private_mask_path",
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
    "workers",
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


def redact(value, secrets):
    return redact_text(value, tuple(secrets))


def redact_arguments(arguments, secrets):
    settings = SimpleNamespace(**{f"value_{i}_key": secret for i, secret in enumerate(secrets)})
    clean, reason = redact_tool_arguments(arguments, settings)
    return {"clean": clean, "reason": reason or ""}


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
        saved = (root / "data/config_versions" / f"{frozen.config_version}.json").read_bytes()
        yaml_files = [name for name in files if name.endswith((".yaml", ".yml")) and frozen.has_config(name)]
        parsed = {name: frozen.load_config(name) for name in yaml_files}
        return {
            "config_version": frozen.config_version,
            "snapshot": base64.b64encode(saved).decode(),
            "configured": configured_values(frozen),
            "parsed": json.dumps(parsed, ensure_ascii=False),
        }


def ordered_digest(text):
    value = yaml.safe_load(text)
    return hashlib.sha256(json.dumps(value, ensure_ascii=False).encode()).hexdigest()


def table(name):
    return {
        "columns": TABLE_COLUMNS[name],
        "append_only": name in APPEND_ONLY,
        "serial": name in SERIAL_TABLES,
        "lean_key": LEAN_DOCUMENTS.get(name, ""),
        "precision": TIMESTAMP_PRECISION_FIELDS.get(name, {}),
    }


def table_names():
    return sorted(TABLE_COLUMNS)


REGISTRY = "internal/model/testdata/golden/registry.jsonl.gz"
SETTINGS = "internal/config/testdata/golden/settings.jsonl.gz"
RESOLVE = "internal/config/testdata/golden/resolve.jsonl.gz"
TEXT = "internal/redact/testdata/golden/text.jsonl.gz"
ARGUMENTS = "internal/redact/testdata/golden/arguments.jsonl.gz"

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
    "export TANK_WORKERS=3 # c\nTANK_FOUNDRY_DEPLOYMENT='a b'\nTANK_USER_AGENT=zz\nTANK_BUILD_SHA\nFOO=1\n",
    "\ufeffTANK_WORKERS=4\r\nTANK_FOUNDRY_DEPLOYMENT=x\r\n",
    "TANK_FOUNDRY_DEPLOYMENT=\"a\\n\\t\\\"b\\\\ \\q\"\nTANK_BUILD_SHA='it\\'s \\n \\\\'\n",
    "TANK_FOUNDRY_DEPLOYMENT=a#b #c\nTANK_BUILD_SHA=#novalue\n",
    "TANK_FOUNDRY_DEPLOYMENT= # comment\nTANK_BUILD_SHA=  spaced value  \t\n",
    "A=one\nTANK_FOUNDRY_DEPLOYMENT=${A}-${B:-two}-${MISSING}-$A-${OUTER}\nTANK_BUILD_SHA='${A}'\n",
    "OUTER=file\nTANK_FOUNDRY_DEPLOYMENT=${OUTER}\n",
    "TANK_FOUNDRY_DEPLOYMENT=${LATER}\nLATER=x\nTANK_FOUNDRY_DEPLOYMENT=${LATER}y\n",
    'TANK_FOUNDRY_DEPLOYMENT="unterminated\nTANK_BUILD_SHA=after\n',
    "TANK_FOUNDRY_DEPLOYMENT='x' junk\nTANK_BUILD_SHA=after\n",
    'TANK_FOUNDRY_DEPLOYMENT="two\nlines" # c\nTANK_BUILD_SHA=after',
    "=x\n'TANK_BUILD_SHA' = quoted\n  # note\n\n\nTANK_WORKERS : 5\n",
    "TANK_BUILD_SHA=one\nTANK_BUILD_SHA\n",
    "tank_build_sha=lower\nexport\tTANK_FOUNDRY_DEPLOYMENT\t=\ttab\n",
    "exportTANK_BUILD_SHA=x\nTANK_BUILD_SHA=a\u00a0#b\n",
    'TANK_FOUNDRY_DEPLOYMENT=\nTANK_BUILD_SHA=""\n',
    "TANK_FOUNDRY_DEPLOYMENT=${A:-${B}}\nTANK_BUILD_SHA=${A:b}\n",
    "TANK_FOUNDRY_DEPLOYMENT=a\x0b#b\nTANK_BUILD_SHA=\u043f\u0440\u0438\u0432\u0435\u0442 \u043c\u0438\u0440\n",
]
ENVIRONMENTS = [
    {},
    {"tank_workers": "9"},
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
    {"TANK_DATA_DIR": "", "TANK_CLICKHOUSE_URL": "", "TANK_REPLAY_PRIVATE_MASK_PATH": ""},
    {
        "TANK_DATA_DIR": "/a//b/./c/../d/",
        "TANK_CONFIG_DIR": "./x/",
        "TANK_REPLAY_PRIVATE_MASK_PATH": "//m//n",
    },
    {"TANK_DATA_DIR": "///a", "TANK_CONFIG_DIR": "/", "TANK_REPLAY_PRIVATE_MASK_PATH": "//"},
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
TEXTS = [
    ("https://api.telegram.org/bot1:AA/x?api_key=k1&z=1 Bearer abc.def postgres://u:pw@h/db s3cr", ["s3cr"]),
    ("https://api.etherscan.io/v2/api?apikey=fake-query-secret&chainid=1", ["fake-query-secret"]),
    ("https://api.telegram.org/botfake-bot-secret/sendMessage", []),
    ("postgresql://reader:db-password@host/tank; Bearer fake-secret", ["fake-secret"]),
    ("abcd abc ab", ["ab", "abcd", "abc", ""]),
    ("aaa [REDACTED]", ["a", "REDACTED"]),
    ("?API-KEY=1&Access_Token=2;x&token=3'q&password=4\"w&secret=<5>&passwords=6", []),
    ("?api_key=a b&x&secret=\u00a0z&token=", []),
    ("BEARER   a+b/c=d bearer\u2003xyz Bearer", []),
    ("p\u0440\u0438\u0432\u0435\u0442://u:p@h ://u:p@h a://u:p:q@h b://u@h c://:p@h", []),
    ("x://a:b@c://d:e@f y://a:b\x1cc@d", []),
    ("http://api.telegram.org/bot\x0bx https://api.telegram.org/bot1\x85/y", []),
    ("https://API.telegram.org/bot1/x", []),
    ("?ap\u0131_key=1&\u017fecret=2&to\u212aen=3&AP\u0130KEY=4", []),
    (
        "\u043a\u043b\u044e\u0447 \u0441\u0435\u043a\u0440\u0435\u0442 \u0441\u0435\u043a\u0440\u0435\u0442\u044b",
        ["\u0441\u0435\u043a\u0440\u0435\u0442"],
    ),
    ("redis://:only@h:1/0 clickhouse+http://u:p%40w@h:8123", []),
    ("", ["x"]),
    ("line one\nBearer\nabc\n", []),
]
ARGUMENT_CASES = [
    ({"token": "plain", "n": 1, "x": None, "f": 1.5, "l": [True, "a"]}, []),
    ({"api_key": "v", "API_KEY": "", "ApiKey": None, "Authorization": 0, "auth": [], "secret": False}, []),
    ({"pa\u00dfword": "x", "\u017fecret": "y", "access_to\u212aen": "z", "passwords": "n"}, []),
    ({"nested": [{"password": {"a": 1}}, ["https://u:p@h/x"]]}, []),
    ({"url": "https://h/p?a=1&token=t&b=&c&token=u#frag"}, []),
    ({"url": "https://h?API_KEY=x"}, []),
    ({"url": "HTTP://H/p q?secret=x y&n=\u00e9&m=%E2%82&k=%zz+1"}, []),
    ({"url": "ftp://h/?token=t"}, []),
    ({"url": "https:///p?token=t"}, []),
    ({"url": "see https://h/?token=t"}, []),
    ({"url": "  https://h/?tok\ten=t"}, []),
    ({"url": "https://u:p@h/?token=t"}, []),
    ({"url": "https://[::1]/?token=t"}, []),
    ({"url": "https://[::1/?token=t"}, []),
    ({"url": "https://[1.2.3.4]/?token=t"}, []),
    ({"url": "https://[v1.a]:8/?token=t"}, []),
    ({"url": "https://x[::1]/?token=t"}, []),
    ({"url": "https://[::1]x/?token=t"}, []),
    ({"url": "https://h\uff0fx/?token=t"}, []),
    ({"url": "https://h\u00e9/?token=t"}, []),
    ({"url": "https://h/?to%6ben=t&x=%F0%9F%98%80%F0%9F&&y=a%2Bb"}, []),
    ({"url": "https://h/?x=1&token"}, []),
    ({"url": "https://h/#?token=t"}, []),
    ({"url": "https://h/?a=\u00e9%C3%A9%C3\u00e9&token=1"}, []),
    ({"u": "ws+x.y-z://name@h and 1http://a@b"}, []),
    ({"u": "http://a b@h http://a\u00a0b@h http://a@b@c"}, []),
    ({"s": "x a b/c y a%20b%2Fc z a+b%2Fc"}, ["a b/c"]),
    ({"s": "secret-long secret"}, ["secret", "secret-long"]),
    (
        {"s": "\u043a\u043b\u044e\u0447 %D0%BA%D0%BB%D1%8E%D1%87", "\u043a\u043b\u044e\u0447": 1},
        ["\u043a\u043b\u044e\u0447"],
    ),
    ("https://h/?token=a+b", ["b"]),
    (["x", 1], ["x"]),
    ("clean", ["x"]),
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


def cases():
    yield REGISTRY, "names", table_names, []
    for name in sorted(TABLE_COLUMNS):
        yield REGISTRY, name, table, [name]
    for i, env in enumerate(ENVIRONMENTS):
        yield SETTINGS, f"environment-{i}", load_settings, [env, None]
    for name, values in (
        ("TANK_OPS_PROGRESS_ENABLED", BOOLEANS),
        ("TANK_WORKERS", INTEGERS),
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
    for i, (text, secrets) in enumerate(TEXTS):
        yield TEXT, f"text-{i}", redact, [text, secrets]
    for i, (arguments, secrets) in enumerate(ARGUMENT_CASES):
        yield ARGUMENTS, f"arguments-{i}", redact_arguments, [arguments, secrets]
    for i, (files, build_sha) in enumerate(TREES):
        yield RESOLVE, f"tree-{i}", resolve, [files, build_sha]
    root = Path(__file__).resolve().parents[2] / "config"
    for path in sorted(root.glob("*.yaml")):
        yield RESOLVE, f"live-{path.stem}", ordered_digest, [path.read_text()]
