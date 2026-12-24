-- Tank, ClickHouse 25.8: database mkt. Six tables with market data, all written only by tank-capture,
-- without any rule that deletes rows. Those rules, and the list of kept days, are in clickhouse_retention.sql.
-- A replay database (mkt_replay_*) holds old timestamps, so it loads only this file, with its own name for mkt.
-- Rules and reasons: TARGET_SCHEMA.md, section 2.15.
--
-- Numbers are Decimal(76, 18) and not Decimal(38, 18): there a price ratio or a price times a volume comes out
-- wrong without an error. Two columns may be multiplied or divided. For more, and always for sum_sq_qty and for
-- the numbers of mkt.trades, which stays Decimal(38, 18), convert with toFloat64 first.
--
-- The new tables use plain CREATE TABLE on purpose. Tables of the same name but another shape exist today,
-- and IF NOT EXISTS would silently keep those. Only mkt.trades carries over as it is.
--
-- All tables: ReplacingMergeTree, the newest _version of a key wins, so read with FINAL. Partitioned by UTC day.
-- recorded_at is when tank-capture knew the row; a calculation filters recorded_at <= its cutoff.
-- Nullable means "may be unknown". ClickHouse stores a null sent to any other column as 0 or '' without an
-- error, so tank-capture must insert with input_format_null_as_default = 0; then such a row is refused.
-- Write a row only if its values differ from the stored one, also after a restart: a second write of the same
-- values has a later recorded_at, and the row vanishes for every earlier cutoff. A complete minute is never
-- replaced by one that is not proven complete.

CREATE DATABASE IF NOT EXISTS mkt;

CREATE TABLE mkt.klines_1m
(
    instrument_id   String CODEC(ZSTD(3)),
    token_id        LowCardinality(String),
    venue           LowCardinality(String),
    open_time       DateTime64(6, 'UTC') CODEC(DoubleDelta, ZSTD(3)),
    o               Decimal(76, 18) CODEC(ZSTD(3)),
    h               Decimal(76, 18) CODEC(ZSTD(3)),
    l               Decimal(76, 18) CODEC(ZSTD(3)),
    c               Decimal(76, 18) CODEC(ZSTD(3)),
    volume_native   Decimal(76, 18) CODEC(ZSTD(3)),
    volume_usd      Nullable(Decimal(76, 18)) COMMENT 'NULL when the quote currency had no USD rate' CODEC(ZSTD(3)),
    quote_usd_rate  Nullable(Decimal(76, 18)) CODEC(ZSTD(3)),
    complete        Bool COMMENT 'false while the minute is still open',
    recorded_at     DateTime64(6, 'UTC') CODEC(DoubleDelta, ZSTD(3)),
    _version        UInt64 CODEC(Delta, ZSTD(3))
)
ENGINE = ReplacingMergeTree(_version)
PARTITION BY toYYYYMMDD(open_time)
ORDER BY (instrument_id, open_time)
COMMENT 'One exchange candle of one minute. Price history of all tokens, with or without trade capture. Kept for good.';

