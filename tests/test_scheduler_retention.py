"""Daily data retention: a scheduler task of its own, once per UTC day (HLD §7.1)."""

from datetime import timedelta
from types import SimpleNamespace
from unittest.mock import AsyncMock

import pytest

from tank.scheduler import Scheduler
from tank.storage import MemoryRepository
from tank.util import parse_time

NOW = parse_time("2026-10-18T02:00:00Z")


def retention_scheduler(repo=None):
    """A scheduler whose settings know nothing about backups; its prunes are recorded."""
    if repo is None:
        repo = MemoryRepository()
        repo.prune_market = AsyncMock()
        repo.prune_jobs = AsyncMock()
    return Scheduler(repo, SimpleNamespace(retention_hour_utc=2), None, None)


@pytest.mark.asyncio
async def test_retention_passes_every_cutoff_and_records_the_finished_day():
    scheduler = retention_scheduler()
    await scheduler.retention(NOW)
    market, jobs = scheduler.repo.prune_market.await_args, scheduler.repo.prune_jobs.await_args
    assert parse_time(market.args[0]) == NOW - timedelta(days=90)
    assert market.kwargs == {
        "book_before": NOW - timedelta(hours=72),
        "trades_before": NOW - timedelta(days=30),
    }
    assert parse_time(jobs.args[0]) == NOW - timedelta(days=30)
    row = await scheduler.repo.get("ops.scheduler_checkpoints", "retention")
    assert parse_time(row["at"]) == NOW and row["at_prec"] == "COLLECTION_ONLY"
    assert parse_time(row["state"]["market_cutoff"]) == NOW - timedelta(days=90)
    assert parse_time(row["state"]["jobs_cutoff"]) == NOW - timedelta(days=30)


@pytest.mark.asyncio
async def test_retention_waits_for_its_hour_then_runs_once_per_utc_day_across_restarts():
    scheduler = retention_scheduler()
    prune = scheduler.repo.prune_market
    await scheduler.retention(NOW - timedelta(minutes=1))
    prune.assert_not_awaited()
    await scheduler.retention(NOW)
    await scheduler.retention(NOW + timedelta(hours=1))
    await retention_scheduler(scheduler.repo).retention(NOW + timedelta(hours=21, minutes=59))
    assert prune.await_count == 1
    await scheduler.retention(NOW + timedelta(hours=23))
    assert prune.await_count == 1
    await scheduler.retention(NOW + timedelta(days=1))
    assert prune.await_count == scheduler.repo.prune_jobs.await_count == 2


@pytest.mark.asyncio
@pytest.mark.parametrize("failing", ["prune_market", "prune_jobs"])
async def test_failed_retention_is_not_marked_done_and_the_next_tick_retries(failing):
    scheduler = retention_scheduler()
    getattr(scheduler.repo, failing).side_effect = [RuntimeError("database unavailable"), None]
    with pytest.raises(RuntimeError, match="database unavailable"):
        await scheduler.retention(NOW)
    assert await scheduler.repo.get("ops.scheduler_checkpoints", "retention") is None
    await scheduler.retention(NOW + timedelta(seconds=30))
    await scheduler.retention(NOW + timedelta(seconds=60))
    assert getattr(scheduler.repo, failing).await_count == 2
    assert await scheduler.repo.get("ops.scheduler_checkpoints", "retention")


@pytest.mark.asyncio
async def test_tick_runs_retention_without_any_backup():
    scheduler = retention_scheduler()
    scheduler.detect_scout_hooks = AsyncMock()
    scheduler.agent_stall = AsyncMock()
    scheduler.heartbeat = AsyncMock()
    try:
        await scheduler.tick(NOW)
        await scheduler.background["retention"]
    finally:
        await scheduler.close()
    scheduler.repo.prune_market.assert_awaited_once()
    scheduler.repo.prune_jobs.assert_awaited_once()
