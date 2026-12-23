# Web search

`web_search` uses the Firecrawl search API, the provider Hermes uses (PRD D9).
`tank.search.FirecrawlSearchService` sends one request per attempt:

```
POST https://api.firecrawl.dev/v2/search
Authorization: Bearer <FIRECRAWL_API_KEY>
{"query": "…", "limit": 10, "timeout": 30000}
```

Only web results are requested, without scraping the pages. `title`, `url` and
`description` become the `title`, `href` and `body` of a result; a result
without a URL is dropped. EventToolService saves each result's JSON bytes as
durable evidence and uses those fields for title, URL and readable snippet.

Redirects are not followed and ambient proxies are ignored, so the key goes only
to `api.firecrawl.dev`.

## Key and credits

The key is the secret `FIRECRAWL_API_KEY` in the host `.env`. Compose passes it
only to the `tank` container and refuses to start without it. Tank uses one key:
unlike Hermes, it has no list of keys to move through when the credits of one run
out. A search with up to 10 results costs 2 credits. The free plan has 1,000
credits a month, which is 500 searches; the estimated load of 135 searches a day
(TDD §3) needs about 8,100 credits a month.

## Timing, errors and accounting

The default limiter is a process-owned object shared by every service instance,
including instances created after SIGHUP configuration changes. It serializes
requests and leaves at least twelve seconds between request starts, including
retries and calls from concurrent sessions: half of the 10 searches a
minute the free plan allows. A request cancelled while waiting for the slot makes no attempt.

| Answer | Error | Retried | Category |
|---|---|---|---|
| 429 | `RATE_LIMIT` | yes | `SOURCE_RATE_LIMITED` |
| 408 or no answer in time | `TIMEOUT` | yes | `SOURCE_TIMEOUT` |
| connection failure | `REQUEST_FAILED` | yes | `SOURCE_TRANSPORT` |
| 5xx | `HTTP_ERROR` | yes | `SOURCE_HTTP` |
| other status | `HTTP_ERROR` | no | `SOURCE_HTTP` |
| 401, 403 | `KEY_REFUSED` | no | `SOURCE_ACCESS_DENIED` |
| 402 | `CREDITS_EXHAUSTED` | no | `SOURCE_ACCESS_DENIED` |
| unreadable or unsuccessful answer | `SEARCH_FAILED` | no | `TOOL_EXECUTION` |
| key not set | `NOT_CONFIGURED` | no request | `TOOL_EXECUTION` |

A retried failure waits 5, 15 and 45 seconds before the second, third and fourth
attempt. After the last attempt the search has failed: `web_search` raises the
`SearchError`, the call is recorded in `ops.tool_calls` with status `ERROR`, and
the agent receives the message with `is_error` and the category. A failed search
produces no evidence and cannot upgrade a fact. Messages omit the query, the key
and the provider's answer.

An empty result list is not a failure. The call is `DONE` with no items, and
`search` in its result is `SearchError.as_dict()` with `NO_RESULTS` and the
attempt count, `verification=UNCONFIRMED` and `certainty=MEDIUM`.

Every attempt appends an immutable `ops.llm_usage` row with `call=WEB_SEARCH`,
`web_searches=1`, `billing_basis=FIRECRAWL_CREDITS` and the credits Firecrawl
reported in `usage.credits_used` (null when it reported none). `cost_usd` is 0:
searches spend plan credits and have no per-call price.
