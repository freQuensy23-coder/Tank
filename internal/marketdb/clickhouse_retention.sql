-- Tank, ClickHouse 25.8: everything that deletes rows. Production only, never in a replay database.
-- Run after clickhouse.sql, as user tank on a server with the named collection tank_postgres
-- (deploy/clickhouse/tank.xml), and after PostgreSQL has its baseline: creating the view connects to it.

-- Order book: a UTC day is dropped whole, 72 hours after its last row. So a row lives 72 to 96 hours.
ALTER TABLE mkt.book_summaries MODIFY SETTING ttl_only_drop_parts = 1;
ALTER TABLE mkt.book_summaries MODIFY TTL toDateTime(exchange_ts) + INTERVAL 72 HOUR;

-- Retention of raw trades: 30 days, but the days around a story that the reader was told about for good (PRD, "History kept").
-- A TTL can read only ClickHouse, so the kept days are copied here every 5 minutes. The list only grows: a
-- story whose decisions are deleted later does not lose trades already promised. This is the only table that needs it.
CREATE TABLE IF NOT EXISTS mkt.preserved_days (day Date, checked_at DateTime('UTC'))
ENGINE = ReplacingMergeTree(checked_at) ORDER BY day;

-- The PostgreSQL view decides which days: from 24 h before to 72 h after the first knowledge of the story and after
-- each message about it. 1970-01-01 is not such a day: it proves that the list was refreshed when no message was sent yet.
-- Without it nothing would ever be deleted before the first message.
CREATE MATERIALIZED VIEW mkt.preserved_days_refresh REFRESH EVERY 5 MINUTE APPEND TO mkt.preserved_days AS
SELECT assumeNotNull(day) AS day, now('UTC') AS checked_at
FROM postgresql(tank_postgres, schema = 'tank', `table` = 'preserved_market_days')
WHERE day BETWEEN '1970-01-01' AND '2149-06-06'
UNION ALL
SELECT toDate('1970-01-01'), now('UTC');

ALTER TABLE mkt.trades MODIFY SETTING materialize_ttl_recalculate_only = 1;

-- A UTC day expires as a whole. ClickHouse evaluates this again when it is about to delete, so a day that
-- joined the list late is kept. WHERE: nothing is deleted while the list is older than one hour.
ALTER TABLE mkt.trades MODIFY TTL
    if(toDate(ts) IN (SELECT day FROM mkt.preserved_days),
       toDateTime('2100-01-01 00:00:00', 'UTC'),
       toDateTime(toStartOfDay(ts)) + toIntervalHour(744))
    WHERE 1 IN (SELECT max(checked_at) > now() - toIntervalHour(1) FROM mkt.preserved_days);
