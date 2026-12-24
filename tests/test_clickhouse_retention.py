"""ClickHouse retention is the TTL of its tables (HLD §7.1), checked on a real server."""

import asyncio
import json
import secrets
import uuid
from datetime import timedelta
from types import SimpleNamespace

import pytest
from deployment_postgres_helpers import IMAGE, ROOT, _docker
from postgres_helpers import _finish
from test_storage import complete_fixture_record

from tank import clickhouse_market as chm
from tank.storage import PostgresRepository
from tank.util import iso, parse_time, utcnow

DAYS = {"base_days": 90, "trades_days": 30, "book_hours": 72}
SOURCE = {"source": "mkt.source_days", "refresh": "1 SECOND"}
CLICKHOUSE_IMAGE = "clickhouse/clickhouse-server:25.8"


def ago(days):
    return utcnow().replace(hour=12, minute=0, second=0, microsecond=0) - timedelta(days=days)


def prints(day, count=3):
    return [
        {
            "instrument_id": "binance:spot:BTCUSDT",
            "trade_id": f"{day}:{n}:{uuid.uuid4().hex}",
            "ts": ago(day).strftime("%Y-%m-%d %H:%M:%S.%f"),
            "price": "1",
            "qty_native": "1",
            "_version": 1,
        }
        for n in range(count)
    ]


async def until(check, message):
    for _ in range(150):
        if await check():
            return
        await asyncio.sleep(0.2)
    pytest.fail(message)


async def stored_days(ch, table=chm.TRADES):
    column = {**chm.MARKET_TABLES, chm.TRADES: "ts"}[table]
    rows = await ch.rows(
        f"SELECT DISTINCT dateDiff('day', toDate({column}), toDate(now('UTC'))) AS d FROM {table}"
    )
    return {int(row["d"]) for row in rows}


async def parts(ch, table=chm.TRADES):
    rows = await ch.rows(
        "SELECT name, dateDiff('day', toDate(parseDateTimeBestEffort(partition)), toDate(now('UTC'))) AS d, "
        "rows_where_ttl_info.max[1] > '2099-01-01' AS forever FROM system.parts "
        f"WHERE database = '{ch.database}' AND table = '{table.removeprefix('mkt.')}' AND active AND rows > 0"
    )
    return {int(row["d"]): (row["name"], bool(row["forever"])) for row in rows}


async def mutations(ch):
    rows = await ch.rows(f"SELECT count() AS n FROM system.mutations WHERE database = '{ch.database}'")
    return int(rows[0]["n"])


async def listed(ch):
    rows = await ch.rows("SELECT count() AS n FROM mkt.preserved_days")
    return int(rows[0]["n"])


@pytest.fixture
async def retained(market_clickhouse):
    """The market tables as an earlier release left them (no TTL), and a stand-in list of kept days."""
    ch = market_clickhouse
    await ch.execute("CREATE TABLE mkt.source_days (day Date) ENGINE = MergeTree ORDER BY day")
    await ch.execute(f"ALTER TABLE {chm.TRADES} MODIFY SETTING merge_with_ttl_timeout = 1")
    return ch


async def keep(ch, day):
    await ch.execute(f"INSERT INTO mkt.source_days VALUES ('{ago(day).date()}')")


def test_whole_days_expire_after_their_threshold_and_only_books_have_no_exception():
    ttls = chm.retention_ttls(base_days=90, trades_days=30, book_hours=72)
    assert set(ttls) == {*chm.MARKET_TABLES, chm.TRADES}
    hours = {table: 24 * 91 for table in ttls} | {chm.TRADES: 24 * 31, chm.BOOKS: 24 * 4}
    for table, ttl in ttls.items():
        assert f"+ toIntervalHour({hours[table]})" in ttl
        assert (chm.PRESERVED_DAYS in ttl) == (table != chm.BOOKS)


async def test_only_the_production_database_gets_a_ttl():
    statements = []

    async def execute(query, params=None):
        statements.append(query)

    replay = SimpleNamespace(database="mkt_replay_x", execute=execute)
    assert await chm.apply_schema(replay, SimpleNamespace()) == []
    assert statements == chm.ddl()
    assert not any("TTL" in statement for statement in statements)


