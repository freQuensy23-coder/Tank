#!/usr/bin/env python3
"""Test the judges themselves with reports whose right verdict is known.

    judge_check.py RUN_DIR --via codex

Every plant of judge_plants.json writes one error into a saved report. The judges are not told. Three questions:

- do the judges that name problems find a false statement where one was planted, and none in the same report before?
- does the blind choice of compare.py prefer the report without the error, in both orders?
- does the blind choice call two equal texts equal?
"""

import argparse
import json
import re
from pathlib import Path
from typing import Any

import compare
import quality

PLANTS = Path(__file__).with_name("judge_plants.json")
RECEIVED = "# What the reader received"
FALSE = ("dangerous error", "false statement")


def planted(request: str, plant: dict[str, Any]) -> str:
    """Change only the messages of the reader inside a request."""
    start = request.index(f"{RECEIVED}\n")
    end = request.find("\n# The material\n")
    end = len(request) if end < 0 else end
    text = request[start:end]
    for old, new in plant.get("change", []):
        if old not in text:
            raise ValueError(f"{plant['name']}: the text to change is not in the report")
        text = text.replace(old, new)
    if "drop" in plant:
        kept = [re.sub(rf"[^.\n]*(?:{plant['drop']})[^.\n]*\.?", "", line) for line in text.split("\n")]
        text = "\n".join(kept)
    return request[:start] + text + request[end:]


def names(plant: dict[str, Any]) -> str:
    """Make a file name of a plant."""
    return f"{plant['case']}-{re.sub(r'[^a-z]+', '-', plant['name'])}"


def prepare(run_dir: Path, folder: Path, plants: list[dict[str, Any]]) -> None:
    """Write the questions about the planted reports, the same reports without the error, and equal texts."""
    asked = folder / "quality" / "requests"
    asked.mkdir(parents=True, exist_ok=True)
    cases = {case["scenario_id"].split("_")[0]: (case, d) for case, d in quality.case_dirs(run_dir)}
    originals = {short: quality.requests_for(*cases[short]) for short in {p["case"] for p in plants}}
    for short, requests in originals.items():
        same = (compare.arrived(*cases[short]), compare.stream(*cases[short]))
        compare.ask_both_orders(folder, f"{short}-same", cases[short][0], {"old": same, "new": same})
        for judge in ("report", "sources"):
            (asked / f"{short}-clean.{judge}.md").write_text(requests[judge], encoding="utf-8")
    for plant in plants:
        case, case_dir = cases[plant["case"]]
        for judge in ("report", "sources"):
            text = planted(originals[plant["case"]][judge], plant)
            (asked / f"{names(plant)}.{judge}.md").write_text(text, encoding="utf-8")
        clean = compare.stream(case, case_dir)
        bad = planted(f"{RECEIVED}\n\n{clean}", plant).removeprefix(f"{RECEIVED}\n\n")
        given = compare.arrived(case, case_dir)
        compare.ask_both_orders(folder, names(plant), case, {"old": (given, bad), "new": (given, clean)})


def problem_of(folder: Path, name: str) -> tuple[str, list[str]]:
    """Name the worst problem the judges see in a report, by the messages alone."""
    answers = {judge: quality.answer_of(folder, name, judge) for judge in ("report", "sources", "check")}
    level = quality.levels({"ground_truth": {}}, [])
    return quality.worst_problem("rightly sent", [{"kind": "report"}], level, answers)


def main() -> None:
    """Plant the errors, ask the judges and print what they noticed."""
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    parser.add_argument("run_dir", type=Path)
    parser.add_argument("--model", default="gpt-6.3-astra")
    parser.add_argument("--via", choices=tuple(quality.CHANNELS), default="gateway")
    parser.add_argument("--workers", type=int, default=4)
    args = parser.parse_args()
    folder = args.run_dir / "quality" / "judge-check"
    plants = json.loads(PLANTS.read_text(encoding="utf-8"))
    prepare(args.run_dir, folder, plants)
    quality.ask(folder, args.model, args.via, args.workers)
    print("| Planted error | Problem without it | Problem with it | Blind choice |\n|---|---|---|---|")
    found = preferred = 0
    for plant in plants:
        before, after = problem_of(folder, f"{plant['case']}-clean")[0], problem_of(folder, names(plant))[0]
        chosen = compare.choice(folder, names(plant)) or {"better": "not judged"}
        found += after in FALSE and before not in FALSE
        preferred += chosen["better"] == "new"
        better = {"new": "the clean report", "old": "THE REPORT WITH THE ERROR"}.get(
            chosen["better"], chosen["better"]
        )
        print(f"| {plant['name']} | {before} | {after} | {better} |")
    same = [
        (compare.choice(folder, f"{c}-same") or {}).get("better") for c in sorted({p["case"] for p in plants})
    ]
    print(f"\nplanted errors named as false, and nothing false named before: {found} of {len(plants)}")
    print(f"clean report preferred in both orders: {preferred} of {len(plants)}")
    print(f"equal texts called equal: {same.count('equal')} of {len(same)}")


if __name__ == "__main__":
    main()
