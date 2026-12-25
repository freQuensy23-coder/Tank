# Tank V0 — Major Event Hunter

The main branch contains the specifications and the production code together. CI builds images from `main`; the Deploy workflow deploys each merged commit after its CI passes.

Tank collects public information and market data, keeps one agent session per event, calculates market assessments and long-position guidance, and delivers evidence-backed decision cards to Telegram. It has no exchange trading credentials and no way to place an order.

It is one Go program, `tank serve`, with the exchange client `tank-capture` beside it, PostgreSQL 16 and ClickHouse. The agent runs inside Tank on the Eino ADK and uses `gpt-6.1-sol` through the operator's ChatGPT subscription. Each session has a Docker container of its own for scripts, files and a browser. There are no local token or spending caps.

Filtering and event routing use Microsoft-Decision-1 version 1 through Azure Foundry ([setup](docs/FOUNDRY_DECISION.md)). Web search uses Firecrawl ([SEARCH.md](docs/SEARCH.md)).

| Read | For |
|---|---|
| [01 PRD](01_Tank_V0_PRD.md) | What Tank does and what it must never do |
| [02 HLD](02_Tank_V0_HLD.md) | Sources, architecture, loops, retention |
| [03 Technical Design](03_Tank_V0_Technical_Design.md) | Data, rules and formulas |
| [Operations](docs/OPERATIONS.md) | Deployment, checks, recovery, operator commands |
| [Sources and X accounts](Tank_V0_Sources_Links.md) | Every source with its link |
| Diagrams | [product](diagrams/tank_v0_product_view.svg), [technical](diagrams/tank_v0_technical_view.svg), [PostgreSQL](diagrams/tank_postgres_schema.svg), [ClickHouse](diagrams/tank_clickhouse_schema.svg) |
| [Status](docs/IMPLEMENTATION_STATUS.md) | What is accepted and what is not |

## Development and tests

```sh
export GOFLAGS=-mod=readonly
go build ./cmd/tank
go test ./...
go test -tags integration ./...
```

The second test command needs a disposable PostgreSQL 16 and ClickHouse 25.8; [TESTING.md](docs/TESTING.md) says how to name them. `GOFLAGS` is needed for every Go command while the directory `vendor/` holds OpenMA instead of Go modules.

Develop in a local checkout; servers are not development environments, and production changes only through the Deploy workflow.

`tank doctor` checks the configuration, the databases, tank-capture and a session container, without printing credentials. `.env.example` lists the settings. For runs outside Compose, set `TANK_FOUNDRY_API_KEY` (or `FOUNDRY_API_KEY`); the ChatGPT sign-in is read from `TANK_CODEX_AUTH_PATH`, else `$CODEX_HOME/auth.json`, else `~/.codex/auth.json`.

## Where things are

| Directory | Content |
|---|---|
| `cmd/tank`, `internal/cli`, `internal/app`, `internal/serve` | The program, its commands, and how its parts are put together |
| `internal/sources`, `internal/sourceparse`, `internal/xsensor` | Reading the sources and the X accounts |
| `internal/pipeline`, `internal/decision1` | Filter and router |
| `internal/agent` | Sessions, the model loop, prompts, session containers |
| `internal/eventtools` | The 23 tools of the agent |
| `internal/truth`, `internal/decision`, `internal/market`, `internal/supply` | Market Truth, grades and actions, market history around an event, supply data |
| `internal/card`, `internal/outbox`, `internal/inbox`, `internal/telegram`, `internal/opscard`, `internal/opsnotice` | Cards, Telegram in both directions, Tank Ops |
| `internal/timer`, `internal/watch`, `internal/workloop` | The minute timer, conditions, and the helper of all work loops |
| `internal/store`, `internal/marketdb`, `internal/rows` | PostgreSQL and ClickHouse: schema files, statements, row types |
| `internal/codexgw`, `internal/websearch`, `internal/webpage` | Model gateway, web search, page reader |
| `internal/review`, `internal/reaction`, `internal/replay`, `internal/calibration`, `internal/cutover` | Operator commands |
| `capture` | `tank-capture`, the only client of the exchanges ([README](capture/README.md)) |
| `config` | Sources, registry, thresholds, and the skills of the agent |
| `apify/x-reader` | The Apify actor that reads X |
| `deploy`, `scripts/deploy` | Images, Grafana, the deploy scripts |
| `fixture_check` | Recomputes the market numbers of the fixtures from exchange data |
| `src`, `tests`, `vendor/openma` | The first implementation in Python and its agent platform; they are removed after the cutover has been confirmed |

## Operator commands

`tank serve` is the service. The others run beside it, in the same container: `doctor`, `sources check`, `sources recapture`, `sources read-report`, `coverage`, `reanalyse`, `reaction`, `review list`, `review show`, `review label`, `review metrics`, `token-context status`, `token-context import`, `replay`, `calibrate`, and for the deployment `db script`, `db clickhouse`, `healthcheck`, `cutover` and `sessions import`. Each explains its arguments with `--help`. They print JSON; the exit code is 0, 1 for a failure, 2 for wrong arguments. [Operations](docs/OPERATIONS.md) describes the ones that change something.

## Token sheets

Tank keeps a research sheet in Markdown for each token in `tank.token_sheets`. A session gets a read-only copy at `/workspace/token-context/<token_id>.md`. The agent can propose a change; it takes effect only after an administrator approves the preview in Tank Ops. See [TOKEN_CONTEXT.md](docs/TOKEN_CONTEXT.md).

## Acceptance

Tests do not replace acceptance: the specifications also require 72 hours of source operation, labeled evidence for filter and routing, complete fixture packets, a live run from a source to Telegram, and 14 days of shadow review. The filter and routing cutoffs are still the **uncalibrated 0.5 midpoint**. [The status](docs/IMPLEMENTATION_STATUS.md) says what has been shown so far.
