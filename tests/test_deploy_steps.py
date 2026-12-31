import json
import os
import shutil
import subprocess
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[1]
OLD, NEW = "a" * 40, "c" * 40
DOCKER = r"""#!/usr/bin/python3 -IS
import json, os, re, signal, sys
from pathlib import Path

host = Path(os.environ["HOST"])
words = sys.argv[1:]
text = " ".join(words)
if not sys.stdin.isatty() and words[0] not in ("ps", "inspect", "image", "stop", "rm"):
    sys.stdin.read()
up = host / "up"
running = json.loads(up.read_text()) if up.exists() else []


def note(entry):
    with (host / "calls").open("a") as calls:
        calls.write(entry + "\n")
    if re.search(os.environ.get("INTERRUPT") or "^$", entry):
        os.kill(int((host / "pid").read_text()), signal.SIGTERM)
    if entry.split(" ", 1)[1:] and re.search(os.environ.get("BREAK") or "^$", entry):
        sys.exit(1)


def service_of(container):
    return re.fullmatch(r"tank-(.+)-\d+", container)[1]


def keep():
    up.write_text(json.dumps(running))


if words[0] == "compose":
    release = {"a": "old", "c": "new"}[os.environ["TANK_VERSION"][0]]
    if " run " in f" {text} ":
        command = text.split(" -T tank ", 1)[1]
        note(f"{release} {command}")
        if command.startswith("tank db script"):
            (host / "schema").write_text(release)
            if release == "new":
                (host / "functions").touch()
            print("INSERT INTO tank.schema_migrations (version) VALUES ('0001_baseline');")
    elif " up " in f" {text} ":
        service = words[-1]
        note(f"{release} up {service}")
        if service == "tank-capture" or service not in map(service_of, running):
            running.append(f"tank-{service}-{len((host / 'calls').read_text().splitlines())}")
        keep()
    elif " config --format" in text:
        print(json.dumps({"services": {words[-1]: {"image": "x:1"}}}))
elif words[0] == "ps" and "status=exited" in text:
    left = host / "stopped"
    print(left.read_text() if left.exists() and "service=tank-capture" in text else "")
elif words[0] == "ps":
    found = re.search(r"service=([a-z-]+)", text)
    print(*(name for name in running if found and service_of(name) == found[1]), sep="\n")
elif words[0] == "inspect":
    print({True: "2026-01-01T00:00:00Z"}.get("StartedAt" in text, "healthy" if "Health" in text else "running"))
elif words[0] in ("stop", "rm"):
    if words[1:] == ["left-over"]:
        note("rm left-over")
    for name in words[1:]:
        if name in running and words[0] == "stop":
            note(f"stop {service_of(name)}")
            running.remove(name)
            keep()
elif words[0] == "exec":
    if "20-tank-owner.sql" in text:
        note("sql owner role")
    elif "to_regprocedure" in text:
        print("t" if (host / "functions").exists() else "f")
    elif "0003_one_decision" in text:
        known, unknown = re.search(r"THEN '(\w+)' ELSE '(\w+)'", text).groups()
        print(known if (host / "schema").read_text() == "new" else unknown)
    elif converted := re.search(r"SET ROLE tank_owner -c SELECT tank\.(\w+)\(\)", text):
        note(f"sql {converted[1]}")
"""


@pytest.fixture
def host(tmp_path):
    shutil.copyfile(ROOT / "scripts/deploy/schema.sh", tmp_path / "schema.sh")
    marker = "previous=$(cat deployed 2>/dev/null || true)"
    source = (ROOT / "scripts/deploy/deploy.sh").read_text()
    hook = 'verify() { [ "$TANK_VERIFY" = yes ]; }\necho $$ > pid\n'
    (tmp_path / "deploy.sh").write_text(source.replace(marker, hook + marker))
    (tmp_path / "grafana.py").write_text("")
    (tmp_path / ".env").touch(mode=0o600)
    for sha in (OLD, NEW):
        stack = tmp_path / "releases" / sha / "stack"
        (stack / "deploy").mkdir(parents=True)
        (stack / "compose.yaml").touch()
        (stack / "deploy/schema-version").write_text("1\n")
    commands = tmp_path / "bin"
    commands.mkdir()
    (commands / "docker").write_text(DOCKER)
    (commands / "sleep").write_text("#!/bin/sh\n")
    for file in commands.iterdir():
        file.chmod(0o755)
    (tmp_path / "deployed").write_text(OLD + "\n")
    (tmp_path / "up").write_text(
        json.dumps([f"tank-{name}-1" for name in ("postgres", "clickhouse", "tank-capture", "tank")])
    )
    return tmp_path


def deploy(host, sha, *, verify=True, broken="", interrupt=""):
    (host / "calls").unlink(missing_ok=True)
    result = subprocess.run(
        ["bash", host / "deploy.sh", sha],
        capture_output=True,
        text=True,
        timeout=60,
        env={
            **os.environ,
            "PATH": f"{host / 'bin'}:{os.environ['PATH']}",
            "HOST": str(host),
            "TANK_VERIFY": "yes" if verify else "no",
            "LIMIT": "30" if verify else "0",
            "BREAK": broken,
            "INTERRUPT": interrupt,
        },
    )
    calls = host / "calls"
    return result, calls.read_text().splitlines() if calls.exists() else []