CREATE TABLE mkt.flow_bars_1m
(
    instrument_id      String CODEC(ZSTD(3)),
    token_id           LowCardinality(String),
    venue              LowCardinality(String),
    minute_start       DateTime64(6, 'UTC') CODEC(DoubleDelta, ZSTD(3)),
    buy_qty            Decimal(76, 18) COMMENT 'Buyer was the aggressor' CODEC(ZSTD(3)),
    sell_qty           Decimal(76, 18) CODEC(ZSTD(3)),
    buy_usd            Nullable(Decimal(76, 18)) CODEC(ZSTD(3)),
    sell_usd           Nullable(Decimal(76, 18)) CODEC(ZSTD(3)),
    n_buy              UInt32 CODEC(ZSTD(3)),
    n_sell             UInt32 CODEC(ZSTD(3)),
    sum_sq_qty         Decimal(76, 36) COMMENT 'Sum of squared trade sizes, for the significance of the flow. The square of a number with 18 decimals has 36' CODEC(ZSTD(3)),
    h                  Nullable(Decimal(76, 18)) COMMENT 'Highest price. NULL in a minute without trades. The outcome review needs the largest move up as well as down' CODEC(ZSTD(3)),
    l                  Nullable(Decimal(76, 18)) COMMENT 'NULL in a minute without trades' CODEC(ZSTD(3)),
    c                  Nullable(Decimal(76, 18)) CODEC(ZSTD(3)),
    size_buckets       Nullable(String) COMMENT 'JSON: buying and selling per trade size' CODEC(ZSTD(3)),
    boundary_segments  Nullable(String) COMMENT 'JSON: parts of the minute, for windows that start or end inside it' CODEC(ZSTD(3)),
    reference_points   Nullable(String) COMMENT 'JSON: prices at asked moments inside the minute' CODEC(ZSTD(3)),
    last_trade         Nullable(String) COMMENT 'JSON' CODEC(ZSTD(3)),
    first_trade_id     Nullable(String) CODEC(ZSTD(3)),
    last_trade_id      Nullable(String) CODEC(ZSTD(3)),
    complete           Bool COMMENT 'Proven that no trade of the minute is missing',
    gap_reason         LowCardinality(Nullable(String)) COMMENT 'Why it is not complete',
    recorded_at        DateTime64(6, 'UTC') CODEC(DoubleDelta, ZSTD(3)),
    _version           UInt64 CODEC(Delta, ZSTD(3))
)
ENGINE = ReplacingMergeTree(_version)
PARTITION BY toYYYYMMDD(minute_start)
ORDER BY (instrument_id, minute_start)
COMMENT 'Buying and selling in one minute, built from trades, with proof that the minute is complete. Kept for good.';

CREATE TABLE mkt.book_summaries
(
    instrument_id          String CODEC(ZSTD(3)),
    token_id               LowCardinality(String),
    venue                  LowCardinality(String),
    exchange_ts            DateTime64(6, 'UTC') CODEC(DoubleDelta, ZSTD(3)),
    mid                    Decimal(76, 18) CODEC(ZSTD(3)),
    spread_bps             Decimal(76, 18) CODEC(ZSTD(3)),
    depth                  Nullable(String) COMMENT 'JSON: amount on each side within fixed distances from mid' CODEC(ZSTD(3)),
    range_covered_pct      Nullable(String) COMMENT 'JSON: how far from mid the received levels reach' CODEC(ZSTD(3)),
    ask_impact             Nullable(String) COMMENT 'JSON: average price impact in bps of buying a fixed ladder of about ten amounts, 1k to 5m USD; null where the book is too thin' CODEC(ZSTD(3)),
    quote_usd_rate         Nullable(Decimal(76, 18)) CODEC(ZSTD(3)),
    integrity_ok           Bool,
    second_path_confirmed  Bool,
    independent_rest       Nullable(String) COMMENT 'JSON: the same book read by another path' CODEC(ZSTD(3)),
    recorded_at            DateTime64(6, 'UTC') CODEC(DoubleDelta, ZSTD(3)),
    _version               UInt64 CODEC(Delta, ZSTD(3))
)
ENGINE = ReplacingMergeTree(_version)
PARTITION BY toYYYYMMDD(exchange_ts)
ORDER BY (instrument_id, exchange_ts)
COMMENT 'The order book at one moment, every 10 s. Kept 72 to 96 hours, see clickhouse_retention.sql.';

CREATE TABLE mkt.readings
(
    instrument_id  String CODEC(ZSTD(3)),
    token_id       LowCardinality(String),
    venue          LowCardinality(String),
    metric         LowCardinality(String),
    ts             DateTime64(6, 'UTC') COMMENT 'Time given by the venue. For a value over an interval: its end' CODEC(DoubleDelta, ZSTD(3)),
    source         LowCardinality(String) COMMENT 'rest:<path> or ws:<channel>. A second path is a second row; a statistic over time counts each ts once. MARK and INDEX from one message share ts and source',
    value          Decimal(76, 18) COMMENT 'OI and VOLUME_24H in the native token, prices in the quote currency, funding as the rate of its interval' CODEC(ZSTD(3)),
    value_usd      Nullable(Decimal(76, 18)) CODEC(ZSTD(3)),
    interval_h     Nullable(Decimal(76, 18)) COMMENT 'Funding: hours between payments' CODEC(ZSTD(3)),
    funding_time   Nullable(DateTime64(6, 'UTC')) COMMENT 'Funding: when it is or was paid' CODEC(ZSTD(3)),
    ts_bucket_s    Nullable(UInt32) COMMENT 'Length of the interval when the venue gives only intervals' CODEC(ZSTD(3)),
    recorded_at    DateTime64(6, 'UTC') CODEC(DoubleDelta, ZSTD(3)),
    _version       UInt64 CODEC(Delta, ZSTD(3)),
    CONSTRAINT known_metric CHECK metric IN ('OI', 'MARK', 'INDEX', 'VOLUME_24H', 'FUNDING_SETTLED', 'FUNDING_ESTIMATE'),
    CONSTRAINT known_source CHECK startsWith(source, 'rest:') OR startsWith(source, 'ws:')
)
ENGINE = ReplacingMergeTree(_version)
PARTITION BY toYYYYMMDD(ts)
ORDER BY (instrument_id, metric, ts, source)
COMMENT 'One number a venue published for an instrument. Kept for good.';

