import os
import shutil
import subprocess
import time
from pathlib import Path

import pytest
import yaml

CANDIDATE = "a" * 40
PREVIOUS = "b" * 40


def helpers(tmp_path):
    for name in ("schema.sh", "grafana.py"):
        shutil.copyfile(Path(__file__).parents[1] / "scripts/deploy" / name, tmp_path / name)


def stage_base(tmp_path):
    helpers(tmp_path)
    (tmp_path / ".env").touch(mode=0o600)
    for sha in (CANDIDATE, PREVIOUS):
        marker = tmp_path / "releases" / sha / "stack/deploy/schema-version"
        marker.parent.mkdir(parents=True)
        marker.write_text("1\n")


@pytest.mark.parametrize(
    "mode,expected_status",
    [("success", 0), ("roll_failed", 1), ("term", 143), ("int", 130)],
)
def test_actual_deploy_orchestration_rolls_back_failures_and_signals(tmp_path, mode, expected_status):
    source = (Path(__file__).parents[1] / "scripts/deploy/deploy.sh").read_text()
    stage_base(tmp_path)
    hook = """roll() {
  printf '%s\\n' "$1" >> roll-calls
  if [ "$1" = "$CANDIDATE" ]; then
    case "$MODE" in
      roll_failed) return 7 ;;
      term) kill -TERM $$ ;;
      int) kill -INT $$ ;;
    esac
  fi
  return 0
}
verify() { return 0; }
docker() { return 0; }
"""
    marker = "previous=$(cat deployed 2>/dev/null || true)"
    assert source.count(marker) == 1
    script = tmp_path / "deploy.sh"
    script.write_text(source.replace(marker, hook + marker))
    (tmp_path / "deployed").write_text(PREVIOUS + "\n")
    result = subprocess.run(
        ["bash", str(script), CANDIDATE],
        capture_output=True,
        text=True,
        timeout=4,
        env={**os.environ, "MODE": mode, "CANDIDATE": CANDIDATE, "LIMIT": "30"},
    )
    assert result.returncode == expected_status, result.stdout + result.stderr
    calls = (tmp_path / "roll-calls").read_text().splitlines()
    expected_calls = [CANDIDATE] if mode == "success" else [CANDIDATE, PREVIOUS]
    assert calls == expected_calls
    expected_marker = CANDIDATE if mode == "success" else PREVIOUS
    assert (tmp_path / "deployed").read_text() == expected_marker + "\n"
    assert not (tmp_path / "deployed.next").exists()


@pytest.mark.parametrize("invalid", ["mode", "symlink", "version", "overlay", "config"])
def test_grafana_preflight_refuses_before_provider_or_rollout(tmp_path, invalid):
    stage_base(tmp_path)
    stack = tmp_path / "releases" / CANDIDATE / "stack"
    (stack / "apify/x-reader").mkdir(parents=True)
    marker = stack / "deploy/grafana/production-version"
    marker.parent.mkdir()
    if invalid in {"overlay", "version"}:
        marker.write_text("1\n" if invalid == "overlay" else "2\n")
    env = tmp_path / ".env"
    if invalid == "mode":
        env.chmod(0o644)
    if invalid == "symlink":
        env.rename(tmp_path / "protected")
        env.symlink_to(tmp_path / "protected")
    (tmp_path / "apify_worker.py").write_text("open('published', 'w').close()")
    docker = tmp_path / "docker"
    refusal = (
        "error while interpolating services.tank: required variable FIRECRAWL_API_KEY is missing a value"
    )
    docker.write_text(
        '#!/bin/sh\nprintf "%s\\n" "$*" >> docker-calls\n'
        f'echo "{refusal}" >&2\necho "near secret-value" >&2\nexit 1\n'
    )
    docker.chmod(0o755)
    script = tmp_path / "deploy.sh"
    shutil.copyfile(Path(__file__).parents[1] / "scripts/deploy/deploy.sh", script)
    result = subprocess.run(
        ["bash", script, CANDIDATE],
        env={**os.environ, "PATH": f"{tmp_path}:{os.environ['PATH']}"},
        capture_output=True,
        text=True,
        timeout=4,
    )
    assert result.returncode != 0
    assert not (tmp_path / "published").exists()
    assert not (tmp_path / "deployed").exists()
    calls = tmp_path / "docker-calls"
    if invalid == "config":
        assert calls.read_text().splitlines() == [
            f"compose --env-file {env} -f releases/{CANDIDATE}/stack/compose.yaml config -q"
        ]
        assert result.stdout.endswith(
            "Invalid candidate Compose configuration: "
            "required variable FIRECRAWL_API_KEY is missing a value in .env\n"
        )
        assert "secret-value" not in result.stdout + result.stderr
    else:
        assert not calls.exists()


