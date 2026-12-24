WITH
    {cutoff:DateTime64(6, 'UTC')} AS cutoff,
    {assembled:DateTime64(6, 'UTC')} AS assembled,
    {iids:Array(String)} AS iids,
    arrayMap(x -> toUInt8(x), {cand:Array(String)}) AS cand,
    toUInt8(length(iids)) AS nv,
    {names:Array(String)} AS names,
    arrayMap(x -> toInt64(x), {lens_us:Array(String)}) AS lens_us,
    toUnixTimestamp64Micro(cutoff) AS cutoff_us,
    arrayMap(l -> cutoff_us - l, lens_us) AS cuts_us,
    toInt64({sync_tol_s:UInt32}) * 1000000 AS sync_us,
    greatest(3 * sync_us, arrayMin(lens_us)) AS wide_us,
    fromUnixTimestamp64Micro(cutoff_us - arrayMax(lens_us) - 3 * sync_us, 'UTC') AS scan_from,
    CAST(NULL AS Nullable(Float64)) AS nil,
    CAST(NULL AS Nullable(String)) AS nils
SELECT
    names[w] AS window,
    r.1 AS series,
    r.2 AS instrument_id,
    r.3 AS cohort,
    if(r.4 = 0, NULL, fromUnixTimestamp64Micro(r.4, 'UTC')) AS start_observed_at,
    r.5 AS oi_native_start,
    r.6 AS oi_usd_start,
    if(r.7 = 0, NULL, fromUnixTimestamp64Micro(r.7, 'UTC')) AS end_observed_at,
    r.8 AS oi_native_end,
    r.9 AS oi_usd_end,
    r.10 AS end_mark,
    r.11 AS end_exact,
    r.12 AS end_ts_bucket_s,
    r.13 AS basis_bps,
    r.14 AS basis_start_bps,
    r.15 AS start_exact,
    r.16 AS start_ts_bucket_s
