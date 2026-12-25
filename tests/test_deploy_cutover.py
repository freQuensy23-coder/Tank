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
piped = "" if sys.stdin.isatty() or words[0] in ("ps", "inspect", "image", "stop", "rm") else sys.stdin.read()
up = host / "up"
running = json.loads(up.read_text()) if up.exists() else []


def note(entry):
    with (host / "calls").open("a") as calls:
        calls.write(entry + "\n")
    if re.search(os.environ.get("INTERRUPT") or "^$", entry):
        os.kill(int((host / "pid").read_text()), signal.SIGTERM)
    if entry.split(" ", 1)[1:] and re.search(os.environ.get("BREAK") or "^$", entry):
        sys.exit(1)


def keep():
    up.write_text(json.dumps(running))


if words[0] == "compose":
    release = {"a": "old", "c": "new"}[os.environ["TANK_VERSION"][0]]
    if " run " in f" {text} ":
        command = text.split(" -T tank ", 1)[1]
        if "cat /data/cutover.json" in command:
            state = host / "cutover.json"
            print(state.read_text() if state.exists() else "")
        elif command.startswith("sh -c"):
            note(f"{release} export {'from the file' if piped == 'export' else 'from nothing'}")
        else:
            note(f"{release} {command}")
            if command.startswith("tank db script"):
                print("INSERT INTO tank.schema_migrations (version) VALUES ('0001_baseline');")
            if command.endswith("--revert"):
                print(json.dumps({"database": "mkt", "restored": [], "set_aside": "mkt_new_1", "moved": []}, indent=1))
            if command.startswith("tank cutover back"):
                (host / "cutover.json").write_text('{"returned": {}}')
    elif " up " in f" {text} ":
        service = words[-1]
        held = "hold" if "--hold" in piped else ""
        note(f"{release} up {service} {held}".strip())
        running = [name for name in running if name != service] + [service]
        keep()
        if service == "tank" and release == "new" and not held:
            (host / "cutover.json").write_text('{"released_at": "now"}')
    elif " config --format" in text:
        print(json.dumps({"services": {words[-1]: {"image": "x:1"}}}))
elif words[0] == "ps" and "status=exited" in text:
    left = host / "stopped"
    print(left.read_text() if left.exists() and "service=tank-capture" in text else "")
elif words[0] == "ps":
    found = re.search(r"service=([a-z-]+)", text)
    if found and found[1] in running:
        print(f"tank-{found[1]}-1")
elif words[0] == "inspect":
    print({True: "2026-01-01T00:00:00Z"}.get("StartedAt" in text, "healthy" if "Health" in text else "running"))
elif words[0] in ("stop", "rm"):
    if words[1:] == ["left-over"]:
        note("rm left-over")
    for name in words[1:]:
        service = name.removeprefix("tank-").removesuffix("-1")
        if service in running and words[0] == "stop":
            note(f"stop {service}")
            running.remove(service)
            keep()
elif words[0] == "exec":
    if "20-tank-owner.sql" in text:
        note("sql owner role")
    elif "DROP SCHEMA" in piped:
        note(f"sql empty {words[words.index('-d') + 1]}")
    elif "ALTER USER" in piped:
        note("sql agent host")
    elif "DROP DATABASE" in piped:
        note(f"sql {piped.strip()}")
    elif "tank.watches" in piped:
        note("sql withdraw the work of a newer release")
    elif "to_regclass" in text:
        print("t" if (host / "ahead").exists() else "f")
    elif "count(*)" in text:
        print((host / "ahead").read_text() if "schema_migrations_ahead" in text else "0")
