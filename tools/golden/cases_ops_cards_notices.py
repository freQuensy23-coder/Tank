from datetime import timedelta
from types import SimpleNamespace
from unittest.mock import patch

from tank.scheduler import POSTGRES_CLEANUP, Scheduler
from tank.storage import MemoryRepository
from tank.util import iso, parse_time

NOTICES = "internal/opsnotice/testdata/golden/notices.jsonl.gz"
NOW = parse_time("2026-12-24T08:00:30Z")
SOURCES = [
    {"source_id": "S16", "feeds": [{"url": "https://a.example"}, {"url": "https://b.example"}]},
    {"source_id": "S29", "feeds": [{"key": "x"}]},
]


def ago(minutes):
    return NOW - timedelta(minutes=minutes)


def settings(**thresholds):
    documents = {"thresholds": thresholds, "sources": {"sources": SOURCES}}
    return SimpleNamespace(load_config=documents.__getitem__)


async def notice(repo):
    rows = await repo.list("out.ops_notices")
    return rows[0] if rows else None


async def agent_stall(now, queued, oldest, busy, busy_since, calls, minutes):
    repo = MemoryRepository()
    scheduler = Scheduler(repo, settings(agent_stall_alarm_min=minutes), None, None)

    async def agent_backlog(at, window):
        del at, window
        return {
            "queued": queued,
            "oldest_waiting_since": oldest,
            "busy_sessions": busy,
            "busy_since": busy_since,
            "agent_calls": calls,
        }

    scheduler.agent_backlog = agent_backlog
    await scheduler.agent_stall(now)
    row = await notice(repo)
    return row and {"text": row["text"], "reasons": row["reasons"]}


async def heartbeat(now, alerts, hot, lag, queued, running, failed_cards, reads, free):
    repo = MemoryRepository()
    for number in range(alerts):
        row = {"alert_id": f"A{number}", "status": "SENT", "at": iso(now)}
        await repo.put("out.deliveries", f"d{number}", row)
    for number in range(hot):
        await repo.put("mkt.hot_tokens", f"t{number}", {"token_id": f"t{number}", "event_id": "E"})
    for number in range(queued + running):
        status = "QUEUED" if number < queued else "RUNNING"
        run_after = iso(now - timedelta(seconds=lag if number == 0 else 0))
        key = f"j{number}"
        job = {"job_id": key, "idem_key": key, "type": "FILTER_ITEM", "status": status}
        await repo.put("ops.jobs", key, {**job, "run_after": run_after})
    for number in range(failed_cards):
        await repo.put("out.ops_cards", f"c{number}", {"item_id": f"c{number}", "delivery_status": "FAILED"})
    for feed, (failed, total) in reads.items():
        recent = [[iso(now), number >= failed] for number in range(total)]
        await repo.put("ops.source_checkpoints", feed, {"source_id": feed, "recent_reads": recent})
    await repo.put("ops.scheduler_checkpoints", POSTGRES_CLEANUP, {"at": iso(now)})
    usage = SimpleNamespace(free=free, total=100844949504)
    with patch("shutil.disk_usage", lambda path: usage):
        await Scheduler(repo, settings(source_failed_read_alarm=0.1), None, None).heartbeat(now)
    return (await notice(repo))["text"]


def notice_cases():
    stalls = {
        "nothing": (0, None, 0, None, 0, 15),
        "fresh-queue": (2, ago(14.99), 0, None, 0, 15),
        "queue": (2, ago(15), 0, None, 0, 15),
        "queue-with-calls": (31, ago(95.9), 2, ago(3), 7, 15),
        "silence": (0, None, 1, ago(15), 0, 15),
        "silence-with-fresh-queue": (1, ago(2), 3, ago(40), 0, 15),
        "busy-with-calls": (0, None, 1, ago(40), 1, 15),
        "both": (4, ago(3000), 2, ago(20), 0, 15),
        "other-threshold": (4, ago(8), 2, ago(8), 0, 7.5),
    }
    for name, args in stalls.items():
        yield NOTICES, f"stall-{name}", agent_stall, [NOW, *args]
    beats = {
        "empty": (0, 0, 0, 0, 0, 0, {}),
        "numbers": (3, 7, 12.4, 5, 2, 0, {}),
        "lag-half-even": (0, 0, 2.5, 1, 0, 0, {}),
        "failed-cards": (1, 1, 90061.5, 2, 0, 4, {}),
        "feeds": (0, 0, 0, 0, 0, 1, {"S29:0": [27, 50], "S16:1": [1, 10], "S16:0": [4, 50], "S99:0": [5, 5]}),
    }
    gib = 1 << 30
    for name, args in beats.items():
        yield NOTICES, f"heartbeat-{name}", heartbeat, [NOW, *args, 20 * gib]
    for name, free in {"at-limit": 10 * gib, "low": 10 * gib - 1, "full": 0}.items():
        yield NOTICES, f"heartbeat-disk-{name}", heartbeat, [NOW, 0, 0, 0, 0, 0, 1, {}, free]
