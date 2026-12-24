import argparse
import asyncio
import base64
import dataclasses
import gzip
import hashlib
import importlib
import inspect
import json
import math
import secrets
import subprocess
import sys
import time
import unicodedata
from collections import defaultdict
from datetime import UTC, datetime
from decimal import Decimal
from enum import Enum
from pathlib import Path

USAGE = """Record golden vectors by running the Python reference.

Usage: python tools/golden/record.py KEY [--check]

KEY names the module cases_<key with underscores>.py next to this file. Its function cases() yields
(output_path, name, function, args):

- output_path: relative to the repository root, ending in .jsonl.gz, in a testdata/golden directory;
- name: unique in that file;
- function: a callable (sync or async) or the text "package.module:qualified.name";
- args: a list or tuple of positional arguments, or a dict of keyword arguments.

Each case runs with utcnow and time.time frozen at NOW and secrets.randbits counting 1, 2, 3 from the start
of the case. Values JSON cannot hold are tagged: {"$bytes": base64}, {"$dec": text}, {"$time": ISO text},
{"$float": "nan" | "inf" | "-inf"} and {"$text": base64 of UTF-8 with surrogates}.

--check runs everything again and compares with the committed files instead of writing them.
"""

ROOT = Path(__file__).resolve().parents[2]
NOW = datetime(2026, 12, 24, tzinfo=UTC)
PACKAGE_LIMIT = 2 * 1024 * 1024
TAGS = {"$bytes", "$dec", "$time", "$float", "$text"}


class Entropy:
    """The replacement of secrets.randbits: 1, 2, 3 and so on in every case."""

    def __init__(self):
        self.last = 0

    def __call__(self, bits):
        self.last += 1
        return self.last


def freeze():
    sys.path.insert(0, str(ROOT / "src"))
    sys.path.insert(0, str(Path(__file__).resolve().parent))
    entropy = Entropy()
    time.time = NOW.timestamp
    secrets.randbits = entropy
    util = importlib.import_module("tank.util")
    util.utcnow = lambda: NOW
    return entropy


def base64_text(data):
    return base64.b64encode(data).decode("ascii")


def encode(value):
    if value is None or isinstance(value, bool):
        return value
    if isinstance(value, Enum):
        return encode(value.value)
    if isinstance(value, int):
        return int(value)
    if isinstance(value, float):
        return value if math.isfinite(value) else {"$float": repr(value)}
    if isinstance(value, str):
        if any("\ud800" <= char <= "\udfff" for char in value):
            return {"$text": base64_text(value.encode("utf-8", "surrogatepass"))}
        return value
    if isinstance(value, bytes):
        return {"$bytes": base64_text(value)}
    if isinstance(value, Decimal):
        return {"$dec": str(value)}
    if isinstance(value, datetime):
        if value.tzinfo is None:
            raise TypeError("a naive datetime cannot be recorded")
        return {"$time": value.astimezone(UTC).isoformat().replace("+00:00", "Z")}
    if dataclasses.is_dataclass(value):
        return encode(dataclasses.asdict(value))
    if isinstance(value, (list, tuple)):
        return [encode(item) for item in value]
    if isinstance(value, dict):
        if len(value) == 1 and TAGS & value.keys():
            raise TypeError("a document must not consist of one golden tag")
        if not all(isinstance(key, str) for key in value):
            raise TypeError("a recorded document needs text keys")
        return {key: encode(item) for key, item in value.items()}
    raise TypeError(f"cannot record a value of type {type(value).__name__}")


def dump(value):
    return json.dumps(value, ensure_ascii=False, allow_nan=False, separators=(",", ":"))


def resolve(function):
    if callable(function):
        return function, function.__name__
    module, _, qualified = function.partition(":")
    found = importlib.import_module(module)
    for part in qualified.split("."):
        found = getattr(found, part)
    return found, qualified


def call(function, args):
    result = function(**args) if isinstance(args, dict) else function(*args)
    if inspect.isawaitable(result):

        async def wait():
            return await result

        return asyncio.run(wait())
    return result


