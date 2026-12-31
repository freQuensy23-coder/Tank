# Web search

`web_search` asks Firecrawl: `POST https://api.firecrawl.dev/v2/search` with the query and a limit of 10 results, authorised by `FIRECRAWL_API_KEY`. There is no second provider and no fallback. The code is `internal/websearch`.

## Timing

One limiter for the whole process lets one request run at a time and leaves at least 12 seconds between two starts, retries and other sessions included. This fits the five requests per minute of the smaller Firecrawl plans. A request may take 35 seconds.

A rate limit, a timeout, an HTTP 5xx or a broken connection is tried again after 5, 15 and 45 seconds. Everything else fails at once.

## Results

Each result has a title, an address and a description. Tank stores each one as an item with status EVIDENCE. A result shows where to look; the agent opens the page itself before it relies on it.

| Outcome | What the agent sees |
|---|---|
| No results | A finished call with an empty list and `NO_RESULTS`. A fact is not disproved by it |
| HTTP 429 | `SOURCE_RATE_LIMITED` |
| HTTP 401, 403: the key is refused; 402: the credits are used up | `SOURCE_ACCESS_DENIED` |
| Timeout | `SOURCE_TIMEOUT` |
| Another HTTP status | `SOURCE_HTTP` |
| No connection | `SOURCE_TRANSPORT` |
| No key, or an answer that cannot be read | `TOOL_EXECUTION` |

A failed search stores nothing and proves nothing. Error texts contain neither the query nor the key.

## Cost

A search costs Firecrawl credits; the number in the answer is written to the log for each attempt. Tank sets no limit of its own. The choice of the plan is open ([status](IMPLEMENTATION_STATUS.md)).

## Tests

`go test ./internal/websearch` runs against a scripted server with a controlled clock. `go test -tags live ./internal/websearch` makes one real search and needs a key; it is not part of CI.
