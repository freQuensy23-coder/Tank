WITH
    {cutoff:DateTime64(6, 'UTC')} AS cutoff,
    {assembled:DateTime64(6, 'UTC')} AS assembled,
    {iids:Array(String)} AS iids,
    cutoff - toIntervalSecond(greatest({look_s:UInt32}, 86400)) AS low,
    cutoff - toIntervalSecond({look_s:UInt32}) AS look_low,
    cutoff - toIntervalSecond({near_s:UInt32}) AS near,
    CAST(NULL AS Nullable(Float64)) AS nilf,
    CAST(NULL AS Nullable(DateTime64(6, 'UTC'))) AS nilt,
    toDateTime64(0, 6, 'UTC') AS never
SELECT
    'klines' AS series, instrument_id, '' AS metric_key, '' AS kind,
    count() AS rows,
    nullIf(maxIf(open_time, complete), never) AS last_at,
    toUInt8(1) AS last_exact,
    nilf AS last_ts_bucket_s,
    nilf AS last_interval_h,
    nullIf(maxIf(open_time + INTERVAL 60 SECOND, complete AND c != 0), never) AS valid_at,
    CAST(sumKahanIf(toFloat64(volume_usd), open_time >= cutoff - INTERVAL 1 DAY) AS Nullable(Float64)) AS usd_volume
FROM mkt.klines_1m FINAL
WHERE instrument_id IN iids AND open_time >= low AND open_time + INTERVAL 60 SECOND <= cutoff AND recorded_at <= assembled
GROUP BY instrument_id
UNION ALL
SELECT
    'flow_bars', instrument_id, '', '',
    count(),
    nullIf(maxIf(minute_start, complete), never),
    toUInt8(1), nilf, nilf,
    nullIf(maxIf(minute_start + INTERVAL 60 SECOND, complete), never),
    nilf
FROM mkt.flow_bars_1m FINAL
WHERE instrument_id IN iids AND minute_start >= look_low AND minute_start + INTERVAL 60 SECOND <= cutoff AND recorded_at <= assembled
GROUP BY instrument_id
UNION ALL
SELECT
    'books', instrument_id, '', '',
    count(),
    max(exchange_ts),
    toUInt8(1), nilf, nilf,
    nullIf(maxIf(exchange_ts, integrity_ok AND mid != 0
        AND toFloat64OrNull(replaceAll(JSONExtractRaw(range_covered_pct, 'bid'), '"', '')) IS NOT NULL
        AND toFloat64OrNull(replaceAll(JSONExtractRaw(range_covered_pct, 'ask'), '"', '')) IS NOT NULL), never),
    nilf
FROM mkt.book_summaries FINAL
WHERE instrument_id IN iids AND exchange_ts >= near AND exchange_ts <= cutoff AND recorded_at <= assembled
GROUP BY instrument_id
UNION ALL
SELECT
    multiIf(metric = 'OI', 'oi', startsWith(metric, 'FUNDING'), 'funding', 'tickers') AS reading_series, instrument_id,
    if(metric = 'OI' OR startsWith(metric, 'FUNDING'), substring(source, position(source, ':') + 1, length(source) - position(source, ':') - if(endsWith(source, '@received'), 9, 0)), '') AS path,
    multiIf(metric = 'FUNDING_SETTLED', 'SETTLED', metric = 'FUNDING_ESTIMATE', 'CURRENT_ESTIMATE', metric = 'MARK', 'MARK_PRICE', '') AS reading_kind,
    uniqExact(ts),
    max(ts),
    toUInt8(argMax(NOT endsWith(source, '@received'), (ts, NOT endsWith(source, '@received')))),
    argMax(toFloat64(ts_bucket_s), ts),
    argMax(toFloat64(interval_h), ts),
    nullIf(maxIf(ts, metric = 'OI' OR startsWith(metric, 'FUNDING') AND ifNull(interval_h, 0) != 0), never),
    nilf
FROM mkt.readings FINAL
WHERE instrument_id IN iids AND metric != 'INDEX'
  AND ts >= if(metric = 'OI' OR metric LIKE 'FUNDING%', look_low, near) AND ts <= cutoff
  AND recorded_at <= assembled
  AND NOT (metric = 'MARK' AND (instrument_id, ts, source) IN (
      SELECT instrument_id, ts, source FROM mkt.readings FINAL
      WHERE instrument_id IN iids AND metric IN ('OI', 'VOLUME_24H') AND ts >= near AND ts <= cutoff
        AND recorded_at <= assembled))
GROUP BY reading_series, instrument_id, path, reading_kind
UNION ALL
SELECT 'liquidations', instrument_id, '', '', count(), max(ts), toUInt8(1), nilf, nilf, nilt, nilf
FROM mkt.liq_obs FINAL
WHERE instrument_id IN iids AND ts >= look_low AND ts <= cutoff AND recorded_at <= assembled
GROUP BY instrument_id
