# tank-capture

`tank-capture` is the only process that talks to crypto exchanges for market data. It
holds the public WebSocket streams, repairs gaps over REST, polls klines, 24h tickers,
open interest and funding, builds the 1m flow bars and 10 s book summaries with their
completeness proofs, and writes them and every print into ClickHouse (database `mkt`).
Tank reads market data from ClickHouse only.

The interface is tables and three HTTP calls. There are no files between the two processes.

| Table | Store | Writer | Reader | Purpose |
|---|---|---|---|---|
| `mkt.flow_bars_1m`, `mkt.book_summaries`, `mkt.klines_1m`, `mkt.readings`, `mkt.liq_obs` | ClickHouse | capture | Tank | market series (ReplacingMergeTree on their identity, read with `FINAL`) |
| `mkt.trades` | ClickHouse | capture | Tank, agent | every print |
| `tank.capture_targets` | PostgreSQL | Tank writes the order, capture the `backfill_*` columns | both | the tokens to watch closely, each with the 24 h before its anchor to load |

| Call | Answered by | Purpose |
|---|---|---|
| `POST /fetch` | any process | one request to an exchange for Tank, within capture's request budget; at most 45 s |
| `POST /repair` | the lock holder | fill the incomplete minutes of a token and store them before the answer; at most `budget_ms` |
| `GET /streams` | the lock holder | state of every stream, with the time it was last known to be alive |

Requests and answers are the types of `internal/captureapi`; Tank calls them through
`internal/captureclient`. A process without the writer lock answers `/repair` and `/streams`
with 503 `NOT_LEADER`, and the client asks the next address. `/fetch` answers 200 for every
finished exchange, whatever status the venue gave, and otherwise `{"reason", "retry_after"}`:

| HTTP | `reason` |
|---|---|
| 400 | `FETCH_HOST_NOT_ALLOWED`, `FETCH_METHOD_NOT_ALLOWED`, `INVALID_REQUEST` |
| 413 | `INVALID_REQUEST`: the request is larger than 1 MB |
| 429 | `RATE_LIMITED`, with `retry_after` in seconds |
| 500 | `INTERNAL_ERROR` |
| 502 | `FETCH_FAILED`, `RESPONSE_TOO_LARGE` (over 32 MiB), `HOST_BANNED` |
| 503 | `NOT_LEADER`: no writer lock, or the process is stopping |
| 504 | `REQUEST_BUDGET_EXHAUSTED` |

Only https addresses of exchange hosts are fetched, and every redirect is checked against the
same list.

An order in `capture_targets` wakes capture through `NOTIFY tank_capture`; a poll every 5 s
covers a lost notification. Capture claims an order (`RUNNING`), loads it and records
`COMPLETE`, `PARTIAL` or `FAILED`, each only while the anchor is still the one it loaded. An
order left `RUNNING` by a dead process is loaded again.

`tank db script` prints the PostgreSQL migrations and `tank db clickhouse` creates the ClickHouse
tables; the deployment runs both. The service refuses to start when the
PostgreSQL migrations or the ClickHouse tables are not the ones it was built for, or without
`TANK_CLICKHOUSE_URL`.

## Running

