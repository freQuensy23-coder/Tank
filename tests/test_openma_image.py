import os
import subprocess
from pathlib import Path

import pytest
import yaml

ROOT = Path(__file__).resolve().parents[1]
DOCKERFILE = ROOT / "vendor/openma/Dockerfile"
IMAGE_JOB = yaml.safe_load((ROOT / ".github/workflows/ci.yml").read_text())["jobs"]["image"]
MATRIX = IMAGE_JOB["strategy"]["matrix"]["include"]
STEPS = {step.get("id") or step.get("name"): step for step in IMAGE_JOB["steps"]}
IMAGE = "ghcr.io/o/r/tank-openma"
PRODUCTION_SANDBOX = "e1ca462f50d6c7223f9e778b4e1eb5a19a3dc5fe47cb412c5cf153cd5f9a1ad6"


def run_step(name, tmp_path, docker="", cwd=ROOT, **env):
    output = tmp_path / "output"
    output.write_text("")
    result = subprocess.run(
        ["bash", "-e", "-o", "pipefail", "-c", f"docker() {{ {docker or 'false'}; }}\n{STEPS[name]['run']}"],
        cwd=cwd,
        capture_output=True,
        text=True,
        timeout=8,
        env={"PATH": os.environ["PATH"], "GITHUB_OUTPUT": str(output), "GITHUB_REPOSITORY": "O/R", **env},
    )
    return result, dict(line.split("=", 1) for line in output.read_text().splitlines())


def stage(text, name):
    lines, current = {}, None
    for line in text.splitlines():
        if line.startswith("FROM "):
            current = line.split(" AS ")[-1].strip() if " AS " in line else None
            lines[current] = []
        elif current is not None:
            lines[current].append(line.strip())
    return lines[name]


def test_runtime_starts_without_pnpm_dependency_reinstall():
    """The install layer is cached on manifests while later layers copy fresher package.json files,
    so pnpm's pre-run dependency check would try `pnpm install` as the unprivileged runtime user
    and the server would exit at once; the runtime stage turns that check off."""
    text = DOCKERFILE.read_text()
    runtime = stage(text, "runtime")
    setting = "ENV pnpm_config_verify_deps_before_run=false"
    assert setting in runtime
    assert runtime.index(setting) < runtime.index('CMD ["pnpm", "start"]')
    assert "pnpm install --frozen-lockfile" in "\n".join(stage(text, "dependencies"))
    assert "COPY packages packages" in stage(text, "deps")


def test_sandbox_tag_changes_only_with_the_sandbox_source(tmp_path):
    openma = next(entry for entry in MATRIX if entry["image"] == "tank-openma")
    assert [entry["image"] for entry in MATRIX if "sandbox" in entry] == ["tank-openma"]
    assert openma["content"] == f"vendor/openma {openma['sandbox']}"
    repository = tmp_path / "repository"
    files = [repository / path for path in openma["sandbox"].split()[:2]]
    files += [repository / "deploy/openma_browser/browser-worker.py", repository / "vendor/openma/app.ts"]
    for file in files:
        file.parent.mkdir(parents=True, exist_ok=True)
        file.write_text("first")

    def names():
        for command in (["init", "-q"], ["add", "."], ["commit", "-q", "--allow-empty", "-m", "change"]):
            identity = ["-c", "user.name=Fixture", "-c", "user.email=fixture@example.test"]
            subprocess.run(["git", *identity, *command], cwd=repository, check=True, timeout=3)
        env = {"IMAGE_NAME": "tank-openma", "CONTENT": openma["content"], "SANDBOX": openma["sandbox"]}
        result, outputs = run_step("name", tmp_path, cwd=repository, **env)
        assert result.returncode == 0, result.stderr
        assert outputs["sandbox"].startswith(f"{IMAGE}:sandbox-")
        return outputs

    before = names()
    assert names() == before
    files[-1].write_text("second")
    application = names()
    assert application["sandbox"] == before["sandbox"]
    assert application["content"] != before["content"]
    tags = {before["sandbox"]}
    for file in files[:-1]:
        file.write_text("second")
        tags.add(names()["sandbox"])
    assert len(tags) == 4


@pytest.mark.parametrize(
    "event,source,registry,state",
    [
        ("push", "a" * 64, "echo found", "published"),
        ("pull_request", "a" * 64, "echo found", "published"),
        ("push", "a" * 64, "echo 'ERROR: tag: not found' >&2; false", "build"),
        ("push", PRODUCTION_SANDBOX, "echo 'ERROR: tag: not found' >&2; false", "seed"),
        ("pull_request", PRODUCTION_SANDBOX, "echo 'ERROR: tag: not found' >&2; false", "build"),
        ("pull_request", "a" * 64, "echo 'ERROR: 403 Forbidden' >&2; false", "build"),
        ("push", "a" * 64, "echo 'ERROR: 503 Service Unavailable' >&2; false", None),
    ],
)
def test_sandbox_is_built_only_when_its_tag_is_missing(tmp_path, event, source, registry, state):
    """An unreachable registry must not look like a missing tag on main: a rebuild would replace the sandbox."""
    sandbox = f"{IMAGE}:sandbox-{source}"
    result, outputs = run_step("sandbox", tmp_path, registry, GITHUB_EVENT_NAME=event, SANDBOX=sandbox)
    assert (result.returncode == 0) == (state is not None), result.stderr
    assert outputs.get("state") == state


@pytest.mark.parametrize(
    "answer,creates,returncode",
    [
        ("exit 0", False, 0),
        ("echo 'ERROR: ghcr.io/x: not found' >&2; exit 1", True, 0),
        ("echo 'ERROR: unexpected status: 503 Service Unavailable' >&2; exit 1", False, 1),
    ],
)
def test_built_sandbox_takes_the_tag_only_while_it_is_free(tmp_path, answer, creates, returncode):
    calls = tmp_path / "calls"
    docker = f"""echo "$*" >> "{calls}"; [ "$3" = create ] || {{ {answer}; }}"""
    built = f"{IMAGE}@sha256:{'b' * 64}"
    name = "Publish the built sandbox unless a parallel build was first"
    result, _ = run_step(name, tmp_path, docker, SANDBOX=f"{IMAGE}:sandbox-x", BUILT=built)
    assert result.returncode == returncode, result.stderr
    created = f"buildx imagetools create -t {IMAGE}:sandbox-x {built}"
    assert (created in calls.read_text().splitlines()) == creates


def test_pull_requests_never_write_the_sandbox_and_main_reads_back_the_published_one():
    names = list(STEPS)
    build, copy = STEPS["build-sandbox"], STEPS["Copy the published sandbox to an OCI layout"]
    publish = "Publish the built sandbox unless a parallel build was first"
    assert build["if"] == "steps.sandbox.outputs.state == 'build'"
    pushed, local = build["with"]["outputs"].removeprefix("${{ github.event_name == 'push' && ").split(" || ")
    assert "push-by-digest=true" in pushed
    assert "push=true" in pushed
    assert "push" not in local
    assert "type=oci,tar=false,dest={0}/sandbox-oci" in local
    assert STEPS[publish]["if"].startswith("github.event_name == 'push' && ")
    assert copy["if"] == (
        "matrix.sandbox && (github.event_name == 'push' || steps.sandbox.outputs.state == 'published')"
    )
    assert names.index("build-sandbox") < names.index(publish) < names.index(copy["name"])
    assert "--preserve-digests" in copy["run"]
