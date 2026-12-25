import os
import shutil
import subprocess
import sys
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[1]
HOST = "grafana.192-0-2-1.sslip.io"
NEW = "a" * 40
OLD = "b" * 40


@pytest.mark.parametrize(
    ("site", "old_shared", "new_shared"),
    [
        (True, False, True),
        (True, True, True),
        (False, False, True),
        (False, True, False),
        (False, False, False),
    ],
)
def test_rollout_selects_the_ingress_and_recovers_the_previous_release(
    tmp_path, site, old_shared, new_shared
):
    stack = tmp_path / "releases" / NEW / "stack"
    old = tmp_path / "releases" / OLD / "stack"
    for release in (stack, old):
        (release / "deploy/grafana").mkdir(parents=True)
        (release / "compose.grafana.yaml").touch()
        (release / "deploy/schema-version").write_text("1\n")
        (release / "deploy/grafana/production-version").write_text("1\n")
    shared = stack / "deploy/grafana/nginx"
    if new_shared:
        shared.mkdir()
        (shared / "compose.yaml").touch()
    if old_shared:
        (old / "deploy/grafana/nginx").mkdir()
        (old / "deploy/grafana/nginx/compose.yaml").touch()
    (tmp_path / "deployed").write_text(OLD + "\n")
    script = (ROOT / "scripts/deploy/deploy.sh").read_text()
    hooks = """docker() {
  case "$1" in
    compose)
      printf '%s %s\\n' "$TANK_VERSION" "$*" >> calls
      case "$*" in *'/nginx/compose.yaml port grafana 3000') echo 127.0.0.2:983 ;; *' port grafana 3000') echo 127.0.0.1:13000 ;; esac ;;
    ps) : ;;
    exec) echo 1 ;;
    *) return 1 ;;
  esac
}
python3() { [[ $1 == grafana.py ]]; }
curl() {
  [[ $FIXTURE_TLS == up ]] || return 1
  case "${!#}" in */login) printf '200' ;; */api/dashboards/uid/*) printf '401' ;; *) return 1 ;; esac
}
content() { return 0; }
healthy() { return 0; }
migrate() { return 0; }
roll_capture() { return 0; }
withdraw_ahead() { return 0; }
verify() { return 1; }
"""
    marker = "previous=$(cat deployed 2>/dev/null || true)"
    enabled = tmp_path / "sites-enabled"
    if site:
        enabled.mkdir()
        (enabled / "zzzz-tank-grafana").write_text(f"server_name {HOST};\n")
    script = script.replace(marker, hooks + marker).replace("/etc/nginx/sites-available", str(enabled))
    (tmp_path / "deploy.sh").write_text(script)
    shutil.copyfile(ROOT / "scripts/deploy/schema.sh", tmp_path / "schema.sh")
    result = subprocess.run(
        ["bash", "deploy.sh", NEW],
        cwd=tmp_path,
        env={
            **os.environ,
            "LIMIT": "0",
            "FIXTURE_TLS": "down" if old_shared else "up",
        },
        capture_output=True,
        text=True,
        timeout=4,
    )
    if not site and (new_shared or old_shared):
        assert result.returncode == 1 and "Provision the Nexus" in result.stdout
        assert not (tmp_path / "calls").exists()
        return
    assert result.returncode == 1 and f"rolled back to {OLD}" in result.stdout, result.stdout + result.stderr
    assert ("Grafana restored locally; shared HTTPS is unavailable" in result.stdout) == old_shared
    calls = (tmp_path / "calls").read_text().splitlines()
    for sha in (NEW, OLD):
        rows = [line for line in calls if line.startswith(sha)]
        assert any(" up " in row and row.endswith(" grafana") for row in rows)
        assert all(("/nginx/compose.yaml" in row) == (site and (sha == NEW or old_shared)) for row in rows)


@pytest.mark.integration
def test_shared_nginx_certificate_viewer_and_rollback():
    subprocess.run([sys.executable, ROOT / "tests/grafana/shared-nginx/edge-run.py"], check=True, timeout=280)
