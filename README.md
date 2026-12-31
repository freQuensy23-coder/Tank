# Tank

News-to-alert agent runtime written in Go. Monitors public feeds and market data, keeps one research session per story (up to 30 minutes), and ends with one decision: send one alert or stay silent. No exchange trading keys and no order execution.

![Tank product flow](diagrams/tank_v0_product_view.svg)

## Facts

| Component | Implementation |
|---|---|
| Core runtime | Go binary (`cmd/tank`), reusable library (`pkg/tank`), Eino ADK agent loop |
| Model | Configurable via `config/agent.yaml` (production default `gpt-6.1-sol` via Codex Gateway; any `tank.LLM` via `pkg/tank`) |
| Filter & router | Microsoft-Decision-1 v1 via Azure Foundry ([setup](docs/FOUNDRY_DECISION.md)) |
| Web search | Firecrawl ([SEARCH.md](docs/SEARCH.md)) |
| Session sandbox | Per-session Docker container (`deploy/sandbox.Dockerfile`: Python 3.13, Node.js, `psql`, Playwright/Chromium) or pluggable `tank.Sandbox` |
| State & market data | PostgreSQL 16 (`tank.*`), ClickHouse 25.8 (`mkt.*`), separate exchange collector `tank-capture` ([capture/README.md](capture/README.md)) |
| Delivery | Telegram (`Tank Alerts` for alerts, `Tank Ops` for every decision & reason) in production; pluggable `tank.DeliverySink` in `pkg/tank` |
| Deployment | Pushing/merging to `main` builds images in CI and deploys automatically via `.github/workflows/deploy.yml` |
| Calibration status | Filter/routing cutoffs are still the uncalibrated `0.5` midpoint ([status](docs/IMPLEMENTATION_STATUS.md)) |

## Production vs Backtest / Benchmark

Both production (`cmd/tank`) and offline benchmarks import the same `pkg/tank` runtime directly — no source patches, overlays, or separate agent implementation.

### Production service (`cmd/tank`)

`tank.RunCLI` wires the full production service around the core agent (Telegram polling/delivery, RSS/X source pollers, CoinGecko supply reader, `tank-capture`, Docker sandboxes):

```go
package main

import (
	"context"
	"os"

	"github.com/freQuensy23-coder/Tank/pkg/tank"
)

func main() {
	os.Exit(tank.RunCLI(
		context.Background(),
		os.Args[1:], os.Stdin, os.Stdout, os.Stderr,
		tank.ServiceSpec{DotEnv: ".env"},
	))
}
```

### Backtest / offline benchmark (`pkg/tank`)

`tank.New(tank.Spec{...})` creates the standalone core agent with no Telegram polling or background source pollers. Swap any capability (`Domain`, `Model`, `LLM`, `WebSearch`, `WebFetch`, `Sandbox`, `DisableBrowser`, `Tools`, `Delivery`, `Classifier`, `Clock`) to test another model, prompt, or asset class (crypto, US equities, commodities):

```go
web := tank.NewMemoryWeb(map[string]tank.WebPage{
	"https://ir.nvidia.com/press/q4": {
		Title: "NVIDIA Reports Q4 Revenue Up 78%",
		Text:  "Full press release text...",
	},
}, nil)
sink := tank.NewMemorySink()

agent, err := tank.New(tank.Spec{
	ConfigDir: "./config",
	Model:     "gpt-6.3-astra",
	Domain: &tank.DomainSpec{
		Name:            "us-equities",
		BenchmarkSymbol: "SPY",
		Assets: []tank.Asset{
			{ID: "nasdaq:NVDA", Symbol: "NVDA", Name: "NVIDIA", Sector: "SEMIS", OfficialSites: []string{"ir.nvidia.com"}},
			{ID: "nyse:SPY", Symbol: "SPY", Name: "S&P 500 ETF", Sector: "BENCHMARK"},
		},
		Instruments: []tank.Instrument{
			{ID: "nasdaq:spot:NVDA-USD", AssetID: "nasdaq:NVDA", Venue: "nasdaq", VenueSymbol: "NVDA", MarketType: "SPOT", QuoteCurrency: "USD"},
			{ID: "nyse:spot:SPY-USD", AssetID: "nyse:SPY", Venue: "nyse", VenueSymbol: "SPY", MarketType: "SPOT", QuoteCurrency: "USD"},
		},
		Prompt: "You monitor US semiconductor equities. Decide whether to alert.",
	},
	DatabaseURL:    testPGURL,
	ClickHouseURL:  fakeCHURL,
	WebSearch:      web,
	WebFetch:       web,
	Sandbox:        tank.NewMemorySandbox(nil),
	DisableBrowser: true,
	Delivery:       sink,
	Classifier:     tank.AcceptAllClassifier(),
	Clock:          tank.NewShiftedClock(shift),
})
defer agent.Close()

go func() { _ = agent.Run(ctx) }()

_, _ = agent.SubmitNews(ctx, tank.NewsItem{
	Title:        "NVIDIA Reports Q4 Revenue Up 78%",
	Body:         "Full press release text...",
	URL:          "https://ir.nvidia.com/press/q4",
	BypassFilter: true,
})

decisions, _ := agent.Decisions(ctx)
alerts := sink.Alerts()
```

