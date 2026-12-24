import hashlib

LOCKED = "internal/store/testdata/golden/locks.jsonl.gz"


def lock_id(key):
    return str(int.from_bytes(hashlib.sha256(str(key).encode()).digest()[:8], "big", signed=True))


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
