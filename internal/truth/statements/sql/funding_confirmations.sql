WITH
    {cutoff:DateTime64(6, 'UTC')} AS cutoff,
    {assembled:DateTime64(6, 'UTC')} AS assembled,
    {iids:Array(String)} AS iids
SELECT
    instrument_id,
    argMaxIf(eq, t_us, eq IS NOT NULL) AS rate_8h_eq,
    fromUnixTimestamp64Micro(maxIf(t_us, eq IS NOT NULL), 'UTC') AS as_of,
    count() AS confirmed
FROM
(
    SELECT
        instrument_id, t_us, eq, path,
        if(prev.1 != 0 AND (next.1 = 0 OR t_us - prev.1 <= next.1 - t_us), prev, next) AS near
    FROM
    (
        SELECT
            instrument_id, t_us, eq, path, is_ws,
            anyLastIf((t_us, path), is_ws = 1)
                OVER (PARTITION BY instrument_id ORDER BY t_us ASC, is_ws DESC ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW) AS prev,
            anyLastIf((t_us, path), is_ws = 1)
                OVER (PARTITION BY instrument_id ORDER BY t_us DESC, is_ws DESC ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW) AS next
        FROM
        (
            SELECT
                instrument_id,
                toInt64(toUnixTimestamp64Micro(ts)) AS t_us,
                toFloat64(value) * 8 / nullIf(toFloat64(interval_h), 0) AS eq,
                source AS path,
                toUInt8(startsWith(source, 'ws:')) AS is_ws
            FROM mkt.readings FINAL
            WHERE instrument_id IN iids
              AND metric = 'FUNDING_ESTIMATE'
              AND ts >= {since:DateTime64(6, 'UTC')} AND ts <= cutoff
              AND recorded_at <= assembled
        )
    )
    WHERE is_ws = 0
)
WHERE near.1 != 0 AND abs(near.1 - t_us) <= 60000000
GROUP BY instrument_id
ORDER BY instrument_id
