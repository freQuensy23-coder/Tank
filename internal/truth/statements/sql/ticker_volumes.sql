WITH
    {cutoff:DateTime64(6, 'UTC')} AS cutoff
SELECT
    instrument_id,
    max(ts) AS observed_at,
    toString(argMax(value, (ts, startsWith(source, 'rest:'), source))) AS volume_native
FROM mkt.readings FINAL
WHERE instrument_id IN {iids:Array(String)}
  AND metric = 'VOLUME_24H'
  AND ts >= cutoff - toIntervalSecond({near_s:UInt32}) AND ts <= cutoff
  AND recorded_at <= {assembled:DateTime64(6, 'UTC')}
GROUP BY instrument_id
ORDER BY instrument_id