`tank-capture` is a service of `compose.yaml` and is deployed with the others ([OPERATIONS.md](../docs/OPERATIONS.md#deployment)). Its image carries the config and settings; the host `.env` supplies only `TANK_DB_PASSWORD`. Environment:

| Variable | Default | |
|---|---|---|
| `TANK_DATABASE_URL` | built from `TANK_DB_PASSWORD` | PostgreSQL URL (role `tank`): orders and the writer lock |
| `TANK_CLICKHOUSE_URL` | `http://tank@clickhouse:8123` | ClickHouse HTTP URL; the password is `TANK_DB_PASSWORD` |
| `TANK_CONFIG_DIR` | `/config` | the versioned configuration baked into the image (`registry.yaml`, `semantics.yaml`, `thresholds.yaml`, `api_limits.yaml`, `sources.yaml`) |
| `TANK_CAPTURE_HEALTH_ADDR` | `:8791` | address of the HTTP server: the calls above, `GET /healthz` (200 when the writer lock is held and the last flush is recent), `GET /readyz` (200 when every stream is connected), `GET /status` |

Profiles (`/debug/pprof/`) are served on `127.0.0.1:6060` inside the container only.

Tank starts no stream, poller, backfill or exchange request of its own.

## Image

CI builds the image from the repository root with `GIT_SHA` set to the commit, which becomes the `code_version` of every print it stores ([DOCKER_BUILDS.md](../docs/DOCKER_BUILDS.md)).

The image is a static binary on distroless, running as UID/GID 1000 like Tank. It publishes no port; the Compose healthcheck runs `/tank-capture healthcheck`,
which calls `/healthz` inside the container. It has no memory or CPU cap; the Go runtime uses its defaults.

## Single writer

tank-capture is the only writer of the market tables. It holds the session advisory
lock `tank:capture:writer` (its number is the first 8 bytes of the
SHA-256 of that name, big-endian, signed) on a dedicated connection. When that connection fails, the
lock is re-acquired on a new one with backoff while the streams keep running: flushes
keep their rows in memory until it is held again, so nothing is written without the lock
and nothing is dropped. Its own earlier session, still holding the lock on a half-open
connection, is terminated. Only another process holding the lock stops the service.

At a release two processes run side by side. The new one connects its streams and answers
`/fetch` while it waits for the lock, and becomes the writer when the old one has stored its
last rows and released it.

## Restart

Capture resumes from the database: the newest flow bar with a print per instrument
(`last_trade`, within 2 days) is the trade cursor; the stablecoin USD samples stored with klines over the last
4 days seed the quote valuation. A restart is a reconnect: the gap from the cursor to the
first print of the new socket is repaired over REST, and incomplete minutes of the hot
windows are repaired from the bars stored. Nothing is re-parsed and no history is
rebuilt.

## Completeness

A flow bar is written provisionally while its minute is open (`complete = false`,
`gap_reason = STREAM_COVERAGE_UNPROVEN`). The minute is *sealed* only when

1. the prints of the minute form one proven chain: on Binance, Coinbase and Kraken every
   trade ID is the previous one plus one (`trade_aggregation` as the registry and
   `normalize` define it); on OKX (increasing IDs), Bybit (sequence) and Hyperliquid
   the chain is one uninterrupted connection; and
2. a print with `ts >= minute end` has been received on that chain, or, for a quiet
   minute, a head check at least `head_check_delay_s` (45 s, bounded to 30–60 s) after
   its end found no print after the last one received. Hyperliquid lists no REST trades,
   so its quiet minutes are sealed by the same connection's exchange-time watermark.

There is no timer seal. A trade-ID hole is repaired over REST by ID; until it is filled
the minutes it touches, both ends included, stay unsealed. A minute REST cannot fill is
sealed incomplete with its reason. A print that lands in a sealed minute later (a late
WebSocket print, a REST repair that found a print the stream missed) writes the bar again,
and the newer row replaces the older one. A complete bar is never replaced by an incomplete
one, and a minute before a chain's proven start is never written as an empty bar. Gaps are
log lines (`capture gap`), not rows.

## Request budget

Every REST request takes its weight from a ledger in memory before it is sent, in the buckets
`internal/budget` defines: at most half of each documented capacity (`config/api_limits.yaml`),
because two processes overlap at a release; Kraken 1 request/s in total. Tank sends its own
exchange requests through `/fetch`, so no other process uses these budgets. A 429 closes the
host for `Retry-After`; a 418 closes it and is never retried; a Binance `X-MBX-USED-WEIGHT-1M`
at the venue limit closes the host for a minute.

## Layout

| Package | |
|---|---|
| `cmd/tank-capture` | the service: settings, writer lock, servers, shutdown |
| `cmd/capture-parity` | prints what the Go code makes of one recorded fixture |
| `internal/httpapi` | `/fetch`, `/repair`, `/streams`, health and status |
| `internal/capture` | orders, stream groups, the flow sealer, repairs, polls, stream state |
| `internal/config` | configuration, settings and versions |
| `internal/store` | typed market writes and reads in ClickHouse; writer lock and notifications in PostgreSQL |
| `internal/rawstore` | every print into `mkt.trades` |
| `internal/rest` | the venue REST adapters and `/fetch`'s client |
| `internal/stream`, `internal/pipeline`, `internal/points`, `internal/flow`, `internal/books`, `internal/normalize` | venue protocols, and the way from a message to a row |
| `../internal/budget`, `../internal/marketdata`, `../internal/store/capturedb`, `../internal/captureapi` | request budgets, the market rows, the orders and the HTTP types; shared with Tank |

## Tests

```
export GOFLAGS=-mod=readonly
go vet ./capture/...
go test ./capture/...
go test -tags integration ./capture/...
```

Integration tests need `TANK_TEST_DATABASE_URL` (PostgreSQL 16) and `CLICKHOUSE_TEST_URL`
(ClickHouse 25.8); each test makes its own databases and drops them.

`testdata/frames` and `testdata/rest` are recorded exchange traffic. `testdata/golden`
directories and `testdata/parity` hold what the Python capture made of it; the tests of
`internal/parity`, `internal/restparity` and the packages they use require the same rows.

## Not in tank-capture

- Discovered instrument metadata (OKX `ctVal`, Hyperliquid `szDecimals`) is held in memory;
  the registry keeps its own values.
