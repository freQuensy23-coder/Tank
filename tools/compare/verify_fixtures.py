import argparse
import json
import re
import subprocess
import sys
from datetime import UTC, datetime
from pathlib import Path

import export_case

MANIFEST = Path(__file__).resolve().parents[2] / "internal/replay/fixture/verified.json"
COMMIT = re.compile(r"[a-f0-9]{40}")
FIXTURE = re.compile(r"F-[0-9]{2}")


def commit_of(reference):
    run = subprocess.run(
        ["git", "-C", str(reference), "rev-parse", "HEAD"], capture_output=True, text=True, check=True
    )
    return run.stdout.strip()


def verified(path, commit, now):
    packet, inputs = export_case.checked(path)
    if not inputs.fixture_reference:
        raise ValueError("The packet declares no fixture reference")
    name = inputs.fixture_reference["fixture_id"]
    if not FIXTURE.fullmatch(name):
        raise ValueError("invalid fixture identifier")
    return {
        "bundle_id": export_case.bundle_id(packet),
        "fixture_id": name,
        "python_commit": commit,
        "verified_at": now,
    }


def merged(manifest, rows):
    known = {row["bundle_id"]: row for row in manifest["packets"]}
    for row in rows:
        known.setdefault(row["bundle_id"], row)
    return {"version": 1, "packets": [known[key] for key in sorted(known)]}


def main():
    parser = argparse.ArgumentParser(
        description="Prove fixture packets with the Python code and add them to the manifest of the Go replay."
    )
    parser.add_argument("packets", type=Path, nargs="+")
    parser.add_argument("--manifest", type=Path, default=MANIFEST)
    parser.add_argument("--reference", type=Path, default=Path(__file__).resolve().parents[2])
    parser.add_argument("--commit", help="commit of the reference when it is not a git checkout")
    options = parser.parse_args()
    reference = options.reference.resolve()
    sys.path.insert(0, str(reference / "src"))
    commit = options.commit or commit_of(reference)
    if not COMMIT.fullmatch(commit):
        parser.error("The commit of the Python code must have 40 hexadecimal digits")
    now = datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%SZ")
    rows, refused = [], 0
    for path in options.packets:
        try:
            rows.append(verified(path, commit, now))
        except (ValueError, KeyError, TypeError, OSError) as error:
            refused += 1
            print(f"{path}: refused: {error}")
        else:
            print(f"{path}: {rows[-1]['fixture_id']} {rows[-1]['bundle_id']}")
    manifest = merged(json.loads(options.manifest.read_text()), rows)
    options.manifest.write_text(json.dumps(manifest, separators=(",", ":")) + "\n")
    return 1 if refused else 0


if __name__ == "__main__":
    sys.exit(main())