def test_historical_target_uses_current_main_deployment_helper(tmp_path):
    root = Path(__file__).parents[1]
    workflow = yaml.safe_load((root / ".github/workflows/deploy.yml").read_text())
    steps = workflow["jobs"]["deploy"]["steps"]
    select_target = next(step["run"] for step in steps if step.get("id") == "target")
    repository = tmp_path / "repository"
    repository.mkdir()
    environment = {
        **os.environ,
        "GIT_AUTHOR_NAME": "Fixture",
        "GIT_AUTHOR_EMAIL": "fixture@example.test",
        "GIT_COMMITTER_NAME": "Fixture",
        "GIT_COMMITTER_EMAIL": "fixture@example.test",
    }

    def git(*arguments):
        result = subprocess.run(
            ["git", *arguments],
            cwd=repository,
            env=environment,
            check=True,
            capture_output=True,
            text=True,
            timeout=3,
        )
        return result.stdout.strip()

    git("init", "--initial-branch=main")
    helper = repository / "scripts/deploy/deploy.sh"
    helper.parent.mkdir(parents=True)
    helper.write_text('python3 "releases/$SHA/apify_deploy.py" prepare\n')
    (repository / "deploy").mkdir()
    (repository / "deploy/schema-version").write_text("1\n")
    git("add", ".")
    git("commit", "-m", "historical deployment helper")
    historical = git("rev-parse", "HEAD")
    current_helper = (root / "scripts/deploy/deploy.sh").read_text()
    current_publisher = (root / "scripts/deploy/apify_worker.py").read_text()
    helper.write_text(current_helper)
    (repository / "scripts/deploy/apify_worker.py").write_text(current_publisher)
    git("add", ".")
    git("commit", "-m", "current deployment helper")
    git("update-ref", "refs/remotes/origin/main", "HEAD")
    runner = tmp_path / "runner"
    runner.mkdir()
    output = tmp_path / "output"
    subprocess.run(
        ["bash", "-e", "-o", "pipefail", "-c", select_target],
        cwd=repository,
        env={
            **environment,
            "INPUT_SHA": historical,
            "RUNNER_TEMP": str(runner),
            "GITHUB_OUTPUT": str(output),
        },
        check=True,
        capture_output=True,
        text=True,
        timeout=4,
    )
    assert git("rev-parse", "HEAD") == historical
    assert "apify_deploy.py" in helper.read_text()
    assert (runner / "tank-orchestrator/deploy.sh").read_text() == current_helper
    assert (runner / "tank-orchestrator/apify_worker.py").read_text() == current_publisher
    assert output.read_text() == f"sha={historical}\n"