CREATE TABLE mkt.liq_obs
(
    instrument_id  String CODEC(ZSTD(3)),
    token_id       LowCardinality(String),
    venue          LowCardinality(String),
    ts             DateTime64(6, 'UTC') CODEC(DoubleDelta, ZSTD(3)),
    event_hash     String COMMENT 'The venue gives no id. Hash of the fields it sent and of the position among equal entries of one message; never of the time of receipt. So two equal liquidations are two rows, and a repeated message adds none' CODEC(ZSTD(3)),
    side           LowCardinality(String) COMMENT 'LONG_LIQ or SHORT_LIQ: whose position was closed',
    price          Nullable(Decimal(76, 18)) CODEC(ZSTD(3)),
    qty_native     Decimal(76, 18) CODEC(ZSTD(3)),
    notional_usd   Nullable(Decimal(76, 18)) CODEC(ZSTD(3)),
    complete_feed  Bool COMMENT 'false when the venue publishes only a sample of its liquidations',
    recorded_at    DateTime64(6, 'UTC') CODEC(DoubleDelta, ZSTD(3)),
    _version       UInt64 CODEC(Delta, ZSTD(3))
)
ENGINE = ReplacingMergeTree(_version)
PARTITION BY toYYYYMMDD(ts)
ORDER BY (instrument_id, ts, event_hash)
COMMENT 'One liquidation. Kept for good.';

-- Raw trades: the statement that origin/main 2be71f92 executes (src/tank/clickhouse_market.py, ddl()), line breaks added.
CREATE TABLE IF NOT EXISTS mkt.trades (
    `instrument_id` String CODEC(ZSTD(3)),
    `trade_id` String CODEC(ZSTD(3)),
    `ts` DateTime64(6, 'UTC') CODEC(DoubleDelta, ZSTD(3)),
    `token_id` LowCardinality(String),
    `venue` LowCardinality(String),
    `market_type` LowCardinality(String),
    `venue_symbol` LowCardinality(String),
    `side` LowCardinality(String),
    `price` Decimal(38, 18) CODEC(ZSTD(3)),
    `qty_native` Decimal(38, 18) CODEC(ZSTD(3)),
    `quote_notional` Nullable(Decimal(38, 18)) CODEC(ZSTD(3)),
    `notional_usd` Nullable(Decimal(38, 18)) CODEC(ZSTD(3)),
    `quote_asset` LowCardinality(String),
    `usd_reason` LowCardinality(Nullable(String)),
    `metric_key` LowCardinality(String),
    `trade_aggregation` LowCardinality(String),
    `raw_first_id` Nullable(String) CODEC(ZSTD(3)),
    `raw_last_id` Nullable(String) CODEC(ZSTD(3)),
    `sequence` Nullable(String) CODEC(ZSTD(3)),
    `sequence_semantics` LowCardinality(Nullable(String)),
    `capture_source` LowCardinality(String),
    `ts_prec` LowCardinality(Nullable(String)),
    `ts_prec_reason` LowCardinality(Nullable(String)),
    `received_ts` Nullable(DateTime64(6, 'UTC')) CODEC(DoubleDelta, ZSTD(3)),
    `received_ts_prec` LowCardinality(Nullable(String)),
    `received_ts_prec_reason` LowCardinality(Nullable(String)),
    `code_version` LowCardinality(String),
    `config_version` LowCardinality(String),
    `_version` UInt64 CODEC(Delta, ZSTD(3))
) ENGINE = ReplacingMergeTree(_version) PARTITION BY toYYYYMMDD(ts) ORDER BY (instrument_id, ts, trade_id);
