"""PostgreSQL has no TTL: the scheduler deletes its aged rows once per UTC day (HLD §7.1)."""

from datetime import timedelta
from types import SimpleNamespace
from unittest.mock import AsyncMock

import pytest

from tank.scheduler import POSTGRES_CLEANUP, Scheduler
from tank.storage import MemoryRepository
from tank.util import parse_time

NOW = parse_time("2026-10-18T02:00:00Z")


def cleanup_scheduler(repo=None):
    """A scheduler whose settings know nothing about backups; its deletions are recorded."""
    if repo is None:
        repo = MemoryRepository()
        repo.prune_market = AsyncMock()
        repo.prune_jobs = AsyncMock()
    return Scheduler(repo, SimpleNamespace(retention_hour_utc=2), None, None)


@pytest.mark.asyncio
async def test_cleanup_waits_for_its_hour_then_runs_once_per_utc_day_across_restarts():
    scheduler = cleanup_scheduler()
    market, jobs = scheduler.repo.prune_market, scheduler.repo.prune_jobs
    await scheduler.postgres_cleanup(NOW - timedelta(minutes=1))
    market.assert_not_awaited()
    await scheduler.postgres_cleanup(NOW)
    market.assert_awaited_once_with(NOW - timedelta(days=90))
    jobs.assert_awaited_once_with(NOW - timedelta(days=30))
    row = await scheduler.repo.get("ops.scheduler_checkpoints", POSTGRES_CLEANUP)
    assert parse_time(row["at"]) == NOW and row["at_prec"] == "COLLECTION_ONLY"
    await cleanup_scheduler(scheduler.repo).postgres_cleanup(NOW + timedelta(hours=21, minutes=59))
    assert market.await_count == 1
    await scheduler.postgres_cleanup(NOW + timedelta(days=1))
    assert market.await_count == jobs.await_count == 2


@pytest.mark.asyncio
@pytest.mark.parametrize("failing", ["prune_market", "prune_jobs"])
async def test_failed_cleanup_is_not_marked_done_and_the_next_tick_retries(failing):
    scheduler = cleanup_scheduler()
    getattr(scheduler.repo, failing).side_effect = [RuntimeError("database unavailable"), None]
    with pytest.raises(RuntimeError, match="database unavailable"):
        await scheduler.postgres_cleanup(NOW)
    assert await scheduler.repo.get("ops.scheduler_checkpoints", POSTGRES_CLEANUP) is None
    await scheduler.postgres_cleanup(NOW + timedelta(seconds=30))
    await scheduler.postgres_cleanup(NOW + timedelta(seconds=60))
    assert getattr(scheduler.repo, failing).await_count == 2
    assert await scheduler.repo.get("ops.scheduler_checkpoints", POSTGRES_CLEANUP)


@pytest.mark.asyncio
async def test_tick_runs_the_cleanup_without_any_backup():
    scheduler = cleanup_scheduler()
    scheduler.detect_scout_hooks = AsyncMock()
    scheduler.agent_stall = AsyncMock()
    scheduler.heartbeat = AsyncMock()
    try:
        await scheduler.tick(NOW)
        await scheduler.background[POSTGRES_CLEANUP]
    finally:
        await scheduler.close()
    scheduler.repo.prune_market.assert_awaited_once()
    scheduler.repo.prune_jobs.assert_awaited_once()