@pytest.mark.parametrize(
    "kline_lag,sandbox,setting,doctor,failure",
    [
        ("2", "true", "true", "0", None),
        ("9999", "true", "true", "0", "no kline recorded for 9999s"),
        ("2", "false", "true", "1", "tank doctor: sandbox_clickhouse"),
        ("2", "true", "false", "1", None),
        ("2", "true", "true", "silent", "tank doctor: no answer"),
    ],
)
def test_verify_holds_in_every_capture_tier(tmp_path, kline_lag, sandbox, setting, doctor, failure):
    """Prints and flow bars exist only for hot tokens (02 §4.9); the post-deploy check needs only
    data every capture tier writes, so it passes with no hot token and fails on stale klines. Of the
    doctor's answer only the named checks count, whatever its exit code; no answer is a failure."""
    source = (Path(__file__).parents[1] / "scripts/deploy/deploy.sh").read_text()
    hook = """docker() {
  case "$1" in
    ps) echo capture-1 ;;
    inspect) case "$*" in *Health*) echo healthy ;; *StartedAt*) echo 2026-11-08T09:00:00Z ;; *) echo running ;; esac ;;
    exec)
      case "$*" in *' tank doctor')
        [ "$DOCTOR" != silent ] || return 1
        echo '{"checks": ['
        echo "{\\"check\\": \\"another_setting\\", \\"ok\\": $SETTING},"
        for name in database schema clickhouse clickhouse_schema capture sandbox sandbox_start sandbox_database; do
          echo "{\\"check\\": \\"$name\\", \\"ok\\": true},"
        done
        echo "{\\"check\\": \\"sandbox_clickhouse\\", \\"ok\\": $SANDBOX_CLICKHOUSE}]}"
        return "$DOCTOR" ;;
      esac
      sql=$(cat)
      printf '%s\\n' "$sql" >> queries
      case "$sql" in *klines_1m*) echo "$KLINE_LAG" ;; esac ;;
  esac
}
if verify 2026-11-08T09:38:15Z; then exit 0; else exit 1; fi
"""
    marker = "previous=$(cat deployed 2>/dev/null || true)"
    assert source.count(marker) == 1
    helpers(tmp_path)
    script = tmp_path / "deploy.sh"
    script.write_text(source.replace(marker, hook + marker))
    result = subprocess.run(
        ["bash", str(script), CANDIDATE],
        cwd=tmp_path,
        capture_output=True,
        text=True,
        timeout=4,
        env={
            **os.environ,
            "KLINE_LAG": kline_lag,
            "SANDBOX_CLICKHOUSE": sandbox,
            "SETTING": setting,
            "DOCTOR": doctor,
        },
    )
    failures = [line for line in result.stdout.splitlines() if line.startswith("FAIL ")]
    assert failures == ([f"FAIL {failure}"] if failure else []), result.stdout + result.stderr
    assert result.returncode == (1 if failure else 0)
    queries = (tmp_path / "queries").read_text()
    assert "mkt.trades" not in queries and "flow_bars_1m" not in queries


