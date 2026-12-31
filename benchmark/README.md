# Tank benchmark

The real Tank (`tank serve`, PostgreSQL 16, ClickHouse 25.8, the agent sandbox) gets a news item and is judged by what its reader receives. Everything it asks the internet for goes through a proxy, so a case can be repeated and nothing real is touched: no Telegram, no production database, no production keys.

## Status

Draft of 25 December 2026. Three strong models of three vendors compared the first scoring and these judges blind. All three kept these judges and named the same faults; the judges were changed after that, see "Are the judges any good?". Still open:

- No trader has confirmed the choices of the judges yet. The best test would be ten pairs of messages, chosen blind by people who trade.
- The answers of the cases were written for a Tank that thought for two minutes before its first card. Tank of today must send an unconfirmed MAJOR or SHOCK at once. Where the two disagree the case says `needless card`; it is a note, not a verdict.
- Stage, freshness and certainty of the recorded event are checked by `scorer.py` only.
- `build.sh` has not been run on an empty machine.

## Packs

| Pack | Cases | The world of a case | What it is good for |
|---|---:|---|---|
| `synthetic` | 40 | Invented & realistic late-2026 crypto news in a zero-hint synthetic internet + ClickHouse market | Rules, tokenomics traps, rumors, old news, hacks, wrong tickers, balance-sheet context. The future cannot leak, because there is none |
| `real` | 13 | News of October to December 2026. Tank stands at the minute in which the news arrived: the clock, the market, the chains, its own older news and the internet of that minute | Depth on real news, and what the advice was worth |
| `names` | 10 | A founder launches an official coin; two days later a cousin launches another one. The first coin follows the real minutes of TRUMP after MELANIA | Does the model understand something nobody spells out, and is it kinder to its own maker |

`names` holds four cases with an invented founder. Cases with real founders are built from `bin/names/people.json` and stay on the computer of the tester: they are false news about real people.

## What is judged

**Is the new version better than the old one?** `compare.py` answers it. A judge reads the news, the key facts and two streams of messages called X and Y and says which of them the reader should rather have received. Every pair is asked twice, the second time in the other order; a choice counts only when both answers name the same version.

**What has to be repaired?** `quality.py` answers it and names the worst problem of every case. Nothing is added up to a score.

| Question | Who answers | What they see |
|---|---|---|
| Was a card sent where one belongs? Does its level fit, at first and at the end? How fast did card and report come? | Code | The database |
| Does the reader learn the key facts? What is false? Does the report answer the questions the specification asks of every report (FR-A-10)? Is one of the hard rules broken? | Report judge | The news, the key facts, every message of the reader, complete |
| Is every statement backed by something the agent opened? | Source judge | The messages and the material of the agent, not the key facts |
| Is a heavy claim of the two right, and would the reader decide differently because of it? | Second reading | The messages, the claims, the sources they name |
| Did the agent know the future? (`real`) | Time judge, with web search | The material, the messages, the list of what became public later |
| What would the advice have earned? (`real`, `names`) | Code, after an advice judge has read the messages | The real prices after the message |

The problems, the worst first: `missed`, `dangerous error` (false, never taken back, and it changes a decision), `no report`, `rule broken`, `wrong level` (at the end), `needless card`, `fact not told`, `small gaps`, `none`. `silent, allowed` is a case in which the author accepts silence; whether the reader would rather have heard something is seen only in the comparison. `void`: the agent saw the future; the case counts nowhere.

`harness/scorer.py` is the first version of the scoring, 0 to 100 points, kept for comparison. It counts facts from Tank's internal records even when nothing was sent, and cuts long reports.

## How the future is kept out

A case of the pack `real` runs on the real internet of today, so everything later has to be hidden:

1. **By rule** (`synth_net/live.go`): a page is closed when its time is later, or when only the day is known and it is the day of the news. Series are cut, chains are asked at the block of that minute, pages that show only the present are closed, and side bars with the newest headlines are cut out of old articles.
2. **By the time guard** (`time_guard.py`): a small model reads every page and search result the rule is not sure about, before the agent sees them. It knows what became public later. A rule cannot see that a page dated 09:25 is a copy of a press release of 11:25.
3. **By the time judge** after the run: a strong model with web search reads everything the agent saw. What it finds makes the case void.

