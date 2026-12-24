from datetime import timedelta
from types import SimpleNamespace

from tank.sources import SourceService
from tank.time_precision import Timestamp, offset_schedule
from tank.util import iso, parse_time

VECTORS = "internal/store/eventsdb/testdata/golden/fast_sources.jsonl.gz"
DUE = "2026-12-24T12:00:00Z"
OFFSETS = {
    "long-before": -86_400_000_000,
    "one-microsecond-early": -300_000_001,
    "five-minutes-before": -300_000_000,
    "just-before-due": -1,
    "due": 0,
    "an-hour-after": 3_600_000_000,
    "last-microsecond": 7_199_999_999,
    "two-hours-after": 7_200_000_000,
    "long-after": 86_400_000_000,
}


async def is_escalated(due_at, now, status):
    due = Timestamp(due_at, "EXACT", None)
    row = {
        "source_id": "S14",
        "status": status,
        "starts_at": offset_schedule(due, -timedelta(minutes=5)).value,
        "expires_at": offset_schedule(due, timedelta(hours=2)).value,
    }

    async def rows(table, filters, limit):
        return [row]

    service = SimpleNamespace(repo=SimpleNamespace(list=rows))
    return await SourceService.is_escalated(service, "S14", now=now)


def cases():
    for name, microseconds in OFFSETS.items():
        now = iso(parse_time(DUE) + timedelta(microseconds=microseconds))
        for status in ("ACTIVE", "CONFIRMED", "CANCELLED"):
            yield VECTORS, f"{name}-{status.lower()}", is_escalated, (DUE, now, status)