"""


@pytest.fixture
def host(tmp_path):
    for name in ("schema.sh", "cutover.sh"):
        shutil.copyfile(ROOT / "scripts/deploy" / name, tmp_path / name)
    marker = "previous=$(cat deployed 2>/dev/null || true)"
    source = (ROOT / "scripts/deploy/deploy.sh").read_text()
    hook = 'verify() { [ "$VERIFY" = yes ]; }\nnsenter() { :; }\ncurl() { :; }\necho $$ > pid\n'
    (tmp_path / "deploy.sh").write_text(source.replace(marker, hook + marker))
    (tmp_path / "grafana.py").write_text("")
    (tmp_path / ".env").touch(mode=0o600)
    for sha in (OLD, NEW):
        stack = tmp_path / "releases" / sha / "stack"
        stack.mkdir(parents=True)
        (stack / "compose.yaml").touch()
    for name, text in {
        "deploy/schema-version": "1\n",
        "tools/openma_export/export.py": "export",
        "deploy/cutover-chats": "alpha=-1\nbeta=-2\n",
    }.items():
        file = tmp_path / "releases" / NEW / "stack" / name
        file.parent.mkdir(parents=True, exist_ok=True)
        file.write_text(text)
    commands = tmp_path / "bin"
    commands.mkdir()
    (commands / "docker").write_text(DOCKER)
    (commands / "sleep").write_text("#!/bin/sh\n")
    for file in commands.iterdir():
        file.chmod(0o755)
    (tmp_path / "deployed").write_text(OLD + "\n")
    (tmp_path / "up").write_text(json.dumps(["postgres", "clickhouse", "openma", "tank-capture", "tank"]))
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
            "VERIFY": "yes" if verify else "no",
            "LIMIT": "30" if verify else "0",
            "BREAK": broken,
            "INTERRUPT": interrupt,
        },
    )
    calls = host / "calls"
    return result, calls.read_text().splitlines() if calls.exists() else []


CHATS = " --chat alpha=-1 --chat beta=-2"
CONVERSION = [
    "stop tank",
    "old export from the file",
    "stop tank-capture",
    "stop openma",
    "new up postgres",
    "new up clickhouse",
    "sql owner role",
    "new tank cutover check" + CHATS,
    "new tank db script",
    "sql empty tank",
    "new tank db script",
    "sql empty tank_replay",
    "new tank cutover ch",
    "sql agent host",
    "new tank cutover pg" + CHATS,
    "new tank sessions import --from /data/openma-export --apply" + CHATS,
    "new tank cutover verify" + CHATS,
    "new up tank-capture",
    "new up tank hold",
]
OLD_SERVICES = [f"old up {name}" for name in ("postgres", "clickhouse", "openma", "tank-capture", "tank")]


def test_the_change_to_the_new_schema_keeps_the_order_of_the_contract(host):
    result, calls = deploy(host, NEW)
    assert result.returncode == 0, result.stdout + result.stderr
    assert calls == [*CONVERSION, "new up tank"]
    assert (host / "deployed").read_text() == NEW + "\n"
    assert (host / "new-schema").read_text() == NEW + "\n"


def test_failed_checks_in_hold_bring_the_old_tables_and_the_old_release_back(host):
    result, calls = deploy(host, NEW, verify=False)
    assert result.returncode == 1 and f"rolled back to {OLD}" in result.stdout, result.stdout + result.stderr
    back = [
        "stop tank",
        "stop tank-capture",
        "new up postgres",
        "new up clickhouse",
        "new tank cutover ch --revert",
        "sql DROP DATABASE mkt_new_1 SYNC",
    ]
    assert calls == [*CONVERSION, *back, *OLD_SERVICES]
    assert not (host / "new-schema").exists() and (host / "deployed").read_text() == OLD + "\n"


@pytest.mark.parametrize("broken", ["new tank cutover check", "sql empty tank_replay"])
def test_a_failure_before_the_first_change_starts_the_old_release_and_reverts_nothing(host, broken):
    result, calls = deploy(host, NEW, broken=broken)
    assert result.returncode == 1 and f"rolled back to {OLD}" in result.stdout, result.stdout + result.stderr
    assert not any("--revert" in call or "cutover back" in call for call in calls)
    assert calls[-5:] == OLD_SERVICES


@pytest.mark.parametrize(
    "broken", ["new tank cutover ch$", "new tank cutover pg", "new tank sessions", "new tank cutover verify"]
)
def test_a_failed_conversion_is_reverted(host, broken):
    result, calls = deploy(host, NEW, broken=broken)
    assert result.returncode == 1 and f"rolled back to {OLD}" in result.stdout, result.stdout + result.stderr
    assert "new tank cutover ch --revert" in calls and not any("cutover back" in call for call in calls)
    assert calls[-5:] == OLD_SERVICES and not (host / "new-schema").exists()


@pytest.mark.parametrize("step", ["new tank cutover ch$", "new tank sessions", "new up tank hold"])
def test_a_deploy_stopped_before_the_release_returns_to_the_old_release(host, step):
    result, calls = deploy(host, NEW, interrupt=step)
    assert result.returncode == 143 and f"rolled back to {OLD}" in result.stdout, (
        result.stdout + result.stderr
    )
    assert "new up tank" not in calls and "new tank cutover ch --revert" in calls
    assert calls[-5:] == OLD_SERVICES and not (host / "new-schema").exists()


def test_a_release_that_has_begun_is_not_taken_back_by_a_signal(host):
    result, calls = deploy(host, NEW, interrupt="new up tank$")
    assert result.returncode == 0 and f"VERIFIED {NEW}" in result.stdout, result.stdout + result.stderr
    assert calls == [*CONVERSION, "new up tank"]
    assert (host / "deployed").read_text() == NEW + "\n"


def test_a_deploy_that_died_in_the_conversion_starts_again_from_the_old_release(host):
    (host / "new-schema").write_text(NEW + "\n")
    result, calls = deploy(host, NEW)
    assert result.returncode == 0, result.stdout + result.stderr
    revert = calls.index("new tank cutover ch --revert")
    assert calls[revert + 1 : revert + 7] == ["sql DROP DATABASE mkt_new_1 SYNC", *OLD_SERVICES]
    assert calls[revert + 7 :] == [*CONVERSION, "new up tank"]


def test_the_way_back_settles_the_work_of_the_new_release(host):
    assert deploy(host, NEW)[0].returncode == 0
    result, calls = deploy(host, OLD)
    assert result.returncode == 0, result.stdout + result.stderr
    assert calls == [
        "stop tank",
        "stop tank-capture",
        "new up postgres",
        "new up clickhouse",
        "new tank cutover ch --revert",
        "new tank cutover back" + CHATS,
        *OLD_SERVICES,
    ]
    assert not (host / "new-schema").exists() and (host / "deployed").read_text() == OLD + "\n"


def test_an_interrupted_way_back_can_only_go_on(host):
    assert deploy(host, NEW)[0].returncode == 0
    result, _ = deploy(host, OLD, broken="cutover back")
    assert result.returncode == 1 and "A way back is not finished" in result.stdout, result.stdout
    assert (host / "new-schema").read_text() == f"{NEW} back\n"
    result, calls = deploy(host, OLD)
    assert result.returncode == 0 and "new tank cutover back" + CHATS in calls, result.stdout


def test_a_way_back_that_died_after_its_last_command_can_go_on(host):
    assert deploy(host, NEW)[0].returncode == 0
    (host / "new-schema").write_text(NEW + " back\n")
    (host / "cutover.json").write_text('{"returned": {}}')
    result, calls = deploy(host, OLD)
    assert result.returncode == 0 and "new tank cutover back" + CHATS in calls, result.stdout + result.stderr
    assert not (host / "new-schema").exists() and calls[-5:] == OLD_SERVICES


def test_the_next_release_migrates_before_capture_starts(host):
    assert deploy(host, NEW)[0].returncode == 0
    result, calls = deploy(host, NEW)
    assert result.returncode == 0, result.stdout + result.stderr
    assert calls == [
        "new up postgres",
        "new up clickhouse",
        "sql owner role",
        "new tank db script",
        "new tank db script --applied ",
        "new tank db clickhouse",
        "new up tank-capture",
        "stop tank-capture",
        "new up tank",
    ]


@pytest.mark.parametrize("ahead", ["1", "0"])
def test_a_rollback_withdraws_the_work_of_the_newer_release_between_the_two(host, ahead):
    assert deploy(host, NEW)[0].returncode == 0
    (host / "ahead").write_text(ahead)
    result, calls = deploy(host, NEW)
    assert result.returncode == 0, result.stdout + result.stderr
    withdrawn = ["stop tank", "sql withdraw the work of a newer release"] if ahead == "1" else []
    assert calls[-3 - len(withdrawn) :] == [
        "new up tank-capture",
        "stop tank-capture",
        *withdrawn,
        "new up tank",
    ]


def test_a_rollback_whose_withdrawal_fails_starts_no_older_release(host):
    assert deploy(host, NEW)[0].returncode == 0
    (host / "ahead").write_text("1")
    result, calls = deploy(host, NEW, broken="withdraw")
    assert result.returncode == 1 and "new up tank" not in calls, result.stdout + result.stderr


def test_a_stopped_capture_of_an_interrupted_deploy_goes_before_the_new_one_starts(host):
    assert deploy(host, NEW)[0].returncode == 0
    (host / "stopped").write_text("left-over\n")
    result, calls = deploy(host, NEW)
    assert result.returncode == 0, result.stdout + result.stderr
    assert "rm left-over" in calls and calls.index("rm left-over") < calls.index("new up tank-capture")


def test_a_new_release_without_its_export_program_is_refused_before_any_change(host):
    (host / "releases" / NEW / "stack/tools/openma_export/export.py").unlink()
    result, calls = deploy(host, NEW)
    assert result.returncode == 1 and "Unsupported schema version" in result.stdout and calls == []
