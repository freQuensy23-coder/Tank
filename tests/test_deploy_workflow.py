import os
import subprocess
from pathlib import Path

import pytest
import yaml

ROOT = Path(__file__).parents[1]
WORKFLOW = yaml.safe_load((ROOT / ".github/workflows/deploy.yml").read_text())
JOB = WORKFLOW["jobs"]["deploy"]
SELECT = WORKFLOW["jobs"]["select"]
SHA = "a" * 40
OTHER = "b" * 40


def git(repository, *arguments):
    identity = ["-c", "user.name=Fixture", "-c", "user.email=fixture@example.test"]
    return subprocess.run(
        ["git", *identity, *arguments],
        cwd=repository,
        check=True,
        capture_output=True,
        text=True,
        timeout=3,
    ).stdout.strip()


def test_workflow_ships_the_release_and_helpers_and_runs_deploy_on_the_host(tmp_path):
    """The workflow's own shell runs with SSH replaced by a local shell, so its remote commands really execute."""
    repository = tmp_path / "repository"
    repository.mkdir()
    (repository / "compose.yaml").write_text("services: {}\n")
    unit = "deploy/host/etc/systemd/system/srv-tank\\x2ddeploy.mount"
    (repository / unit).parent.mkdir(parents=True)
    (repository / unit).write_text("[Mount]\n")
    git(repository, "init", "--initial-branch=main")
    git(repository, "add", ".")
    git(repository, "commit", "-m", "release")
    sha = git(repository, "rev-parse", "HEAD")
    helpers = tmp_path / "runner/tank-orchestrator"
    helpers.mkdir(parents=True)
    (helpers / "deploy.sh").write_text('#!/bin/bash\nprintf "shipped %s\\n" "$1" > "${0%/*}/dispatch"\n')
    (helpers / "deploy.sh").chmod(0o755)
    (helpers / "apify_worker.py").touch()
    (helpers / "grafana.py").touch()
    host = tmp_path / "tank-deploy"
    host.mkdir()
    (tmp_path / "home").mkdir()
    transport = """sudo() { shift; "$@"; }
export -f sudo
ssh() {
  local command=${!#}
  bash -c "${command//"/srv/tank-deploy"/"$HOST_ROOT"}"
}
"""
    script = next(step["run"] for step in JOB["steps"] if "SSH_HOST" in step.get("env", {}))
    result = subprocess.run(
        ["bash", "-e", "-o", "pipefail", "-c", transport + script],
        cwd=repository,
        capture_output=True,
        text=True,
        timeout=8,
        env={
            "PATH": os.environ["PATH"],
            "HOME": str(tmp_path / "home"),
            "RUNNER_TEMP": str(tmp_path / "runner"),
            "SHA": sha,
            "SSH_KEY": "fixture",
            "SSH_KNOWN_HOSTS": "fixture",
            "SSH_USER": "fixture",
            "SSH_HOST": "fixture.invalid",
            "HOST_ROOT": str(host),
        },
    )
    assert result.returncode == 0, result.stderr
    assert (host / f"releases/{sha}/stack/compose.yaml").read_text() == "services: {}\n"
    assert (host / f"releases/{sha}/stack" / unit).read_text() == "[Mount]\n"
    assert (host / "dispatch").read_text() == f"shipped {sha}\n"


def test_workflow_starts_only_for_green_pushes_to_main_of_this_repository():
    triggers = WORKFLOW[True]
    assert triggers["workflow_run"] == {"workflows": ["ci"], "types": ["completed"], "branches": ["main"]}
    assert set(triggers) == {"workflow_dispatch", "workflow_run"}
    assert " ".join(SELECT["if"].split()) == (
        "github.event_name == 'workflow_dispatch' || "
        "(github.event.workflow_run.conclusion == 'success' && "
        "github.event.workflow_run.event == 'push' && "
        "github.event.workflow_run.head_repository.full_name == github.repository)"
    )


def test_only_a_selected_deploy_enters_the_production_queue():
    """GitHub keeps one waiting run per group: a skipped or superseded run there would evict the newest deploy."""
    assert "concurrency" not in WORKFLOW
    assert "concurrency" not in SELECT
    assert "environment" not in SELECT
    assert SELECT["outputs"] == {"deploy": "${{ steps.current.outputs.deploy }}"}
    assert JOB["needs"] == "select"
    assert JOB["if"] == "needs.select.outputs.deploy == 'true'"
    assert JOB["concurrency"] == {
        "group": "${{ needs.select.outputs.deploy == 'true' && 'deploy-prod' || "
        "format('deploy-skipped-{0}', github.run_id) }}",
        "cancel-in-progress": False,
    }


@pytest.mark.parametrize(
    "job,step_id,event,head,output",
    [
        (SELECT, "current", "workflow_run", SHA, "deploy=true\n"),
        (SELECT, "current", "workflow_run", OTHER, ""),
        (SELECT, "current", "workflow_dispatch", OTHER, "deploy=true\n"),
        (JOB, "recheck", "workflow_run", SHA, ""),
        (JOB, "recheck", "workflow_run", OTHER, "superseded=true\n"),
    ],
)
def test_automatic_deploy_stops_when_main_moved_on(tmp_path, job, step_id, event, head, output):
    script = next(step["run"] for step in job["steps"] if step.get("id") == step_id)
    outputs = tmp_path / "output"
    outputs.touch()
    subprocess.run(
        ["bash", "-e", "-c", f"gh() {{ echo {head}; }}\n{script}"],
        check=True,
        capture_output=True,
        timeout=3,
        env={
            **os.environ,
            "SHA": SHA,
            "GITHUB_EVENT_NAME": event,
            "GITHUB_REPOSITORY": "o/r",
            "GITHUB_OUTPUT": str(outputs),
        },
    )
    assert outputs.read_text() == output


def test_superseded_automatic_deploy_never_reaches_production():
    steps = JOB["steps"]
    deploy = next(index for index, step in enumerate(steps) if "SSH_HOST" in step.get("env", {}))
    assert steps[deploy - 1]["id"] == "recheck"
    assert steps[deploy - 1]["if"] == "github.event_name == 'workflow_run'"
    assert steps[deploy]["if"] == "steps.recheck.outputs.superseded != 'true'"
    assert all("${{" not in step.get("run", "") for step in SELECT["steps"] + steps)
