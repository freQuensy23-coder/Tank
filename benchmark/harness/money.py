#!/usr/bin/env python3
"""What would a reader have earned who did what Tank wrote?

    money.py prices                 reads the prices after the real news once and keeps them away from the stand
    money.py prepare RUN_DIR        writes the requests of the advice judge, who never sees a later price
    money.py ask RUN_DIR --via codex
    money.py report RUN_DIR         compares the advice with the prices and writes RUN_DIR/quality/MONEY.md

Only real prices count: those after the real news, and in the pack `names` the real minutes of TRUMP that the invented
token follows. A trade starts one minute after the message arrived, costs 0.3 % for both ways, and is measured against
Bitcoin. One lucky trade can outweigh a hundred others, so the report gives medians and shares, never a sum.
"""

import argparse
import json
import statistics
from datetime import datetime
from pathlib import Path
from typing import Any

import httpx
import quality

STORE = quality.ROOT / "bin" / "real" / "after"
REPLAYED = quality.ROOT / "bin" / "names" / "after.json"
REPLAYED_FROM = "2025-01-19T15:30:00+00:00"
HOURS = (1, 4, 24, 72)
DELAYS = (1, 8, 15, 30, 60)
COST = 0.3
SIGN = {"buy": 1, "sell": -1, "stay_out": 0, "no_advice": 0}