Leave `LLM: nil` to use the real model gateway configured in `Model`, or pass `tank.NewScriptedLLM(...)` / a custom `tank.LLM` implementation (receives full `System` prompt + conversation `Messages` + `ToolsJSON`). Leave `Sandbox: nil` to use real Docker session containers. Add domain-specific tools via `Spec.Tools`.

For the 40-case zero-hint crypto benchmark suite (`benchmark/cmd/tank-bench` + synthetic web + time-shifted ClickHouse/Postgres), see [benchmark/README.md](benchmark/README.md).

## Build and test

```sh
go build ./cmd/tank
go test ./...
go test -tags integration ./...
```

Integration tests require disposable PostgreSQL 16 and ClickHouse 25.8 ([TESTING.md](docs/TESTING.md)).

## Repository layout

| Path | Role |
|---|---|
| `pkg/tank` | Public embeddable agent runtime, capabilities (`LLM`, `Searcher`, `PageFetcher`, `Sandbox`, `DeliverySink`, `Classifier`, `Tool`), and `DomainSpec` |
| `cmd/tank`, `internal/cli`, `internal/app`, `internal/serve` | Production CLI and service wiring |
| `internal/sources`, `internal/sourceparse`, `internal/xsensor` | Feed and X account ingestion |
| `internal/pipeline`, `internal/decision1` | Relevance filter and story router |
| `internal/agent` | Sessions, Eino model loop, prompt builder, Docker sandboxes |
| `internal/eventtools` | Agent tools (`decide` closes research for a news item) |
| `internal/truth`, `internal/market`, `internal/supply` | Market Truth computations, klines/history, circulating supply |
| `internal/outbox`, `internal/inbox`, `internal/telegram`, `internal/opscard`, `internal/opsnotice` | Telegram delivery/polling and `Tank Ops` cards/notices |
| `internal/store`, `internal/marketdb`, `internal/rows` | PostgreSQL and ClickHouse schemas, migrations, row types |
| `internal/codexgw`, `internal/websearch`, `internal/webpage` | Model gateway, Firecrawl search, page fetcher |
| `internal/review`, `internal/replay`, `internal/dryrun`, `internal/calibration` | Operator subcommands |
| `benchmark` | 40-case LLM benchmark binary (`benchmark/cmd/tank-bench`), harness, scenarios, and run summaries |
| `capture` | `tank-capture` exchange collector ([capture/README.md](capture/README.md)) |
| `config` | Sources, asset registry, thresholds, agent skills (`config/skills/`) |
| `apify/x-reader` | Apify actor for X ingestion |
| `deploy`, `scripts/deploy` | Dockerfiles, Compose, Grafana dashboards, deploy scripts |
| `diagrams` | [product](diagrams/tank_v0_product_view.svg), [technical](diagrams/tank_v0_technical_view.svg), [PostgreSQL](diagrams/tank_postgres_schema.svg), [ClickHouse](diagrams/tank_clickhouse_schema.svg) |

## Operator commands

`tank serve` runs the service. Auxiliary commands run in the same binary and output JSON (exit `0` ok, `1` error, `2` usage): `doctor`, `sources check`, `sources recapture`, `sources read-report`, `coverage`, `reanalyse`, `review list`, `token-context status`, `token-context import`, `replay`, `dry-run`, `calibrate`, `db script`, `db clickhouse`, `healthcheck`. Details in [OPERATIONS.md](docs/OPERATIONS.md).

## Specifications and docs

- [01_Tank_V0_PRD.md](01_Tank_V0_PRD.md) — product requirements and hard constraints
- [02_Tank_V0_HLD.md](02_Tank_V0_HLD.md) — architecture, loops, retention
- [03_Tank_V0_Technical_Design.md](03_Tank_V0_Technical_Design.md) — data model, rules, formulas
- [docs/OPERATIONS.md](docs/OPERATIONS.md) — deployment, recovery, operator workflows
- [docs/TOKEN_CONTEXT.md](docs/TOKEN_CONTEXT.md) — per-token research sheets (`/workspace/token-context/<token_id>.md`)
- [Tank_V0_Sources_Links.md](Tank_V0_Sources_Links.md) — monitored sources
- [docs/IMPLEMENTATION_STATUS.md](docs/IMPLEMENTATION_STATUS.md) — acceptance checklist
