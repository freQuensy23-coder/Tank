WITH
cfg AS (
    SELECT @token_id::text AS token_id,
           @cutoff::timestamptz AS cutoff,
           @lookback_s::float8 * interval '1 second' AS lookback
),
inv AS MATERIALIZED (
    SELECT s.ts, s.reason, s.payload -> 'balances' AS balances
    FROM tank.supply_obs s, cfg
    WHERE s.token_id = cfg.token_id
      AND s.kind = 'EXCHANGE_INVENTORY'
      AND s.ts <= cfg.cutoff
      AND s.ts >= cfg.cutoff - cfg.lookback
),
bal AS MATERIALIZED (
    SELECT DISTINCT ON (i.ts, k.key)
           i.ts, k.key, k.venue, k.chainid, k.contract, k.commit, k.qty
    FROM inv i
    CROSS JOIN LATERAL (
        SELECT jsonb_build_array(e.v -> 'venue', e.v -> 'chainid', e.v -> 'contract', e.v -> 'wallet_list_commit') AS key,
               e.v ->> 'venue' AS venue,
               (e.v ->> 'chainid')::bigint AS chainid,
               e.v ->> 'contract' AS contract,
               e.v ->> 'wallet_list_commit' AS commit,
               (e.v ->> 'qty_native')::numeric AS qty,
               e.n
        FROM jsonb_array_elements(CASE WHEN jsonb_typeof(i.balances) = 'array' THEN i.balances ELSE '[]'::jsonb END)
             WITH ORDINALITY AS e(v, n)
        WHERE e.v -> 'complete' = 'true'::jsonb
          AND e.v ->> 'qty_native' IS NOT NULL
    ) k
    ORDER BY i.ts, k.key, k.n DESC
),
cur AS (
    SELECT ts FROM inv ORDER BY ts DESC LIMIT 1
),
prev AS (
    SELECT p.ts, p.reason
    FROM inv p, cfg
    WHERE p.ts <= cfg.cutoff - interval '1 day'
      AND p.ts >= cfg.cutoff - interval '1 day' - interval '21600 seconds'
    ORDER BY p.ts DESC
    LIMIT 1
),
cohort AS MATERIALIZED (
    SELECT n.key, n.venue, n.chainid, n.contract, n.commit, n.qty AS now_qty, o.qty AS old_qty,
           '(' || coalesce('''' || n.venue || '''', 'None') || ', ' || coalesce(n.chainid::text, 'None') || ', '
               || coalesce('''' || n.contract || '''', 'None') || ', ' || coalesce('''' || n.commit || '''', 'None') || ')' AS sort_key
    FROM bal n
    JOIN bal o ON o.key = n.key
    WHERE n.ts = (SELECT ts FROM cur)
      AND o.ts = (SELECT ts FROM prev)
      AND (SELECT reason IS NULL FROM prev)
),
tot AS MATERIALIZED (
    SELECT b.ts, sum(b.qty) AS qty
    FROM bal b
    JOIN cohort c ON c.key = b.key
    GROUP BY b.ts
    HAVING count(*) = (SELECT count(*) FROM cohort)
),
hist AS (
    SELECT t.ts, ((t.qty - o.qty) / o.qty)::float8 AS x
    FROM (SELECT r.ts, tr.qty FROM inv r JOIN tot tr ON tr.ts = r.ts) t
    CROSS JOIN LATERAL (
        SELECT p.ts
        FROM tank.supply_obs p, cfg
        WHERE p.token_id = cfg.token_id
          AND p.kind = 'EXCHANGE_INVENTORY'
          AND p.ts <= t.ts - interval '1 day'
          AND p.ts >= t.ts - interval '1 day' - interval '21600 seconds'
          AND p.ts >= cfg.cutoff - cfg.lookback
        ORDER BY p.ts DESC
        LIMIT 1
    ) pp
    JOIN tot o ON o.ts = pp.ts
    WHERE o.qty <> 0
),
venues AS (
    SELECT array_agg(venue ORDER BY sort_key COLLATE "C") AS venues,
           array_agg(chainid ORDER BY sort_key COLLATE "C") AS chainids,
           array_agg(contract ORDER BY sort_key COLLATE "C") AS contracts,
           array_agg(now_qty ORDER BY sort_key COLLATE "C") AS qty_native,
           array_agg(now_qty - old_qty ORDER BY sort_key COLLATE "C") AS chg_native,
           array_agg(CASE WHEN old_qty <> 0 THEN ((now_qty - old_qty) / old_qty)::float8 END ORDER BY sort_key COLLATE "C") AS chg_pct
    FROM cohort
)
SELECT w.name AS "window",
       (SELECT ts FROM cur) AS current_at,
       (SELECT ts FROM prev) AS previous_at,
       (SELECT min(ts) FROM inv) AS first_at,
       (SELECT jsonb_array_length(balances) FROM inv WHERE ts = (SELECT ts FROM cur)
            AND jsonb_typeof(balances) = 'array') AS observed_balances,
       (SELECT count(*) FROM bal WHERE ts = (SELECT ts FROM cur)) AS complete_balances,
       (SELECT count(*) FROM cohort) AS comparable_balances,
       (SELECT sum(old_qty) FROM cohort) AS base,
       (SELECT sum(now_qty) FROM cohort) AS total,
       (SELECT sum(now_qty - old_qty) FROM cohort) AS change,
       (SELECT CASE WHEN sum(old_qty) <> 0 THEN (sum(now_qty - old_qty) / sum(old_qty))::float8 END FROM cohort) AS pct,
       count(h.x) AS samples,
       percentile_cont(0.025) WITHIN GROUP (ORDER BY h.x) AS normal_low,
       percentile_cont(0.975) WITHIN GROUP (ORDER BY h.x) AS normal_high,
       coalesce((SELECT venues FROM venues), '{}') AS venues,
       coalesce((SELECT chainids FROM venues), '{}') AS chainids,
       coalesce((SELECT contracts FROM venues), '{}') AS contracts,
       coalesce((SELECT qty_native FROM venues), '{}') AS qty_native,
       coalesce((SELECT chg_native FROM venues), '{}') AS chg_native,
       coalesce((SELECT chg_pct FROM venues), '{}') AS chg_pct
FROM unnest(@names::text[], @starts::timestamptz[]) WITH ORDINALITY AS w(name, start, n)
LEFT JOIN hist h ON h.ts < w.start
GROUP BY w.n, w.name
ORDER BY w.n
