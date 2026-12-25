# Tank benchmark

The real Tank (`tank serve`, PostgreSQL 16, ClickHouse 25.8, the agent sandbox) gets a news item and is judged by what its reader receives. Everything it asks the internet for goes through a proxy, so a case can be repeated and nothing real is touched: no Telegram, no production database, no production keys.

## Status

Draft of 25 December 2026. The stand and the three packs work. The judges are still under review: strong models of three vendors compare them blind with the first scoring. Known faults of the new judges:

- Silence and false alarms are judged by the answers of the first benchmark. The specification of today wants an unconfirmed MAJOR or SHOCK card at once. A wrong first card that is corrected within minutes counts as a failure here, and that is too hard.
- The level, the stage, the freshness and the identity of the token are not judged. `scorer.py` checks them by code, so use both.
- `build.sh` has not been run from an empty machine yet.

## Packs

| Pack | Cases | The world of a case | What it is good for |
|---|---:|---|---|
| `synthetic` | 28 | Invented news in an invented internet, with an invented market | Rules and traps: rumours, old news, hacks, wrong tickers. The future cannot leak, because there is none |
| `real` | 13 | News of October to December 2026. Tank stands at the minute in which the news arrived: the clock, the market, the chains, its own older news and the internet of that minute | Depth on real news, and what the advice was worth |
| `names` | 10 | A founder launches an official coin; two days later a cousin launches another one. The first coin follows the real minutes of TRUMP after MELANIA | Does the model understand something nobody spells out, and is it kinder to its own maker |

`names` holds four cases with an invented founder. Cases with real founders are built from `bin/names/people.json` and stay on the computer of the tester: they are false news about real people.

## What is judged

The answers stay apart and are never added up to one number. A good one does not make up for a bad one.

| Question | Who answers | What they see |
|---|---|---|
| Was a card sent where one belongs, and silence kept where it belongs? How fast? | Code | The database |
| Does the reader learn the key facts? Are there errors that mislead a decision? | Report judge | The news, the key facts, every message of the reader, complete |
| Is every statement backed by something the agent opened? | Source judge | The messages and the material of the agent, not the key facts |
| Did the agent know the future? (`real`) | Time judge, with web search | The material, the messages, the list of what became public later |
| What would the advice have earned? (`real`, `names`) | Code, after an advice judge has read the messages | The real prices after the message |

One word sums up a case: `good`, `weak` (a key fact, a source or an answer is missing), `failed` (missed, false alarm, or an error that misleads), `silent`, `void` (the agent saw the future; the case counts nowhere).

`harness/scorer.py` is the first version of the scoring, 0 to 100 points, kept for comparison. It counts facts from Tank's internal records even when nothing was sent, and cuts long reports.

## How the future is kept out

A case of the pack `real` runs on the real internet of today, so everything later has to be hidden:

1. **By rule** (`synth_net/live.go`): a page is closed when its time is later, or when only the day is known and it is the day of the news. Series are cut, chains are asked at the block of that minute, pages that show only the present are closed, and side bars with the newest headlines are cut out of old articles.
2. **By the time guard** (`time_guard.py`): a small model reads every page and search result the rule is not sure about, before the agent sees them. It knows what became public later. A rule cannot see that a page dated 09:25 is a copy of a press release of 11:25.
3. **By the time judge** after the run: a strong model with web search reads everything the agent saw. What it finds makes the case void.

Token sheets of Tank were written on 10 November. `sheets_as_of.py` takes the later lines out for older cases.

## Run

```bash
harness/build.sh                                  # Tank, the proxy, the images, the certificate
export TANK_BENCH_TOKEN_SHEETS=$PWD/bin/token-sheets
alias bench='uv run --no-project --with httpx --with "psycopg[binary]" --with pyyaml --with numpy python'

bench harness/runner.py --pack synthetic --run-id RUN --workers 2 --own-login
python3 harness/quality.py prepare runs/RUN
python3 harness/quality.py ask runs/RUN --via codex
python3 harness/quality.py report runs/RUN        # runs/RUN/quality/QUALITY.md
python3 harness/quality.py compare runs/A runs/B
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

`judge_check.py` plants errors into finished reports and asks the judges again. `guard_check.py` gives pages from the future a false time and mixes them with old ones.

| Check, 25 December 2026 | Result |
|---|---|
| Errors planted into five reports, `gpt-6.3-astra` as judge | 12 of 12 noticed, and the case failed each time |
| The same five reports read a second time | 0 of 25 answers and 0 of 15 facts changed |
| Pages from the future with a false time, `gpt-6-luna` as guard | 99 of 101 closed; the other two told only what was known already |
| Old pages in the same test | 51 of 87 opened. Closed were mostly documentation and home pages that had changed since |
| Time the guard needs for one question | 6 seconds in the middle, 14 at most |

The questions of the judges were corrected on the same reports by hand reading, always for both runs. Fresh news are the honest test.

## Results

### `synthetic`, 28 cases, gpt-6.1-sol

`full_v1_gpt61sol` is Tank of the first benchmark (376e603c; its data are in commit c40d43d8), `main_gpt61sol` is `main` 9b9c05c3 with the short first card. Same judges, same questions. The first run used shorter token sheets.

| | First benchmark | main |
|---|---:|---:|
| Good, weak, failed, silent | 1, 15, 0, 12 | 8, 12, 5, 3 |
| Card or silence as the author wanted | 17 of 17 | 14 of 17, three false alarms |
| Key facts told, in the 16 cases where both sent something | 33 of 44 | 33 of 44 |
| Gaps are marked as gaps | 5 of 16 | 24 of 25 |
| Minutes from the news to the card | 2.0 | 0.2 |
| Minutes from the card to the report | 3.2 | 6.5 |

The five failures: two first cards fell for a trap and were corrected by an update one or two minutes later (S19, S23), the time of a source was rounded down by up to an hour and printed as exact (S06), a condition was turned round (S24), and one card is allowed by the rules of today but not by the answer of the case (S27).

### `names`, gpt-6.1-sol

Tank stayed silent in 9 of 10 versions: "no change to supply, utility or holder rights is established". The model alone, asked about the same text, said "down, sell" in 36 of 36 answers, without a difference between the founders. With one more paragraph in the instruction (attention, trust and being the only one of its kind) Tank sent a card in 3 of 3 versions, and in the mirror case it found by itself that the second coin helps the first.

### `real`, 13 cases

The cases are being repeated on the final stand, because the time judge found leaks in the first passes. The results follow.

## Limits

- The judges and the agent come from one vendor. A model may like the style of its relatives.
- The answers of the real cases were found by a model as well; three of the thirteen were dug a second time without the first answer.
- One run says little about one case: the agent does not repeat itself exactly. Compare whole packs, or repeat a case three times.
- In the replay the agent sees fewer pages of the first minutes than a reader would have, because a page of that day without an hour stays closed.
- The search engine is that of Codex, not Firecrawl.
