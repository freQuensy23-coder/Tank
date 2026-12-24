WITH
    {cutoff:DateTime64(6, 'UTC')} AS cutoff,
    {instrument_ids:Array(String)} AS iids,
    {groups:Array(String)} AS grps
SELECT
    venue,
    latest.1 AS observed_at,
    latest.2 AS ask_p1,
    latest.3 AS ask_impact
FROM
(
    SELECT
        grps[indexOf(iids, instrument_id)] AS venue,
        argMax((exchange_ts, toFloat64OrNull(replaceAll(JSONExtractRaw(depth, 'ask', 'p1', 'usd'), '"', '')), ask_impact), exchange_ts) AS latest
    FROM mkt.book_summaries FINAL
    WHERE instrument_id IN iids
      AND exchange_ts >= cutoff - INTERVAL 1 HOUR AND exchange_ts <= cutoff
      AND recorded_at <= {assembled:DateTime64(6, 'UTC')} AND integrity_ok
    GROUP BY venue
)
ORDER BY venue
