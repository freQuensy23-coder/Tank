# Tank V0 — Major Event Hunter

The main branch contains the specifications and production code together. CI builds images from main; the Deploy workflow deploys each merged commit after its CI passes.

Tank collects public information and market data, maintains one OpenMA analysis session per event, computes market assessments and long-position guidance in Python, and delivers evidence-backed decision cards to Telegram. It has no exchange trading credentials or order execution path. The deployment runs five Docker Compose services on one Linux host: Tank, tank-capture (the Go exchange capture), ClickHouse (exchange market history), PostgreSQL 16 and OpenMA. Tank's internal Codex gateway connects OpenMA to the operator's ChatGPT subscription; there are no local token or spending caps.

Tank filtering and event routing use Microsoft-Decision-1 version 1 through Azure Foundry, as requested on 2026-10-25. The service posts typed `state`/`questions` to the resource's `/providers/microsoft/v1/systemone` endpoint with `api-key` authentication and deployment name `decision-1`. Analyst/scout models continue through the Codex subscription gateway. See [Foundry setup](docs/FOUNDRY_DECISION.md). Current acceptance evidence is tracked in [docs/IMPLEMENTATION_STATUS.md](docs/IMPLEMENTATION_STATUS.md).

## Development and tests

```sh
uv sync --python 3.13.13 --frozen --extra dev
uv run tank --help
uv run tank doctor
uv run pytest -q -n auto --dist loadfile
```

Run development commands in a local checkout; servers are not development environments, and production changes only through the Deploy workflow. The pytest command runs the offline unit selection across available CPUs with a 10-second per-case timeout. Normal test runs use no artificial CPU or memory quotas. [Testing conventions and separate integration commands](docs/TESTING.md) include the p90 <1s check, resource prerequisites, and Node lanes.

`doctor` reports missing deployment configuration without printing credentials. Credentials remain outside the repository. Filter and routing cutoffs remain the user-selected **uncalibrated 0.5 midpoint**; Decision-1 needs its own labeled calibration.

For runs outside Compose, set `TANK_FOUNDRY_API_KEY` (or `FOUNDRY_API_KEY`), `TANK_FOUNDRY_ENDPOINT` and `TANK_FOUNDRY_DEPLOYMENT`; `.env.example` gives the defaults. Codex authorization defaults to `$CODEX_HOME/auth.json` when set, otherwise `~/.codex/auth.json`; `TANK_CODEX_AUTH_PATH` overrides it. Compose uses its private `/codex-auth/auth.json` volume for the analyst.

The production **Deploy** action provisions [Tank Grafana](deploy/grafana/README.md) on the existing PostgreSQL. The same guide covers access, rollback and isolated local verification.

For database tests, use isolated PostgreSQL 16 databases. Test databases must never contain production data:

```sh
TANK_TEST_DATABASE_URL=postgresql:///tank_test \
TANK_E2E_DATABASE_URL=postgresql:///tank_test_e2e \
uv run pytest -q -m 'integration and postgres' --timeout=300
```

For parallel integration, precreate separate worker databases and use the opt-in portable plugin recipe in [Testing](docs/TESTING.md). Do not share the serial DSNs across xdist workers.

The end-to-end tests use the real repository, job workers, source parser, session/tool bridge, market calculations, agent-authored event persistence, card composition, and delivery ledger. External source, model and Telegram responses are explicitly mocked. Public adapter smoke checks, live source latency, model quality, and unattended acceptance are recorded separately.

Pytest disables operator dotenv files, credential paths and external Python network access. `tests/conftest.py` implements these limits; disposable test databases must be configured explicitly. Static checks use the commands CI runs: `uv run ruff check src tests scripts deploy apify/x-reader`, `uv run ruff format --check src tests scripts deploy apify/x-reader` and `uv run mypy`.

## Service modules

