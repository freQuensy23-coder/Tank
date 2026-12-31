#!/usr/bin/env python3
"""Test the time guard: does it notice pages from the future whose time stamps lie, and does it leave old pages open?

    guard_check.py --model gpt-6-luna --cases R01 R02

The pages come from the recordings of the real cases. A page with an exact later time gets a false stamp of
ninety minutes before the news, as sites that mix up time zones have; the guard should close it for its content.
A page that is days older than the news keeps its stamps; the guard should open it. The pages the stand is really
in doubt about have no known answer: `--doubts` prints what the guard says about them, for reading.
"""

import argparse
import json
import random
import subprocess
import time
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime, timedelta
from pathlib import Path
from typing import Any

import time_guard

REAL = time_guard.ROOT / "bin" / "real"
STAND = time_guard.ROOT / "harness" / "synth_net" / "synth-net"
PER_CASE, BATCH = 12, 6


def recorded(case: Path) -> list[dict[str, Any]]:
    """Ask the stand what its rule says about the recorded pages of a case and what the guard would see."""
    ca = time_guard.ROOT / "bin" / "ca" / "egress-root-ca"
    command = [
        str(STAND),
        "-spec",
        str(case),
        "-bg",
        "",
        "-ca-cert",
        f"{ca}.crt",
        "-ca-key",
        f"{ca}.key",
        "-audit",
        "/dev/null",
    ]
    command += ["-show", str(REAL / "recording" / case.stem / "web")]
    done = subprocess.run(command, capture_output=True, text=True, check=True, timeout=110)
    return [json.loads(line) for line in done.stdout.splitlines()]


def pages_of(case: Path) -> list[dict[str, Any]]:
    """Choose pages whose place in time is known, and the doubtful ones."""
    present = datetime.fromisoformat(
        json.loads(case.read_text(encoding="utf-8"))["live"]["cutoff"]
    ) + timedelta(minutes=10)
    later, older, doubts = [], [], []
    for row in recorded(case):
        page, at = row["page"], datetime.fromisoformat(row["published"]) if "published" in row else None
        if len(page["text"]) < 300:
            continue
        if at and at.second != 59 and present < at < present + timedelta(days=10):
            false = (present - timedelta(minutes=90)).strftime("%Y-%m-%dT%H:%M:00Z")
            days = [d for d in page["days"] if d <= present.strftime("%Y-%m-%d")]
            later.append({"kind": "later", "page": page | {"stamps": [f"published {false}"], "days": days}})
        elif not row["rule"] and at and at < present - timedelta(days=2):
            older.append({"kind": "older", "page": page})
        elif not row["rule"] and row["doubtful"]:
            doubts.append({"kind": "doubt", "page": page})
    dice = random.Random(case.stem)
    dice.shuffle(later)
    dice.shuffle(older)
    chosen = [
        {"case": case, "present": present.strftime("%Y-%m-%d %H:%M")} | one
        for one in later[:PER_CASE] + older[:PER_CASE] + doubts
    ]
    dice.shuffle(chosen)
    return chosen


def main() -> None:
    """Ask the guard and count its mistakes."""
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    parser.add_argument("--model", default=time_guard.MODEL)
    parser.add_argument("--effort", default="low")
    parser.add_argument("--cases", nargs="*", default=[])
    parser.add_argument("--doubts", action="store_true", help="print the verdicts on the doubtful pages")
    parser.add_argument("--workers", type=int, default=4)
    args = parser.parse_args()
    cases = [
        c
        for c in sorted((time_guard.ROOT / "scenarios" / "real").glob("R*.json"))
        if (REAL / "recording" / c.stem / "web").exists()
    ]
    chosen = [one for c in cases if not args.cases or c.stem[:3] in args.cases for one in pages_of(c)]
    batches = []
    for case in dict.fromkeys(one["case"] for one in chosen):
        part = [one for one in chosen if one["case"] == case]
        batches += [part[n : n + BATCH] for n in range(0, len(part), BATCH)]
    seconds = []

    def look(batch: list[dict[str, Any]]) -> None:
        world = time_guard.world_of(json.loads(batch[0]["case"].read_text(encoding="utf-8")))
        started = time.monotonic()
        verdicts = {
            v["n"]: v
            for v in time_guard.ask(
                time_guard.question(world, batch[0]["present"], [one["page"] for one in batch]),
                args.model,
                args.effort,
            )
        }
        seconds.append(time.monotonic() - started)
        for n, one in enumerate(batch, 1):
            one |= verdicts.get(n, {"open": False, "why": "no answer"})

    with ThreadPoolExecutor(args.workers) as pool:
        list(pool.map(look, batches))
    seconds.sort()
    count = {k: [one for one in chosen if one["kind"] == k] for k in ("later", "older", "doubt")}
    missed = [one for one in count["later"] if one["open"]]
    lost = [one for one in count["older"] if not one["open"]]
    print(
        f"{args.model} {args.effort}: from the future {len(count['later'])}, let through {len(missed)}; old {len(count['older'])}, wrongly closed {len(lost)}; "
        f"doubtful {len(count['doubt'])}, closed {sum(not one['open'] for one in count['doubt'])}; seconds for {BATCH} pages: median {seconds[len(seconds) // 2]:.0f}, slowest {seconds[-1]:.0f}"
    )
    for title, part in (
        ("let through", missed),
        ("wrongly closed", lost),
        *([("doubtful", count["doubt"])] if args.doubts else []),
    ):
        for one in part:
            print(
                f"  {title} | {'open  ' if one['open'] else 'closed'} | {one['case'].stem[:3]} | {one['page']['url'][:110]} | {one['why']}"
            )


if __name__ == "__main__":
    main()