def steps(release, *, converted=True):
    function = {"new": "take_over", "old": "hand_back"}[release]
    return [
        f"{release} up postgres",
        f"{release} up clickhouse",
        "sql owner role",
        f"{release} tank db script",
        f"{release} tank db script --applied ",
        f"{release} tank db clickhouse",
        f"{release} up tank-capture",
        "stop tank-capture",
        *(["stop tank", f"sql {function}"] if converted else []),
        f"{release} up tank",
    ]


def test_a_release_migrates_before_capture_starts(host):
    result, calls = deploy(host, NEW)
    assert result.returncode == 0 and f"VERIFIED {NEW}" in result.stdout, result.stdout + result.stderr
    assert calls == steps("new")
    assert (host / "deployed").read_text() == NEW + "\n"


def test_failed_checks_bring_the_previous_release_back(host):
    result, calls = deploy(host, NEW, verify=False)
    assert result.returncode == 1 and f"rolled back to {OLD}" in result.stdout, result.stdout + result.stderr
    assert calls == [*steps("new"), *steps("old")]
    assert (host / "deployed").read_text() == OLD + "\n"


@pytest.mark.parametrize(
    "broken",
    [
        "new up postgres",
        "new tank db script",
        "new tank db clickhouse",
        "new up tank-capture",
        "new up tank$",
    ],
)
def test_a_failed_step_brings_the_previous_release_back(host, broken):
    result, calls = deploy(host, NEW, broken=broken)
    assert result.returncode == 1 and f"rolled back to {OLD}" in result.stdout, result.stdout + result.stderr
    assert calls[-1] == "old up tank"
    assert (host / "deployed").read_text() == OLD + "\n"


@pytest.mark.parametrize("step", ["new tank db clickhouse", "new up tank-capture", "new up tank$"])
def test_an_interrupted_deploy_returns_to_the_previous_release(host, step):
    result, calls = deploy(host, NEW, interrupt=step)
    assert result.returncode == 143 and f"rolled back to {OLD}" in result.stdout, (
        result.stdout + result.stderr
    )
    assert calls[-1] == "old up tank" and (host / "deployed").read_text() == OLD + "\n"


def newer_release_runs(host):
    (host / "deployed").write_text(NEW + "\n")
    (host / "functions").touch()


def test_going_back_by_hand_converts_the_rows_for_the_older_release(host):
    newer_release_runs(host)
    result, calls = deploy(host, OLD)
    assert result.returncode == 0 and "are converted: hand_back" in result.stdout, (
        result.stdout + result.stderr
    )
    assert calls == steps("old")


def test_nothing_is_converted_in_a_database_without_the_functions(host):
    result, calls = deploy(host, OLD)
    assert result.returncode == 0, result.stdout + result.stderr
    assert calls == steps("old", converted=False)


def test_a_release_does_not_start_on_rows_that_could_not_be_converted(host):
    result, calls = deploy(host, NEW, broken="take_over")
    assert result.returncode == 1 and f"rolled back to {OLD}" in result.stdout, result.stdout + result.stderr
    assert "new up tank" not in calls and calls[-2:] == ["sql hand_back", "old up tank"]


def test_an_older_release_does_not_start_on_rows_that_could_not_be_handed_back(host):
    newer_release_runs(host)
    result, calls = deploy(host, OLD, broken="hand_back")
    assert result.returncode == 1 and f"rolled back to {NEW}" in result.stdout, result.stdout + result.stderr
    assert "old up tank" not in calls and calls[-2:] == ["sql take_over", "new up tank"]


def test_a_stopped_capture_of_an_interrupted_deploy_goes_before_the_new_one_starts(host):
    (host / "stopped").write_text("left-over\n")
    result, calls = deploy(host, NEW)
    assert result.returncode == 0, result.stdout + result.stderr
    assert "rm left-over" in calls and calls.index("rm left-over") < calls.index("new up tank-capture")


@pytest.mark.parametrize("foreign", [OLD, NEW])
def test_only_go_releases_are_deployed_or_returned_to(host, foreign):
    (host / "releases" / foreign / "stack/deploy/schema-version").unlink()
    result, calls = deploy(host, NEW)
    assert result.returncode == 1 and calls == [], result.stdout + result.stderr
    assert f"{foreign} has no deploy/schema-version: it is not a Go release of Tank" in result.stdout
    assert (host / "deployed").read_text() == OLD + "\n"


def test_an_unknown_schema_version_is_refused_before_any_change(host):
    (host / "releases" / NEW / "stack/deploy/schema-version").write_text("2\n")
    result, calls = deploy(host, NEW)
    assert result.returncode == 1 and "Unsupported schema version" in result.stdout and calls == []


@pytest.mark.parametrize("verify", [True, False])
def test_files_that_earlier_releases_left_on_the_host_change_nothing(host, verify):
    left = {
        "new-schema": OLD + "\n",
        "cutover.json": '{"released_at": "now"}',
        "cutover.sh": "exit 1\n",
        f"releases/{OLD}/stack/tools/openma_export/export.py": "export",
        f"releases/{OLD}/stack/deploy/grafana/https/Caddyfile": "caddy",
        f"releases/{OLD}/stack/deploy/grafana/https/compose.yaml": "services: {}\n",
    }
    for name, text in left.items():
        (host / name).parent.mkdir(parents=True, exist_ok=True)
        (host / name).write_text(text)
    result, calls = deploy(host, NEW, verify=verify)
    assert result.returncode == (0 if verify else 1), result.stdout + result.stderr
    assert calls == (steps("new") if verify else [*steps("new"), *steps("old")])
    assert {name: (host / name).read_text() for name in left} == left
