#!/usr/bin/env python3
"""Let a judge choose blindly between two versions of Tank, case by case.

    compare.py runs/OLD runs/NEW --via codex

The judge reads the news, the key facts and two streams of messages called X and Y, and says which of the two the
reader should rather have received. Every pair is asked twice, the second time in the other order, and a choice counts
only when both answers name the same version. Cases in which neither version wrote anything are left out.

The result is written to runs/NEW/quality/against-OLD.md and .json.
"""

import argparse
import json
import math
import statistics
from pathlib import Path
from typing import Any

import quality

ORDERS = {"old-first": ("old", "new"), "new-first": ("new", "old")}


def news(case: dict[str, Any], case_dir: Path) -> list[dict[str, Any]]:
    """List the news of a case, without the older items Tank read at the start or brought along as its history."""
    items: list[dict[str, Any]] = quality.load(case_dir / "db_dump" / "items.json", []) or []
    fresh = [i for i in items if i["status"] not in ("BASELINE", "EVIDENCE")]
    if "live" not in case:
        return fresh
    begins = quality.moment(case["live"]["cutoff"])
    return [i for i in fresh if (quality.moment(i["observed_at"]) or begins) >= begins]  # type: ignore[operator]


def stream(case: dict[str, Any], case_dir: Path) -> str:
    """Write what the reader received, with the minutes since the news."""
    start = quality.moment(min(i["observed_at"] for i in news(case, case_dir)))
    messages = []
    for message in quality.received(case_dir):
        passed = (quality.moment(message["at"]) - start).total_seconds() / 60  # type: ignore[operator]
        messages.append(f"[{passed:.1f} min after the news, {message['kind']}]\n{message['text'].strip()}")
    return "\n\n".join(messages) or "(nothing was sent)"


def arrived(case: dict[str, Any], case_dir: Path) -> str:
    """Write the news as it reached Tank."""
    return "\n\n(later:)\n".join(f"{i['title']}\n{i['body']}" for i in news(case, case_dir))


def question(case: dict[str, Any], x: tuple[str, str], y: tuple[str, str]) -> str:
    """Put one pair before the judge; each side brings the news as it reached it and its stream."""
    task = (quality.PROMPTS / "choice.md").read_text(encoding="utf-8")
    facts = "\n".join(f"- {f['fact']}" for f in quality.key_facts(case))
    given = (
        f"# The news\n\n{x[0]}"
        if x[0] == y[0]
        else f"# The news as it reached X\n\n{x[0]}\n\n# The news as it reached Y\n\n{y[0]}"
    )
    return (
        f"{task}\n{given}\n\n# What was really going on (the reader did not have this)\n\n{facts}"
        f"\n\n# Stream X\n\n{x[1]}\n\n# Stream Y\n\n{y[1]}\n"
    )


def ask_both_orders(folder: Path, name: str, case: dict[str, Any], sides: dict[str, tuple[str, str]]) -> None:
    """Write the two questions about one pair."""
    for order, (x, y) in ORDERS.items():
        target = folder / "quality" / "requests" / f"{name}.{order}.md"
        target.write_text(question(case, sides[x], sides[y]), encoding="utf-8")


def choice(folder: Path, name: str) -> dict[str, Any] | None:
    """Turn the two answers about a pair back into old and new."""
    seen = []
    for order, sides in ORDERS.items():
        answer = quality.load(folder / "quality" / "answers" / f"{name}.{order}.json")
        if answer is None:
            return None
        seen.append(
            {
                "better": dict(zip(("X", "Y"), sides, strict=True)).get(answer["choice"], "equal"),
                "strength": answer["strength"],
                "worth": dict(zip(sides, (answer["x_worth"], answer["y_worth"]), strict=True)),
                "why": answer["why"],
            }
        )
    agreed = seen[0]["better"] == seen[1]["better"]
    return {
        "case": name,
        "better": seen[0]["better"] if agreed else "undecided",
        "strength": min(s["strength"] for s in seen) if agreed else 0,
        "worth": {side: statistics.mean(s["worth"][side] for s in seen) for side in ("old", "new")},
        "why": [s["why"] for s in seen],
    }


def by_chance(wins: int, losses: int) -> float:
    """Say how often a fair coin splits at least as unevenly."""
    total, most = wins + losses, max(wins, losses)
    return min(1.0, 2 * sum(math.comb(total, n) for n in range(most, total + 1)) / 2**total)


def report(choices: list[dict[str, Any]], old: str, new: str, silent: int) -> list[str]:
    """Write the result."""
    found = [c["better"] for c in choices]
    wins, losses = found.count("new"), found.count("old")
    worth = {side: statistics.mean(c["worth"][side] for c in choices) for side in ("old", "new")}
    lines = [
        f"# Which messages would the reader rather have: {new} or {old}?",
        "",
        f"- `{new}` is better in {wins} cases, `{old}` in {losses}; undecided {len(found) - wins - losses}, both silent {silent}",
        f"- Worth for the reader, 1 to 5, on average: `{old}` {worth['old']:.1f}, `{new}` {worth['new']:.1f}",
        f"- A coin splits at least as unevenly in {100 * by_chance(wins, losses):.0f} of 100 tries",
        "",
        "| Case | Better | How clearly, 1 to 3 | Worth, old and new | Why |",
        "|---|---|---:|---|---|",
    ]
    for c in choices:
        why = c["why"][0].replace("|", "/").replace("\n", " ")
        lines.append(
            f"| {c['case']} | {c['better']} | {c['strength']} | {c['worth']['old']:.1f}, {c['worth']['new']:.1f} | {why} |"
        )
    return [*lines, ""]


def main() -> None:
    """Ask about every case both runs have, and write the result."""
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    parser.add_argument("old", type=Path)
    parser.add_argument("new", type=Path)
    parser.add_argument("--model", default="gpt-6.3-astra")
    parser.add_argument("--via", choices=tuple(quality.CHANNELS), default="gateway")
    parser.add_argument("--workers", type=int, default=4)
    args = parser.parse_args()
    folder = args.new / "quality" / f"against-{args.old.name}"
    (folder / "quality" / "requests").mkdir(parents=True, exist_ok=True)
    before = {case["scenario_id"]: case_dir for case, case_dir in quality.case_dirs(args.old)}
    both = [
        (case, case_dir) for case, case_dir in quality.case_dirs(args.new) if case["scenario_id"] in before
    ]
    names = []
    for case, case_dir in both:
        name = case["scenario_id"]
        sides = {
            side: (arrived(case, where), stream(case, where))
            for side, where in (("old", before[name]), ("new", case_dir))
        }
        if sides["old"][1] != sides["new"][1]:
            names.append(name)
            ask_both_orders(folder, name, case, sides)
    quality.ask_judges(folder, args.model, args.via, args.workers)
    choices = [c for c in (choice(folder, name) for name in names) if c]
    if not choices:
        raise SystemExit("There is nothing to compare")
    lines = report(choices, args.old.name, args.new.name, len(both) - len(names))
    target = args.new / "quality" / f"against-{args.old.name}"
    target.with_suffix(".json").write_text(
        json.dumps(choices, ensure_ascii=False, indent=1), encoding="utf-8"
    )
    target.with_suffix(".md").write_text("\n".join(lines), encoding="utf-8")
    print("\n".join(lines))


if __name__ == "__main__":
    main()
