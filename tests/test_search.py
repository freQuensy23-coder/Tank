"""Offline contract of the Firecrawl web search."""

import asyncio
import json
from itertools import pairwise

import httpx
import pytest
from test_agents import seed_session, settings

from tank import search
from tank.agents.sessions import SessionService
from tank.event_tools import EventToolService
from tank.search import FirecrawlSearchService, SearchError, SearchLimiter
from tank.settings import Settings
from tank.storage import MemoryRepository

KEY = "FAKE-firecrawl-key"
USER_AGENT = "TankV0/search-test (offline fixture)"
ROW = {"title": "Official announcement", "url": "https://example.test/official", "description": "A fact."}
RESULT = {"title": "Official announcement", "href": "https://example.test/official", "body": "A fact."}


class Time:
    def __init__(self):
        self.now = 0.0
        self.delays = []

    def clock(self):
        return self.now

    async def sleep(self, delay):
        self.delays.append(delay)
        self.now += delay
        await asyncio.sleep(0)


def answer(*rows, credits=2):
    return httpx.Response(200, json={"success": True, "data": {"web": list(rows)}, "creditsUsed": credits})


def service(respond, *, api_key=KEY):
    timer = Time()
    return FirecrawlSearchService(
        api_key=api_key,
        user_agent=USER_AGENT,
        limiter=SearchLimiter(clock=timer.clock, sleep=timer.sleep),
        sleep=timer.sleep,
        transport=httpx.MockTransport(respond),
    ), timer


def recorder():
    accounted = []

    async def account(number, credits_used):
        accounted.append((number, credits_used))

    return accounted, account


async def test_search_sends_one_authorized_request_and_maps_results(monkeypatch):
    monkeypatch.setenv("HTTPS_PROXY", "http://forbidden.test:1")
    requests = []

    def respond(request):
        requests.append(request)
        return answer(ROW, {"title": "No link", "url": " "}, {"url": "https://example.test/bare"})

    adapter, _ = service(respond)
    accounted, account = recorder()
    found = await adapter.search("official announcement", on_attempt=account)
    assert found.results == [RESULT, {"title": "", "href": "https://example.test/bare", "body": ""}]
    assert found.attempts == 1 and accounted == [(1, 2)]
    (request,) = requests
    assert (request.method, str(request.url)) == ("POST", "https://api.firecrawl.dev/v2/search")
    assert request.headers["Authorization"] == f"Bearer {KEY}"
    assert request.headers["User-Agent"] == USER_AGENT
    assert json.loads(request.content) == {"query": "official announcement", "limit": 10, "timeout": 30000}


@pytest.mark.parametrize(
    "reply,code",
    [
        (httpx.Response(429), "RATE_LIMIT"),
        (httpx.Response(408), "TIMEOUT"),
        (httpx.Response(503), "HTTP_ERROR"),
        (httpx.ReadTimeout("slow"), "TIMEOUT"),
        (httpx.ConnectError("down"), "REQUEST_FAILED"),
    ],
)
async def test_transient_failures_retry_after_5_15_45_seconds(reply, code):
    starts = []

    def respond(request):
        starts.append(timer.now)
        if isinstance(reply, Exception):
            raise reply
        return httpx.Response(reply.status_code)

    adapter, timer = service(respond)
    accounted, account = recorder()
    with pytest.raises(SearchError) as failure:
        await adapter.search("official", on_attempt=account)
    assert failure.value.code == code and failure.value.attempts == 4
    assert starts == [0, 12, 27, 72]
    assert accounted == [(1, None), (2, None), (3, None), (4, None)]
    assert failure.value.as_dict()["verification"] == "UNCONFIRMED"


@pytest.mark.parametrize(
    "reply,code",
    [
        (httpx.Response(402, json={"error": f"Insufficient credits for {KEY}"}), "CREDITS_EXHAUSTED"),
        (httpx.Response(401), "KEY_REFUSED"),
        (httpx.Response(403), "KEY_REFUSED"),
        (httpx.Response(400), "HTTP_ERROR"),
        (httpx.Response(302, headers={"Location": "https://forbidden.test"}), "HTTP_ERROR"),
        (httpx.Response(200, text="<html>"), "SEARCH_FAILED"),
        (httpx.Response(200, json={"success": False, "data": {"web": [ROW]}}), "SEARCH_FAILED"),
        (httpx.Response(200, json={"success": True, "data": [ROW]}), "SEARCH_FAILED"),
        (httpx.Response(200, json={"success": True, "data": {"web": ["row"]}}), "SEARCH_FAILED"),
    ],
)
async def test_permanent_failures_return_once_without_leaking_the_key(reply, code):
    requests = []
    adapter, timer = service(lambda request: requests.append(request) or reply)
    with pytest.raises(SearchError) as failure:
        await adapter.search("a fact")
    assert failure.value.code == code and failure.value.attempts == 1
    assert len(requests) == 1 and timer.delays == []
    assert KEY not in str(failure.value) and "a fact" not in str(failure.value)