@pytest.mark.integration
async def test_stored_parts_expire_and_a_day_marked_after_the_write_is_kept_without_rewrites(retained):
    ch = retained
    for day in (0, 29, 40, 41, 42):
        await ch.insert(chm.TRADES, prints(day))
    await keep(ch, 41)
    await ch.execute(f"SYSTEM STOP TTL MERGES {chm.TRADES}")
    assert chm.TRADES in await chm.apply_retention(ch, **DAYS, **SOURCE)

    async def computed():
        rows = await ch.rows(
            f"SELECT count() AS n FROM system.parts WHERE database = '{ch.database}' AND table = 'trades' "
            "AND active AND empty(rows_where_ttl_info.max)"
        )
        return int(rows[0]["n"]) == 0

    await until(computed, "the stored parts got no expiry")
    before = await parts(ch)
    assert {day: forever for day, (_, forever) in before.items()} == {
        0: False,
        29: False,
        40: False,
        41: True,
        42: False,
    }
    await keep(ch, 42)
    known = await listed(ch)

    async def refreshed():
        rows = await ch.rows(f"SELECT count() AS n FROM mkt.preserved_days WHERE day = '{ago(42).date()}'")
        return int(rows[0]["n"]) > 0

    await until(refreshed, f"the late day did not reach the list of {known} rows")
    await ch.execute(f"SYSTEM START TTL MERGES {chm.TRADES}")

    async def expired():
        return 40 not in await stored_days(ch) and (await parts(ch))[42][1]

    await until(expired, "the expired day was not deleted")
    assert await stored_days(ch) == {0, 29, 41, 42}
    settled = await parts(ch)
    assert settled[41] == before[41]
    await asyncio.sleep(4)
    assert await parts(ch) == settled


@pytest.mark.integration
async def test_nothing_is_deleted_without_a_fresh_list_and_writes_go_on(retained):
    ch = retained
    for day in (40, 41):
        await ch.insert(chm.TRADES, prints(day))
    await chm.apply_retention(ch, **DAYS, **SOURCE)
    await asyncio.sleep(3)
    assert await stored_days(ch) == {40, 41}
    assert await chm.preserved_days_state(ch) == (False, None)

    await ch.execute("DROP TABLE mkt.source_days")
    await ch.execute("SYSTEM STOP VIEW mkt.preserved_days_refresh")
    await ch.execute(
        f"INSERT INTO mkt.preserved_days SELECT '{ago(200).date()}', now() - toIntervalHour({chm.PRESERVED_MAX_AGE_HOURS + 1})"
    )
    fresh, checked_at = await chm.preserved_days_state(ch)
    assert not fresh and timedelta(hours=1) < utcnow() - parse_time(checked_at + "Z") < timedelta(hours=3)
    for _ in range(3):
        await ch.insert(chm.TRADES, prints(0))
    await ch.execute(f"OPTIMIZE TABLE {chm.TRADES} FINAL")
    await asyncio.sleep(3)
    assert await stored_days(ch) == {0, 40, 41}
    assert len(await ch.rows(f"SELECT trade_id FROM {chm.TRADES}")) == 15

    await ch.execute(f"INSERT INTO mkt.preserved_days SELECT '{ago(41).date()}', now()")
    assert (await chm.preserved_days_state(ch))[0]

    async def expired():
        return 40 not in await stored_days(ch) and (await parts(ch))[41][1]

    await until(expired, "deletion did not resume with a fresh list")
    assert await stored_days(ch) == {0, 41}


@pytest.mark.integration
async def test_books_expire_after_72_hours_even_on_a_preserved_day(retained):
    ch = retained
    await keep(ch, 5)
    rows = [
        {
            "storage_key": str(day),
            "instrument_id": "okx:spot:BTC-USDT",
            "exchange_ts": ago(day).strftime("%Y-%m-%d %H:%M:%S.%f"),
            "_version": 1,
        }
        for day in (0, 3, 5)
    ]
    await ch.insert(chm.BOOKS, rows)
    await chm.apply_retention(ch, **DAYS, **SOURCE)

    async def expired():
        return await stored_days(ch, chm.BOOKS) == {0, 3}

    await until(expired, "the old book summaries were not deleted")


@pytest.mark.integration
async def test_second_start_changes_nothing_and_a_new_threshold_or_missing_expiry_is_applied(retained):
    ch = retained
    await ch.insert(chm.TRADES, prints(0))
    assert set(await chm.apply_retention(ch, **DAYS, **SOURCE)) == {*chm.MARKET_TABLES, chm.TRADES}
    done = await mutations(ch)
    assert await chm.apply_retention(ch, **DAYS, **SOURCE) == []
    assert await mutations(ch) == done
    unreachable = {**SOURCE, "source": "postgresql('unreachable.invalid', 'tank', 'days', 'tank', '')"}
    assert await chm.apply_retention(ch, **DAYS, **unreachable) == []
    assert await chm.apply_retention(ch, **{**DAYS, "trades_days": 45}, **SOURCE) == [chm.TRADES]

    await ch.execute("DROP TABLE mkt.trades SYNC")
    await chm.create_database(ch)
    await ch.insert(chm.TRADES, prints(0))
    ttl = chm.retention_ttls(**DAYS)[chm.TRADES]
    await ch.execute(f"ALTER TABLE {chm.TRADES} MODIFY TTL {ttl} SETTINGS materialize_ttl_after_modify = 0")
    assert await chm.apply_retention(ch, **DAYS, **SOURCE) == [chm.TRADES]


async def _published(container, port):
    state = json.loads(await _docker("inspect", container))[0]
    return state["NetworkSettings"]["Ports"][port][0]["HostPort"]


