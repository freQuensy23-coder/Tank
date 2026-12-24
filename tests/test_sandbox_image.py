import os
import subprocess
from pathlib import Path

import pytest
import yaml

ROOT = Path(__file__).resolve().parents[1]
IMAGE_JOB = yaml.safe_load((ROOT / ".github/workflows/ci.yml").read_text())["jobs"]["image"]
MATRIX = {entry["image"]: entry for entry in IMAGE_JOB["strategy"]["matrix"]["include"]}
STEPS = {step.get("id") or step.get("name"): step for step in IMAGE_JOB["steps"]}
FIND, GIVE = "sandbox", "Give the commit the one session image of its source"
IMAGE = "ghcr.io/o/r/tank-sandbox"
SOURCE, COMMIT = f"{IMAGE}:source-x", f"{IMAGE}:{'a' * 40}"
MISSING = f"echo 'ERROR: {SOURCE}: not found' >&2; exit 1"
BROKEN = "echo 'ERROR: unexpected status: 503 Service Unavailable' >&2; exit 1"


def run_step(name, tmp_path, inspect="exit 1", cwd=ROOT, **env):
    output, calls = tmp_path / "output", tmp_path / "calls"
    output.write_text("")
    docker = f"""docker() {{ echo "$*" >> "{calls}"; [ "$3" = create ] || {{ {inspect}; }}; }}"""
    result = subprocess.run(
        ["bash", "-e", "-o", "pipefail", "-c", f"{docker}\n{STEPS[name]['run']}"],
        cwd=cwd,
        capture_output=True,
        text=True,
        timeout=8,
        env={"PATH": os.environ["PATH"], "GITHUB_OUTPUT": str(output), "GITHUB_REPOSITORY": "O/R", **env},
    )
    written = dict(line.split("=", 1) for line in output.read_text().splitlines())
    return result, written, calls.read_text().splitlines() if calls.exists() else []


def test_the_source_tag_changes_only_with_the_files_of_the_image(tmp_path):
    content = MATRIX["tank-sandbox"]["content"]
    repository = tmp_path / "repository"
    files = [repository / path for path in content.split()[:2]]
    files += [repository / "deploy/openma_browser/browser-worker.py", repository / "internal/app.go"]
    for file in files:
        file.parent.mkdir(parents=True, exist_ok=True)
        file.write_text("first")

    def tag():
        for command in (["init", "-q"], ["add", "."], ["commit", "-q", "--allow-empty", "-m", "change"]):
            identity = ["-c", "user.name=Fixture", "-c", "user.email=fixture@example.test"]
            subprocess.run(["git", *identity, *command], cwd=repository, check=True, timeout=3)
        result, outputs, _ = run_step(
            "name", tmp_path, cwd=repository, IMAGE_NAME="tank-sandbox", CONTENT=content
        )
        assert result.returncode == 0, result.stderr
        assert outputs["sandbox"] == f"{IMAGE}:source-{outputs['content']}"
        return outputs["sandbox"]

    tags = {tag(), tag()}
    files[-1].write_text("second")
    tags.add(tag())
    assert len(tags) == 1
    for file in files[:-1]:
        file.write_text("second")
        tags.add(tag())
    assert len(tags) == 4


@pytest.mark.parametrize(
    "event,registry,state",
    [
        ("push", "echo found", "published"),
        ("pull_request", "echo found", "published"),
        ("push", MISSING, "build"),
        ("pull_request", MISSING, "build"),
        ("pull_request", BROKEN, "build"),
        ("push", BROKEN, None),
    ],
)
def test_the_session_image_is_built_only_when_its_tag_is_missing(tmp_path, event, registry, state):
    """A registry that does not answer must not look like a missing tag on main: a new build replaces every session."""
    result, outputs, _ = run_step(FIND, tmp_path, registry, GITHUB_EVENT_NAME=event, SANDBOX=SOURCE)
    assert (result.returncode == 0) == (state is not None), result.stderr
    assert outputs.get("state") == state


@pytest.mark.parametrize(
    "registry,copied,returncode",
    [("echo found", (COMMIT, SOURCE), 0), (MISSING, (SOURCE, COMMIT), 0), (BROKEN, None, 1)],
)
def test_every_commit_gets_the_first_image_of_its_source(tmp_path, registry, copied, returncode):
    result, _, calls = run_step(GIVE, tmp_path, registry, SANDBOX=SOURCE, COMMIT=COMMIT)
    assert result.returncode == returncode, result.stderr
    created = [call for call in calls if " create " in call]
    assert created == (
        [f"buildx imagetools create --prefer-index=false -t {copied[0]} {copied[1]}"] if copied else []
    )


def test_a_published_image_is_tested_and_not_built_again():
    names = list(STEPS)
    build = STEPS["Build the image of the session containers for its tests"]
    take = STEPS["Take the published session image for its tests"]
    final = [step for step in IMAGE_JOB["steps"] if step.get("with", {}).get("push")]
    assert build["if"] == "steps.sandbox.outputs.state == 'build'"
    assert take["if"] == "steps.sandbox.outputs.state == 'published'"
    assert [step["if"] for step in final] == ["steps.sandbox.outputs.state != 'published'"]
    assert build["with"]["tags"] in take["run"]
    assert STEPS[GIVE]["if"] == "github.event_name == 'push' && matrix.image == 'tank-sandbox'"
    assert names.index(FIND) < names.index("Run the tests with real session containers") < names.index(GIVE)
