WITH
    {cutoff:DateTime64(6, 'UTC')} AS cutoff,
    {assembled:DateTime64(6, 'UTC')} AS assembled
SELECT
    toDateTime64(bucket * 900, 6, 'UTC') AS bucket_start,
    venue,
    uniqExact(minute_start) AS minutes,
    countIf(NOT complete) AS incomplete,
    countIf(bu IS NULL OR su IS NULL) AS missing,
    sumKahan(ifNull(bu, 0) + ifNull(su, 0)) AS notional
FROM
(
    SELECT
        minute_start, complete,
        intDiv(toUnixTimestamp(minute_start), 900) AS bucket,
        ifNull(nullIf(venue, ''), splitByChar(':', instrument_id)[1]) AS venue,
        toFloat64(buy_usd) AS bu, toFloat64(sell_usd) AS su
    FROM mkt.flow_bars_1m FINAL
    WHERE instrument_id IN {instrument_ids:Array(String)}
      AND minute_start >= cutoff - INTERVAL 1 DAY AND minute_start < cutoff
      AND recorded_at <= assembled
)
GROUP BY bucket, venue
ORDER BY bucket, venue
