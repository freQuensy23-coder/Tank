import calendar
import re
import time

BASE, NEXT = "a" * 40, "c" * 40
LEFT = {"new-schema": "e" * 40 + "\n", "cutover.sh": "exit 1\n"}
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


def grafana(r, view):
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
    assert result.returncode == 0, (view, result.stdout, result.stderr)


def migrations(r, table, database="tank"):
    return r.sql(f'SELECT version FROM tank.{table} ORDER BY version COLLATE "C"', database).split()


def checks_of_a_release(r, sha, ahead):
    """`ahead` tells whether the migrations of the next release are in the database of a release without them."""
    deployed(r, sha)
    assert migrations(r, "schema_migrations") == r.versions[sha]
    if ahead is not None:
        added = [one for one in r.versions[NEXT] if one not in r.versions[BASE]]
        assert migrations(r, "schema_migrations_ahead") == (added if ahead else [])
        assert r.sql("SELECT to_regclass('tank.rehearsal_marks') IS NOT NULL") == "t"
    owner = r.sql("SELECT string_agg(DISTINCT tableowner, ',') FROM pg_tables WHERE schemaname = 'tank'")
    assert owner == "tank_owner", owner
    assert r.sql("SELECT count(*) FROM tank.items WHERE item_id LIKE 'rehearsal%'") == "20"
    for view in ("work_now", "feed_health"):
        grafana(r, view)
    r.until("the service asks for updates", lambda: r.polled(time.time() - 10))
    r.once()
    for name, text in LEFT.items():
        assert (r.host / name).read_text() == text, name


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


def checks_of_the_rows_taken_over(r):
    article = r.sql("SELECT status, event_id IS NOT NULL FROM tank.items WHERE item_id = 'ITM-REHEARSAL2'")
    assert article in ("NEW|f", "WITH_AGENT|t"), article
    card = r.sql(
        "SELECT kind, decision_id IS NOT NULL FROM tank.telegram_messages WHERE event_id = 'EVT-REHEARSAL1'"
    )
    assert card == "ALERT|t", card
    assert r.sql("SELECT milestone_id FROM tank.milestones WHERE status = 'ARMED'") == "CND-REHEARSAL1"
    assert r.sql("SELECT count(*) FROM tank.watches WHERE status = 'ARMED'") == "0"
    r.say("the new release has the article, the delivered card and the date of the old one")


def checks_of_the_rows_handed_back(r):
    def alerts():
        return [line for line in r.sent() if "The rehearsal alert." in str(line["body"].get("text"))]

    r.until("the alert of the newer release is sent", alerts)
    waiting = (
        "SELECT count(*) FROM tank.telegram_messages WHERE event_id = 'EVT-REHEARSAL3' AND status <> 'SENT'"
    )
    r.until("the alert is recorded as sent", lambda: r.sql(waiting) == "0")
    assert len(alerts()) == 1, alerts()
    sessions = r.sql(
        "SELECT DISTINCT status FROM tank.agent_sessions WHERE session_id IN ('SES-REHEARSAL3', 'SES-REHEARSAL4')"
    )
    assert sessions == "OPEN", sessions
    articles = r.sql(
        "SELECT item_id, status FROM tank.items WHERE item_id LIKE 'ITM-REHEARSAL%' "
        "AND item_id <> 'ITM-REHEARSAL3' AND status NOT IN ('NEW', 'WITH_AGENT')"
    )
    assert articles == "", articles
    inputs = "SELECT count(*) FROM tank.agent_messages WHERE seq IS NULL AND dedup_key LIKE 'continue:%'"
    assert r.sql(inputs) == "0"
    armed = r.sql(
        "SELECT watch_id, kind FROM tank.watches WHERE status = 'ARMED' ORDER BY watch_id COLLATE \"C\""
    )
    assert armed.split() == ["CND-REHEARSAL1|MILESTONE", "MST-REHEARSAL3|MILESTONE"], armed
    r.say("the old release has the articles, the alert and the dates of the new one")


def checks_of_the_sessions(r):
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
    env = r.environment()
    env.pop("TANK_VERSION")
    r.run("bash", r.host / "replay.sh", cwd=r.host, env=env)
    r.sql(
        "INSERT INTO tank.feeds (feed, source_id, cursor) VALUES ('https://example.org/', 'S01', '{}')",
        "tank_replay",
    )
    r.run("bash", r.host / "replay.sh", cwd=r.host, env=env)
    assert r.sql("SELECT count(*) FROM tank.feeds", "tank_replay") == "0"
    assert migrations(r, "schema_migrations", "tank_replay") == r.versions[NEXT]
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
