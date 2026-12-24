WITH
    {cutoff:DateTime64(6, 'UTC')} AS cutoff,
    {assembled:DateTime64(6, 'UTC')} AS assembled,
    {iids:Array(String)} AS iids,
    {names:Array(String)} AS names,
    arrayMap(x -> toInt64(x), {lens_us:Array(String)}) AS lens_us,
    toInt64(toUnixTimestamp64Micro(cutoff)) AS cutoff_us,
    arrayMap(l -> cutoff_us - l, lens_us) AS starts_us,
    CAST(NULL AS Nullable(String)) AS nils
SELECT
    names[w] AS window,
    instrument_id,
    if(n_settled = 0, NULL, settled.1) AS settled_rate,
    if(n_settled = 0, NULL, settled.2) AS settled_interval_h,
    if(n_settled = 0, NULL, settled.3) AS settled_at,
    settled.4 AS settled_eq,
    if(n_settled = 0, NULL, settled.5) AS settled_exact,
    if(n_estimate = 0, NULL, estimate.1) AS estimate_rate,
    if(n_estimate = 0, NULL, estimate.2) AS estimate_interval_h,
    if(n_estimate = 0, NULL, estimate.3) AS estimate_at,
    estimate.4 AS estimate_eq,
    if(n_estimate = 0, NULL, estimate.5) AS estimate_exact,
    if(empty(started), nils, started[-1].2) AS start_rate,
    if(empty(started), NULL, started[-1].3) AS start_interval_h,
    if(empty(started), NULL, fromUnixTimestamp64Micro(started[-1].1, 'UTC')) AS start_at,
    if(empty(started), NULL, started[-1].5) AS start_exact,
    length(hist) AS samples,
    if(empty(hist), NULL, fromUnixTimestamp64Micro(arrayMin(arrayMap(x -> x.1, hist)), 'UTC')) AS history_first,
    if(empty(hist), NULL, fromUnixTimestamp64Micro(arrayMax(arrayMap(x -> x.1, hist)), 'UTC')) AS history_last,
    if(empty(hist), NULL, qs[1]) AS normal_low,
    if(empty(hist), NULL, qs[2]) AS normal_high
FROM
(
    SELECT
        instrument_id, settled, estimate, n_settled, n_estimate, w,
        arraySort(x -> x.1, arrayFilter(x -> x.1 <= starts_us[w], settled_rows)) AS started,
        arrayFilter(x -> x.1 < starts_us[w] AND x.4 IS NOT NULL, settled_rows) AS hist,
        arrayReduce('quantilesExactInclusive(0.025, 0.975)', arrayMap(x -> assumeNotNull(x.4), hist)) AS qs
    FROM
    (
        SELECT
            instrument_id,
            argMaxIf((rate, ih, as_of, eq, exact), as_of, metric = 'FUNDING_SETTLED') AS settled,
            argMaxIf((rate, ih, as_of, eq, exact), as_of, metric = 'FUNDING_ESTIMATE') AS estimate,
            countIf(metric = 'FUNDING_SETTLED') AS n_settled,
            countIf(metric = 'FUNDING_ESTIMATE') AS n_estimate,
            groupArrayIf((toInt64(toUnixTimestamp64Micro(as_of)), rate, ih, if(ih > 0, eq, NULL), exact), metric = 'FUNDING_SETTLED') AS settled_rows
        FROM
        (
            SELECT instrument_id, metric, ts AS as_of, toString(value) AS rate, toFloat64(r.interval_h) AS ih, toUInt8(NOT endsWith(source, '@received')) AS exact,
                toFloat64(value) AS rf, rf * 8 / nullIf(ih, 0) AS eq
            FROM mkt.readings AS r FINAL
            WHERE instrument_id IN iids
              AND metric IN ('FUNDING_SETTLED', 'FUNDING_ESTIMATE')
              AND ts >= cutoff - toIntervalSecond({lookback_s:UInt32})
              AND ts <= cutoff
              AND recorded_at <= assembled
            ORDER BY instrument_id, metric, ts, startsWith(source, if(metric = 'FUNDING_SETTLED', 'rest:', 'ws:')) DESC, source
            LIMIT 1 BY instrument_id, metric, ts
        )
        GROUP BY instrument_id
    )
    ARRAY JOIN arrayEnumerate(names) AS w
)
ORDER BY w, instrument_id
