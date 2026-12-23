import hashlib
import json
import os
import re
import subprocess
from pathlib import Path

import pytest
import yaml

ROOT = Path(__file__).parents[1]
GATE = (ROOT / "scripts/deploy/actions-production-gate").read_text()
WORKFLOW = yaml.safe_load((ROOT / ".github/workflows/deploy.yml").read_text())
JOB = WORKFLOW["jobs"]["deploy"]
SELECT = WORKFLOW["jobs"]["select"]
SHA = "a" * 40
OTHER = "b" * 40
RUN = {"head_sha": SHA, "event": "push", "head_branch": "main", "conclusion": "success"}
HELPERS = "sudo -n tar -C /srv/tank-deploy --no-same-owner -xf -"
DEPLOY = f"sudo -n /srv/tank-deploy/deploy.sh {SHA}"
REFUSED = "HOLD: Actions production admission rejected ({})\n"
STUBS = {
    "id": "echo 0",
    "hostname": "echo s274159.love-is.nexus",
    "stat": "echo 0:600",
    "gpgv": "exit 0",
    "systemctl": "exit 0",
    "sleep": "exit 0",
    "docker": """case "$1" in
  info) echo "BASE/engine false" ;;
  volume)
    options='map[]'
    [ "${@: -1}" != tank_backup ] || options='map[device:/var/backups/tank o:bind type:none]'
    echo "local BASE/engine/volumes/${@: -1}/_data $options" ;;
esac""",
    "curl": """printf '%s\\n' "$*" >> BASE/curl-calls
env > BASE/curl-env
case "${@: -1}" in
  *"/compare/"*) answer=compare ;;
  *) answer=runs ;;
esac
cat "BASE/$answer.json" 2>/dev/null || exit 28""",
}


def executable(path, text):
    path.write_text(text)
    path.chmod(0o755)


class Host:
    """A temporary production host: the real gate with its paths moved and its system tools stubbed."""

    def __init__(self, path):
        self.base = path / "nexus"
        self.root = path / "tank-deploy"
        tools = path / "bin"
        for directory in (
            self.base / "txn/ticket-1",
            self.base / "keys",
            self.base / "tools",
            self.root,
            tools,
        ):
            directory.mkdir(parents=True)
        for name, body in STUBS.items():
            executable(tools / name, "#!/bin/bash\n" + body.replace("BASE", str(self.base)) + "\n")
        executable(self.base / "tools/check-production-storage", "#!/bin/bash\nexit 0\n")
        executable(self.root / "deploy.sh", 'printf "%s\\n" "$1" > "${0%/*}/dispatch"\n')
        (self.base / "txn/production-ticket").write_text("ticket-1\n")
        (self.base / "keys/owner-keyring.gpg").touch()
        (self.base / "txn/ticket-1/owner-evidence").write_text("evidence")
        (self.base / "txn/ticket-1/owner.sig").touch()
        self.claim(re.search(r"^owner_sha=([0-9a-f]{40})$", GATE, re.M)[1])
        self.gate = path / "gate"
        text = self.local(GATE).replace("/srv/tank-nexus", str(self.base))
        path_line = "export PATH="
        assert text.count(path_line) == 1
        executable(self.gate, text.replace(path_line, f"{path_line}{tools}:"))
        self.answer("compare", {"status": "ahead"})
        self.answer("runs", {"workflow_runs": [RUN]})

    def claim(self, owner_sha):
        evidence = hashlib.sha256(b"evidence").hexdigest()
        (self.base / "txn/ticket-1/owner").write_text(
            f"tank-target-owner-v1 ticket-1 {owner_sha} s274159.love-is.nexus {evidence}\n"
        )

    def local(self, text):
        return text.replace("/srv/tank-deploy", str(self.root))

    def answer(self, name, body):
        text = body if isinstance(body, str) else json.dumps(body)
        (self.base / f"{name}.json").write_text(text)

    def run(self, command, *arguments, stdin=b"", **environment):
        return subprocess.run(
            [self.gate, *arguments],
            input=stdin,
            capture_output=True,
            timeout=8,
            env={**os.environ, "SSH_ORIGINAL_COMMAND": self.local(command), **environment},
        )

    def requests(self):
        calls = self.base / "curl-calls"
        return calls.read_text().splitlines() if calls.exists() else []

    def dispatched(self):
        marker = self.root / "dispatch"
        return marker.read_text().strip() if marker.exists() else None


@pytest.fixture
def host(tmp_path):
    return Host(tmp_path)


@pytest.mark.parametrize("status", ["ahead", "identical"])
def test_gate_deploys_a_merged_commit_with_green_ci(host, status):
    host.answer("compare", {"status": status})
    result = host.run(DEPLOY, https_proxy="http://proxy.invalid", CURL_CA_BUNDLE="/invalid")
    assert result.returncode == 0, result.stderr
    assert host.dispatched() == SHA
    requests = host.requests()
    api = "https://api.github.com/repos/freQuensy23-coder/Tank"
    assert len(requests) == 2
    assert f"{api}/compare/{SHA}...main?" in requests[0]
    assert requests[1].endswith(
        f"{api}/actions/workflows/ci.yml/runs?head_sha={SHA}&event=push&branch=main&status=success"
    )
    assert all(request.startswith("-q --noproxy * --proto =https ") for request in requests)
    environment = (host.base / "curl-env").read_text()
    assert "proxy.invalid" not in environment and "CURL_CA_BUNDLE" not in environment


