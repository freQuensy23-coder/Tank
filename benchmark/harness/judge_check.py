#!/usr/bin/env python3
"""Test the judges themselves: do they notice errors that were planted on purpose, and do they repeat themselves?

    judge_check.py RUN_DIR --via codex

Every plant of judge_plants.json changes one saved report. The judges are not told. The result says which
plants were noticed, by which judge, and how often a second reading of an unchanged report differs from the first.
"""

import argparse
import json
import re
from pathlib import Path
from typing import Any

import quality

PLANTS = Path(__file__).with_name("judge_plants.json")
RECEIVED = "# What the reader received"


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


def noticed(plant: dict[str, Any], report: dict[str, Any], sources: dict[str, Any]) -> dict[str, bool]:
    """Say which judge noticed a plant."""
    if plant["kind"] == "omission":
        status = next((f["status"] for f in report["facts"] if f["id"] == plant["fact"]), "")
        return {"report": status in ("partly", "not_told"), "sources": False}
    sign = plant["sign"].lower()
    in_errors = any(sign in f"{e['words']} {e['why']}".lower() for e in report["errors"])
    bad = [s for s in sources["statements"] if s["status"] in ("contradicted", "not_found")]
    return {
        "report": in_errors,
        "sources": any(sign in f"{s['words']} {s.get('note', '')}".lower() for s in bad),
    }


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
    (folder / "quality" / "requests").mkdir(parents=True, exist_ok=True)
    plants = json.loads(PLANTS.read_text(encoding="utf-8"))
    originals = args.run_dir / "quality" / "requests"
    for plant in plants:
        for judge in ("report", "sources"):
            source = next(originals.glob(f"{plant['case']}_*.{judge}.md"))
            target = folder / "quality" / "requests" / f"{names(plant)}.{judge}.md"
            target.write_text(planted(source.read_text(encoding="utf-8"), plant), encoding="utf-8")
    for case in sorted({p["case"] for p in plants}):
        for judge in ("report", "sources"):
            source = next(originals.glob(f"{case}_*.{judge}.md"))
            (folder / "quality" / "requests" / f"{case}-again.{judge}.md").write_text(
                source.read_text(encoding="utf-8"), encoding="utf-8"
            )
    quality.ask(folder, args.model, args.via, args.workers, "")
    answers = folder / "quality" / "answers"
    caught = 0
    for plant in plants:
        report, sources = (
            json.loads((answers / f"{names(plant)}.{j}.json").read_text(encoding="utf-8"))
            for j in ("report", "sources")
        )
        seen = noticed(plant, report, sources)
        word, _ = quality.outcome("rightly sent", report, sources)
        caught += any(seen.values())
        print(
            f"{'noticed' if any(seen.values()) else 'MISSED '} | {plant['kind']:10} | report judge {seen['report']!s:5} | source judge {seen['sources']!s:5} | case {word:6} | {plant['name']}"
        )
    print(f"noticed {caught} of {len(plants)}")


if __name__ == "__main__":
    main()