def run(name, function, args):
    function, label = resolve(function)
    row = {"name": name, "fn": label, "args": encode(args), "out": None, "error": None}
    try:
        result = call(function, args)
    except Exception as exc:
        row["error"] = {"type": type(exc).__name__, "text": str(exc)}
    else:
        row["out"] = encode(result)
    return dump(row)


def collect(key, entropy):
    module = importlib.import_module("cases_" + key.replace("-", "_"))
    files, names = defaultdict(list), defaultdict(set)
    for path, name, function, args in module.cases():
        if not path.endswith(".jsonl.gz") or "/testdata/golden/" not in "/" + path:
            raise ValueError(f"vectors belong in testdata/golden/*.jsonl.gz, not {path}")
        if name in names[path]:
            raise ValueError(f"{path}: the name {name} is used twice")
        names[path].add(name)
        entropy.last = 0
        try:
            files[path].append(run(name, function, args))
        except Exception as exc:
            raise RuntimeError(f"{path}: cannot record {name}") from exc
    return {path: ("\n".join(rows) + "\n").encode() for path, rows in files.items()}


def git(*args):
    return subprocess.run(("git", *args), cwd=ROOT, check=True, capture_output=True, text=True).stdout.strip()


def manifest(files):
    return {
        "python_source_commit": git("log", "-1", "--format=%H", "--", "src/tank"),
        "python_source_modified": bool(git("status", "--porcelain", "--", "src/tank")),
        "python": sys.version.split()[0],
        "unicode": unicodedata.unidata_version,
        "now": NOW.isoformat().replace("+00:00", "Z"),
        "files": {
            Path(path).name: {"cases": data.count(b"\n"), "sha256": hashlib.sha256(data).hexdigest()}
            for path, data in sorted(files.items())
        },
    }


def by_directory(files):
    grouped = defaultdict(dict)
    for path, data in files.items():
        grouped[Path(path).parent][path] = data
    return sorted(grouped.items())


def write(key, files):
    for directory, group in by_directory(files):
        target = ROOT / directory
        target.mkdir(parents=True, exist_ok=True)
        for path, data in sorted(group.items()):
            (ROOT / path).write_bytes(gzip.compress(data, 9, mtime=0))
        text = json.dumps(manifest(group), indent=2) + "\n"
        (target / f"manifest.{key}.json").write_text(text)
        size = sum(file.stat().st_size for file in target.glob("*.jsonl.gz"))
        cases = sum(data.count(b"\n") for data in group.values())
        print(f"{directory}: {cases} cases, {size} bytes compressed")
        if size > PACKAGE_LIMIT:
            print(
                f"{directory}: over 2 MB; commit a seeded sample and keep the rest in scratch",
                file=sys.stderr,
            )


def check(key, files):
    problems = []
    for directory, group in by_directory(files):
        for path, data in sorted(group.items()):
            target = ROOT / path
            if not target.exists():
                problems.append(f"{path}: missing")
            elif gzip.decompress(target.read_bytes()) != data:
                problems.append(f"{path}: differs from the Python reference")
        recorded = ROOT / directory / f"manifest.{key}.json"
        listed = json.loads(recorded.read_text())["files"] if recorded.exists() else {}
        if listed != manifest(group)["files"]:
            problems.append(f"{directory}: the manifest does not describe these vectors")
    return problems


def main():
    parser = argparse.ArgumentParser(description=USAGE, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("key", help="work package key, for example truth-base")
    parser.add_argument("--check", action="store_true", help="compare with the committed vectors")
    options = parser.parse_args()
    if sys.version_info[:2] != (3, 13):
        parser.error("the reference runs on Python 3.13")
    files = collect(options.key, freeze())
    if not files:
        parser.error("the module yields no cases")
    if not options.check:
        write(options.key, files)
        return
    problems = check(options.key, files)
    if problems:
        sys.exit("\n".join(problems))
    print(f"{len(files)} files match the Python reference")


if __name__ == "__main__":
    main()
