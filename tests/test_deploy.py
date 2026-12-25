import re
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


def test_postgres_image_hba_confines_every_role_to_its_compose_address():
    rules = (ROOT / "deploy/postgres/pg_hba.conf").read_text().splitlines()
    assert rules[:2] == ["local all postgres peer", "local all all reject"]
    assert "host tank,tank_replay tank 172.30.60.0/24 scram-sha-256" in rules
    assert "host tank tank_agent 172.30.61.0/24 scram-sha-256" in rules
    assert "host tank_replay tank_replay_agent 172.30.62.0/24 scram-sha-256" in rules
    assert sum("agent" in rule for rule in rules) == 2
    assert not any("172.30.61." in rule and "tank_agent" not in rule for rule in rules)
    assert not any("172.30.62." in rule and "tank_replay_agent" not in rule for rule in rules)
    assert rules[-2:] == ["host all all 0.0.0.0/0 reject", "host all all ::/0 reject"]
    assert not any(rule.split()[-1] in ("trust", "password", "md5") for rule in rules)


def test_clickhouse_admits_the_agent_only_from_the_session_network():
    script = (ROOT / "deploy/clickhouse/initdb/10-tank-agent.sh").read_text()
    assert re.findall(r"IP '([^']+)'", script) == ["172.30.61.0/24"]
