WITH
cfg AS (
    SELECT @token_id::text AS token_id,
           @cutoff::timestamptz AS cutoff
),
latest AS (
    SELECT DISTINCT ON (s.chain) s.chain, s.ts, s.reason, s.payload -> 'series' AS series
    FROM tank.supply_obs s, cfg
    WHERE s.token_id = cfg.token_id
      AND s.kind = 'CHAIN_LIQUIDITY'
      AND s.ts <= cfg.cutoff
    ORDER BY s.chain, s.ts DESC
),
points AS (
    SELECT l.chain, (e.v ->> 'ts')::timestamptz AS at, e.n, (e.v ->> 'supply_usd')::numeric AS usd
    FROM latest l,
         jsonb_array_elements(CASE WHEN jsonb_typeof(l.series) = 'array' THEN l.series ELSE '[]'::jsonb END)
             WITH ORDINALITY AS e(v, n)
    WHERE l.reason IS NULL
),
targets AS (
    SELECT l.chain, t.target
    FROM latest l, cfg,
         LATERAL (VALUES (cfg.cutoff), (cfg.cutoff - interval '1 day'), (cfg.cutoff - interval '7 days')) AS t(target)
),
supply AS (
    SELECT g.chain, g.target, p.usd
    FROM targets g
    CROSS JOIN LATERAL (
        SELECT q.usd
        FROM points q
        WHERE q.chain IS NOT DISTINCT FROM g.chain
          AND q.at <= g.target
          AND q.at >= g.target - interval '86400 seconds'
        ORDER BY q.at DESC, q.n DESC
        LIMIT 1
    ) p
)
SELECT l.chain,
       l.ts AS observed_at,
       l.reason,
       now_.usd AS supply_usd,
       now_.usd - day_.usd AS supply_chg_24h,
       now_.usd - week_.usd AS supply_chg_7d
FROM latest l
CROSS JOIN cfg
LEFT JOIN supply now_ ON now_.chain IS NOT DISTINCT FROM l.chain AND now_.target = cfg.cutoff
LEFT JOIN supply day_ ON day_.chain IS NOT DISTINCT FROM l.chain AND day_.target = cfg.cutoff - interval '1 day'
LEFT JOIN supply week_ ON week_.chain IS NOT DISTINCT FROM l.chain AND week_.target = cfg.cutoff - interval '7 days'
ORDER BY l.ts, l.chain
