import argparse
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
from datetime import datetime
from io import BytesIO
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
BASE_COMMIT = "213c2bf5ecff190f9f822b907f35f6afefe8a8d8"
BASE, NEXT = "a" * 40, "c" * 40
NAMES = ("tank", "tank-capture", "tank-postgres", "tank-clickhouse", "tank-sandbox")
PERPS = [
    "binance:perp_linear:BTCUSDT",
    "okx:perp_linear:BTC-USDT-SWAP",
    "bybit:perp_linear:BTCUSDT",
    "hyperliquid:perp_linear:BTC",
]
STACK = (
    "compose.yaml",
    "deploy/schema-version",
    "compose.grafana.yaml",
    "deploy/grafana/production-version",
    "deploy/grafana/bootstrap.sql",
    "deploy/grafana/install-views.sql",
    "deploy/grafana/queue-views.sql",
    "deploy/grafana/pipeline-views.sql",
    "deploy/grafana/dashboards",
    "deploy/grafana/provisioning",
)
MIGRATIONS = "internal/store/migrations"
MIGRATION = """CREATE TABLE tank.rehearsal_marks (mark text PRIMARY KEY);
GRANT SELECT, INSERT ON tank.rehearsal_marks TO tank;
"""
FILLED = """BEGIN;
INSERT INTO tank.events (event_id, statement, lifecycle, stage, stage_verified, certainty, class, major_at, known_at, last_news_at)
 VALUES ('EVT-REHEARSAL1', 'A story with a delivered card', 'OPEN', 'RUMOR', false, 'LOW', 'MAJOR', now(), now(), now());
INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
 VALUES ('SES-REHEARSAL1', 'EVT-REHEARSAL1', 'OPEN', now(), now(), '{}', 'rehearsal', 'rehearsal'),
 ('SES-REHEARSAL2', NULL, 'OPEN', now(), now(), '{}', 'rehearsal', 'rehearsal');
INSERT INTO tank.items (item_id, source_id, external_id, title, body, content_hash, observed_at, status, relevance, session_id)
 VALUES ('ITM-REHEARSAL2', 'S01', 'story-2', 'An article in work', 'Nothing happened.', 'story-2', now(), 'WITH_AGENT', 0.9, 'SES-REHEARSAL2');
INSERT INTO tank.agent_messages (session_id, kind, dedup_key, priority, content)
 VALUES ('SES-REHEARSAL2', 'INPUT', 'item:ITM-REHEARSAL2', 1, '{"payload": {"kind": "NEW_ITEM", "item_id": "ITM-REHEARSAL2"}}');
INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, session_id, build, created_at)
 VALUES ('EVT-REHEARSAL1', 1, 'FULL', 'MAJOR', '{}', '{"text": "A delivered card"}', '{}', '{}', true, 'SES-REHEARSAL1', 'rehearsal', now());
INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, event_id, card_version, status, created_at, sent_at)
 VALUES ('OUT', 'CARD', 'card:EVT-REHEARSAL1:1', -2001, 1, 'EVT-REHEARSAL1', 1, 'SENT', now(), now());
INSERT INTO tank.watches (watch_id, event_id, token_id, kind, origin, text, expr, due_at, expires_at, status, created_at) VALUES
 ('CND-REHEARSAL1', 'EVT-REHEARSAL1', NULL, 'MILESTONE', 'ANALYST', 'The vote ends', NULL, now() + interval '3 days', now() + interval '4 days', 'ARMED', now()),
 ('CND-REHEARSAL2', 'EVT-REHEARSAL1', 'ondo:ONDO', 'METRIC', 'ANALYST', 'It is live', '{"metric": "event.state", "op": "==", "value": "LIVE"}',
  NULL, now() + interval '4 days', 'ARMED', now());
COMMIT;"""
DECIDED = """BEGIN;
INSERT INTO tank.events (event_id, statement, lifecycle, known_at, last_news_at) VALUES
 ('EVT-REHEARSAL3', 'A story with a message that waits', 'OPEN', now(), now()), ('EVT-REHEARSAL4', 'A story in research', 'OPEN', now(), now());
INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, turn_attempts, next_turn_at, sheet_revisions, model, prompt_version)
 VALUES ('SES-REHEARSAL3', 'EVT-REHEARSAL3', 'OPEN', now(), now(), 0, NULL, '{}', 'rehearsal', 'rehearsal'),
 ('SES-REHEARSAL4', 'EVT-REHEARSAL4', 'OPEN', now(), now(), 1, now() + interval '1 hour', '{}', 'rehearsal', 'rehearsal');
INSERT INTO tank.items (item_id, source_id, external_id, title, body, content_hash, observed_at, status, relevance, session_id, event_id) VALUES
 ('ITM-REHEARSAL3', 'S01', 'story-3', 'A decided article', 'Something happened.', 'story-3', now(), 'DONE', 0.9, 'SES-REHEARSAL3', 'EVT-REHEARSAL3'),
 ('ITM-REHEARSAL4', 'S01', 'story-4', 'An article in research', 'Nothing happened.', 'story-4', now(), 'WITH_AGENT', 0.9, 'SES-REHEARSAL4', 'EVT-REHEARSAL4');
INSERT INTO tank.agent_messages (session_id, seq, kind, dedup_key, priority, content)
 SELECT 'SES-REHEARSAL' || n, 1, 'INPUT', 'item:ITM-REHEARSAL' || n, 2,
 json_build_object('payload', json_build_object('kind', 'NEW_ITEM', 'item_id', 'ITM-REHEARSAL' || n), 'text', 'An article') FROM generate_series(3, 4) n;
INSERT INTO tank.agent_messages (session_id, kind, dedup_key, priority, content)
 SELECT session_id, 'INPUT', 'continue:' || id, 1, json_build_object('payload', json_build_object('kind', 'CONTINUE', 'why', 'INTERRUPTED',
 'news_kind', 'NEW_ITEM', 'news_key', dedup_key, 'item_id', 'ITM-REHEARSAL4', 'spent_seconds', 60))
 FROM tank.agent_messages WHERE session_id = 'SES-REHEARSAL4';
INSERT INTO tank.decisions (decision_id, event_id, session_id, news_key, item_id, send, text, source_url, reason, model, prompt_version, build, created_at)
 VALUES ('DEC-REHEARSAL3', 'EVT-REHEARSAL3', 'SES-REHEARSAL3', 'item:ITM-REHEARSAL3', 'ITM-REHEARSAL3', true, 'The rehearsal alert.',
 'https://example.org/', 'It is new.', 'rehearsal', 'rehearsal', 'rehearsal', now());
INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, event_id, decision_id, session_id, status, next_attempt_at, created_at)
 VALUES ('OUT', 'ALERT', 'alert:DEC-REHEARSAL3', -2001, 'EVT-REHEARSAL3', 'DEC-REHEARSAL3', 'SES-REHEARSAL3', 'PENDING', now() + interval '30 minutes', now());
INSERT INTO tank.milestones (milestone_id, event_id, text, due_at, status, created_at)
 VALUES ('MST-REHEARSAL3', 'EVT-REHEARSAL3', 'The unlock', now() + interval '3 days', 'ARMED', now());
COMMIT;"""
SEED = """INSERT INTO mkt.klines_1m (instrument_id, token_id, venue, open_time, o, h, l, c, volume_native, complete, recorded_at, _version)
 SELECT 'okx:spot:ONDO', 'ondo:ONDO', 'okx', toStartOfMinute(now()) - toIntervalHour(number), 1.5, 2, 1, 1.75, number, true,
 now() - toIntervalHour(number) + 61, 1 FROM numbers(5000) SETTINGS max_partitions_per_insert_block = 0;
INSERT INTO mkt.trades (instrument_id, trade_id, ts, price, qty_native, _version)
 SELECT 'okx:spot:ONDO', toString(number), now64(6, 'UTC') - toIntervalMinute(number), 1.5, number, 1 FROM numbers(500);"""
