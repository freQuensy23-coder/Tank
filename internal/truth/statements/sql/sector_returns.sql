WITH
    {cutoff:DateTime64(6, 'UTC')} AS cutoff,
    {assembled:DateTime64(6, 'UTC')} AS assembled,
    {peer_ids:Array(String)} AS iids,
    arrayMap(x -> toUnixTimestamp64Micro(toDateTime64(x, 6, 'UTC')), {starts:Array(String)}) AS a_us,
    arrayMap(x -> toUnixTimestamp64Micro(toDateTime64(x, 6, 'UTC')), {ends:Array(String)}) AS z_us
SELECT instrument_id, name, peer_return
FROM
(
    SELECT
        instrument_id,
        name,
        arrayMap(t -> t.2, arraySort(t -> t.1, grouped)) AS prices,
        arraySort(arrayMap(t -> t.1, grouped)) AS times,
        arrayLastIndex(t -> t <= a_bound, times) AS ia,
        arrayLastIndex(t -> t <= z_bound, times) AS iz,
        if(ia > 0 AND iz > 0
            AND a_bound - times[ia] <= greatest(if(ia > 1, times[ia] - times[ia - 1], 60000000), 60000000)
            AND z_bound - times[iz] <= greatest(if(iz > 1, times[iz] - times[iz - 1], 60000000), 60000000),
            prices[iz] / prices[ia] - 1, NULL) AS peer_return
    FROM
    (
        SELECT
            instrument_id,
            groupArrayIf((toUnixTimestamp64Micro(open_time) + 60000000, price), ok) AS grouped
        FROM
        (
            SELECT
                instrument_id, open_time, toNullable(toFloat64(c)) AS price,
                recorded_at <= assembled AND complete AND price > 0 AS ok
            FROM mkt.klines_1m FINAL
            WHERE instrument_id IN iids
              AND open_time >= toDateTime64(cutoff - toIntervalSecond({lookback_s:UInt32}), 6, 'UTC')
              AND open_time <= cutoff - INTERVAL 60 SECOND
        )
        GROUP BY instrument_id
        HAVING countIf(ok) > 0
    )
    ARRAY JOIN {names:Array(String)} AS name, a_us AS a_bound, z_us AS z_bound
)
ORDER BY instrument_id, name