@pytest.mark.parametrize(
    "mode,expected_status,expected_rolls,expected_restore",
    [
        ("unchanged", 0, [CANDIDATE], None),
        ("published", 0, [CANDIDATE], None),
        ("published_not_verified", 1, [CANDIDATE, PREVIOUS], "OldBuild000000001"),
        ("unchanged_not_verified", 1, [CANDIDATE, PREVIOUS], None),
        ("publish_failed", 1, [], None),
        ("no_worker", 0, [CANDIDATE], None),
    ],
)
def test_deploy_publishes_a_changed_x_worker_first_and_restores_it_on_rollback(
    tmp_path, mode, expected_status, expected_rolls, expected_restore
):
    """A changed X worker is built and activated before Tank rolls; a failed build leaves Tank and
    the worker untouched, and a Tank rollback points the worker's direct tag back first."""
    source = (Path(__file__).parents[1] / "scripts/deploy/deploy.sh").read_text()
    stage_base(tmp_path)
    hook = """roll() { printf '%s\\n' "$1" >> roll-calls; printf 'roll %s\\n' "$1" >> order; return 0; }
verify() { [[ "$MODE" != *not_verified ]]; }
docker() { return 0; }
python3() {
  if [[ $1 == grafana.py ]]; then command python3 "$@"; return; fi
  printf '%s\\n' "$*" >> worker-calls
  printf '%s %s\\n' "$2" "$3" >> order
  case "$2" in
    publish)
      case "$MODE" in
        publish_failed) return 1 ;;
        unchanged*) echo "OldBuild000000001 OldBuild000000001" ;;
        *) echo "OldBuild000000001 NewBuild000000002" ;;
      esac ;;
  esac
  return 0
}
"""
    marker = "previous=$(cat deployed 2>/dev/null || true)"
    assert source.count(marker) == 1
    script = tmp_path / "deploy.sh"
    script.write_text(source.replace(marker, hook + marker))
    (tmp_path / "deployed").write_text(PREVIOUS + "\n")
    if mode != "no_worker":
        (tmp_path / "releases" / CANDIDATE / "stack/apify/x-reader").mkdir(parents=True)
    result = subprocess.run(
        ["bash", str(script), CANDIDATE],
        capture_output=True,
        text=True,
        timeout=4,
        env={**os.environ, "MODE": mode, "LIMIT": "0" if "not_verified" in mode else "30"},
    )
    assert result.returncode == expected_status, result.stdout + result.stderr
    roll_calls = tmp_path / "roll-calls"
    rolls = roll_calls.read_text().splitlines() if roll_calls.exists() else []
    assert rolls == expected_rolls
    worker_calls = tmp_path / "worker-calls"
    calls = worker_calls.read_text().splitlines() if worker_calls.exists() else []
    publish = f"apify_worker.py publish releases/{CANDIDATE}/stack/apify/x-reader {CANDIDATE}"
    publishes = [call for call in calls if " publish " in f" {call} "]
    assert publishes == ([] if mode == "no_worker" else [publish])
    restores = [call for call in calls if call.startswith("apify_worker.py restore")]
    assert restores == ([f"apify_worker.py restore {expected_restore}"] if expected_restore else [])
    expected_marker = CANDIDATE if expected_status == 0 else PREVIOUS
    assert (tmp_path / "deployed").read_text() == expected_marker + "\n"
    order = (tmp_path / "order").read_text().splitlines() if (tmp_path / "order").exists() else []
    if expected_restore:
        assert order.index(f"restore {expected_restore}") < order.index(f"roll {PREVIOUS}")
    if mode != "no_worker" and expected_rolls:
        assert order.index(f"publish releases/{CANDIDATE}/stack/apify/x-reader") < order.index(
            f"roll {CANDIDATE}"
        )


def test_a_slow_roll_leaves_the_whole_limit_to_the_checks(tmp_path):
    source = (Path(__file__).parents[1] / "scripts/deploy/deploy.sh").read_text()
    stage_base(tmp_path)
    (tmp_path / "now").write_text("1000\n")
    hook = """date() { if [ "$*" = +%s ]; then cat now; else command date "$@"; fi; }
roll() { echo 1500 > now; }
verify() { return 0; }
docker() { return 0; }
"""
    marker = "previous=$(cat deployed 2>/dev/null || true)"
    assert source.count(marker) == 1
    script = tmp_path / "deploy.sh"
    script.write_text(source.replace(marker, hook + marker))
    (tmp_path / "deployed").write_text(PREVIOUS + "\n")
    result = subprocess.run(
        ["bash", str(script), CANDIDATE],
        capture_output=True,
        text=True,
        timeout=4,
        env={**os.environ, "LIMIT": "480"},
    )
    assert result.returncode == 0, result.stdout + result.stderr
    assert (tmp_path / "deployed").read_text() == CANDIDATE + "\n"


UNIT = "etc/systemd/system/srv-tank\\x2ddeploy.mount"
DROPIN = "etc/systemd/system/tank-nexus-docker.service.d/50-production-storage.conf"
CHECK = "srv/tank-nexus/tools/check-production-storage"