async def test_search_recovers_after_a_transient_failure():
    replies = [httpx.Response(429), answer(ROW)]
    adapter, _ = service(lambda request: replies.pop(0))
    accounted, account = recorder()
    found = await adapter.search("official", on_attempt=account)
    assert found.results == [RESULT] and found.attempts == 2
    assert accounted == [(1, None), (2, 2)]


async def test_missing_key_and_empty_query_make_no_request():
    accounted, account = recorder()
    adapter, _ = service(lambda request: pytest.fail("Request sent"), api_key=None)
    with pytest.raises(SearchError) as failure:
        await adapter.search("official", on_attempt=account)
    assert failure.value.code == "NOT_CONFIGURED" and accounted == []
    adapter, _ = service(lambda request: pytest.fail("Request sent"))
    with pytest.raises(ValueError):
        await adapter.search(" ")


async def test_process_limiter_spaces_concurrent_searches_of_all_generations(monkeypatch):
    timer = Time()
    limiter = SearchLimiter(clock=timer.clock, sleep=timer.sleep)
    monkeypatch.setattr(search, "_PROCESS_LIMITER", limiter)
    starts = []

    def respond(request):
        starts.append(timer.now)
        return answer(ROW)

    generations = [
        FirecrawlSearchService(api_key=KEY, user_agent=USER_AGENT, transport=httpx.MockTransport(respond))
        for _ in range(3)
    ]
    await asyncio.gather(*(generation.search("official") for generation in generations))
    assert starts == [0, 12, 24]


async def test_retries_and_other_searches_share_the_limiter():
    starts = []
    failed = []

    def respond(request):
        starts.append(timer.now)
        if json.loads(request.content)["query"] == "retry" and not failed:
            failed.append(True)
            return httpx.Response(429)
        return answer(ROW)

    adapter, timer = service(respond)
    await asyncio.gather(adapter.search("retry"), adapter.search("other"))
    assert len(starts) == 3
    assert all(later - earlier >= 12 for earlier, later in pairwise(starts))


async def test_cancelled_request_is_counted_and_frees_the_slot():
    entered = asyncio.Event()

    async def respond(request):
        if json.loads(request.content)["query"] == "slow":
            entered.set()
            await asyncio.Event().wait()
        return answer(ROW)

    adapter, _ = service(respond)
    accounted, account = recorder()
    task = asyncio.create_task(adapter.search("slow", on_attempt=account))
    await asyncio.wait_for(entered.wait(), 2)
    task.cancel()
    with pytest.raises(asyncio.CancelledError):
        await task
    assert accounted == [(1, None)]
    assert (await adapter.search("next")).results == [RESULT]


async def test_cancel_before_the_request_counts_no_attempt():
    adapter, _ = service(lambda request: pytest.fail("Cancelled request sent"))
    accounted, account = recorder()
    async with adapter.limiter._lock:
        task = asyncio.create_task(adapter.search("official", on_attempt=account))
        await asyncio.sleep(0)
        task.cancel()
        with pytest.raises(asyncio.CancelledError):
            await task
    assert accounted == []


@pytest.mark.parametrize(
    "reply,attempts,status,category",
    [
        (httpx.Response(429), 4, "ERROR", "SOURCE_RATE_LIMITED"),
        (httpx.Response(402), 1, "ERROR", "SOURCE_ACCESS_DENIED"),
        (httpx.ReadTimeout("slow"), 4, "ERROR", "SOURCE_TIMEOUT"),
        (httpx.Response(500), 4, "ERROR", "SOURCE_HTTP"),
        (httpx.ConnectError("down"), 4, "ERROR", "SOURCE_TRANSPORT"),
        (httpx.Response(200, json={"success": True, "data": {}}), 1, "DONE", None),
    ],
)
async def test_only_a_failed_search_is_stored_and_answered_as_a_failed_call(
    tmp_path, reply, attempts, status, category
):
    def respond(request):
        if isinstance(reply, Exception):
            raise reply
        return httpx.Response(reply.status_code, content=reply.content)

    posts = []

    def openma(request):
        posts.append(json.loads(request.content)["events"][0])
        return httpx.Response(200, json={"data": [{"id": "ack"}]})

    repo, (options, _) = MemoryRepository(), settings()
    await seed_session(repo)
    tools = EventToolService(repo, Settings(data_dir=tmp_path), None, None, search=service(respond)[0])
    async with httpx.AsyncClient(transport=httpx.MockTransport(openma)) as http:
        await SessionService(repo, options, tools.dispatch, http=http).process_event(
            "ses_1",
            {
                "id": "call",
                "type": "agent.custom_tool_use",
                "name": "web_search",
                "input": {"query": "official"},
            },
        )

    call = await repo.get("ops.tool_calls", "ses_1:call")
    assert call["status"] == status and call["is_error"] is (status == "ERROR")
    assert call["result"].get("error", {}).get("category") == category
    assert [post.get("is_error", False) for post in posts] == [status == "ERROR"]
    assert len(await repo.list("ops.llm_usage")) == attempts
    assert await repo.list("ingest.source_items") == []
