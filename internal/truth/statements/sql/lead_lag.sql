WITH
    {cutoff:DateTime64(6, 'UTC')} AS cutoff,
    {assembled:DateTime64(6, 'UTC')} AS assembled,
    {iids:Array(String)} AS iids,
    {low:Float64} AS low,
    {high:Float64} AS high
SELECT
    instrument_id,
    count() AS bars,
    toUInt8(countIf(NOT complete) = 0 AND countIf(gap_us != 60000000) = 0) AS usable,
    nullIf(minIf(open_time, ifNull(p0 != 0 AND (c / p0 - 1 < low OR c / p0 - 1 > high), false)), toDateTime64(0, 6, 'UTC')) AS first_exit_at
FROM
(
    SELECT
        instrument_id,
        open_time,
        complete,
        toNullable(toFloat64(c)) AS c,
        first_value(toNullable(toFloat64(o))) OVER (PARTITION BY instrument_id ORDER BY open_time) AS p0,
        toUnixTimestamp64Micro(open_time)
            - lagInFrame(toUnixTimestamp64Micro(open_time), 1, toUnixTimestamp64Micro(open_time) - 60000000)
                OVER (PARTITION BY instrument_id ORDER BY open_time) AS gap_us
    FROM mkt.klines_1m FINAL
    WHERE instrument_id IN iids
      AND open_time >= {start:DateTime64(6, 'UTC')}
      AND open_time < cutoff
      AND open_time + toIntervalSecond(60) <= cutoff
      AND recorded_at <= assembled
)
GROUP BY instrument_id
ORDER BY instrument_id
