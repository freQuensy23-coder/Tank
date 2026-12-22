"""A database error costs a job one attempt, never a worker and never the job itself."""

import asyncio
from datetime import timedelta
from types import SimpleNamespace
from unittest.mock import AsyncMock

import pytest

from tank.delivery import DeliveryDeferred
from tank.runtime import Runtime
from tank.storage import MemoryRepository
from tank.time_precision import collection_clock, offset_schedule
from tank.util import utcnow


class FlakyRepository(MemoryRepository):
    """Refuses the next `refusals` job writes, then reports the first accepted one."""

    def __init__(self):
        super().__init__()
        self.refusals = 0
        self.settled = asyncio.Event()

    async def put(self, collection, key, record, *, immutable=False):
        if collection == "ops.jobs" and self.refusals:
            self.refusals -= 1
            raise ConnectionError("database connection lost")
        stored = await super().put(collection, key, record, immutable=immutable)
        if collection == "ops.jobs" and record["attempts"]:
            self.settled.set()
        return stored


async def no_wait(stop, seconds):
    await asyncio.sleep(0)


def worker_runtime(repo, **handlers):
    runtime = object.__new__(Runtime)
    runtime.repo = repo
    runtime.handlers = handlers
    runtime.pause = no_wait
    runtime.reconcile_delivery_failures = AsyncMock()
    return runtime


@pytest.mark.parametrize("refusals", [1, 4])
@pytest.mark.parametrize("kind", ["AGENT_MESSAGE", "DELIVER"])
async def test_a_job_whose_return_to_the_queue_failed_is_queued_again(kind, refusals):
    repo = FlakyRepository()
    job = await repo.enqueue(kind, {}, kind, max_attempts=3)

    async def no_slot(job):
        repo.refusals = refusals
        raise TimeoutError

    async def not_yet(payload):
        repo.refusals = refusals
        raise DeliveryDeferred(offset_schedule(collection_clock(utcnow()), timedelta(minutes=1)))

    runtime = worker_runtime(repo, AGENT_MESSAGE=AsyncMock(), DELIVER=not_yet)
    runtime.sessions = SimpleNamespace(admit=no_slot)
    stop = asyncio.Event()
    worker = asyncio.create_task(runtime.worker(stop))
    await asyncio.wait_for(repo.settled.wait(), 2)
    assert not worker.done()
    stop.set()
    await worker
    queued = await repo.get("ops.jobs", job["job_id"])
    assert (queued["status"], queued["attempts"], queued["last_error"]) == ("QUEUED", 1, "ConnectionError")


async def test_an_unrecorded_failure_does_not_block_the_next_job_of_a_capped_kind():
    repo = FlakyRepository()
    failing = await repo.enqueue("RUN_MARKET_TRUTH", {"fails": True}, "failing", priority=0)
    following = await repo.enqueue("RUN_MARKET_TRUTH", {"fails": False}, "following")
    done = asyncio.Event()

    async def compute(payload):
        if payload["fails"]:
            repo.refusals = 3
            raise ValueError
        done.set()

    stop = asyncio.Event()
    worker = asyncio.create_task(worker_runtime(repo, RUN_MARKET_TRUTH=compute).worker(stop))
    await asyncio.wait_for(done.wait(), 2)
    stop.set()
    await worker
    assert (await repo.get("ops.jobs", failing["job_id"]))["last_error"] == "ValueError"
    assert (await repo.get("ops.jobs", following["job_id"]))["status"] == "DONE"


async def test_workers_outlive_failing_idle_checks():
    class Service:
        async def run(self, stop):
            await stop.wait()

    repo = MemoryRepository()
    done, checked = asyncio.Event(), asyncio.Event()
    checks = 0

    async def failing_check():
        nonlocal checks
        checks += 1
        if checks == 1:
            return
        if checks > 20:
            checked.set()
            return
        raise ConnectionError("database connection lost")

    async def compute(payload):
        done.set()

    runtime = worker_runtime(repo, RUN_MARKET_TRUTH=compute)
    runtime.reconcile_delivery_failures = failing_check
    runtime.settings = SimpleNamespace(shutdown_grace_s=1)
    runtime.validate = lambda: None
    runtime.bootstrap = AsyncMock()
    runtime.gateway = SimpleNamespace(start=AsyncMock())
    for name in ("sources", "scheduler", "market", "sessions", "pipeline", "delivery", "event_tools"):
        setattr(runtime, name, Service())
    stop = asyncio.Event()
    service = asyncio.create_task(runtime.run(stop))
    try:
        await asyncio.wait_for(checked.wait(), 2)
        await repo.enqueue("RUN_MARKET_TRUTH", {}, "after the outage")
        await asyncio.wait_for(done.wait(), 2)
    finally:
        stop.set()
        await service
