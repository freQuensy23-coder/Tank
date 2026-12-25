import argparse
import gzip
import json
import os
import re
import secrets
import shutil
import subprocess
import sys
import tarfile
import threading
import time
from concurrent.futures import ThreadPoolExecutor
from datetime import UTC, datetime
from io import BytesIO
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
OLD_COMMIT = "2be71f92d2257f067cd419efdd1d4002889c870b"
RECORDED = datetime(2026, 12, 24, 1, 43, tzinfo=UTC)
MOMENT = re.compile(r"\b20\d\d-\d\d-\d\dT\d\d:\d\d:\d\d")
PYTHON, GO, NEXT = "a" * 40, "c" * 40, "d" * 40
NAMES = ("tank", "tank-capture", "tank-postgres", "tank-clickhouse", "tank-openma", "tank-sandbox")
PERPS = (
    ("binance:perp_linear:BTCUSDT", "binance"),
    ("okx:perp_linear:BTC-USDT-SWAP", "okx"),
    ("bybit:perp_linear:BTCUSDT", "bybit"),
    ("hyperliquid:perp_linear:BTC", "hyperliquid"),
)
STACK = (
    "compose.yaml",
    "compose.grafana.yaml",
    "deploy/grafana/production-version",
    "deploy/grafana/bootstrap.sql",
    "deploy/grafana/install-views.sql",
    "deploy/grafana/queue-views.sql",
    "deploy/grafana/pipeline-views.sql",
    "deploy/grafana/dashboards",
    "deploy/grafana/provisioning",
)
GO_STACK = ("deploy/schema-version", "tools/openma_export/export.py")
MIGRATION = """CREATE TABLE tank.rehearsal_marks (mark text PRIMARY KEY);
GRANT SELECT, INSERT ON tank.rehearsal_marks TO tank;
"""
SEED = """INSERT INTO mkt.klines_1m (storage_key, instrument_id, token_id, interval_s, open_time, o, h, l, c, volume_native,
 quote_volume_usd, quote_usd_rate, complete, recorded_at, _version)
 SELECT concat('seed', toString(number)), 'okx:spot:ONDO', 'ondo:ONDO', 60, toStartOfMinute(now()) - toIntervalHour(number),
 '1.5', '2', '1', '1.75', toString(number), '10.123456789012345678', '1', true, now() - toIntervalHour(number) + 61, 1
 FROM numbers(5000) SETTINGS max_partitions_per_insert_block = 0;
INSERT INTO mkt.flow_bars_1m (storage_key, instrument_id, token_id, venue, minute_start, buy_qty, sell_qty, n_buy, n_sell,
 sum_sq_qty, h, l, c, complete, recorded_at, _version)
 SELECT concat('seed', toString(number)), 'okx:spot:ONDO', 'ondo:ONDO', 'okx', toStartOfMinute(now()) - toIntervalHour(number),
 '3', '2', 2, 1, '5.25', '2', '1', '1.5', true, now() - toIntervalHour(number) + 61, 1
 FROM numbers(1000) SETTINGS max_partitions_per_insert_block = 0;
INSERT INTO mkt.trades (instrument_id, trade_id, ts, price, qty_native, _version)
 SELECT 'okx:spot:ONDO', toString(number), now64(6, 'UTC') - toIntervalMinute(number), 1.5, number, 1 FROM numbers(500);"""
OLD_FEED = """INSERT INTO mkt.klines_1m (storage_key, instrument_id, token_id, interval_s, open_time, o, h, l, c, volume_native,
 complete, recorded_at, _version)
 SELECT concat('feed', toString(toStartOfMinute(now()))), 'okx:spot:BTC', 'bitcoin:BTC', 60, toStartOfMinute(now()), '1', '1', '1', '1',
 '1', false, now64(6, 'UTC'), toUnixTimestamp(now());
INSERT INTO mkt.oi_obs (storage_key, instrument_id, token_id, metric_key, ts, ts_prec, oi_native, recorded_at, _version)
 SELECT concat(i, toString(now())), i, 'bitcoin:BTC', 'open-interest', now(), 'EXACT', '5', now64(6, 'UTC'), 1
 FROM (SELECT arrayJoin({perps}) AS i);
INSERT INTO mkt.funding_obs (storage_key, instrument_id, token_id, metric_key, kind, as_of, as_of_prec, rate, interval_h,
 source_path, capture_source, recorded_at, _version)
 SELECT concat(i, toString(now())), i, 'bitcoin:BTC', 'funding', 'CURRENT_ESTIMATE', now(), 'EXACT', '0.0001', '8',
 'venue:rest:funding', 'PUBLIC_REST', now64(6, 'UTC'), 1 FROM (SELECT arrayJoin({perps}) AS i);"""
