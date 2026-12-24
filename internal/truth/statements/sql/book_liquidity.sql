WITH
    {cutoff:DateTime64(6, 'UTC')} AS cutoff,
    {assembled:DateTime64(6, 'UTC')} AS assembled,
    {since:DateTime64(6, 'UTC')} AS since,
    {instrument_ids:Array(String)} AS iids,
    {groups:Array(String)} AS grps,
    {names:Array(String)} AS names,
    arrayMap(x -> toInt64(x), {lens_us:Array(String)}) AS lens,
    toInt64OrNull({anchor_us:String}) AS anchor_us,
    toInt64({interval_us:UInt64}) AS interval_us,
    toInt64({refill_us:UInt64}) AS refill_us,
    toInt64({resilience_us:UInt64}) AS resilience_us,
    toInt64(toUnixTimestamp64Micro(cutoff)) AS cutoff_us,
    arrayMap(l -> cutoff_us - l, lens) AS starts,
    fromUnixTimestamp64Micro(arrayMin(starts), 'UTC') AS first_start,
    CAST(NULL AS Nullable(Float64)) AS nil,
    CAST(NULL AS Nullable(String)) AS nils
SELECT
    window, venue, books, latest_at, latest_spread, latest_bid, latest_ask,
    latest_bid_native, latest_ask_native, latest_covered, pre_books, pre_bid, pre_ask, pre_bid_native, pre_ask_native,
    pre_native_missing, pre_depth, pre_spread, window_bid, window_ask, bars, bursts, replenished, resilient_bursts,
    burst_at, burst_replenished, burst_recovery_s, burst_resilient, ask_building,
    ask_testable_bars, ask_recovered_bars
