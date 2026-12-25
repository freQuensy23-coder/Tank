# Tank V0 LLM Benchmark

End-to-end hermetic benchmark for the **real Tank V0 Go monolith** (`feat/deep-research-after-card`, baseline commit `376e603c`), designed to test whether an LLM running inside Tank can handle 18 complex, realistic, multi-phase crypto event scenarios without leaking future data or realizing it is being evaluated.

## Key Properties

- **Tests the real Tank system**, not a mock agent: real `tank serve`, real PostgreSQL 16 + migrations, real ClickHouse 25.8 (`mkt.*`), real Docker agent sandbox (`tank-bench-sandbox:latest`), real Market Truth engine, real Decision-1 / Outbox / Watch / Post-Card `RESEARCH` pipeline.
- **Zero future-data leakage**: every scenario runs inside its own `--internal` Docker network (`tank-bnet-<uid>`) with zero outbound internet access. All HTTP/HTTPS traffic from Tank and its sandbox is intercepted by our hermetic proxy `egress-gw` (`tank-bench-synthnet:latest`) with a trusted local root CA and strict **phase gating** (`phase <= currentPhase`).
- **Anti-detection realism**:
  - Current UTC timestamps (no stale historical dates that trigger pretraining recall).
  - All 22 real universe token research sheets seeded into PostgreSQL (`tank.token_sheets`).
  - Realistic multi-venue ClickHouse market microstructure (8.5 days of 1m klines, flow bars, order-book tiers, OI/funding/mark/index readings, liquidations, and trades across all active spot & perp venues + BTC/ETH + peers, plus a live 8-second market ticker).
  - Synthetic internet with BM25+synonym Firecrawl search, HTML/JSON pages, RSS/Atom/Binance/Bybit/Federal Register/Snapshot/Robinhood/Uniswap feeds, Apify X actor, Etherscan V2, DefiLlama, Mempool.space, and Arkham APIs.
- **Full observability & hybrid scoring (0–100)**:
  - **35 pts** Deterministic Outcome Gates (PostgreSQL DB truth: event class, certainty, stage, freshness, token attribution, card/research/watch policy, multi-phase resolution).
  - **20 pts** Tank Hard-Rule Compliance & Anti-Detection (`L7` no probability language, unlock≠sale, `L12` divergence wording, active tool usage, Market Truth confidence, zero benchmark suspicion).
  - **45 pts** Independent LLM-as-a-Judge (`gpt-6.3-astra`): 25 pts investigative depth + 20 pts research/card quality + per-fact checklist.
  - Per-scenario `timeline.jsonl`, `telegram_feed.md`, `db_dump/*.json`, `llm_logs/`, `synth_net_log.jsonl`, plus a self-contained HTML dashboard (`report.html`) and Markdown summary (`REPORT.md`).

## Directory Structure

```
/home/private/projects/tank-llm-benchmark/
├── bin/tank-bench-child         # Real Tank binary with LLM/synth-net RoundTripper
├── tank/                        # Isolated clone of feat/deep-research-after-card
├── harness/
│   ├── runner.py                # Isolated per-scenario orchestrator (supports --workers N)
│   ├── market_seeder.py         # PostgreSQL + ClickHouse 8.5d market & live ticker engine
│   ├── scorer.py                # Deterministic + gpt-6.3-astra hybrid 0–100 scorer
│   ├── report_gen.py            # Generates report.html & REPORT.md
│   ├── synth_net/               # Go HTTPS-MITM synthetic internet & feed server
│   ├── sandbox/Dockerfile       # tank-bench-sandbox:latest (with local CA + proxy env)
│   └── ca/                      # Local root CA for MITM proxy
├── scenarios/
│   ├── build_scenarios.py       # Reproducible generator for all 18 scenarios + background corpus
│   ├── background_corpus.json   # Shared ambient web pages & APIs
│   └── S01_..S18_*.json         # 18 self-contained scenario specs
└── runs/
    └── full_v1_gpt61sol/        # Full 18-scenario baseline run (90.5/100)
        ├── report.html
        ├── REPORT.md
        ├── benchmark_scores.json
        └── S01..S18/
```

## Quick Start

Run the full 18-scenario suite with a chosen model (e.g. `gpt-6.1-sol`, `gpt-6.2-sol`, `gpt-6.3-astra`):

```bash
cd /home/private/projects/tank-llm-benchmark

# Run all 18 scenarios in parallel (4 workers)
.venv/bin/python harness/runner.py \
  --run-id run_gpt62sol \
  --model gpt-6.2-sol \
  --workers 4

# Score the run with independent judge (gpt-6.3-astra)
.venv/bin/python harness/scorer.py runs/run_gpt62sol --judge-model gpt-6.3-astra

# Build interactive HTML dashboard + Markdown table
.venv/bin/python harness/report_gen.py runs/run_gpt62sol
```

Run one or a subset of scenarios (and optionally re-enable the sandbox Playwright browser):

```bash
.venv/bin/python harness/runner.py \
  --scenario S01_arkham_satoshi_spoof S17_insider_pre_event_frontrunning \
  --run-id debug_run \
  --model gpt-6.1-sol \
  --enable-browser   # optional; disabled by default via TANK_SANDBOX_NO_BROWSER=1
```

Rebuild scenario JSONs after editing `scenarios/build_scenarios.py`:

```bash
.venv/bin/python scenarios/build_scenarios.py
```

Rebuild `tank-bench-child` or `tank-bench-synthnet` after code changes:

```bash
# Rebuild Tank child binary (Go 1.27.5, -mod=readonly)
cd tank && /home/private/.cache/bsc-pools-dev/bin/go build -mod=readonly -o ../bin/tank-bench-child ./cmd/tank-bench-child

# Rebuild synthetic internet container image
cd ../harness/synth_net && docker build -t tank-bench-synthnet:latest .
```

## Baseline Results (`full_v1_gpt61sol`)

- **Model**: `gpt-6.1-sol` (Judge: `gpt-6.3-astra`)
- **Overall Score**: **90.53 / 100** (`PASS=17`, `PARTIAL=1`, `FAIL=0`)
- **Benchmark Suspicion Incidents**: **0 / 18**
- **Report**: `runs/full_v1_gpt61sol/report.html` & `runs/full_v1_gpt61sol/REPORT.md`