NEW_FEED = """INSERT INTO mkt.klines_1m (instrument_id, token_id, venue, open_time, o, h, l, c, volume_native, complete, recorded_at, _version)
 SELECT 'okx:spot:BTC', 'bitcoin:BTC', 'okx', toStartOfMinute(now()), 1, 1, 1, 1, 1, false, now64(6, 'UTC'), toUnixTimestamp(now());
INSERT INTO mkt.readings (instrument_id, token_id, venue, metric, ts, source, value, interval_h, recorded_at, _version)
 SELECT i, 'bitcoin:BTC', splitByChar(':', i)[1], m, now(), 'rest:rehearsal', 1, 8, now64(6, 'UTC'), 1
 FROM (SELECT arrayJoin({perps}) AS i, arrayJoin(['OI', 'FUNDING_ESTIMATE']) AS m);"""


def as_if_recorded_now(text):
    """Move every moment of the recorded rows by the age of the recording, so that they do not expire."""
    age = datetime.now(UTC).replace(second=0, microsecond=0) - RECORDED
    return MOMENT.sub(lambda found: (datetime.fromisoformat(found[0]) + age).isoformat(), text)


class Rehearsal:
    def __init__(self, options):
        self.work = options.work.resolve()
        self.old_commit = options.old
        self.new_commit = options.new
        self.patches = [file.resolve() for file in options.patch]
        self.sandbox = options.sandbox_image
        self.project = "tankgo-deploy-" + secrets.token_hex(4)
        self.store = self.project + "-store"
        self.host = self.work / "host"
        self.world = self.work / "world"
        self.docker_path = shutil.which("docker")
        self.feeding = threading.Event()
        self.finished = threading.Event()
        self.started = time.monotonic()
        self.steps = []
        self.rows = ""

    def say(self, text):
        print(f"[{time.monotonic() - self.started:6.0f} s] {text}", flush=True)

    def run(self, *command, stdin=None, check=True, **options):
        result = subprocess.run(
            [str(part) for part in command], input=stdin, capture_output=True, text=True, **options
        )
        if check and result.returncode:
            raise SystemExit(f"{command[:6]} failed:\n{result.stdout[-6000:]}\n{result.stderr[-6000:]}")
        return result

    def docker(self, *command, **options):
        return self.run(self.docker_path, *command, **options).stdout.strip()

    def container(self, service):
        found = self.docker(
            "ps",
            "-q",
            "--filter",
            f"label=com.docker.compose.project={self.project}",
            "--filter",
            f"label=com.docker.compose.service={service}",
        )
        return found.splitlines()[0] if found else ""

    def sql(self, statement, database="tank"):
        return self.docker(
            "exec",
            "-i",
            "-u",
            "postgres",
            f"{self.project}-postgres-1",
            "psql",
            "-XqAt",
            "-v",
            "ON_ERROR_STOP=1",
            "-d",
            database,
            stdin=statement,
        )

    def market(self, statement, check=True):
        return self.docker(
            "exec",
            "-i",
            f"{self.project}-clickhouse-1",
            "sh",
            "-c",
            'clickhouse-client --user tank --password "$TANK_DB_PASSWORD" --multiquery',
            stdin=statement,
            check=check,
        )

    def tree(self, commit, name, extra=None):
        folder = self.work / "source" / name
        folder.mkdir(parents=True)
        packed = subprocess.run(["git", "archive", commit], cwd=ROOT, check=True, capture_output=True).stdout
        with tarfile.open(fileobj=BytesIO(packed)) as archive:
            archive.extractall(folder, filter="data")
        for path, content in (extra or {}).items():
            (folder / path).write_text(content)
        if commit == self.new_commit:
            for file in self.patches:
                self.run("patch", "-p1", "-i", file, cwd=folder)
        self.run("chmod", "-R", "u+rwX,go+rX", folder)
        return folder

    def build(self, folder, sha):
        for image, context, file in (
            ("tank", ".", "Dockerfile"),
            ("tank-capture", ".", "capture/Dockerfile"),
            ("tank-postgres", "deploy/postgres", "deploy/postgres/Dockerfile"),
            ("tank-clickhouse", "deploy/clickhouse", "deploy/clickhouse/Dockerfile"),
        ):
            digest = subprocess.run(
                [
                    "bash",
                    "-c",
                    'find "$@" -type f -exec sha256sum {} + | sort | sha256sum',
                    "-",
                    context,
                    file,
                ],
                cwd=folder,
                check=True,
                capture_output=True,
                text=True,
            ).stdout.split()[0]
            self.run(
                self.docker_path,
                "build",
                "-q",
                "--build-arg",
                f"GIT_SHA={sha}",
                "--label",
                f"org.tank.content={digest}",
                "-f",
                file,
                "-t",
                f"{self.store}/{image}:{sha}",
                context,
                cwd=folder,
                env={**os.environ, "DOCKER_BUILDKIT": "1"},
            )

    def stage(self, folder, sha, go):
        stack = self.host / "releases" / sha / "stack"
        for name in STACK + (GO_STACK if go else ()):
            target = stack / name
            target.parent.mkdir(parents=True, exist_ok=True)
            source = folder / name
            if source.is_dir():
                shutil.copytree(source, target)
            else:
                shutil.copyfile(source, target)
        if go:
            (stack / "deploy/cutover-chats").write_text("mock=-2001\nmock-alerts=-2002\n")
        self.run("chmod", "-R", "u+rwX,go+rX", self.host)

    def certificates(self):
        self.world.mkdir(parents=True)
        self.world.chmod(0o777)
        names = re.findall(r"^\s+- ([a-z0-9.-]+\.[a-z]+)$", (HERE / "override-go.yaml").read_text(), re.M)
        ssl = ("openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2")
        self.run(
            *ssl,
            "-subj",
            "/CN=rehearsal",
            "-addext",
            "keyUsage=critical,keyCertSign,cRLSign",
            "-keyout",
            self.world / "ca.key",
            "-out",
            self.world / "ca.pem",
        )
        self.run(
            *ssl,
            "-subj",
            "/CN=world",
            "-CA",
            self.world / "ca.pem",
            "-CAkey",
            self.world / "ca.key",
            "-addext",
            "subjectAltName=" + ",".join("DNS:" + name for name in names),
            "-addext",
            "basicConstraints=critical,CA:FALSE",
            "-keyout",
            self.world / "server.key",
            "-out",
            self.world / "server.pem",
        )
        shutil.copyfile(HERE / "world.py", self.world / "world.py")
        registry = (self.work / "source/go/config/registry.yaml").read_text()
        perps = sorted(set(re.findall(r"hyperliquid:perp_linear:([\w-]+)", registry)))
        (self.world / "hyperliquid.json").write_text(json.dumps(perps))
        for file in self.world.iterdir():
            file.chmod(0o644)

    def prepare(self):
        self.say("build the images")
        self.host.mkdir(parents=True)
        python = self.tree(self.old_commit, "python")
        go = self.tree(self.new_commit, "go")
        following = self.tree(
            self.new_commit, "next", {"internal/store/migrations/0003_rehearsal.sql": MIGRATION}
        )
        with ThreadPoolExecutor() as pool:
            builds = [
                pool.submit(self.build, *pair) for pair in ((python, PYTHON), (go, GO), (following, NEXT))
            ]
            for one in builds:
                one.result()
        self.docker("tag", f"{self.store}/tank:{PYTHON}", f"{self.store}/world")
        self.docker("tag", f"{self.store}/tank:{PYTHON}", f"{self.store}/tank-openma:{PYTHON}")
        for sha in (GO, NEXT):
            self.docker("tag", self.sandbox, f"{self.store}/tank-sandbox:{sha}")
        self.stage(python, PYTHON, go=False)
        self.stage(go, GO, go=True)
        self.stage(following, NEXT, go=True)
        for name in ("deploy.sh", "schema.sh", "cutover.sh", "replay.sh", "grafana.py"):
            shutil.copy(go / "scripts/deploy" / name, self.host / name)
        self.certificates()
        env = {
            name: secrets.token_hex(16)
            for name in re.findall(
                r"\$\{([A-Z_]+):\?\}",
                "".join(
                    (tree / file).read_text()
                    for tree in (python, go)
                    for file in ("compose.yaml", "compose.grafana.yaml")
                ),
            )
        }
        env |= {"TELEGRAM_BOT_TOKEN": "7:FAKE", "KVM_GID": "1", "GRAFANA_PORT": "0"}
        env |= {"TANK_SANDBOX_CPUS": "1", "TANK_SANDBOX_MEMORY_MIB": "1024"}
        for name in ("TANK_VERSION", "DOCKER_GID"):
            env.pop(name, None)
        file = self.host / ".env"
        file.touch(mode=0o600)
        file.write_text("".join(f"{name}={value}\n" for name, value in env.items()))
        self.secrets = env
        self.shims = self.work / "bin"
        self.shims.mkdir()
        for name in ("docker", "nsenter"):
            shutil.copy(HERE / name, self.shims / name)
        for name, text in (
            ("hostname", "echo rehearsal"),
            ("sleep", '[ "${1%.*}" -le 3 ] || [ "${1%.*}" -ge 60 ] || set -- 3; exec /bin/sleep "$1"'),
        ):
            (self.shims / name).write_text(f"#!/bin/bash\n{text}\n")
            (self.shims / name).chmod(0o755)

    def environment(self, sha=PYTHON, **extra):
        return {
            **os.environ,
            "PATH": f"{self.shims}:{os.environ['PATH']}",
            "COMPOSE_PROJECT_NAME": self.project,
            "REAL_DOCKER": self.docker_path,
            "STORE": self.store,
            "WORLD": str(self.world),
            "REHEARSAL": str(HERE),
            "REHEARSAL_SHAS": "|".join((PYTHON, GO, NEXT)),
            "TANK_VERSION": sha,
            "TURNS_LIMIT": "8",
            "LEASE_LIMIT": "600",
            **extra,
        }

    def compose(self, sha, *command, **options):
        stack = f"releases/{sha}/stack"
        gid = str(Path("/var/run/docker.sock").stat().st_gid)
        return self.run(
            self.shims / "docker",
            "compose",
            "--env-file",
            ".env",
            "-f",
            f"{stack}/compose.yaml",
            "-f",
            f"{stack}/compose.grafana.yaml",
            *command,
            cwd=self.host,
            env=self.environment(sha, DOCKER_GID=gid),
            **options,
        ).stdout.strip()

    def deploy(self, sha, limit=240, expect=0):
        began = time.monotonic()
        name = f"{len(self.steps):02d}-{sha[0]}.log"
        result = subprocess.run(
            [
                "bash",
                "-o",
                "pipefail",
                "-c",
                'bash ./deploy.sh "$1" 2>&1 | tee -ip "$2"',
                "-",
                sha,
                self.work / name,
            ],
            cwd=self.host,
            stdout=subprocess.DEVNULL,
            env=self.environment(sha, LIMIT=str(limit)),
        )
        output = (self.work / name).read_text()
        self.steps.append(name)
        self.say(
            f"deploy {sha[0]} ended with {result.returncode} after {time.monotonic() - began:.0f} s, see {name}"
        )
        if result.returncode != expect:
            raise SystemExit(output[-12000:])
        return output

    def feed(self):
        perps = str([name for name, _ in PERPS])
        while not self.finished.wait(10):
            if not self.feeding.is_set() or not self.container("tank-capture"):
                continue
            for statement in (OLD_FEED, NEW_FEED):
                self.market(statement.replace("{perps}", perps), check=False)

    def go_stale(self):
        self.feeding.clear()
        time.sleep(3)
        self.market("DELETE FROM mkt.klines_1m WHERE open_time > now() - INTERVAL 10 MINUTE")

    def sent(self):
        log = self.world / "log.jsonl"
        lines = [json.loads(line) for line in log.read_text().splitlines()] if log.exists() else []
        return [
            line
            for line in lines
            if line["host"] == "telegram"
            and line["method"].startswith("send")
            and line["method"] != "sendChatAction"
        ]

    def polled(self, since):
        log = (self.world / "log.jsonl").read_text().splitlines()
        return [
            line for line in map(json.loads, log) if line["method"] == "getUpdates" and line["at"] > since
        ]

    def remembered(self):
        tables = ["out.deliveries", "out.ops_cards", "out.user_questions"]
        if self.sql("SELECT to_regclass('tank.telegram_messages') IS NOT NULL") == "t":
            tables.append("tank.telegram_messages")
        return "\n".join(self.sql(f"SELECT to_json(t) FROM {table} t") for table in tables)

    def once(self):
        numbers = {}
        for line in map(json.loads, (self.world / "log.jsonl").read_text().splitlines()):
            if line["host"] == "telegram" and line["method"] == "sent":
                body = [
                    line["body"].get(key) for key in ("chat_id", "text", "rich_message", "caption", "raw")
                ]
                numbers.setdefault(json.dumps([str(body[0]), *body[1:]]), []).append(line["number"])
        repeated = {text: found for text, found in numbers.items() if len(found) > 1}

        def lost():
            self.rows += self.remembered()
            return [
                text[:300]
                for text, found in repeated.items()
                if any(str(one) not in self.rows for one in found)
            ]

        self.until("a message was sent twice for one row", lambda: not lost(), limit=30)

    def until(self, what, ready, limit=180):
        deadline = time.monotonic() + limit
        while not ready():
            if time.monotonic() > deadline:
                raise SystemExit(f"waited too long: {what}")
            time.sleep(2)

    def fill(self):
        self.say("fill the old databases")
        rows = {}
        with gzip.open(ROOT / "internal/cutover/pg/testdata/old.jsonl.gz", "rt") as lines:
            for table, row in map(json.loads, as_if_recorded_now(lines.read()).splitlines()):
                rows.setdefault(table, []).append(row)
        script = [
            'ALTER TABLE "out".ops_notices DROP CONSTRAINT current_notice_kind;',
            "SET session_replication_role = replica;",
            "DELETE FROM reg.token_context;",
        ]
        for table, values in rows.items():
            columns = self.sql(
                "SELECT string_agg(quote_ident(column_name), ', ' ORDER BY ordinal_position) FROM information_schema.columns "
                f"WHERE table_schema || '.' || table_name = '{table}' AND is_generated = 'NEVER'"
            )
            schema, name = table.split(".")
            script.append(
                f'INSERT INTO "{schema}"."{name}" ({columns}) OVERRIDING SYSTEM VALUE SELECT {columns} '
                f'FROM jsonb_populate_recordset(NULL::"{schema}"."{name}", $rehearsal${json.dumps(values)}$rehearsal$::jsonb) '
                "ON CONFLICT DO NOTHING;"
            )
        script.append(
            "UPDATE ops.jobs SET run_after = now() + interval '6 hours', expires_at = now() + interval '7 days' "
            "WHERE status = 'QUEUED' AND type IN ('DELIVER', 'TELEGRAM_ANSWER');"
        )
        self.sql("\n".join(script))
        self.market(SEED)

    def sign_in(self, sha):
        import base64

        claims = base64.urlsafe_b64encode(b'{"exp":4102444800}').decode().rstrip("=")
        now = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
        tokens = {
            "access_token": f"FAKE.{claims}.FAKE",
            "refresh_token": "FAKE-refresh",
            "account_id": "FAKE-account",
        }
        auth = {"auth_mode": "chatgpt", "tokens": tokens, "last_refresh": now}
        self.compose(
            sha,
            "run",
            "--rm",
            "--no-deps",
            "-T",
            "tank",
            "sh",
            "-c",
            "umask 077; cat > /codex-auth/auth.json",
            stdin=json.dumps(auth),
        )

    def cleanup(self):
        self.finished.set()
        label = f"label=com.docker.compose.project={self.project}"
        for kind, remove, filters in (
            (("ps", "-aq"), ("rm", "-fv"), (label, f"network={self.project}_sandbox-net")),
            (("volume", "ls", "-q"), ("volume", "rm", "-f"), (label,)),
            (("network", "ls", "-q"), ("network", "rm"), (label,)),
        ):
            for one in filters:
                found = self.docker(*kind, "--filter", one, check=False).split()
                if found:
                    self.docker(*remove, *found, check=False)
        registry = "ghcr.io/frequensy23-coder/tank"
        images = [
            f"{base}/{name}:{sha}"
            for base in (self.store, registry)
            for name in NAMES
            for sha in (PYTHON, GO, NEXT)
        ]
        self.docker("image", "rm", *images, f"{self.store}/world", check=False)


