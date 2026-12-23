"""Firecrawl web search, the same provider Hermes uses. See docs/SEARCH.md."""

import asyncio
import time
from collections.abc import Awaitable, Callable
from dataclasses import dataclass
from typing import Any

import httpx

PROVIDER = "firecrawl"
SEARCH_URL = "https://api.firecrawl.dev/v2/search"
MAX_RESULTS = 10
SERVER_TIMEOUT_S = 30
CLIENT_TIMEOUT_S = 35
REQUEST_SPACING_S = 12
RETRY_DELAYS = (5, 15, 45)
FAILURE_CATEGORIES = {
    "RATE_LIMIT": "SOURCE_RATE_LIMITED",
    "KEY_REFUSED": "SOURCE_ACCESS_DENIED",
    "CREDITS_EXHAUSTED": "SOURCE_ACCESS_DENIED",
    "TIMEOUT": "SOURCE_TIMEOUT",
    "HTTP_ERROR": "SOURCE_HTTP",
    "REQUEST_FAILED": "SOURCE_TRANSPORT",
}


class SearchError(Exception):
    """A search failure that must never be mistaken for corroborating evidence."""

    def __init__(self, code: str, message: str, *, retryable: bool = False, attempts: int = 0):
        super().__init__(message)
        self.code, self.retryable, self.attempts = code, retryable, attempts

    @property
    def category(self) -> str:
        """The category of the failed tool call, from the same set as a failed fetch_page."""
        return FAILURE_CATEGORIES.get(self.code, "TOOL_EXECUTION")

    def as_dict(self) -> dict[str, Any]:
        return {
            "provider": PROVIDER,
            "error": self.code,
            "message": str(self),
            "attempts": self.attempts,
            "retryable": self.retryable,
            "verification": "UNCONFIRMED",
            "certainty": "MEDIUM",
        }


@dataclass(frozen=True)
class SearchPage:
    """One successful answer; ``credits_used`` is None when Firecrawl did not report it."""

    results: list[dict[str, Any]]
    credits_used: int | None


@dataclass(frozen=True)
class SearchResponse:
    results: list[dict[str, Any]]
    attempts: int


type AttemptCallback = Callable[[int, int | None], Awaitable[None]]


class SearchLimiter:
    """One in-flight request and a minimum time between actual request starts.

    This object belongs to the process, not a config generation.
    """

    def __init__(
        self,
        *,
        clock: Callable[[], float] = time.monotonic,
        sleep: Callable[[float], Awaitable[None]] = asyncio.sleep,
    ):
        self.clock, self.sleep = clock, sleep
        self._lock = asyncio.Lock()
        self._last_started: float | None = None

    async def run(self, attempt: Callable[[], Awaitable[SearchPage]]) -> SearchPage:
        async with self._lock:
            if self._last_started is not None:
                while (remaining := REQUEST_SPACING_S - (self.clock() - self._last_started)) > 0:
                    await self.sleep(remaining)
            self._last_started = self.clock()
            return await attempt()


_PROCESS_LIMITER = SearchLimiter()


def _status_error(status: int) -> SearchError | None:
    if status == 200:
        return None
    if status == 402:
        return SearchError("CREDITS_EXHAUSTED", "Firecrawl credits are exhausted (HTTP 402)")
    if status in {401, 403}:
        return SearchError("KEY_REFUSED", f"Firecrawl refused the search (HTTP {status})")
    if status == 408:
        return SearchError("TIMEOUT", "Firecrawl search timed out (HTTP 408)", retryable=True)
    if status == 429:
        return SearchError("RATE_LIMIT", "Firecrawl rate limited the search (HTTP 429)", retryable=True)
    return SearchError("HTTP_ERROR", f"Firecrawl returned HTTP {status}", retryable=status >= 500)


def _parse(response: httpx.Response) -> SearchPage:
    malformed = SearchError("SEARCH_FAILED", "Firecrawl returned an unreadable search answer")
    try:
        payload = response.json()
    except ValueError as exc:
        raise malformed from exc
    if not isinstance(payload, dict) or payload.get("success") is not True:
        raise malformed
    data = payload.get("data")
    if not isinstance(data, dict):
        raise malformed
    rows = data.get("web") or []
    if not isinstance(rows, list) or not all(isinstance(row, dict) for row in rows):
        raise malformed
    credits_used = payload.get("creditsUsed")
    return SearchPage(
        results=[
            {
                "title": str(row.get("title") or ""),
                "href": str(row["url"]).strip(),
                "body": str(row.get("description") or ""),
            }
            for row in rows
            if str(row.get("url") or "").strip()
        ][:MAX_RESULTS],
        credits_used=credits_used if type(credits_used) is int else None,
    )


class FirecrawlSearchService:
    def __init__(
        self,
        *,
        api_key: str | None,
        user_agent: str,
        limiter: SearchLimiter | None = None,
        sleep: Callable[[float], Awaitable[None]] = asyncio.sleep,
        transport: httpx.AsyncBaseTransport | None = None,
    ):
        self._api_key, self.user_agent = (api_key or "").strip(), user_agent
        self.limiter = limiter or _PROCESS_LIMITER
        self.sleep, self._transport = sleep, transport

    async def _request(self, query: str) -> SearchPage:
        try:
            async with (
                asyncio.timeout(CLIENT_TIMEOUT_S),
                httpx.AsyncClient(
                    timeout=CLIENT_TIMEOUT_S,
                    follow_redirects=False,
                    trust_env=False,
                    transport=self._transport,
                ) as client,
            ):
                response = await client.post(
                    SEARCH_URL,
                    headers={"Authorization": f"Bearer {self._api_key}", "User-Agent": self.user_agent},
                    json={"query": query, "limit": MAX_RESULTS, "timeout": SERVER_TIMEOUT_S * 1000},
                )
        except (TimeoutError, httpx.TimeoutException) as exc:
            raise SearchError("TIMEOUT", "Firecrawl search timed out", retryable=True) from exc
        except httpx.RequestError as exc:
            raise SearchError("REQUEST_FAILED", "Firecrawl search request failed", retryable=True) from exc
        if error := _status_error(response.status_code):
            raise error
        return _parse(response)

    async def search(self, query: str, *, on_attempt: AttemptCallback | None = None) -> SearchResponse:
        """Search once, retrying only transient failures; ``on_attempt`` gets the attempt and its credits."""
        if not isinstance(query, str) or not query.strip():
            raise ValueError("Search query must not be empty")
        if not self._api_key:
            raise SearchError("NOT_CONFIGURED", "FIRECRAWL_API_KEY is not set; web search is unavailable")
        for attempt_number in range(1, len(RETRY_DELAYS) + 2):
            launched = False
            error: SearchError | None = None
            page = SearchPage([], None)

            async def attempt() -> SearchPage:
                nonlocal launched
                launched = True
                return await self._request(query)

            try:
                page = await self.limiter.run(attempt)
            except asyncio.CancelledError:
                if launched and on_attempt is not None:
                    await on_attempt(attempt_number, None)
                raise
            except SearchError as exc:
                error = exc
            if on_attempt is not None:
                await on_attempt(attempt_number, page.credits_used)
            if error is None and not page.results:
                error = SearchError("NO_RESULTS", "Firecrawl returned no search results")
            if error is None:
                return SearchResponse(results=page.results, attempts=attempt_number)
            error.attempts = attempt_number
            if not error.retryable or attempt_number > len(RETRY_DELAYS):
                raise error
            await self.sleep(RETRY_DELAYS[attempt_number - 1])
        raise AssertionError("unreachable")