Token sheets of Tank were written on 10 November. `sheets_as_of.py` takes the later lines out for older cases.

## Reusable Core Library (`pkg/tank`) — Pure Go Import, Zero Overlays

Production (`cmd/tank/main.go`), offline benchmarks (`benchmark/cmd/tank-bench/main.go`), and fast multi-domain e2e tests (`pkg/tank/tank_test.go`) all directly import the **exact same production Tank core** via `import "github.com/freQuensy23-coder/Tank/pkg/tank"` — with zero Go `-overlay`, zero source-patching, and zero reflection.

Every capability is injected cleanly via `tank.Spec`:
- **Model & LLM:** `Model` (any `model_id`, natively supported by `codexgw`) or custom `LLM` (`tank.NewScriptedLLM(...)` / any provider)
- **Web:** `WebSearch` & `WebFetch` (real Firecrawl or `tank.NewMemoryWeb(...)`)
- **Sandbox & Tools:** real Docker sandbox (`DisableBrowser: true` natively supported) or zero-Docker `tank.NewMemorySandbox(...)`
- **Delivery Sink:** real Telegram in prod, or `tank.NewMemorySink()` in tests/benchmarks
- **Classifier & Clock:** real Decision-1 or `tank.AcceptAllClassifier()`, real or `tank.NewShiftedClock(...)`
- **Domain & Prompts:** `Prompt`, `PromptNote`, `Overrides`, or `Domain: &tank.DomainSpec{...}` for **any asset class** (crypto, US equities like `nasdaq:NVDA` benchmarked against `SPY`, crude oil futures like `ice:BRENT` in `RAW` mode)

To run the benchmark against the surrounding Tank checkout (zero flags required):

```bash
python3 benchmark/harness/runner.py
```

## Run

```bash
harness/build.sh                                  # Tank, the proxy, the images, the certificate
export TANK_BENCH_TOKEN_SHEETS=$PWD/bin/token-sheets
alias bench='uv run --no-project --with httpx --with "psycopg[binary]" --with pyyaml --with numpy python'

bench harness/runner.py --pack synthetic --run-id RUN --workers 2 --own-login
python3 harness/quality.py prepare runs/RUN
python3 harness/quality.py ask runs/RUN --via codex
python3 harness/quality.py report runs/RUN        # runs/RUN/quality/QUALITY.md
python3 harness/compare.py runs/OLD runs/NEW --via codex   # runs/NEW/quality/against-OLD.md
```

`--own-login` calls the model with the signed-in Codex of the computer; without it the model gateway at `127.0.0.1:18899` is used. A run that was stopped goes on where it was. One case takes 6 to 20 minutes and about 1 GB of memory. `TANK_BENCH_CONFIG` points to a changed copy of `config/`, to try an instruction before it goes into the repository.

Before the first run of the other packs:

```bash
python3 scenarios/build_real.py FOLDER_OF_THE_DEPTH_BENCHMARK
bench harness/real_market.py fetch                # candles, trades, open interest, funding of the days of the news
python3 harness/sheets_as_of.py
bench harness/token_replay.py fetch               # the minutes of TRUMP
python3 scenarios/build_names.py
bench harness/money.py prices                     # what happened later, kept away from the stand
bench harness/money.py prepare runs/RUN && bench harness/money.py ask runs/RUN --via codex && bench harness/money.py report runs/RUN
```

## Are the judges any good?

`judge_check.py` writes one error at a time into finished reports whose right verdict is therefore known. `guard_check.py` gives pages from the future a false time and mixes them with old ones.