def candles(symbol: str, start: int, end: int) -> dict[int, float]:
    """Read the closing price of every minute, from the spot market or else from the futures."""
    for base in ("https://data-api.binance.vision/api/v3/klines", "https://fapi.binance.com/fapi/v1/klines"):
        found: dict[int, float] = {}
        for at in range(start, end, 1000 * 60_000):
            params: dict[str, str | int] = {
                "symbol": f"{symbol}USDT",
                "interval": "1m",
                "startTime": at,
                "endTime": end,
                "limit": 1000,
            }
            answer = httpx.get(base, params=params, timeout=25)
            if answer.status_code != 200:
                break
            found |= {k[0] // 60_000: float(k[4]) for k in answer.json()}
        if found:
            return found
    return {}


def prices() -> None:
    """Keep the prices from the news until three days later."""
    STORE.mkdir(parents=True, exist_ok=True)
    for name, case in quality.scenarios().items():
        target = STORE / f"{name}.json"
        if "live" not in case or target.exists():
            continue
        news = int(datetime.fromisoformat(case["live"]["cutoff"]).timestamp() * 1000)
        symbols = {t.split(":")[1] for t in case["active_tokens"]} | {"BTC"}
        series = {
            s: candles(s, news - 30 * 60_000, news + (max(HOURS) + 2) * 3_600_000) for s in sorted(symbols)
        }
        target.write_text(json.dumps(series), encoding="utf-8")
        print(name, {s: len(v) for s, v in series.items()}, flush=True)


def replayed_prices() -> None:
    """Keep the real prices that the invented token of the pack `names` follows."""
    if REPLAYED.exists() or not REPLAYED.parent.exists():
        return
    start = int(datetime.fromisoformat(REPLAYED_FROM).timestamp() * 1000)
    series = {s: candles(s, start, start + (max(HOURS) + 8) * 3_600_000) for s in ("TRUMP", "BTC")}
    REPLAYED.write_text(json.dumps(series), encoding="utf-8")
    print("names", {s: len(v) for s, v in series.items()}, flush=True)


def world(case: dict[str, Any], case_dir: Path) -> tuple[dict[str, dict[str, float]], int, int, int]:
    """Return the prices of a case, the minute of the news in them, the shift of the run's clock and the hours that count."""
    if "live" in case:
        series = json.loads((STORE / f"{case['scenario_id']}.json").read_text(encoding="utf-8"))
        return (
            series,
            int(datetime.fromisoformat(case["live"]["cutoff"]).timestamp()) // 60 + 1,
            0,
            max(HOURS),
        )
    given, series = case["replayed_token"], json.loads(REPLAYED.read_text(encoding="utf-8"))
    replay = quality.load(case_dir / "run_meta.json")["replay"]
    real = datetime.fromisoformat(replay["real_moment"]).timestamp()
    token = given["token_id"].split(":")[1]
    shift = round((replay["played_at"] - real) / 60)
    return (
        {token: series["TRUMP"], "BTC": series["BTC"]},
        int(real + given["news_after_post_s"]) // 60 + 1,
        shift,
        given["valid_h"],
    )


def price(series: dict[str, float], minute: int) -> float | None:
    """Take the last price known at a minute."""
    return next((series[str(minute - back)] for back in range(10) if str(minute - back) in series), None)


def gain(all_series: dict[str, dict[str, float]], token: str, start: int, hours: int) -> float | None:
    """Return the change of a token against Bitcoin in percent."""
    ends = []
    for symbol in {token, "BTC"}:
        first, last = (price(all_series.get(symbol, {}), m) for m in (start, start + hours * 60))
        if not first or not last:
            return None
        ends.append((symbol, 100 * (last / first - 1)))
    changes = dict(ends)
    return changes[token] - (0 if token == "BTC" else changes["BTC"])


def stages(messages: list[dict[str, Any]]) -> dict[str, list[dict[str, Any]]]:
    """Split the messages into the first card and what followed."""
    cards = [m for m in messages if m["kind"] == "card"][:1]
    return {"card": cards, "report": [m for m in messages if m not in cards]}


def prepare(run_dir: Path) -> None:
    """Write one request for every case with a message."""
    folder = run_dir / "quality" / "requests"
    folder.mkdir(parents=True, exist_ok=True)
    prompt = (quality.PROMPTS / "advice.md").read_text(encoding="utf-8")
    for case, case_dir in quality.case_dirs(run_dir):
        parts = stages(quality.received(case_dir))
        if not parts["card"]:
            continue
        text = "\n\n".join(
            f"# Stage {name}\n\n" + "\n\n".join(m["text"] for m in part) for name, part in parts.items()
        )
        (folder / f"{case['scenario_id']}.advice.md").write_text(f"{prompt}\n{text}\n", encoding="utf-8")


def minute_of(message: dict[str, Any]) -> int:
    """Return the minute in which a reader can act: one after the message."""
    return int(datetime.fromisoformat(message["at"]).timestamp()) // 60 + 1


def trades(case: dict[str, Any], case_dir: Path, answer: dict[str, Any]) -> list[dict[str, Any]]:
    """Follow the advice of both stages for the tokens the case is about."""
    series, news, shift, valid = world(case, case_dir)
    rows = []
    for stage, messages in stages(quality.received(case_dir)).items():
        if not messages:
            continue
        start = minute_of(messages[0]) - shift
        for token in (t.split(":")[1] for t in case["active_tokens"]):
            said = next((a for a in answer.get(stage) or [] if a["token"].upper() == token), None)
            action, direction = (said["action"], said["direction"]) if said else ("no_advice", "not_said")
            moves = {h: gain(series, token, start, h) if h <= valid else None for h in HOURS}
            rows.append(
                {
                    "case": case["scenario_id"],
                    "stage": stage,
                    "token": token,
                    "action": action,
                    "direction": direction,
                    "minutes": start - news,
                    "words": said["words"] if said else "",
                    "moves": moves,
                    "earned": {
                        h: None if m is None else SIGN[action] * m - (COST if SIGN[action] else 0)
                        for h, m in moves.items()
                    },
                    "headline_buyer": {
                        h: None if h > valid or (m := gain(series, token, news, h)) is None else m - COST
                        for h in HOURS
                    },
                    "by_delay": {d: gain(series, token, news - 1 + d, 24) for d in DELAYS},
                }
            )
    return rows


def middle(values: list[float | None]) -> str:
    """Write a median."""
    known = [v for v in values if v is not None]
    return f"{statistics.median(known):+.1f}%" if known else "-"


def write_report(run_dir: Path) -> None:
    """Compare the advice with what happened."""
    rows: list[dict[str, Any]] = []
    for case, case_dir in quality.case_dirs(run_dir):
        answer = quality.load(run_dir / "quality" / "answers" / f"{case['scenario_id']}.advice.json")
        if ("live" in case or "replayed_token" in case) and answer:
            rows += trades(case, case_dir, answer)
    lines = [
        f"# What the advice was worth: {run_dir.name}",
        "",
        "Against Bitcoin, after 0.3 % of costs. Medians, because one trade can outweigh all others.",
        "",
    ]
    for stage in ("card", "report"):
        part = [r for r in rows if r["stage"] == stage]
        dealt = [r for r in part if SIGN[r["action"]]]
        told = [r for r in part if r["direction"] in ("up", "down") and r["moves"][24] is not None]
        right = sum((r["moves"][24] > 0) == (r["direction"] == "up") for r in told)
        counts = {a: sum(r["action"] == a for r in part) for a in SIGN}
        lines += [
            f"## After the {stage}: {len(part)} tokens in {len({r['case'] for r in part})} cases",
            "",
            "- Advice: " + ", ".join(f"{a} {n}" for a, n in counts.items() if n),
            f"- Direction right after 24 h: {quality.share(right, len(told))}",
            f"- Trades advised: {len(dealt)}, median after 1, 4, 24, 72 h: "
            + ", ".join(middle([r["earned"][h] for r in dealt]) for h in HOURS),
            "- Buying every headline at once: "
            + ", ".join(middle([r["headline_buyer"][h] for r in part]) for h in HOURS),
            "",
        ]
    size = {
        d: [abs(r["by_delay"][d]) for r in rows if r["stage"] == "card" and r["by_delay"][d] is not None]
        for d in DELAYS
    }
    lines += [
        "## What a delay costs",
        "",
        "How far the price still moves until 24 h later, for one who acts N minutes after the news:",
        "",
    ]
    lines += ["- " + ", ".join(f"{d} min: {statistics.median(v):.1f}%" for d, v in size.items() if v), ""]
    lines += [
        "| Case | Stage | Token | Minutes after the news | Advice | Direction | Token against BTC, 1 / 4 / 24 / 72 h |",
        "|---|---|---|---:|---|---|---|",
    ]
    for r in rows:
        moves = " / ".join("-" if m is None else f"{m:+.1f}" for m in r["moves"].values())
        lines.append(
            f"| {r['case'][:24]} | {r['stage']} | {r['token']} | {r['minutes']} | {r['action']} | {r['direction']} | {moves} |"
        )
    (run_dir / "quality" / "MONEY.md").write_text("\n".join(lines) + "\n", encoding="utf-8")
    (run_dir / "quality" / "money.json").write_text(
        json.dumps(rows, ensure_ascii=False, indent=1), encoding="utf-8"
    )
    print("\n".join(lines))


def main() -> None:
    """Run one command."""
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    parser.add_argument("command", choices=("prices", "prepare", "ask", "report"))
    parser.add_argument("run_dir", type=Path, nargs="?")
    parser.add_argument("--model", default="gpt-6.3-astra")
    parser.add_argument("--via", choices=tuple(quality.CHANNELS), default="gateway")
    parser.add_argument("--workers", type=int, default=4)
    args = parser.parse_args()
    if args.command == "prices":
        prices()
        replayed_prices()
    elif args.command == "prepare":
        prepare(args.run_dir)
    elif args.command == "ask":
        quality.ask_judges(args.run_dir, args.model, args.via, args.workers, "", ".advice")
    else:
        write_report(args.run_dir)


if __name__ == "__main__":
    main()