FROM
(
    SELECT
        w,
        arrayConcat(
            [(
                toUInt8(0), 'composite', arrayStringConcat(arrayMap(v -> iids[v], coh), ','),
                if(ends[1].5, toInt64(ends[1].2), toInt64(0)), if(ends[1].5, ends[1].3, nil), if(ends[1].5, ends[1].4, nil),
                if(ends[2].5, toInt64(ends[2].2), toInt64(0)), if(ends[2].5, ends[2].3, nil), if(ends[2].5, ends[2].4, nil),
                nil, NULL, NULL, nil, nil, NULL, NULL
            )],
            arrayMap(v -> (
                toUInt8(v), iids[v], '',
                vs[v].2, vs[v].3, vs[v].4,
                ve[v].2, ve[v].3, ve[v].4,
                end_marks[v], ve[v].5, ve[v].6,
                latest[v], startb[v],
                vs[v].5, vs[v].6
            ), range(1, nv + 1))
        ) AS out_rows
    FROM
    (
        SELECT
            w, coh, vs, ve,
            arrayMap(v -> arraySort(x -> -x.2, arrayFilter(x -> x.1 = v, b1))[1].3, range(1, nv + 1)) AS latest,
            arrayMap(v -> arraySort(x -> (abs(x.2 - cuts_us[w]), x.2), arrayFilter(x -> x.1 = v, b0))[1].3, range(1, nv + 1)) AS startb,
            arrayMap(v -> if(ve[v].1 = 0, nil, arraySort(k -> (abs(k.2 - ve[v].2), k.2, k.3), arrayFilter(k -> k.1 = v AND abs(k.2 - ve[v].2) <= sync_us, k1))[1].3), range(1, nv + 1)) AS end_marks,
            arrayMap(b -> arraySort(c -> (c.1, c.2),
                arrayFilter(c -> c.5,
                    arrayMap(
                        p -> (
                            p.1, p.2,
                            arrayReduce('sum', arrayMap(y -> y.3, p.3)),
                            if(arrayExists(y -> y.4 IS NULL, p.3), nil, arrayReduce('sum', arrayMap(y -> y.4, p.3))),
                            arrayAll(y -> y.1 != 0 AND y.3 IS NOT NULL, p.3)
                        ),
                        arrayMap(
                            T -> (
                                abs(T - b.1), T,
                                arrayMap(v -> arraySort(x -> (abs(x.2 - T), x.2), arrayFilter(x -> x.1 = v AND abs(x.2 - T) <= sync_us, b.2))[1], coh)
                            ),
                            arrayDistinct(arrayMap(x -> x.2, arrayFilter(x -> has(coh, x.1) AND abs(x.2 - b.1) <= sync_us, b.2)))
                        )
                    )
                ))[1], [(cuts_us[w], a0), (cutoff_us, a1)]) AS ends
        FROM
        (
            SELECT
                w, a0, a1, b0, b1, k1,
                arrayMap(v -> arraySort(x -> (abs(x.2 - cuts_us[w]), x.2), arrayFilter(x -> x.1 = v AND abs(x.2 - cuts_us[w]) <= sync_us, a0))[1], range(1, nv + 1)) AS vs,
                arrayMap(v -> arraySort(x -> (abs(x.2 - cutoff_us), x.2), arrayFilter(x -> x.1 = v AND abs(x.2 - cutoff_us) <= sync_us, a1))[1], range(1, nv + 1)) AS ve,
                arrayFilter(v -> cand[v] = 1 AND vs[v].1 != 0 AND ve[v].1 != 0, range(1, nv + 1)) AS coh
            FROM
            (
                SELECT
                    w,
                    arrayMap(x -> (x.1, x.2, x.3, ifNull(x.4, x.3 * arraySort(k -> (abs(k.2 - x.2), k.2, k.3), arrayFilter(k -> k.1 = x.1 AND abs(k.2 - x.2) <= sync_us, k0))[1].3), x.5, x.6), r0) AS a0,
                    arrayMap(x -> (x.1, x.2, x.3, ifNull(x.4, x.3 * arraySort(k -> (abs(k.2 - x.2), k.2, k.3), arrayFilter(k -> k.1 = x.1 AND abs(k.2 - x.2) <= sync_us, k1))[1].3), x.5, x.6), r1) AS a1,
                    b0, b1, k1
                FROM
                (
                    SELECT
                        w,
                        groupArrayIf((vi, ts_us, n, u, exact, bsz), src = 0 AND which = 0 AND abs(ts_us - bound) <= 3 * sync_us) AS r0,
                        groupArrayIf((vi, ts_us, n, u, exact, bsz), src = 0 AND which = 1 AND abs(ts_us - bound) <= 3 * sync_us) AS r1,
                        groupArrayIf((vi, ts_us, bs), src = 1 AND which = 1 AND bs IS NOT NULL AND rest AND cutoff_us - ts_us <= wide_us) AS b1,
                        groupArrayIf((vi, ts_us, bs), src = 1 AND which = 0 AND bs IS NOT NULL AND rest AND abs(ts_us - bound) <= sync_us) AS b0,
                        groupArrayIf((vi, ts_us, mk), src = 1 AND which = 0 AND mk IS NOT NULL AND abs(ts_us - bound) <= 3 * sync_us) AS k0,
                        groupArrayIf((vi, ts_us, mk), src = 1 AND which = 1 AND mk IS NOT NULL AND abs(ts_us - bound) <= 3 * sync_us) AS k1
                    FROM
                    (
                        SELECT
                            toUInt8(0) AS src,
                            toUInt8(indexOf(iids, instrument_id)) AS vi,
                            toUnixTimestamp64Micro(ts) AS ts_us,
                            CAST(toFloat64(value) AS Nullable(Float64)) AS n,
                            toFloat64(value_usd) AS u,
                            nil AS mk,
                            nil AS bs,
                            CAST(toUInt8(NOT endsWith(source, '@received')) AS Nullable(UInt8)) AS exact,
                            toUInt8(0) AS rest,
                            ts_bucket_s AS bsz
                        FROM mkt.readings FINAL
                        WHERE instrument_id IN iids AND metric = 'OI'
                          AND ts >= scan_from AND ts <= cutoff
                          AND recorded_at <= assembled
                        ORDER BY instrument_id, ts, startsWith(source, 'rest:') DESC, source
                        LIMIT 1 BY instrument_id, ts
                        UNION ALL
                        SELECT
                            toUInt8(1), toUInt8(indexOf(iids, instrument_id)), toUnixTimestamp64Micro(ts), nil, nil,
                            nullIf(maxIf(toFloat64(value), metric = 'MARK'), 0) AS mark,
                            (mark / nullIf(maxIf(toFloat64(value), metric = 'INDEX'), 0) - 1) * 10000,
                            NULL, startsWith(any(source), 'rest:'), NULL
                        FROM mkt.readings FINAL
                        WHERE instrument_id IN iids AND metric IN ('MARK', 'INDEX')
                          AND ts >= scan_from AND ts <= cutoff
                          AND recorded_at <= assembled
                        GROUP BY instrument_id, ts, startsWith(source, 'rest:')
                    )
                    ARRAY JOIN
                        arrayConcat(arrayEnumerate(lens_us), arrayEnumerate(lens_us)) AS w,
                        arrayConcat(arrayMap(x -> toUInt8(0), lens_us), arrayMap(x -> toUInt8(1), lens_us)) AS which,
                        arrayConcat(cuts_us, arrayMap(x -> cutoff_us, lens_us)) AS bound
                    WHERE abs(ts_us - bound) <= 3 * sync_us OR (which = 1 AND src = 1 AND cutoff_us - ts_us <= wide_us)
                    GROUP BY w
                )
            )
        )
    )
)
ARRAY JOIN out_rows AS r
ORDER BY w, series
