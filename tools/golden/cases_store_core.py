import hashlib

from psycopg import errors

LOCKED = "internal/store/testdata/golden/locks.jsonl.gz"
STATES = "internal/store/testdata/golden/states.jsonl.gz"


def lock_id(key):
    return str(int.from_bytes(hashlib.sha256(str(key).encode()).digest()[:8], "big", signed=True))


def error_class(code):
    return errors.lookup(code).__name__


def error_base(code):
    return errors.lookup(code).__mro__[1].__name__


NAMED = """
0A000 22001 22003 22007 22008 22012 22021 22P02 22P05 23502 23503 23505 23514 25006 25P02 25P03 28P01 3D000
40001 40003 40P01 42501 42601 42703 42804 42883 42P01 42P06 42P07 53100 53200 53300 54000 55P03
57014 57P01 57P02 57P03 58030 P0001 XX000 XX001 XX002
""".split()
UNNAMED = """
02000 03000 08006 20000 21000 22000 23001 24000 25001 26000 27000 28000 2B000 2D000 2F000 34000 38000 39000
3B000 3F000 40002 42000 44000 53400 54001 55000 57P04 58000 F0000 HV000 P0000
""".split()

LOCKS = [
    "tank:serve",
    "tank:migrations",
    "market-hot-set",
    "content:0f1e2d3c",
    "event:EVT-1",
    "",
    "тест:ключ 🙂",
]


def cases():
    for i, key in enumerate(LOCKS):
        yield LOCKED, f"lock-{i}", lock_id, {"key": key}
    for code in NAMED:
        yield STATES, f"named-{code}", error_class, {"code": code}
    for code in UNNAMED:
        yield STATES, f"unnamed-{code}", error_base, {"code": code}