@pytest.mark.parametrize(
    "mode,machine,expected_status,expected_rolls,expected_reloads,installed",
    [
        ("identical", "s274159", 0, [CANDIDATE], 0, "old"),
        ("changed", "s274159", 0, [CANDIDATE], 1, "new"),
        ("changed", "another-machine", 0, [CANDIDATE], 0, "old"),
        ("changed_not_verified", "s274159", 1, [CANDIDATE, PREVIOUS], 2, "old"),
        ("changed_reload_failed", "s274159", 1, [], 2, "old"),
        ("changed_unbound", "s274159", 1, [], 0, "old"),
        ("changed_not_moved", "s274159", 1, [], 2, "old"),
        ("absent", "s274159", 0, [CANDIDATE], 0, "old"),
        ("identical_noexec", "s274159", 0, [CANDIDATE], 0, "old"),
        ("changed_added", "s274159", 0, [CANDIDATE], 1, "new"),
        ("changed_added_not_verified", "s274159", 1, [CANDIDATE, PREVIOUS], 2, "old"),
    ],
)
def test_deploy_delivers_host_files_without_restarting_docker(
    tmp_path, mode, machine, expected_status, expected_rolls, expected_reloads, installed
):
    """Only changed files are replaced, only on their own host, before Tank changes, and systemd is only reloaded."""
    source = (Path(__file__).parents[1] / "scripts/deploy/deploy.sh").read_text()
    stage_base(tmp_path)

    def write(root, value):
        for name in (UNIT, DROPIN, CHECK):
            path = root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(f"BindsTo=live.mount\n{value}\n" if name == DROPIN else value)
            path.chmod(0o755 if name == CHECK else 0o644)

    host = tmp_path / "host"
    write(host, "old")
    write(tmp_path / "releases" / PREVIOUS / "stack/deploy/host", "old")
    if mode != "absent":
        value = "new" if mode.startswith("changed") else "old"
        write(tmp_path / "releases" / CANDIDATE / "stack/deploy/host", value)

    def state():
        stats = {name: (host / name).stat() for name in (UNIT, DROPIN, CHECK)}
        return {name: (stat.st_ino, stat.st_mtime_ns, stat.st_ctime_ns) for name, stat in stats.items()}

    added = "etc/systemd/system/added.mount"
    if "added" in mode:
        (tmp_path / "releases" / CANDIDATE / "stack/deploy/host" / added).write_text("added")
    if mode == "identical_noexec":
        (host / CHECK).chmod(0o600)
    before = state()
    hook = """roll() { printf '%s\\n' "$1" >> roll-calls; }
verify() { [[ "$MODE" != *not_verified ]]; }
docker() { return 0; }
hostname() { printf '%s\\n' "$FIXTURE_MACHINE"; }
systemctl() {
  printf '%s\\n' "$*" >> systemctl-calls
  case "$1" in
    is-active) [[ "$MODE" != *unbound ]] ;;
    *) [[ "$MODE" != *reload_failed ]] ;;
  esac
}
mv() {
  if [[ "$MODE" == *not_moved && $2 == */50-production-storage.conf.next ]]; then return 1; fi
  command mv "$@"
}
"""
    marker = "previous=$(cat deployed 2>/dev/null || true)"
    target = "target=/${file#"
    assert source.count(marker) == 1 and source.count(target) == 2
    script = tmp_path / "deploy.sh"
    script.write_text(source.replace(marker, hook + marker).replace(target, 'target="$HOST_ROOT"/${file#'))
    (tmp_path / "deployed").write_text(PREVIOUS + "\n")
    result = subprocess.run(
        ["bash", str(script), CANDIDATE],
        capture_output=True,
        text=True,
        timeout=4,
        env={
            **os.environ,
            "MODE": mode,
            "FIXTURE_MACHINE": machine,
            "HOST_ROOT": str(host),
            "LIMIT": "0" if "not_verified" in mode else "30",
        },
    )
    assert result.returncode == expected_status, result.stdout + result.stderr
    assert ("restore failed" in result.stdout) == (mode == "changed_reload_failed")
    rolls = tmp_path / "roll-calls"
    assert (rolls.read_text().splitlines() if rolls.exists() else []) == expected_rolls
    calls_file = tmp_path / "systemctl-calls"
    calls = calls_file.read_text().splitlines() if calls_file.exists() else []
    assert calls.count("daemon-reload") == expected_reloads
    assert set(calls) <= {"daemon-reload", "is-active --quiet live.mount"}
    assert (host / DROPIN).read_text() == f"BindsTo=live.mount\n{installed}\n"
    assert (host / CHECK).read_text() == (host / UNIT).read_text() == installed
    assert os.access(host / CHECK, os.X_OK)
    assert (host / added).exists() == (mode == "changed_added")
    if expected_status == 0 and expected_reloads:
        assert (host / f"{UNIT}.previous").read_text() == "old"
    elif mode == "identical_noexec":
        assert (host / f"{CHECK}.previous").exists() and state()[UNIT] == before[UNIT]
    elif expected_reloads:
        assert not [*host.rglob("*.previous"), *host.rglob("*.next")]
    else:
        assert state() == before
        assert not [*host.rglob("*.previous"), *host.rglob("*.next")]