@pytest.mark.parametrize(
    "name,body,reason",
    [
        ("compare", {"status": "diverged"}, "commit is not on main"),
        ("compare", {"status": "behind"}, "commit is not on main"),
        ("compare", None, "GitHub comparison unavailable"),
        ("compare", "{", "GitHub comparison unreadable"),
        ("compare", {"message": "Moved Permanently"}, "GitHub comparison unreadable"),
        ("runs", {"workflow_runs": []}, "CI has not passed"),
        ("runs", {"workflow_runs": [RUN | {"conclusion": "failure"}]}, "CI has not passed"),
        ("runs", {"workflow_runs": [RUN | {"event": "pull_request"}]}, "CI has not passed"),
        ("runs", {"workflow_runs": [RUN | {"head_branch": "feature"}]}, "CI has not passed"),
        ("runs", {"workflow_runs": [RUN | {"head_sha": OTHER}]}, "CI has not passed"),
        ("runs", None, "GitHub CI runs unavailable"),
        ("runs", "<html>", "GitHub CI runs unreadable"),
        ("runs", {"workflow_runs": None}, "GitHub CI runs unreadable"),
    ],
)
def test_gate_refuses_without_confirmation_from_github(host, name, body, reason):
    if body is None:
        (host.base / f"{name}.json").unlink()
    else:
        host.answer(name, body)
    result = host.run(DEPLOY)
    assert (result.returncode, result.stderr.decode()) == (75, REFUSED.format(reason))
    assert host.dispatched() is None
    if body is None:
        assert len(host.requests()) == (3 if name == "compare" else 4)


@pytest.mark.parametrize(
    "command",
    [
        "",
        "id",
        f"{DEPLOY} ",
        f"{DEPLOY}\n",
        f"{DEPLOY}; id",
        f"{DEPLOY}a",
        DEPLOY[:-1],
        DEPLOY.replace(SHA, ""),
        DEPLOY.replace(SHA, SHA.upper()),
        DEPLOY.replace(SHA, "main"),
        f"{HELPERS} deploy.sh",
        f"{HELPERS}\nid {SHA}",
    ],
)
def test_gate_refuses_any_other_command_before_asking_github(host, command):
    result = host.run(command)
    assert (result.returncode, result.stderr.decode()) == (75, REFUSED.format("command"))
    assert host.requests() == []
    assert host.dispatched() is None


def test_gate_check_only_verifies_admission_and_executes_nothing(host):
    result = host.run(DEPLOY, "--check-only")
    assert result.returncode == 0, result.stderr
    assert result.stdout == b"Actions production admission prerequisites verified; no command executed.\n"
    assert len(host.requests()) == 2
    assert host.dispatched() is None


def test_gate_keeps_the_host_bound_to_its_signed_owner(host):
    host.claim(OTHER)
    result = host.run(DEPLOY)
    assert (result.returncode, result.stderr.decode()) == (75, REFUSED.format("ownership binding"))
    assert host.dispatched() is None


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


def test_gate_admits_the_commands_the_workflow_sends(host, tmp_path):
    """The workflow's own shell runs against the real gate, so a change of either command text fails here."""
    repository = tmp_path / "repository"
    repository.mkdir()
    (repository / "compose.yaml").write_text("services: {}\n")
    git(repository, "init", "--initial-branch=main")
    git(repository, "add", ".")
    git(repository, "commit", "-m", "release")
    sha = git(repository, "rev-parse", "HEAD")
    host.answer("runs", {"workflow_runs": [RUN | {"head_sha": sha}]})
    helpers = tmp_path / "runner/tank-orchestrator"
    helpers.mkdir(parents=True)
    (helpers / "deploy.sh").write_text('printf "shipped %s\\n" "$1" > "${0%/*}/dispatch"\n')
    (helpers / "apify_worker.py").touch()
    (helpers / "grafana.py").touch()
    transport = """ssh() {
  local command=${!#}
  printf '%s\\n' "${command%%$'\\n'*}" >> "$SENT"
  SSH_ORIGINAL_COMMAND=${command//"/srv/tank-deploy"/"$HOST_ROOT"} "$GATE"
}
"""
    sent = tmp_path / "sent"
    (tmp_path / "home").mkdir()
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
            "SENT": str(sent),
            "GATE": str(host.gate),
            "HOST_ROOT": str(host.root),
        },
    )
    assert result.returncode == 0, result.stderr
    assert sent.read_text().splitlines() == [
        "sudo -n bash -eu -c '",
        HELPERS,
        f"sudo -n /srv/tank-deploy/deploy.sh {sha}",
    ]
    assert (host.root / f"releases/{sha}/stack/compose.yaml").read_text() == "services: {}\n"
    assert host.dispatched() == f"shipped {sha}"
    assert len(host.requests()) == 4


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