FEED = """INSERT INTO mkt.klines_1m (instrument_id, token_id, venue, open_time, o, h, l, c, volume_native, complete, recorded_at, _version)
 SELECT 'okx:spot:BTC', 'bitcoin:BTC', 'okx', toStartOfMinute(now()), 1, 1, 1, 1, 1, false, now64(6, 'UTC'), toUnixTimestamp(now());
INSERT INTO mkt.readings (instrument_id, token_id, venue, metric, ts, source, value, interval_h, recorded_at, _version)
 SELECT i, 'bitcoin:BTC', splitByChar(':', i)[1], m, now(), 'rest:rehearsal', 1, 8, now64(6, 'UTC'), 1
 FROM (SELECT arrayJoin({perps}) AS i, arrayJoin(['OI', 'FUNDING_ESTIMATE']) AS m);"""


def migrations(folder):
    return sorted(file.stem for file in (folder / MIGRATIONS).glob("*.sql"))


class Rehearsal:
    def __init__(self, options):
        self.work = options.work.resolve()
        self.base_commit = options.base
        self.new_commit = options.new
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
        self.versions = {}
        self.rows = ""
        self.queued = 0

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

    def tree(self, commit, name):
        folder = self.work / "source" / name
        folder.mkdir(parents=True)
        packed = subprocess.run(["git", "archive", commit], cwd=ROOT, check=True, capture_output=True).stdout
        with tarfile.open(fileobj=BytesIO(packed)) as archive:
            archive.extractall(folder, filter="data")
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

    def stage(self, folder, sha):
        stack = self.host / "releases" / sha / "stack"
        for name in STACK:
            target = stack / name
            target.parent.mkdir(parents=True, exist_ok=True)
            source = folder / name
            if source.is_dir():
                shutil.copytree(source, target)
            else:
                shutil.copyfile(source, target)
        self.run("chmod", "-R", "u+rwX,go+rX", self.host)

    def certificates(self):
        self.world.mkdir(parents=True)
        self.world.chmod(0o777)
        names = re.findall(r"^\s+- ([a-z0-9.-]+\.[a-z]+)$", (HERE / "override.yaml").read_text(), re.M)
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
        registry = (self.work / "source/next/config/registry.yaml").read_text()
        perps = sorted(set(re.findall(r"hyperliquid:perp_linear:([\w-]+)", registry)))
        (self.world / "hyperliquid.json").write_text(json.dumps(perps))
        for file in self.world.iterdir():
            file.chmod(0o644)

    def prepare(self):
        self.say("build the images")
        self.host.mkdir(parents=True)
        base = self.tree(self.base_commit, "base")
        following = self.tree(self.new_commit, "next")
        number = int(migrations(following)[-1][:4]) + 1
        added = following / MIGRATIONS / f"{number:04d}_rehearsal.sql"
        added.write_text(MIGRATION)
        added.chmod(0o644)
        self.versions = {BASE: migrations(base), NEXT: migrations(following)}
        with ThreadPoolExecutor() as pool:
            builds = [pool.submit(self.build, *pair) for pair in ((base, BASE), (following, NEXT))]
            for one in builds:
                one.result()
        self.docker("tag", self.sandbox, f"{self.store}/world")
        for sha in (BASE, NEXT):
            self.docker("tag", self.sandbox, f"{self.store}/tank-sandbox:{sha}")
        self.stage(base, BASE)
        self.stage(following, NEXT)
        for name in ("deploy.sh", "schema.sh", "replay.sh", "grafana.py"):
            shutil.copy(following / "scripts/deploy" / name, self.host / name)
        self.certificates()
        env = {
            name: secrets.token_hex(16)
            for name in re.findall(
                r"\$\{([A-Z_]+):\?\}",
                "".join(
                    (tree / file).read_text()
                    for tree in (base, following)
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
        shutil.copy(HERE / "docker", self.shims / "docker")
        for name, text in (
            ("hostname", "echo rehearsal"),
            ("sleep", '[ "${1%.*}" -le 3 ] || [ "${1%.*}" -ge 60 ] || set -- 3; exec /bin/sleep "$1"'),
        ):
            (self.shims / name).write_text(f"#!/bin/bash\n{text}\n")
            (self.shims / name).chmod(0o755)

    def environment(self, sha=BASE, **extra):
        return {
            **os.environ,
            "PATH": f"{self.shims}:{os.environ['PATH']}",
            "COMPOSE_PROJECT_NAME": self.project,
            "REAL_DOCKER": self.docker_path,
            "STORE": self.store,
            "WORLD": str(self.world),
            "REHEARSAL": str(HERE),
            "REHEARSAL_SHAS": "|".join((BASE, NEXT)),
            "TANK_VERSION": sha,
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
        while not self.finished.wait(10):
            if not self.feeding.is_set() or not self.container("tank-capture"):
                continue
            self.market(FEED.replace("{perps}", str(PERPS)), check=False)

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
        return self.sql("SELECT to_json(t) FROM tank.telegram_messages t")

    def queue(self, count, after, apart=5):
        """Put messages in the queue, the first due after `after` seconds and the next ones `apart` seconds later."""
        first = self.queued
        self.queued += count
        self.sql(
            "INSERT INTO tank.telegram_messages "
            "(direction, kind, dedup_key, chat_id, content, status, next_attempt_at, created_at) "
            "SELECT 'OUT', (ARRAY['NOTICE', 'ANSWER'])[1 + n / 2 % 2], 'rehearsal:' || n || ':1', (ARRAY[-2001, -2002])[1 + n % 2], "
            "jsonb_build_object('text', 'rehearsal message ' || n || '.', 'question', 0, 'part', 1, 'parts', 1), 'PENDING', "
            f"now() + make_interval(secs => {after} + (n - {first}) * {apart}), now() "
            f"FROM generate_series({first}, {self.queued - 1}) n"
        )

    def waiting(self):
        return self.sql(
            "SELECT dedup_key, chat_id, content, status, attempts FROM tank.telegram_messages "
            "WHERE status = 'PENDING' AND next_attempt_at > now() + interval '1 hour' ORDER BY id"
        )

    def delivered(self):
        due = (
            "SELECT count(*) FROM tank.telegram_messages WHERE dedup_key LIKE 'rehearsal:%' "
            "AND status <> 'SENT' AND next_attempt_at < now() + interval '1 hour'"
        )
        self.until("every message that was due is sent", lambda: self.sql(due) == "0")
        later = json.loads(
            self.sql(
                "SELECT coalesce(json_agg(content->>'text'), '[]') FROM tank.telegram_messages "
                "WHERE dedup_key LIKE 'rehearsal:%' AND status <> 'SENT'"
            )
        )
        sent = self.sent()
        again = []
        for number in range(self.queued):
            text = f"rehearsal message {number}."
            times = [line["at"] for line in sent if text in str(line["body"].get("text"))]
            if self.cut_off(times):
                again.append(number)
                times.pop()
            assert len(times) == (text not in later), (text, times)
        self.once()
        self.say(
            f"{self.queued - len(later)} messages are sent, each once, and {len(later)} wait; "
            f"sent again because PostgreSQL was replaced during the sending: {again or 'none'}"
        )

    def cut_off(self, times):
        """Tank sends a message again when PostgreSQL went away before the first sending was recorded."""
        file = self.world / "postgres-starts"
        starts = [datetime.fromisoformat(one).timestamp() for one in file.read_text().split()]
        return len(times) == 2 and any(times[0] < one < times[1] < times[0] + 30 for one in starts)

    def once(self):
        numbers, times = {}, {}
        for line in map(json.loads, (self.world / "log.jsonl").read_text().splitlines()):
            if line["host"] == "telegram" and line["method"] == "sent":
                body = [
                    line["body"].get(key) for key in ("chat_id", "text", "rich_message", "caption", "raw")
                ]
                text = json.dumps([str(body[0]), *body[1:]])
                numbers.setdefault(text, []).append(line["number"])
                times.setdefault(text, []).append(line["at"])
        repeated = {
            text: found for text, found in numbers.items() if len(found) > 1 and not self.cut_off(times[text])
        }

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
        self.say("fill the databases")
        self.sql(
            "INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status, next_attempt_at) "
            "SELECT 'rehearsal' || n, 'S01', 'rehearsal' || n, now(), 'DONE', now() FROM generate_series(1, 20) n"
        )
        self.market(SEED)
        self.queue(12, after=6 * 3600)
        self.sql(FILLED)
        from checks import LEFT

        for name, text in LEFT.items():
            (self.host / name).write_text(text)
        self.compose(
            BASE, "run", "--rm", "--no-deps", "-T", "tank", "sh", "-c", "cat > /data/cutover.json", stdin="{}"
        )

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
            for sha in (BASE, NEXT)
        ]
        self.docker("image", "rm", *images, f"{self.store}/world", check=False)


def scenario(r):
    from checks import (
        checks_of_a_release,
        checks_of_the_replay_step,
        checks_of_the_rows_handed_back,
        checks_of_the_rows_taken_over,
        checks_of_the_sessions,
        one_capture_takes_over,
    )

    r.prepare()
    r.feeding.set()
    threading.Thread(target=r.feed, daemon=True).start()
    r.compose(BASE, "pull")
    r.compose(BASE, "up", "-d", "--wait", "world", "postgres", "clickhouse")
    r.sign_in(BASE)
    r.say("install a release")
    r.deploy(BASE)
    r.fill()
    checks_of_a_release(r, BASE, ahead=None)
    waiting = r.waiting()
    assert waiting

    r.say("the next release, with a new migration, fails its checks")
    r.go_stale()
    r.queue(50, after=0)
    output = r.deploy(NEXT, limit=20, expect=1)
    assert f"rolled back to {BASE}" in output and "NOT VERIFIED" in output, output[-6000:]
    r.feeding.set()
    checks_of_a_release(r, BASE, ahead=True)
    r.delivered()
    assert r.waiting() == waiting

    r.say("a second attempt")
    r.queue(40, after=0)
    one_capture_takes_over(r, r.deploy(NEXT))
    checks_of_a_release(r, NEXT, ahead=False)
    checks_of_the_rows_taken_over(r)
    r.delivered()
    checks_of_the_sessions(r)
    checks_of_the_replay_step(r)

    r.say("back to the first release by hand")
    r.sql(DECIDED)
    r.queue(40, after=0)
    one_capture_takes_over(r, r.deploy(BASE))
    checks_of_a_release(r, BASE, ahead=True)
    r.delivered()
    assert r.waiting() == waiting
    r.sql("UPDATE tank.telegram_messages SET next_attempt_at = now() WHERE status = 'PENDING'")
    r.delivered()
    checks_of_the_rows_handed_back(r)


def main():
    parser = argparse.ArgumentParser(
        description="Rehearse the deployment of a release with a new migration over a released one"
    )
    parser.add_argument("--work", type=Path, required=True)
    parser.add_argument("--base", default=BASE_COMMIT)
    parser.add_argument(
        "--new", default="HEAD", help="a commit, or the tree of a change that is not committed yet"
    )
    parser.add_argument("--sandbox-image", required=True)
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
