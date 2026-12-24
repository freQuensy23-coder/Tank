"""The heartbeat tells when aged data stops being deleted and how full the data disk is (03 §7.6)."""

import asyncio
import shutil
from datetime import timedelta
from types import SimpleNamespace

import pytest

from tank import scheduler as scheduler_module
from tank.scheduler import GIB, POSTGRES_CLEANUP, Scheduler
from tank.settings import Settings, threshold
from tank.storage import MemoryRepository
from tank.util import iso, parse_time

NOW = parse_time("2026-12-23T08:00:10Z")


def clickhouse(row=None, *, database="mkt", error=None):
    """A ClickHouse client that answers every query with one row, or fails, or never answers."""

    async def rows(query, params=None):
        if error == "hang":
            await asyncio.Event().wait()
        if error:
            raise error
        return [row]

    return SimpleNamespace(database=database, rows=rows)


async def heartbeat(cleanup_at=NOW - timedelta(hours=6), ch=None, settings=None):
    repo = MemoryRepository()
    repo.clickhouse = ch
    if cleanup_at:
        row = {"checkpoint_id": POSTGRES_CLEANUP, "at": iso(cleanup_at)}
        await repo.put("ops.scheduler_checkpoints", POSTGRES_CLEANUP, row)
    await Scheduler(repo, settings or SimpleNamespace(), None, None).heartbeat(NOW)
    [notice] = await repo.list("out.ops_notices")
    assert len(await repo.list("ops.jobs", filters={"type": "DELIVER"})) == 1
    return notice["text"]


@pytest.mark.parametrize(
    ("cleanup_at", "problem"),
    [
        (NOW, None),
        (parse_time("2026-12-22T00:00:00Z"), None),
        (parse_time("2026-12-21T23:59:59Z"), "2026-12-21"),
        (None, "never"),
    ],
)
async def test_postgres_cleanup_is_overdue_once_it_missed_a_whole_day(cleanup_at, problem):
    text = await heartbeat(cleanup_at)
    if problem:
        assert text.endswith(f"; PostgreSQL cleanup overdue, last finished: {problem}")
    else:
        assert "cleanup" not in text


@pytest.mark.parametrize(
    ("row", "problem"),
    [
        ({"fresh": 1, "days": 5, "refreshed_at": "2026-12-23 07:58:00"}, None),
        ({"fresh": 0, "days": 5, "refreshed_at": "2026-12-23 06:10:00"}, "2026-12-23 06:10:00 UTC"),
        ({"fresh": 0, "days": 0, "refreshed_at": "1970-01-01 00:00:00"}, "never"),
    ],
)
async def test_a_stale_list_of_kept_days_is_reported_as_stopped_deletion(row, problem):
    text = await heartbeat(ch=clickhouse(row))
    if problem:
        assert text.endswith(f"; ClickHouse deletion stopped, list of kept days last refreshed: {problem}")
    else:
        assert "ClickHouse" not in text


@pytest.mark.parametrize("error", [RuntimeError("ClickHouse 500"), "hang"])
async def test_a_failed_clickhouse_check_is_reported_and_the_heartbeat_is_still_sent(monkeypatch, error):
    monkeypatch.setattr(scheduler_module, "CLICKHOUSE_CHECK_S", 0.01)
    text = await heartbeat(cleanup_at=None, ch=clickhouse(error=error))
    assert text.endswith(
        "; PostgreSQL cleanup overdue, last finished: never; ClickHouse deletion check failed"
    )


async def test_a_replay_database_has_no_retention_to_check():
    text = await heartbeat(ch=clickhouse(database="mkt_replay_x", error=RuntimeError("not asked")))
    assert "ClickHouse" not in text


@pytest.mark.parametrize(
    ("free", "label"),
    [
        (10 * GIB, "; data disk free 10.0 of 93.9 GiB"),
        (10 * GIB - 1, "; LOW DISK SPACE: data disk free 10.0 of 93.9 GiB"),
    ],
)
async def test_free_space_of_the_data_volume_is_always_shown_and_marked_when_low(
    monkeypatch, tmp_path, free, label
):
    asked = []

    def disk_usage(path):
        asked.append(path)
        return SimpleNamespace(total=100844949504, free=free)

    monkeypatch.setattr(shutil, "disk_usage", disk_usage)
    settings = Settings(data_dir=tmp_path)
    text = await heartbeat(settings=settings)
    assert text.endswith(label) and asked == [tmp_path]
    assert threshold(settings, "disk_free_low_gib", None) == 10


async def test_an_unreadable_data_volume_does_not_stop_the_heartbeat(tmp_path):
    text = await heartbeat(settings=Settings(data_dir=tmp_path / "missing"))
    assert text.endswith("; data disk free space unknown")
