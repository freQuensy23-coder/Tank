import calendar
import json
import re
import time

PYTHON, GO, NEXT = "a" * 40, "c" * 40, "d" * 40
RELEASED = "0001_baseline 0002_wake_schedule"
READ_BOTH = """import os, urllib.parse, httpx, psycopg
url = os.environ["TANK_DB_URL"]
with psycopg.connect(url) as c:
    print(*c.execute("SELECT current_user, current_database(), (SELECT count(*) > 0 FROM items)").fetchone())
password = urllib.parse.unquote(urllib.parse.urlsplit(url).password)
answer = httpx.post("http://clickhouse:8123", content="SELECT count() > 1500 FROM mkt.klines_1m FINAL",
                    headers={"X-ClickHouse-User": "tank_agent", "X-ClickHouse-Key": password})
print(answer.status_code, answer.text.strip())
"""
OPTIONS = "?options=-c%20search_path%3Dtank%2Cpublic"


def deployed(r, sha):
    assert (r.host / "deployed").read_text().strip() == sha
    image = r.docker("inspect", "-f", "{{.Config.Image}} {{.State.Running}}", f"{r.project}-tank-1")
    assert image == f"ghcr.io/frequensy23-coder/tank/tank:{sha} true", image


def tables(r, database):
    return set(r.market(f"SELECT name FROM system.tables WHERE database = '{database}'").split())


def cutover_state(r):
    return r.docker(
        "run",
        "--rm",
        "-v",
        f"{r.project}_tank-data:/data:ro",
        "--entrypoint",
        "sh",
        f"{r.store}/world",
        "-c",
        "cat /data/cutover.json 2>/dev/null || true",
    )


def waiting(r):
    return r.sql(
        "SELECT type, idem_key, status FROM ops.jobs WHERE type IN ('DELIVER', 'TELEGRAM_ANSWER') "
        "AND run_after > now() + interval '1 hour' ORDER BY 1, 2"
    )


def grafana(r, view, works=True):
    result = r.run(
        r.docker_path,
        "exec",
        "-i",
        "-u",
        "postgres",
        f"{r.project}-postgres-1",
        "psql",
        "-XqAt",
        "-v",
        "ON_ERROR_STOP=1",
        "-d",
        "tank",
        "-c",
        "SET ROLE tank_grafana_reader",
        "-c",
        f"SELECT count(*) FROM tank_metrics.{view}",
        check=False,
    )
    assert (result.returncode == 0) == works, (view, result.stdout, result.stderr)


def checks_of_the_old_release(r, before):
    deployed(r, PYTHON)
    assert not (r.host / "new-schema").exists()
    assert "released_at" not in cutover_state(r)
    assert {"oi_obs", "funding_obs", "tickers_24h"} <= tables(r, "mkt")
    assert "readings" not in tables(r, "mkt")
    assert not tables(r, "mkt_old")
    assert r.container("openma")
    grafana(r, "queue_now")
    r.until("the old service asks for updates", lambda: r.polled(time.time() - 10))
    r.once()
    now = waiting(r)
    assert now and (before is None or now == before), (before, now)
    r.say(f"the Python release works with its own queue: {len(now.splitlines())} messages wait")
    return now


def silent_in_hold(r, output, end):
    day = time.strftime("%Y-%m-%d ", time.gmtime())
    first, last = (
        calendar.timegm(
            time.strptime(day + re.search(mark + r" ([0-9:]{8})", output)[1], "%Y-%m-%d %H:%M:%S")
        )
        for mark in ("tank recreate in hold", end)
    )
    log = [json.loads(line) for line in (r.world / "log.jsonl").read_text().splitlines()]
    heard = [line for line in log if line["host"] == "telegram" and first + 1 < line["at"] < last]
    assert last - first > 10 and not heard, (first, last, heard[:5])
    r.say(f"the Go release said nothing to Telegram in {last - first} s of hold")


