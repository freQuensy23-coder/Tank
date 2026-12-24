WITH
    {cutoff:DateTime64(6, 'UTC')} AS cutoff,
    {assembled:DateTime64(6, 'UTC')} AS assembled,
    {iids:Array(String)} AS iids,
    toUInt8(length(iids)) AS nv,
    {names:Array(String)} AS names,
    arrayMap(x -> toInt64(x), {lens_us:Array(String)}) AS lens_us,
    toInt64(toUnixTimestamp64Micro(cutoff)) AS cutoff_us,
    arrayMap(l -> cutoff_us - l, lens_us) AS starts_us,
    CAST(NULL AS Nullable(Float64)) AS nil
SELECT
    names[w] AS window,
    count() AS samples,
    if(count() = 0, NULL, fromUnixTimestamp64Micro(min(t_us), 'UTC')) AS history_first,
    if(count() = 0, NULL, fromUnixTimestamp64Micro(max(t_us), 'UTC')) AS history_last,
    if(count() = 0, NULL, quantilesExactInclusive(0.025, 0.975)(disp)[1]) AS normal_low,
    if(count() = 0, NULL, quantilesExactInclusive(0.025, 0.975)(disp)[2]) AS normal_high
FROM
(
    SELECT
        t_us,
        arrayMax(arrayMap(x -> assumeNotNull(x), st)) - arrayMin(arrayMap(x -> assumeNotNull(x), st)) AS disp
    FROM
    (
        SELECT
            t_us,
            anyLastForEach(cur) OVER (ORDER BY t_us ASC, instrument_id DESC ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW) AS st
        FROM
        (
            SELECT
                instrument_id,
                toInt64(toUnixTimestamp64Micro(ts)) AS t_us,
                toUInt8(indexOf(iids, instrument_id)) AS vi,
                toFloat64(value) * 8 / toFloat64(interval_h) AS eq,
                arrayMap(k -> if(k = vi, eq, nil), range(1, nv + 1)) AS cur
            FROM mkt.readings FINAL
            WHERE instrument_id IN iids
              AND metric = 'FUNDING_SETTLED'
              AND ts >= cutoff - toIntervalSecond({lookback_s:UInt32})
              AND ts < cutoff
              AND recorded_at <= assembled
              AND ifNull(interval_h, 0) != 0
            ORDER BY instrument_id, ts, startsWith(source, 'rest:') DESC, source
            LIMIT 1 BY instrument_id, ts
        )
    )
    WHERE nv >= 2 AND arrayAll(x -> x IS NOT NULL, st)
)
ARRAY JOIN arrayEnumerate(names) AS w
WHERE t_us < starts_us[w]
GROUP BY w
ORDER BY w
