import json
import os
import urllib.parse

import httpx
import psycopg
from psycopg.rows import dict_row


def q(sql, **params):
    with psycopg.connect(os.environ["TANK_DB_URL"], row_factory=dict_row) as connection:
        return connection.execute(sql, params).fetchall()


def ch(sql, **params):
    password = urllib.parse.unquote(urllib.parse.urlsplit(os.environ["TANK_DB_URL"]).password)
    answer = httpx.post(
        "http://clickhouse:8123/",
        content=sql,
        timeout=130,
        params={
            "default_format": "JSONEachRow",
            **{f"param_{name}": value for name, value in params.items()},
        },
        headers={"X-ClickHouse-User": "tank_agent", "X-ClickHouse-Key": password},
    )
    if answer.is_error:
        raise RuntimeError(answer.text)
    return [json.loads(line) for line in answer.text.splitlines()]