@pytest.mark.parametrize(
    "present,sysctl_status,expected_status,expected_rolls,installed",
    [(False, 0, 0, [CANDIDATE], True), (True, 0, 0, [CANDIDATE], True), (False, 1, 1, [], False)],
)
def test_deploy_applies_a_new_kernel_setting_once(
    tmp_path, present, sysctl_status, expected_status, expected_rolls, installed
):
    source = (Path(__file__).parents[1] / "scripts/deploy/deploy.sh").read_text()
    stage_base(tmp_path)
    name = "etc/sysctl.d/90-tank-panic.conf"
    host = tmp_path / "host"
    for root in [tmp_path / "releases" / CANDIDATE / "stack/deploy/host", *([host] if present else [])]:
        (root / name).parent.mkdir(parents=True)
        (root / name).write_text("kernel.panic = 10\n")
        (root / name).chmod(0o644)
    hook = """roll() { printf '%s\\n' "$1" >> roll-calls; }
verify() { return 0; }
docker() { return 0; }
hostname() { echo s274159; }
systemctl() { return 1; }
sysctl() { printf '%s\\n' "$*" >> sysctl-calls; return "$SYSCTL_STATUS"; }
"""
    marker = "previous=$(cat deployed 2>/dev/null || true)"
    script = tmp_path / "deploy.sh"
    script.write_text(
        source.replace(marker, hook + marker).replace("target=/${file#", 'target="$HOST_ROOT"/${file#')
    )
    (tmp_path / "deployed").write_text(PREVIOUS + "\n")
    result = subprocess.run(
        ["bash", str(script), CANDIDATE],
        capture_output=True,
        text=True,
        timeout=4,
        env={**os.environ, "HOST_ROOT": str(host), "SYSCTL_STATUS": str(sysctl_status), "LIMIT": "30"},
    )
    assert result.returncode == expected_status, result.stdout + result.stderr
    calls = tmp_path / "sysctl-calls"
    assert (calls.read_text() if calls.exists() else "") == ("" if present else f"-q -p {host / name}\n")
    rolls = tmp_path / "roll-calls"
    assert (rolls.read_text().splitlines() if rolls.exists() else []) == expected_rolls
    assert (host / name).exists() == installed