def one_capture_takes_over(r, output):
    ready = re.search(r"tank-capture ready=yes ([0-9:]{8})", output)
    stopped = re.search(r"old tank-capture stopped ([0-9:]{8})", output)
    assert ready and stopped, output[-6000:]
    first, last = (
        calendar.timegm(time.strptime("1970-01-01 " + one[1], "%Y-%m-%d %H:%M:%S"))
        for one in (ready, stopped)
    )
    assert (last - first) % 86400 >= 75, (ready[1], stopped[1])
    capture = r.container("tank-capture")
    assert (
        len(
            r.docker(
                "ps",
                "-q",
                "--filter",
                f"label=com.docker.compose.project={r.project}",
                "--filter",
                "label=com.docker.compose.service=tank-capture",
            ).split()
        )
        == 1
    )

    def flushed():
        health = r.run(r.docker_path, "exec", capture, "/tank-capture", "healthcheck", check=False)
        return health.returncode == 0

    r.until("the new tank-capture holds the lock and writes", flushed, limit=60)
    r.say(f"the new tank-capture was ready and took over after {(last - first) % 86400} s")


def session_box(r, network, database, *command):
    return r.run(
        r.docker_path,
        "run",
        "--rm",
        "-i",
        "--network",
        f"{r.project}_{network}",
        "-e",
        f"TANK_DB_URL={database}",
        r.sandbox,
        *command,
        check=False,
    )


def checks_after_release(r):
    deployed(r, GO)
    assert (r.host / "new-schema").read_text().split() == [GO]
    assert "released_at" in cutover_state(r)
    assert not r.container("openma")
    assert {"readings", "klines_1m", "trades"} <= tables(r, "mkt") and "oi_obs" not in tables(r, "mkt")
    assert "oi_obs" in tables(r, "mkt_old")
    aside = r.market("SELECT name FROM system.databases WHERE startsWith(name, 'mkt_new_')").split()
    assert aside == [], aside
    owner = r.sql("SELECT string_agg(DISTINCT tableowner, ',') FROM pg_tables WHERE schemaname = 'tank'")
    assert owner == "tank_owner", owner
    grafana(r, "work_now")
    r.until("the new service asks for updates", lambda: r.polled(time.time() - 10))
    pending = "SELECT count(*) FROM tank.telegram_messages WHERE direction = 'OUT' AND status = 'PENDING' AND next_attempt_at > now() + interval '1 hour'"
    r.say(f"{r.sql(pending)} converted messages wait")
    before = len(r.sent())
    r.sql(
        "UPDATE tank.telegram_messages SET next_attempt_at = now() WHERE id IN (SELECT id FROM tank.telegram_messages "
        "WHERE direction = 'OUT' AND status = 'PENDING' AND kind IN ('CARD', 'ANSWER', 'NOTICE') AND next_attempt_at > now() ORDER BY id LIMIT 12)"
    )
    r.until("the new service sends", lambda: len(r.sent()) > before)
    time.sleep(10)
    r.once()
    r.say(f"the Go release sent {len(r.sent()) - before} messages, none twice")
    agent = f"postgresql://tank_agent:{r.secrets['TANK_AGENT_DB_PASSWORD']}@postgres:5432/tank{OPTIONS}"
    box = session_box(r, "sandbox-net", agent, "python3", "-c", READ_BOTH)
    assert box.stdout.split("\n")[:2] == ["tank_agent tank True", "200 1"], (box.stdout, box.stderr)
    addresses = {
        service: r.docker(
            "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", r.container(service)
        )
        for service in ("tank", "tank-capture")
    }
    targets = [
        "tank-capture:8791",
        f"{addresses['tank-capture']}:8791",
        "tank:8790",
        f"{addresses['tank']}:8790",
    ]
    reach = (
        "for t in {}; do curl -s -o /dev/null --max-time 3 http://$t/healthz && echo $t; done; true".format(
            " ".join(targets)
        )
    )
    inside = r.docker("run", "--rm", "--network", f"{r.project}_tank-net", r.sandbox, "bash", "-c", reach)
    assert inside.split() == targets, inside
    for network in ("sandbox-net", "replay-net"):
        box = session_box(r, network, agent, "bash", "-c", reach)
        assert box.returncode == 0 and box.stdout == "", (network, box.stdout)
    r.say("a session container reads both databases and reaches neither capture nor the gateway")


