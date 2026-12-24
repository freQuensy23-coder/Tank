WITH
    {cutoff:DateTime64(6, 'UTC')} AS cutoff,
    {assembled:DateTime64(6, 'UTC')} AS assembled,
    {iids:Array(String)} AS iids,
    {names:Array(String)} AS names,
    arrayMap(x -> toInt64(x), {lens_us:Array(String)}) AS lens_us,
    toInt64(toUnixTimestamp64Micro(cutoff)) AS cutoff_us,
    arrayMap(l -> cutoff_us - l, lens_us) AS starts_us,
    arrayMap(l -> cutoff_us - l + intDiv(l, 2), lens_us) AS halves_us
SELECT
    names[w] AS window,
    instrument_id,
    count() AS observations,
    countIf(side = 'LONG_LIQ') AS long_count,
    sumKahanIf(usd, side = 'LONG_LIQ') AS long_usd,
    countIf(side = 'LONG_LIQ' AND usd IS NULL) AS long_usd_missing,
    sumKahanIf(native, side = 'LONG_LIQ') AS long_native,
    countIf(side = 'LONG_LIQ' AND native IS NULL) AS long_native_missing,
    countIf(side = 'SHORT_LIQ') AS short_count,
    sumKahanIf(usd, side = 'SHORT_LIQ') AS short_usd,
    countIf(side = 'SHORT_LIQ' AND usd IS NULL) AS short_usd_missing,
    sumKahanIf(native, side = 'SHORT_LIQ') AS short_native,
    countIf(side = 'SHORT_LIQ' AND native IS NULL) AS short_native_missing,
    sumKahan(usd) AS total_usd,
    countIf(usd IS NULL) AS total_usd_missing,
    countIf(t_us < halves_us[w]) AS first_half_count,
    sumKahanIf(usd, t_us < halves_us[w]) AS first_half_usd,
    countIf(t_us < halves_us[w] AND usd IS NULL) AS first_half_usd_missing
FROM
(
    SELECT
        instrument_id, side,
        toInt64(toUnixTimestamp64Micro(ts)) AS t_us,
        toFloat64(notional_usd) AS usd,
        toNullable(toFloat64(qty_native)) AS native
    FROM mkt.liq_obs FINAL
    WHERE instrument_id IN iids
      AND ts >= fromUnixTimestamp64Micro(cutoff_us - arrayMax(lens_us), 'UTC')
      AND ts < cutoff
      AND recorded_at <= assembled
)
ARRAY JOIN arrayEnumerate(names) AS w
WHERE t_us >= starts_us[w]
GROUP BY w, instrument_id
ORDER BY w, instrument_id
