"""Configuration vectors from the Python reference: yaml.safe_load of config/*.yaml and of a
YAML 1.1 document, the registry reading of the retired MarketService, and the configuration
version of tank.settings. Each vector carries its input.

uv run python capture/internal/config/testdata/gen_vectors.py
"""

import gzip
import json
import tempfile
from pathlib import Path

import yaml

from tank.settings import _CONFIG_SUFFIXES, _capture_tree, _config_version, _digest

HERE = Path(__file__).resolve().parent
CONFIG = HERE.parents[3] / "config"
YAML11 = """
bools: [yes, No, on, OFF, true, y, n]
ints: [010, 0x1F, 0b101, 1_000, "1_000", 1:30, -0, +7, 08]
floats: [1.5, .5, 1e3, 1.0e+3, 6.8e-5, -.inf, 1_0.5, 1:30.5]
nulls: [~, null, Null, "", '']
empty:
base: &base {a: 1, b: 2}
merged:
  <<: *base
  b: 3
quoted: ["yes", '1.5', !!str 12, !!int "12"]
"""
TREE = {
    "a.yaml": "a: 1\n",
    "sub/b.json": "{}",
    "sub/notes.md": "x",
    "ignored.txt": "x",
    ".hidden.yaml": "x",
    ".git/config.yaml": "x",
    "__pycache__/c.yaml": "x",
}


def canonical(value):
    return json.dumps(value, sort_keys=True, separators=(",", ":"), ensure_ascii=False, default=str)


def registry(files):
    loaded = {name: yaml.safe_load(text) for name, text in files.items()}
    reg = loaded["registry.yaml"]
    active = [i["instrument_id"] for i in reg["instruments"] if i.get("active", True)]
    return canonical(
        {
            "ids": list(dict.fromkeys(active)),
            "tokens": list({t["token_id"]: t for t in reg["tokens"]}),
            "metrics": len(loaded["semantics.yaml"]["metrics"]),
            "baskets": len(reg.get("sector_baskets", [])),
            "contact": loaded["sources.yaml"].get("contact_email"),
        }
    )


def tree():
    with tempfile.TemporaryDirectory() as directory:
        root = Path(directory)
        for name, text in TREE.items():
            path = root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(text)
        captured = _capture_tree(root, _CONFIG_SUFFIXES)
        return {
            "files": TREE,
            "captured": sorted(captured),
            "version": _config_version(None, _digest(captured)),
        }


def main():
    files = {path.name: path.read_text() for path in sorted(CONFIG.glob("*.yaml"))}
    payload = {
        "files": files,
        "loaded": {name: canonical(yaml.safe_load(text)) for name, text in files.items()},
        "yaml11": {"text": YAML11, "loaded": canonical(yaml.safe_load(YAML11))},
        "registry": registry(files),
        "tree": tree(),
    }
    text = json.dumps(payload, ensure_ascii=False, separators=(",", ":")) + "\n"
    (HERE / "vectors.json.gz").write_bytes(gzip.compress(text.encode(), mtime=0))


if __name__ == "__main__":
    main()