FROM
(
    SELECT
        names[w] AS window,
        venue,
        countIf(kind = 1) AS books,
        if(latest.1 = 0, NULL, fromUnixTimestamp64Micro(latest.1, 'UTC')) AS latest_at,
        latest.2 AS latest_spread,
        latest.3 AS latest_bid,
        latest.4 AS latest_ask,
        latest.5 AS latest_bid_native,
        latest.6 AS latest_ask_native,
        latest.7 AS latest_covered,
        countIf(kind = 1 AND pre) AS pre_books,
        avgIf(bid, kind = 1 AND pre AND bid IS NOT NULL) AS pre_bid,
        avgIf(ask, kind = 1 AND pre AND ask IS NOT NULL) AS pre_ask,
        avgIf(bid_native, kind = 1 AND pre AND bid_native IS NOT NULL) AS pre_bid_native,
        avgIf(ask_native, kind = 1 AND pre AND ask_native IS NOT NULL) AS pre_ask_native,
        groupBitOrIf(toUInt8(bid_native IS NULL) + 2 * toUInt8(ask_native IS NULL), kind = 1 AND pre) AS pre_native_missing,
        avgIf(bid + ask, kind = 1 AND pre AND bid IS NOT NULL AND ask IS NOT NULL) AS pre_depth,
        avgIf(spread, kind = 1 AND pre AND spread IS NOT NULL) AS pre_spread,
        avgIf(bid, kind = 1 AND ts_us >= starts[w] AND bid IS NOT NULL) AS window_bid,
        avgIf(ask, kind = 1 AND ts_us >= starts[w] AND ask IS NOT NULL) AS window_ask,
        countIf(kind = 2 AND ts_us >= starts[w]) AS bars,
        countIf(burst AND ts_us >= starts[w]) AS bursts,
        countIf(burst AND ts_us >= starts[w] AND repl_flag = 1) AS replenished,
        countIf(burst AND ts_us >= starts[w] AND repl_flag = 1 AND resil_flag = 1) AS resilient_bursts,
        arraySort(groupArrayIf((ts_us, repl_flag, if(recovered_us != 0, (recovered_us - ts_us) / 1000000, nil), resil_flag), burst AND ts_us >= starts[w])) AS found,
        arrayMap(x -> fromUnixTimestamp64Micro(x.1, 'UTC'), found) AS burst_at,
        arrayMap(x -> x.2, found) AS burst_replenished,
        arrayMap(x -> x.3, found) AS burst_recovery_s,
        arrayMap(x -> x.4, found) AS burst_resilient,
        argMaxIf((toUInt8(ask_any IS NOT NULL), ifNull(ask_any, 0.)), ts_us, kind = 1 AND ts_us <= starts[w] AND ts_us >= starts[w] - interval_us) AS before,
        argMaxIf((toUInt8(ask_any IS NOT NULL), ifNull(ask_any, 0.)), ts_us, kind = 1) AS after,
        if(before.1 = 1 AND after.1 = 1, toUInt8(after.2 > before.2), NULL) AS ask_building,
        countIf(ask_testable AND ts_us >= starts[w]) AS ask_testable_bars,
        countIf(ask_testable AND ts_us >= starts[w] AND ask_recovered) AS ask_recovered_bars,
        argMaxIf((ts_us, spread, bid, ask, bid_native, ask_native, covered), ts_us, kind = 1) AS latest
    FROM
    (
        SELECT
            venue, ts_us, kind, spread, bid, ask, bid_native, ask_native, ask_any, covered,
            kind = 1 AND anchor_us IS NOT NULL AND ts_us >= anchor_us - 3600000000 AND ts_us < anchor_us AS pre,
            kind = 2 AND base.1 != 0 AND base.1 >= ts_us - interval_us AS has_base,
            has_base AND net IS NOT NULL AND base.2 IS NOT NULL AND net >= base.2 AS burst,
            ifNull(arrayFirst(x -> x.2 >= base.2 AND x.1 <= cutoff_us, fut_books).1, 0) AS recovered_us,
            if(burst AND ts_us + refill_us <= cutoff_us, toUInt8(recovered_us != 0), NULL) AS repl_flag,
            if(burst AND fut_low IS NOT NULL AND low IS NOT NULL AND ts_us + resilience_us <= cutoff_us, toUInt8(fut_low >= low), NULL) AS resil_flag,
            has_base AND net_ask IS NOT NULL AND base.3 IS NOT NULL AND net_ask >= base.3 AND ts_us + refill_us <= cutoff_us AS ask_testable,
            ask_testable AND arrayExists(x -> x.3 >= base.3 AND x.1 <= ts_us + refill_us, fut_books) AS ask_recovered
        FROM
        (
            SELECT
                venue, ts_us, kind, spread, bid, ask, bid_native, ask_native, ask_any, covered, low, net, net_ask,
                argMaxIf((ts_us, bid, ask_any), ts_us, kind = 1) OVER (PARTITION BY venue ORDER BY ts_us ASC, kind DESC ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING) AS base,
                groupArrayIf((ts_us, bid, ask_any), kind = 1) OVER (PARTITION BY venue ORDER BY ts_us ASC RANGE BETWEEN 1 FOLLOWING AND refill_us FOLLOWING) AS fut_books,
                minIf(low, kind = 2) OVER (PARTITION BY venue ORDER BY ts_us ASC RANGE BETWEEN 1 FOLLOWING AND resilience_us FOLLOWING) AS fut_low
            FROM
            (
                SELECT venue, ts_us, kind, spread, bid, ask, bid_native, ask_native, ask_any, covered, low, net, net_ask, ok
                FROM
                (
                    SELECT
                        grps[indexOf(iids, instrument_id)] AS venue,
                        toInt64(toUnixTimestamp64Micro(exchange_ts)) AS ts_us,
                        toUInt8(1) AS kind,
                        toNullable(toFloat64(spread_bps)) AS spread,
                        toFloat64OrNull(replaceAll(if(startsWith(range_covered_pct, '{'), JSONExtractRaw(range_covered_pct, 'bid'), range_covered_pct), '"', '')) >= {band_pct:Float64} AS bid_covered,
                        toFloat64OrNull(replaceAll(if(startsWith(range_covered_pct, '{'), JSONExtractRaw(range_covered_pct, 'ask'), range_covered_pct), '"', '')) >= {band_pct:Float64} AS ask_covered,
                        if(bid_covered, toFloat64OrNull(replaceAll(JSONExtractRaw(depth, 'bid', {band_key:String}, 'usd'), '"', '')), nil) AS bid,
                        if(ask_covered, toFloat64OrNull(replaceAll(JSONExtractRaw(depth, 'ask', {band_key:String}, 'usd'), '"', '')), nil) AS ask,
                        if(bid_covered, toFloat64OrNull(replaceAll(JSONExtractRaw(depth, 'bid', {band_key:String}, 'native'), '"', '')), nil) AS bid_native,
                        if(ask_covered, toFloat64OrNull(replaceAll(JSONExtractRaw(depth, 'ask', {band_key:String}, 'native'), '"', '')), nil) AS ask_native,
                        toFloat64OrNull(replaceAll(JSONExtractRaw(depth, 'ask', 'p1', 'usd'), '"', '')) AS ask_any,
                        range_covered_pct AS covered,
                        nil AS low,
                        nil AS net,
                        nil AS net_ask,
                        recorded_at <= assembled AS ok
                    FROM mkt.book_summaries FINAL
                    WHERE instrument_id IN iids
                      AND exchange_ts >= since - toIntervalMicrosecond(interval_us)
                      AND exchange_ts <= cutoff
                      AND integrity_ok
                )
                UNION ALL
                SELECT
                    grps[indexOf(iids, instrument_id)] AS venue,
                    toInt64(toUnixTimestamp64Micro(minute_start)) AS ts_us,
                    toUInt8(2) AS kind,
                    nil AS spread, nil AS bid, nil AS ask, nil AS bid_native, nil AS ask_native, nil AS ask_any,
                    nils AS covered,
                    toFloat64(l) AS low,
                    toFloat64(sell_usd) - toFloat64(buy_usd) AS net,
                    toFloat64(buy_usd) - toFloat64(sell_usd) AS net_ask,
                    recorded_at <= assembled AS ok
                FROM mkt.flow_bars_1m FINAL
                WHERE instrument_id IN iids
                  AND minute_start >= first_start
                  AND minute_start <= cutoff - INTERVAL 60 SECOND
                  AND complete
            )
            WHERE ok
        )
    )
    ARRAY JOIN arrayEnumerate(names) AS w
    GROUP BY w, venue
)
ORDER BY window, venue