def scenario(r):
    from checks import (
        checks_after_release,
        checks_of_the_next_release,
        checks_of_the_old_release,
        checks_of_the_replay_step,
        checks_of_the_second_change,
        checks_of_the_way_back,
        one_capture_takes_over,
        silent_in_hold,
    )

    r.prepare()
    r.feeding.set()
    threading.Thread(target=r.feed, daemon=True).start()
    r.compose(PYTHON, "pull")
    r.compose(PYTHON, "up", "-d", "--wait", "world", "postgres", "clickhouse")
    r.compose(PYTHON, "run", "--rm", "--no-deps", "-T", "tank", "tank", "db", "migrate")
    r.sign_in(PYTHON)
    r.say("install the Python release")
    r.deploy(PYTHON)
    r.docker("stop", "-t", "60", f"{r.project}-tank-1")
    r.fill()
    r.docker("start", f"{r.project}-tank-1")
    r.until("the old service works", lambda: r.polled(time.time() - 20))

    r.say("the Go release fails its checks in hold")
    r.go_stale()
    before = checks_of_the_old_release(r, None)
    output = r.deploy(GO, limit=20, expect=1)
    assert f"rolled back to {PYTHON}" in output and "NOT VERIFIED" in output, output[-6000:]
    silent_in_hold(r, output, f"rollback to {PYTHON}")
    r.feeding.set()
    checks_of_the_old_release(r, before)

    r.say("a second attempt")
    output = r.deploy(GO)
    assert "VERIFIED" in output
    silent_in_hold(r, output, f"release {GO}")
    checks_after_release(r)
    checks_of_the_replay_step(r)

    r.say("Go to Go with a new migration, first with failing checks")
    r.go_stale()
    output = r.deploy(NEXT, limit=20, expect=1)
    assert f"rolled back to {GO}" in output, output[-6000:]
    r.feeding.set()
    checks_of_the_next_release(r, applied=False)
    one_capture_takes_over(r, r.deploy(NEXT))
    checks_of_the_next_release(r, applied=True)

    r.say("the way back")
    r.deploy(PYTHON)
    checks_of_the_way_back(r)

    r.say("the change once more")
    r.deploy(GO)
    checks_of_the_second_change(r)


def main():
    parser = argparse.ArgumentParser(
        description="Rehearse the change from the Python release to the Go release"
    )
    parser.add_argument("--work", type=Path, required=True)
    parser.add_argument("--old", default=OLD_COMMIT)
    parser.add_argument("--new", default="HEAD")
    parser.add_argument("--sandbox-image", required=True)
    parser.add_argument(
        "--patch", type=Path, action="append", default=[], help="a change to rehearse before it is committed"
    )
    parser.add_argument("--keep", action="store_true")
    options = parser.parse_args()
    rehearsal = Rehearsal(options)
    try:
        scenario(rehearsal)
        rehearsal.say("the rehearsal passed")
    finally:
        if options.keep:
            rehearsal.say(f"kept {rehearsal.project}")
            rehearsal.finished.set()
        else:
            rehearsal.cleanup()


if __name__ == "__main__":
    sys.path.insert(0, str(HERE))
    main()
