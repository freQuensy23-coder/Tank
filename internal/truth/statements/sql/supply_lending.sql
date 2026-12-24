WITH
cfg AS (
    SELECT @token_id::text AS token_id,
           @cutoff::timestamptz AS cutoff
),
latest AS (
    SELECT s.payload -> 'pools' AS pools
    FROM tank.supply_obs s, cfg
    WHERE s.token_id = cfg.token_id
      AND s.kind = 'LENDING'
      AND s.ts <= cfg.cutoff
    ORDER BY s.ts DESC
    LIMIT 1
),
earlier AS (
    SELECT s.payload -> 'pools' AS pools
    FROM tank.supply_obs s, cfg
    WHERE s.token_id = cfg.token_id
      AND s.kind = 'LENDING'
      AND s.reason IS NULL
      AND s.ts <= cfg.cutoff - interval '1 day'
      AND s.ts >= cfg.cutoff - interval '1 day' - interval '1800 seconds'
    ORDER BY s.ts DESC
    LIMIT 1
),
before AS (
    SELECT DISTINCT ON (e.v ->> 'pool_id') e.v ->> 'pool_id' AS pool_id, (e.v ->> 'utilization')::float8 AS utilization
    FROM earlier,
         jsonb_array_elements(CASE WHEN jsonb_typeof(earlier.pools) = 'array' THEN earlier.pools ELSE '[]'::jsonb END)
             WITH ORDINALITY AS e(v, n)
    ORDER BY e.v ->> 'pool_id', e.n DESC
)
SELECT DISTINCT ON (p.v ->> 'pool_id')
       p.v ->> 'pool_id' AS pool_id,
       (p.v ->> 'utilization')::float8 - b.utilization AS chg_24h
FROM latest,
     jsonb_array_elements(CASE WHEN jsonb_typeof(latest.pools) = 'array' THEN latest.pools ELSE '[]'::jsonb END)
         WITH ORDINALITY AS p(v, n)
LEFT JOIN before b ON b.pool_id = p.v ->> 'pool_id'
WHERE p.v ->> 'pool_id' IS NOT NULL
ORDER BY p.v ->> 'pool_id', p.n DESC