@pytest.fixture
async def deployed(tmp_path):
    """The ClickHouse deployment files next to a PostgreSQL named `postgres`, on a network of their own."""
    name = "tank-test-retention-" + uuid.uuid4().hex
    password = secrets.token_urlsafe(24)
    mounts = {
        "tank.xml": "/etc/clickhouse-server/config.d/tank.xml",
        "profiles.xml": "/etc/clickhouse-server/users.d/tank-profiles.xml",
        "tank-entrypoint.sh": "/tank-entrypoint.sh",
    }
    for file in mounts:
        (tmp_path / file).write_bytes((ROOT / "deploy/clickhouse" / file).read_bytes())
        (tmp_path / file).chmod(0o644)
    ch = repo = None

    async def cleanup():
        try:
            if repo is not None:
                await repo.close()
            if ch is not None:
                await ch.close()
        finally:
            await _docker("rm", "--force", "--volumes", name + "-ch", name + "-pg")
            await _docker("network", "rm", name)

    await _docker("network", "create", name)
    try:
        await _docker(
            *("run", "--detach", "--name", name + "-pg", "--network", name, "--network-alias", "postgres"),
            *("--publish", "127.0.0.1::5432", "--tmpfs", "/var/lib/postgresql/data"),
            *(
                "--env",
                "POSTGRES_USER=tank",
                "--env",
                "POSTGRES_DB=tank",
                "--env",
                "POSTGRES_PASSWORD=" + password,
            ),
            IMAGE,
        )
        await _docker(
            *("run", "--detach", "--name", name + "-ch", "--network", name, "--publish", "127.0.0.1::8123"),
            *("--env", "TANK_DB_PASSWORD=" + password, "--env", "CLICKHOUSE_USER=tank"),
            *("--env", "CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT=1", "--entrypoint", "bash"),
            *(
                part
                for s, d in mounts.items()
                for part in ("--mount", f"type=bind,src={tmp_path / s},dst={d},readonly")
            ),
            *(CLICKHOUSE_IMAGE, "/tank-entrypoint.sh"),
        )
        port = await _published(name + "-ch", "8123/tcp")
        ch = chm.ClickHouse(f"http://tank@127.0.0.1:{port}", password=password)
        port = await _published(name + "-pg", "5432/tcp")
        candidate = PostgresRepository(f"postgresql://tank:{password}@127.0.0.1:{port}/tank")

        async def ready():
            try:
                await ch.rows("SELECT 1")
                await _docker(
                    "exec", name + "-pg", "pg_isready", "-h", "127.0.0.1", "-U", "tank", "-d", "tank"
                )
            except Exception:
                return False
            return True

        await until(ready, "the deployment databases did not start")
        repo = await candidate.open()
        await repo.migrate()
        yield ch, repo, password
    finally:
        await _finish(cleanup())


@pytest.mark.integration
async def test_deployed_clickhouse_reads_the_preserved_days_from_postgres_itself(deployed):
    ch, repo, password = deployed
    await ch.execute("CREATE DATABASE IF NOT EXISTS mkt")

    async def assess(event, version, grade):
        ems = f"{event}:{version}"
        record = {"ems_id": ems, "event_id": event, "version": version, "class": grade}
        await repo.put("evt.ems_assessments", ems, complete_fixture_record("evt.ems_assessments", record))

    for event, day, grade in (("major", 40, "MAJOR"), ("late", 60, "MATERIAL")):
        at = iso(ago(day))
        record = {"event_id": event, "public_at": at, "known_to_us_at": at}
        await repo.put("evt.events", event, complete_fixture_record("evt.events", record))
        await assess(event, 1, grade)
    await chm.create_database(ch)
    for day in (0, 40, 50, 60):
        await ch.insert(chm.TRADES, prints(day))
    disks = await ch.rows("SELECT name, path, toString(keep_free_space) AS reserve FROM system.disks")
    assert disks == [{"name": "default", "path": "/var/lib/clickhouse/", "reserve": str(2 << 30)}]
    assert chm.TRADES in await chm.apply_schema(ch, SimpleNamespace())
    assert await chm.apply_schema(ch, SimpleNamespace()) == []
    rows = await ch.rows("SELECT DISTINCT toString(day) AS day FROM mkt.preserved_days")
    assert {row["day"] for row in rows} == {str(day) for day in await repo.preserved_market_days()}
    assert {row["day"] for row in rows} == {str(ago(day).date()) for day in range(37, 42)}

    async def expired():
        return await stored_days(ch) == {0, 40}

    await until(expired, "the days outside MAJOR+ events were not deleted")
    await ch.insert(chm.TRADES, prints(29))
    await assess("late", 2, "MAJOR")
    await ch.execute("SYSTEM REFRESH VIEW mkt.preserved_days_refresh")
    await ch.execute("SYSTEM WAIT VIEW mkt.preserved_days_refresh")
    rows = await ch.rows(f"SELECT count() AS n FROM mkt.preserved_days WHERE day = '{ago(60).date()}'")
    assert int(rows[0]["n"]) == 1
    definitions = await ch.rows(
        "SELECT create_table_query AS q FROM system.tables WHERE database = 'mkt' "
        "SETTINGS format_display_secrets_in_show_and_select = 1"
    )
    assert definitions and password not in json.dumps(definitions)