def checks_of_the_replay_step(r):
    r.sql(
        "INSERT INTO tank.feeds (feed, source_id, cursor) VALUES ('https://example.org/', 'S01', '{}')",
        "tank_replay",
    )
    env = r.environment()
    env.pop("TANK_VERSION")
    r.run("bash", r.host / "replay.sh", cwd=r.host, env=env)
    assert r.sql("SELECT count(*) FROM tank.feeds", "tank_replay") == "0"
    versions = r.sql(
        "SELECT string_agg(version, ' ' ORDER BY version) FROM tank.schema_migrations", "tank_replay"
    )
    assert versions == RELEASED, versions
    password = r.secrets["TANK_REPLAY_AGENT_DB_PASSWORD"]
    replay = f"postgresql://tank_replay_agent:{password}@postgres:5432/tank_replay{OPTIONS}"
    read = 'psql "$TANK_DB_URL" -Atc "SELECT current_database(), count(*) FROM items"'
    box = session_box(r, "replay-net", replay, "bash", "-c", read)
    assert box.stdout.strip() == "tank_replay|0", (box.stdout, box.stderr)
    for network, url in (
        ("replay-net", replay.replace("/tank_replay?", "/tank?")),
        ("sandbox-net", replay),
        ("replay-net", f"postgresql://tank:{r.secrets['TANK_DB_PASSWORD']}@postgres:5432/tank_replay"),
        ("sandbox-net", f"postgresql://tank:{r.secrets['TANK_DB_PASSWORD']}@postgres:5432/tank"),
    ):
        box = session_box(r, network, url, "psql", url, "-c", "SELECT 1")
        assert box.returncode and "pg_hba.conf rejects" in box.stderr, (network, box.stdout, box.stderr)
    closed = (
        "curl -s --max-time 3 http://clickhouse:8123/ || curl -s --max-time 3 http://1.1.1.1/ || echo closed"
    )
    assert session_box(r, "replay-net", replay, "bash", "-c", closed).stdout.strip() == "closed"
    r.say("a replay container reaches tank_replay and nothing else")


def checks_of_the_next_release(r, applied):
    deployed(r, NEXT if applied else GO)
    versions = r.sql("SELECT string_agg(version, ' ' ORDER BY version) FROM tank.schema_migrations")
    assert versions == (f"{RELEASED} 0003_rehearsal" if applied else RELEASED), versions
    ahead = r.sql("SELECT string_agg(version, ' ') FROM tank.schema_migrations_ahead")
    assert ahead == ("" if applied else "0003_rehearsal"), ahead
    assert r.sql("SELECT to_regclass('tank.rehearsal_marks') IS NOT NULL") == "t"
    r.until("the service asks for updates", lambda: r.polled(time.time() - 10))
    r.once()


def checks_of_the_way_back(r):
    deployed(r, PYTHON)
    assert not (r.host / "new-schema").exists()
    state = json.loads(cutover_state(r))
    assert "returned" in state and "released_at" not in state, state
    assert "oi_obs" in tables(r, "mkt") and "readings" not in tables(r, "mkt")
    assert r.container("openma")
    left = json.loads(
        r.sql(
            "SELECT coalesce(json_agg(idem_key), '[]') FROM ops.jobs WHERE type IN ('DELIVER', 'TELEGRAM_ANSWER') AND status = 'QUEUED'"
        )
    )
    before = len(r.sent())
    r.sql(
        "UPDATE ops.jobs SET run_after = now() WHERE type IN ('DELIVER', 'TELEGRAM_ANSWER') AND status = 'QUEUED'"
    )
    r.until("the old service sends what is left", lambda: len(r.sent()) > before)
    time.sleep(30)
    r.once()
    r.say(
        f"the Python release sent {len(r.sent()) - before} of {len(left)} messages that were left, none twice"
    )


def checks_of_the_second_change(r):
    deployed(r, GO)
    assert (r.host / "new-schema").read_text().split() == [GO]
    state = json.loads(cutover_state(r))
    assert "released_at" in state and "returned" not in state, state
    r.until("the new service asks for updates", lambda: r.polled(time.time() - 10))
    time.sleep(10)
    r.once()
    r.say("the Go release works again after the way back, nothing was sent twice")
