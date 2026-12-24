import importlib
import random
from datetime import UTC, datetime, timedelta

from cases_f_bytes_json import decode_cases, encode_cases, repr_cases, value_cases
from cases_f_bytes_numbers import number_cases
from cases_f_bytes_shared import TEXTS
from cases_f_bytes_text import text_cases
from cases_f_bytes_time import time_cases

from tank import util

ALIASES = [
    "ITEM",
    "EVENT",
    "OBSERVATION",
    "CLAIM",
    "EDGE",
    "OUTLOOK",
    "DECISION",
    "COND",
    "CONDITION",
    "CALL",
    "ALERT",
    "PROPOSAL",
    "FIXTURE",
    "DELIVERY",
    "REVIEW",
    "STATE",
    "TRUTH-REQUEST",
    "JOB",
    "TIER",
    "PRP",
    "TCP",
    "RPL",
    "event-",
    "item",
    "review--",
    "Truth-Request",
]


def ulid(prefix, at, entropy):
    return util.new_id(prefix, timestamp=at, entropy=int.from_bytes(entropy, "big"))


def id_cases(rng):
    path = "internal/clock/testdata/golden/new_id.jsonl.gz"
    entropies = [bytes(10), b"\xff" * 10, (12345678901234567890).to_bytes(10, "big"), (1).to_bytes(10, "big")]
    now = datetime(2026, 12, 24, tzinfo=UTC)
    epoch = datetime(1970, 1, 1, tzinfo=UTC)
    for prefix in ALIASES:
        yield path, f"prefix {prefix}", ulid, (prefix, now, entropies[2])
    times = [
        *(epoch, now, epoch + timedelta(milliseconds=1), epoch - timedelta(microseconds=1)),
        *(epoch - timedelta(milliseconds=1), epoch - timedelta(microseconds=1500)),
        *(datetime(1960, 1, 1, tzinfo=UTC), datetime(9999, 12, 31, 23, 59, 59, 999999, UTC)),
        *(now + timedelta(milliseconds=123), datetime(2255, 6, 6, 1, 2, 3, 123456, UTC)),
        *(datetime(2300, 1, 1, 0, 0, 0, 999, UTC),),
    ]
    times += [epoch + timedelta(microseconds=rng.randrange(8 * 10**15)) for _ in range(400)]
    for number, at in enumerate(times):
        yield (
            path,
            f"time {number}",
            ulid,
            ("JOB", at, entropies[number % 4] if number < 40 else rng.randbytes(10)),
        )


ERROR_CLASSES = [
    "builtins:ValueError",
    "builtins:KeyError",
    "builtins:TypeError",
    "builtins:RuntimeError",
    "builtins:TimeoutError",
    "builtins:OSError",
    "builtins:OverflowError",
    "builtins:RecursionError",
    "builtins:NotImplementedError",
    "builtins:UnicodeDecodeError",
    "builtins:UnicodeEncodeError",
    "builtins:IndexError",
    "builtins:ZeroDivisionError",
    "json:JSONDecodeError",
    "decimal:InvalidOperation",
    "decimal:DivisionByZero",
    "statistics:StatisticsError",
    "asyncio:CancelledError",
    "pydantic:ValidationError",
    "httpx:HTTPStatusError",
    "httpx:ConnectError",
    "httpx:ConnectTimeout",
    "httpx:ReadTimeout",
    "httpx:TransportError",
    "httpx:TooManyRedirects",
    "tank.delivery:DeliveryError",
    "tank.delivery:DeliveryDeferred",
    "tank.telegram_inbox:FileTooLarge",
    "tank.codex_gateway:GatewayError",
    "tank.replay_evidence:ReplayEvidenceError",
    "tank.market.normalize:SemanticError",
    "tank.calibration:CalibrationError",
    "tank.search:SearchError",
    "tank.storage:ImmutableRecordError",
    "tank.agents.pipeline:RoutingDeferred",
    "tank.agents.pipeline:ConfigurationError",
    "tank.clickhouse_market:RequiredFieldError",
    "tank.market.supply:EtherscanBudgetDeferred",
    "tank.replay:ReplayError",
    "tank.replay:ReplayDivergence",
    "tank.replay:ReplayEvidenceUnavailable",
    "tank.agents.sessions:AdmissionDeferred",
    "tank.sources.xsensor:ApifyRunFailed",
    "tank.sources.capture_fetch:CaptureRateLimited",
]


def error_family(path):
    module, _, name = path.partition(":")
    found = getattr(importlib.import_module(module), name)
    return {
        "kind": found.__name__,
        "refusal": issubclass(found, (ValueError, KeyError)),
        "safe": issubclass(found, (ValueError, KeyError, RuntimeError)),
    }


def key_text(key):
    return str(KeyError(key))


def fault_cases(rng):
    path = "internal/fault/testdata/golden/errors.jsonl.gz"
    for name in ERROR_CLASSES:
        yield path, name, error_family, (name,)
    for number, text in enumerate(TEXTS):
        yield path, f"key {number}", key_text, (text,)


def cases():
    groups = (
        id_cases,
        fault_cases,
        repr_cases,
        decode_cases,
        encode_cases,
        value_cases,
        number_cases,
        text_cases,
        time_cases,
    )
    for group in groups:
        yield from group(random.Random(group.__name__))