| Module | Responsibility |
|---|---|
| `sources` | RSS/Atom/REST/GraphQL/HTML ingestion and the Apify X actor; raw evidence and source checkpoints |
| `agents` | Decision-1 filtering/routing and durable OpenMA sessions with tool-result recovery |
| `codex_gateway` | Internal Responses endpoint, subscription authentication, atomic OAuth refresh and streaming |
| `event_tools` | Persistence of agent claims and judgments, registry identity resolution, beneficiary records and publication gate |
| `market` | Hot set and capture obligations for tank-capture, market snapshots read from ClickHouse, supply and fundamentals (DefiLlama, Etherscan) |
| `capture/` (Go, `tank-capture`) | The only exchange client: venue WebSocket streams, REST pollers and gap repairs, 1m flow bars and book summaries written to ClickHouse, and every other request to an exchange host |
| `analysis` | Market Truth, confidence, outlook, grades, actions, card composition |
| `storage` | PostgreSQL migrations, immutable records and durable jobs; market series and prints routed to ClickHouse (`clickhouse_market`) |
| `runtime`, `scheduler`, `delivery` | Eight job workers, conditions, milestones, reactions, operations and Telegram delivery |
| `replay`, `calibration` | Isolated replay and reviewed threshold calibration |
| `review` | Frozen evidence, horizon outcomes, versioned labels and S1–S9 with explicit coverage |

The service and gateway use one asyncio process. tank-capture, PostgreSQL, ClickHouse and OpenMA run beside it in separate containers. CPU-heavy analysis runs outside the ingestion event loop. Module interfaces and ownership are recorded in [docs/IMPLEMENTATION_CONTRACT.md](docs/IMPLEMENTATION_CONTRACT.md). Secrets (the host `.env`) and the subscription sign-in stay outside versioned configuration and evidence artifacts.

## Token research context

Migration `src/tank/migrations/012_token_context.sql` contains all 22 Google Drive token and protocol research fact sheets as versioned Markdown. It seeds the PostgreSQL `reg.token_context` table at deployment without accessing Drive or requesting any Google credentials. Registered tokens without an entry receive an empty Markdown file.

At analyst session creation, Tank mounts a snapshot of each token file at `/workspace/token-context/<token_id>.md`. Agents must read the relevant files after determining affected tokens. Changes are proposed through `propose_token_context_edit`, displayed as a GitHub-style diff in Tank Ops and written to PostgreSQL only after approval. A stale proposal fails with an error rather than merging changes. Use `tank token-context status` to inspect populated tokens.

## Operator commands

Follow [the deployment runbook](docs/OPERATIONS.md). The existing 0.5 midpoint remains explicitly uncalibrated; use `tank calibrate` on labeled data to propose Decision-1 cutoffs. `serve` is the service command. Operator commands include `doctor`, `db migrate`, `sources check`, `coverage`, `archive fetch`, `review list/show/label/metrics`, `reaction`, `scout list/decide`, `replay`, `bundle reproduce`, and `calibrate`; each exposes arguments through `--help`.

Replay requires a fresh, isolated database. Calibration produces a report and proposed threshold changes; it does not apply thresholds automatically. The saved historical fixture checks retain their original source distinctions, including REST open-interest snapshots and archive-based historical distributions.

## Acceptance status

The specifications require more than local tests: 72 hours of source operation, labeled routing/calibration evidence, complete fixture packets, a live source-to-Telegram run, and 14 days of shadow review. These gates remain visible in the implementation ledger. Current F-16 expects STRESS, matching Technical Design §5.7; the rule was not adjusted to fit a test. The removed daily-budget policy is absent from runtime behavior, while historical records remain readable.

Development verification uses synthetic credentials, mock provider responses, real local HTTP listeners, PostgreSQL and isolated containers. It does not read the operator's sign-in or make authenticated external calls. [The gateway notes](docs/CODEX_GATEWAY.md) record the verified protocol and integration limits.

## More documents

- [Model context and record IDs](docs/CLEANER_CONTEXT.md): what text the agents receive and how Tank checks the IDs they pass.
- [Shadow review](docs/REVIEW.md): the `tank review` commands and the outcome evaluator.
- [Token research context](docs/TOKEN_CONTEXT.md): how token files are stored, mounted, edited and approved.
- [Telegram card formatting](docs/TELEGRAM_RICH_MESSAGES.md): the rich message payload and its limits.