@pytest.mark.parametrize(
    "mode,expected_status,verified",
    [
        ("pipe", 141, False),
        ("hangup", 129, False),
        ("failed", 1, False),
        ("publish_pipe", 141, False),
        ("publish_hangup", 129, False),
        ("publish_terminated", 143, False),
        ("verified_pipe", 0, True),
        ("verified_signals", 0, True),
    ],
)
def test_lost_connection_recovers_like_a_failure_and_keeps_a_verified_deploy(
    tmp_path, mode, expected_status, verified
):
    """Nobody reads the output any more: host files, the X worker and Tank still return to the previous
    commit, although the recovery and its helpers write to it, unless the deploy was already verified."""
    source = (Path(__file__).parents[1] / "scripts/deploy/deploy.sh").read_text()
    stage_base(tmp_path)
    host = tmp_path / "host"
    for root, value in ((host, "old"), (tmp_path / "releases" / CANDIDATE / "stack/deploy/host", "new")):
        (root / CHECK).parent.mkdir(parents=True)
        (root / CHECK).write_text(value)
        (root / CHECK).chmod(0o755)
    publishing = mode.startswith("publish_")
    if publishing:
        (tmp_path / "releases" / CANDIDATE / "stack/apify/x-reader").mkdir(parents=True)
        (tmp_path / ".env").write_text("APIFY_API_TOKEN=fixture\n")
        publisher = (Path(__file__).parents[1] / "scripts/deploy/apify_worker.py").read_text()
        guard = 'if __name__ == "__main__":'
        assert publisher.count(guard) == 1
        fake = """import os
import signal


class Worker:
    def __init__(self, api):
        pass

    def tag(self, build_id):
        Path("direct").write_text(build_id)

    def publish(self, root, sha):
        self.tag("NewBuild000000002")
        Path("waiting").touch()
        while not Path("lost").exists():
            time.sleep(0.02)
        signals = {"publish_hangup": signal.SIGHUP, "publish_terminated": signal.SIGTERM}
        if os.environ["MODE"] in signals:
            os.kill(int(os.environ["DEPLOY_PID"]), signals[os.environ["MODE"]])
        return "OldBuild000000001", "NewBuild000000002"


"""
        (tmp_path / "apify_worker.py").write_text(publisher.replace(guard, fake + guard))
    hook = """export DEPLOY_PID=$$
lose_connection() {
  touch waiting
  while [ ! -e lost ]; do sleep 0.02; done
}
roll() {
  if [ "$1" = "$CANDIDATE" ]; then
    case "$MODE" in
      pipe) lose_connection; echo "candidate" ;;
      hangup) lose_connection; kill -HUP $$ ;;
      failed) return 1 ;;
    esac
    return 0
  fi
  if [ "$MODE" = failed ]; then lose_connection; fi
  command python3 -c 'import sys; print("helper", flush=True); print("helper", file=sys.stderr, flush=True)' || return 1
  env echo helper || return 1
  printf '%s\n' "$1" >> rolled-back
}
verify() { if [ "$MODE" = verified_pipe ]; then lose_connection; fi; }
docker() {
  if [ "$MODE $1" = "verified_signals image" ]; then lose_connection; kill -HUP $$; kill -TERM $$; fi
}
hostname() { echo s274159; }
systemctl() { return 0; }
"""
    marker = "previous=$(cat deployed 2>/dev/null || true)"
    target = "target=/${file#"
    assert source.count(marker) == 1 and source.count(target) == 2
    script = tmp_path / "deploy.sh"
    script.write_text(source.replace(marker, hook + marker).replace(target, 'target="$HOST_ROOT"/${file#'))
    (tmp_path / "deployed").write_text(PREVIOUS + "\n")
    with subprocess.Popen(
        ["bash", str(script), CANDIDATE],
        stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        env={**os.environ, "MODE": mode, "CANDIDATE": CANDIDATE, "HOST_ROOT": str(host), "LIMIT": "30"},
    ) as process:
        assert process.stdout is not None
        deadline = time.monotonic() + 4
        while not (tmp_path / "waiting").exists() and time.monotonic() < deadline:
            time.sleep(0.02)
        process.stdout.close()
        (tmp_path / "lost").touch()
        try:
            status = process.wait(timeout=4)
        finally:
            process.kill()
    assert status == expected_status
    assert (tmp_path / "deployed").read_text() == (CANDIDATE if verified else PREVIOUS) + "\n"
    assert (host / CHECK).read_text() == ("new" if verified else "old")
    rolled_back = tmp_path / "rolled-back"
    assert (rolled_back.read_text() if rolled_back.exists() else None) == (
        None if verified or publishing else PREVIOUS + "\n"
    )
    if publishing:
        assert (tmp_path / "direct").read_text() == "OldBuild000000001"
