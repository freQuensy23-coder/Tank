#!/usr/bin/env python3
"""
Zero-patch Go -overlay builder for running the benchmark against ANY Tank checkout/branch/MR.

Never writes to or modifies <tank_dir>. Uses Go's native `-overlay` flag to:
  1. Inject `cmd/tank-bench-child/main.go` (wrapping Tank's real `internal/app` + `internal/cli`).
  2. Patch `internal/codexgw/translate.go` in-overlay if it still hardcodes `gpt-6.1-sol`.
  3. Patch `internal/agent/sandbox/builtins.go` in-overlay if it lacks `TANK_SANDBOX_NO_BROWSER=1`.

Compiled binaries are cached in `bin/cache/tank-bench-child-<fingerprint>` keyed by the target
repo's HEAD SHA, working-tree diff, and overlay sources — so switching branches or iterating
on Tank core in one checkout requires zero manual syncing or benchmark rewrites.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import re
import shutil
import subprocess
import tempfile
from dataclasses import dataclass
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parent.parent
CHILD_SRC = ROOT / "harness" / "tank_child_main.go"
CACHE_DIR = ROOT / "bin" / "cache"
OVERLAY_SCHEMA_VERSION = "v1"


@dataclass
class TankBuild:
    tank_dir: Path
    binary: Path
    sha: str
    branch: str
    dirty: bool
    prompt_version: str
    cached: bool
    patches_applied: list[str]

    @property
    def branch_label(self) -> str:
        dirty_tag = "+dirty" if self.dirty else ""
        pv = f" · {self.prompt_version}" if self.prompt_version else ""
        return f"{self.branch} ({self.sha[:8]}{dirty_tag}{pv})"


def _find_go() -> str:
    preferred = Path("/home/private/.local/opt/go1.26.6/bin/go")
    if preferred.exists():
        return str(preferred)
    found = shutil.which("go")
    if not found:
        raise RuntimeError("Go compiler not found on PATH or /home/private/.local/opt/go1.26.6/bin/go")
    return found


def _git(tank_dir: Path, *args: str) -> str:
    res = subprocess.run(["git", "-C", str(tank_dir), *args], capture_output=True, text=True)
    return res.stdout.strip() if res.returncode == 0 else ""


def _read_module_path(tank_dir: Path) -> str:
    gomod = (tank_dir / "go.mod").read_text(encoding="utf-8")
    m = re.search(r"^module\s+(\S+)", gomod, re.MULTILINE)
    if not m:
        raise RuntimeError(f"Could not find module path in {tank_dir / 'go.mod'}")
    return m.group(1)


def _read_prompt_version(tank_dir: Path) -> str:
    for rel in ("config/agent.yaml", "config/openma.yaml"):
        p = tank_dir / rel
        if p.exists():
            try:
                doc = yaml.safe_load(p.read_text(encoding="utf-8")) or {}
                if doc.get("prompt_version"):
                    return str(doc["prompt_version"])
            except Exception:
                pass
    return ""


def _patch_translate_go(src: str) -> tuple[str, bool]:
    """Allow any non-empty string model ID when codexgw/translate.go still hardcodes gpt-6.1-sol."""
    if "TANK_BENCH_MODEL" in src or "TANK_MODEL_OVERRIDE" in src:
        return src, False
    old = 'if name, _ := body.Get("model"); name != model {'
    if old not in src:
        return src, False
    new = 'if name, ok := body.Get("model"); !ok || name == "" {'
    patched = src.replace(old, new, 1)
    # Remove now-unused `const model = "..."` so Go compiles cleanly
    patched = re.sub(r'^const model = "[^"]+"\n', "", patched, count=1, flags=re.MULTILINE)
    return patched, True


def _patch_builtins_go(src: str) -> tuple[str, bool]:
    """Honor TANK_SANDBOX_NO_BROWSER=1 in sandbox/builtins.go so browser_* tools are omitted when disabled."""
    if "TANK_SANDBOX_NO_BROWSER" in src:
        return src, False
    patched = src
    if '"os"' not in patched:
        patched = patched.replace('\t"encoding/json"\n', '\t"encoding/json"\n\t"os"\n', 1)

    actions_target = "\tfor name, tool := range browserTools {\n\t\tmade[name] = tool.run\n\t}"
    actions_repl = (
        '\tif os.Getenv("TANK_SANDBOX_NO_BROWSER") != "1" {\n'
        "\t\tfor name, tool := range browserTools {\n"
        "\t\t\tmade[name] = tool.run\n"
        "\t\t}\n"
        "\t}"
    )
    if actions_target not in patched:
        return src, False
    patched = patched.replace(actions_target, actions_repl, 1)

    builtins_target = "\t\tif s.replay && d.Name == webFetch {\n\t\t\tcontinue\n\t\t}"
    builtins_repl = (
        "\t\tif s.replay && d.Name == webFetch {\n"
        "\t\t\tcontinue\n"
        "\t\t}\n"
        '\t\tif os.Getenv("TANK_SANDBOX_NO_BROWSER") == "1" && strings.HasPrefix(d.Name, "browser_") {\n'
        "\t\t\tcontinue\n"
        "\t\t}"
    )
    if builtins_target not in patched:
        return src, False
    patched = patched.replace(builtins_target, builtins_repl, 1)
    return patched, True


def _fingerprint(tank_dir: Path, sha: str, child_text: str) -> tuple[str, bool]:
    h = hashlib.sha256()
    h.update(OVERLAY_SCHEMA_VERSION.encode())
    h.update(sha.encode())
    h.update(child_text.encode())

    diff = subprocess.run(["git", "-C", str(tank_dir), "diff", "HEAD", "--", ".", ":!benchmark"], capture_output=True).stdout
    untracked = subprocess.run(
        ["git", "-C", str(tank_dir), "ls-files", "--others", "--exclude-standard", "--", ".", ":!benchmark"],
        capture_output=True,
        text=True,
    ).stdout.splitlines()
    dirty = bool(diff) or bool(untracked)
    if diff:
        h.update(diff)
    for rel in sorted(untracked):
        p = tank_dir / rel
        if p.is_file() and p.stat().st_size < 2_000_000:
            h.update(rel.encode())
            h.update(p.read_bytes())
    return h.hexdigest()[:16], dirty


def is_tank_repo(path: Path) -> bool:
    """Return True if path looks like a Tank Go repository root."""
    return (
        (path / "go.mod").is_file()
        and (path / "cmd" / "tank" / "main.go").is_file()
        and (path / "config").is_dir()
    )


def discover_tank_dir(explicit: Path | None = None) -> Path:
    """Auto-discover the Tank core repository to benchmark with zero flags required.

    Resolution order:
      1. Explicit path (if caller passed one)
      2. TANK_BENCH_REPO environment variable (if set)
      3. Current working directory or any parent directory (so `cd /any/tank && runner.py` just works)
      4. Enclosing repository (`ROOT.parent`, when `benchmark/` lives inside Tank)
      5. Nested checkout (`ROOT / "tank"`, in a standalone benchmark workspace)
    """
    if explicit is not None:
        p = explicit.resolve()
        if not is_tank_repo(p):
            raise FileNotFoundError(f"Not a Tank repository (missing go.mod/cmd/tank/config): {p}")
        return p

    env_repo = os.environ.get("TANK_BENCH_REPO", "").strip()
    if env_repo:
        p = Path(env_repo).resolve()
        if is_tank_repo(p):
            return p
        raise FileNotFoundError(f"TANK_BENCH_REPO is not a valid Tank repository: {p}")

    cwd = Path.cwd().resolve()
    for cand in (cwd, *cwd.parents):
        if is_tank_repo(cand):
            return cand

    for cand in (ROOT.parent.resolve(), (ROOT / "tank").resolve()):
        if is_tank_repo(cand):
            return cand

    raise FileNotFoundError(
        "Could not auto-detect a Tank repository. Run from inside a Tank checkout, place benchmark/ inside Tank, or pass --tank-dir."
    )


def ensure_tank_child(tank_dir: Path | None = None, force: bool = False) -> TankBuild:
    """Build (or reuse cached) `tank-bench-child` for any Tank checkout without modifying it."""
    tank_dir = discover_tank_dir(tank_dir)

    sha = _git(tank_dir, "rev-parse", "HEAD") or "nogit"
    branch = _git(tank_dir, "rev-parse", "--abbrev-ref", "HEAD") or "detached"
    prompt_version = _read_prompt_version(tank_dir)

    mod_path = _read_module_path(tank_dir)
    child_text = CHILD_SRC.read_text(encoding="utf-8")
    if mod_path != "github.com/freQuensy23-coder/Tank":
        child_text = child_text.replace("github.com/freQuensy23-coder/Tank/", f"{mod_path}/")

    fp, dirty = _fingerprint(tank_dir, sha, child_text)
    CACHE_DIR.mkdir(parents=True, exist_ok=True)
    out_bin = CACHE_DIR / f"tank-bench-child-{sha[:8]}-{fp}"
    meta_path = out_bin.with_suffix(".json")

    if out_bin.exists() and not force:
        patches = []
        if meta_path.exists():
            try:
                patches = json.loads(meta_path.read_text(encoding="utf-8")).get("patches_applied", [])
            except Exception:
                pass
        return TankBuild(
            tank_dir=tank_dir,
            binary=out_bin,
            sha=sha,
            branch=branch,
            dirty=dirty,
            prompt_version=prompt_version,
            cached=True,
            patches_applied=patches,
        )

    # Fast, pure-import path: when the Tank checkout includes `benchmark/cmd/tank-bench`
    # (which directly imports production `pkg/tank`), compile with plain `go build` — ZERO overlay, ZERO patches!
    native_cmd = tank_dir / "benchmark" / "cmd" / "tank-bench" / "main.go"
    go_bin = _find_go()
    tmp_out = CACHE_DIR / f".tmp-{out_bin.name}-{os.getpid()}"
    if native_cmd.exists():
        cmd = [go_bin, "build", "-mod=readonly", "-o", str(tmp_out), "./benchmark/cmd/tank-bench"]
        res = subprocess.run(cmd, cwd=str(tank_dir), capture_output=True, text=True)
        if res.returncode != 0:
            tmp_out.unlink(missing_ok=True)
            raise RuntimeError(
                f"go build ./benchmark/cmd/tank-bench failed for {tank_dir}:\nCMD: {' '.join(cmd)}\nSTDOUT: {res.stdout}\nSTDERR: {res.stderr}"
            )
        os.replace(tmp_out, out_bin)
        os.chmod(out_bin, 0o755)
        meta_path.write_text(
            json.dumps(
                {
                    "tank_dir": str(tank_dir),
                    "sha": sha,
                    "branch": branch,
                    "dirty": dirty,
                    "prompt_version": prompt_version,
                    "patches_applied": [],
                    "build_mode": "pure-go-import",
                },
                indent=2,
            ),
            encoding="utf-8",
        )
        return TankBuild(
            tank_dir=tank_dir,
            binary=out_bin,
            sha=sha,
            branch=branch,
            dirty=dirty,
            prompt_version=prompt_version,
            cached=False,
            patches_applied=[],
        )

    patches_applied: list[str] = []
    with tempfile.TemporaryDirectory(prefix="tank-overlay-") as tmp:
        tmp_dir = Path(tmp)
        replace: dict[str, str] = {}

        # 1. Inject cmd/tank-bench-child/main.go via overlay (never written to tank_dir!)
        child_tmp = tmp_dir / "tank_bench_child_main.go"
        child_tmp.write_text(child_text, encoding="utf-8")
        # Prefer replacing cmd/tank/main.go via overlay so Go always sees an existing package dir!
        # That way `go build -overlay ... ./cmd/tank` builds our bench child cleanly even on strict Go toolchains.
        tank_main = tank_dir / "cmd" / "tank" / "main.go"
        if not tank_main.exists():
            raise FileNotFoundError(f"Expected Tank entrypoint not found: {tank_main}")
        replace[str(tank_main)] = str(child_tmp)

        # 2. Optional overlay patch for codexgw/translate.go (model override)
        tr_path = tank_dir / "internal" / "codexgw" / "translate.go"
        if tr_path.exists():
            tr_patched, did = _patch_translate_go(tr_path.read_text(encoding="utf-8"))
            if did:
                tr_tmp = tmp_dir / "translate.go"
                tr_tmp.write_text(tr_patched, encoding="utf-8")
                replace[str(tr_path)] = str(tr_tmp)
                patches_applied.append("codexgw/translate.go:allow-any-model")

        # 3. Optional overlay patch for sandbox/builtins.go (TANK_SANDBOX_NO_BROWSER=1)
        bi_path = tank_dir / "internal" / "agent" / "sandbox" / "builtins.go"
        if bi_path.exists():
            bi_patched, did = _patch_builtins_go(bi_path.read_text(encoding="utf-8"))
            if did:
                bi_tmp = tmp_dir / "builtins.go"
                bi_tmp.write_text(bi_patched, encoding="utf-8")
                replace[str(bi_path)] = str(bi_tmp)
                patches_applied.append("sandbox/builtins.go:TANK_SANDBOX_NO_BROWSER")

        overlay_file = tmp_dir / "overlay.json"
        overlay_file.write_text(json.dumps({"Replace": replace}, indent=2), encoding="utf-8")

        go_bin = _find_go()
        tmp_out = CACHE_DIR / f".tmp-{out_bin.name}-{os.getpid()}"
        cmd = [go_bin, "build", "-mod=readonly", "-overlay", str(overlay_file), "-o", str(tmp_out), "./cmd/tank"]
        res = subprocess.run(cmd, cwd=str(tank_dir), capture_output=True, text=True)
        if res.returncode != 0:
            tmp_out.unlink(missing_ok=True)
            raise RuntimeError(
                f"go build -overlay failed for {tank_dir}:\nCMD: {' '.join(cmd)}\nSTDOUT: {res.stdout}\nSTDERR: {res.stderr}"
            )
        os.replace(tmp_out, out_bin)
        os.chmod(out_bin, 0o755)
        meta_path.write_text(
            json.dumps(
                {
                    "tank_dir": str(tank_dir),
                    "sha": sha,
                    "branch": branch,
                    "dirty": dirty,
                    "prompt_version": prompt_version,
                    "patches_applied": patches_applied,
                },
                indent=2,
            ),
            encoding="utf-8",
        )

    return TankBuild(
        tank_dir=tank_dir,
        binary=out_bin,
        sha=sha,
        branch=branch,
        dirty=dirty,
        prompt_version=prompt_version,
        cached=False,
        patches_applied=patches_applied,
    )


def main() -> None:
    ap = argparse.ArgumentParser(description="Build cached zero-patch tank-bench-child via Go -overlay (auto-detects Tank core by default)")
    ap.add_argument("tank_dir", type=Path, nargs="?", default=None, help="Optional path to a Tank checkout (default: auto-detect from cwd / enclosing repo)")
    ap.add_argument("--force", action="store_true", help="Rebuild even if cached binary exists")
    args = ap.parse_args()
    b = ensure_tank_child(args.tank_dir, force=args.force)
    print(
        json.dumps(
            {
                "tank_dir": str(b.tank_dir),
                "binary": str(b.binary),
                "branch_label": b.branch_label,
                "sha": b.sha,
                "dirty": b.dirty,
                "prompt_version": b.prompt_version,
                "cached": b.cached,
                "patches_applied": b.patches_applied,
            },
            indent=2,
        )
    )


if __name__ == "__main__":
    main()