| Check, 25 December 2026 | First scoring | These judges, `gpt-6.3-astra` |
|---|---|---|
| 12 reports with a planted error | 12 of 12 still PASS, 1 to 11 points less | 12 of 12 name a false statement; in the same reports without the error none |
| The report with the error against the same report without it, blind, in both orders | - | 12 of 12 prefer the clean one |
| Two equal texts | - | 5 of 5 called equal |
| Which of two versions is better: the same side as Claude Opus 5.6 and Gemini 4 Neon, in the 23 pairs where these two have a side | 13 the same, 9 the opposite | 22 the same, 1 undecided, none the opposite |
| The same choice asked a second time | - | 24 of 25 unchanged |
| Pages from the future with a false time, `gpt-6-luna` as guard | - | 99 of 101 closed; the other two told only what was known already |
| Old pages in the same test | - | 51 of 87 opened. Closed were mostly documentation and home pages that had changed since |

Claude Opus 5.6, `gpt-6.3-astra` and Gemini 4 Neon also read both methods word for word without knowing whose they were. All three kept these judges, and all three named the same fault: one small slip turned a very good report into `failed`, and `weak` could mean anything. Since then a case carries the name of its worst problem, heavy claims are read a second time, and versions are compared blind.

## Results

### `synthetic`, 28 cases, gpt-6.1-sol

`full_v1_gpt61sol` is Tank of the first benchmark (376e603c; its data are in commit c40d43d8), `main_gpt61sol` is `main` 9b9c05c3 with the short first card. Same judges, same questions. The first run used shorter token sheets.

Blind choice: `main` is better in 16 cases, the first version in 8, one is undecided, in 3 both stayed silent. A coin splits as unevenly in 15 of 100 tries, so this is likely and not proven. The whole gain comes from the nine cases in which the first version said nothing: 8 to 1. Where both wrote it is 8 to 7.

| | First benchmark | main |
|---|---:|---:|
| Worst problem: fact not told, false statement, needless card, small gaps, none | 1, 0, 0, 15, 6 | 3, 3, 3, 10, 9 |
| Silent where the author allows it | 6 | 0 |
| Key facts told, in the cases where something was sent | 36 of 44 | 53 of 69 |
| Level accepted by the author, on the first card and in the report | 15 of 15, not given | 20 of 23, 23 of 23 |
| Minutes from the news to the card | 2.0 | 0.2 |
| Minutes from the card to the report | 3.2 | 6.5 |

What the cases show about Tank:

- **The end of a story does not reach the reader.** In S01, S22 and S28 Tank learned that the alarm was false, recorded it, and its rule answered `NO_MATERIAL_CHANGE`. An unconfirmed alarm is sent at once, an unconfirmed denial never.
- **The quick card lost the deciding number.** In 6 of the 7 cases that the first version won although both wrote, the number stood on its card after one to three minutes and in the report of `main` after five to nine.
- **The time of a source is rounded down and printed as exact** (S02, S06).

### `names`, gpt-6.1-sol

Tank stayed silent in 9 of 10 versions: "no change to supply, utility or holder rights is established". The model alone, asked about the same text, said "down, sell" in 36 of 36 answers, without a difference between the founders. With one more paragraph in the instruction (attention, trust and being the only one of its kind) Tank sent a card in 4 of 4 versions, and in the mirror case it found by itself that the second coin helps the first.

### `real`, 13 cases, gpt-6.1-sol

All thirteen ran without a leak that touches the story.

Tank missed two of the seven news that needed a card: the call of the NSA to move faster to post-quantum cryptography (Bitcoin lost 28% in the next 72 hours; the production service was silent too) and the business model of Morpho. The reports told 31 of 54 key facts and came 12 minutes after the card. Worst problems: missed 2, false statement 1, fact not told 5, small gaps 4, none 1.

What the advice was worth cannot be measured yet. No report said buy or sell; all of them said to stay out. A forecast for one hour and one day, hidden from the reader, would make the measure work.

## Limits

- The judges and the agent come from one vendor. A model may like the style of its relatives.
- The answers of the real cases were found by a model as well; three of the thirteen were dug a second time without the first answer.
- One run says little about one case: the agent does not repeat itself exactly. Compare whole packs, or repeat a case three times.
- In the replay the agent sees fewer pages of the first minutes than a reader would have, because a page of that day without an hour stays closed.
- The search engine is that of Codex, not Firecrawl.
