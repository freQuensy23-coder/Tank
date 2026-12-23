CREATE VIEW evt.preserved_market_days AS
SELECT DISTINCT span.day::date AS day
FROM evt.events e
CROSS JOIN LATERAL generate_series(
    date_trunc('day', LEAST(e.event_time, e.public_at, e.known_to_us_at) AT TIME ZONE 'UTC' - interval '24 hours'),
    date_trunc('day', GREATEST(e.event_time, e.public_at, e.known_to_us_at) AT TIME ZONE 'UTC' + interval '72 hours'),
    interval '1 day'
) AS span(day)
WHERE EXISTS (
    SELECT 1 FROM evt.ems_assessments a
    WHERE a.event_id = e.event_id AND a.class IN ('MAJOR', 'STRUCTURAL', 'STRUCTURAL_SHOCK')
);
