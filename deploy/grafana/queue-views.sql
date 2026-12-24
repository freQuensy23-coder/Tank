CREATE OR REPLACE VIEW tank_metrics.work_now AS
SELECT 'news item' AS work,
       count(*) FILTER (WHERE next_attempt_at <= now()) AS due,
       NULL::bigint AS running,
       count(*) FILTER (WHERE next_attempt_at > now()) AS scheduled,
       extract(epoch FROM now() - min(next_attempt_at) FILTER (WHERE next_attempt_at <= now())) AS oldest_due_seconds
FROM tank.items WHERE status = 'NEW'
UNION ALL
SELECT 'analyst turn',
       count(*) FILTER (WHERE s.turn_started_at IS NULL AND coalesce(s.next_turn_at, w.since) <= now()),
       count(*) FILTER (WHERE s.turn_started_at IS NOT NULL),
       count(*) FILTER (WHERE s.turn_started_at IS NULL AND s.next_turn_at > now()),
       extract(epoch FROM now() - min(greatest(s.next_turn_at, w.since))
           FILTER (WHERE s.turn_started_at IS NULL AND coalesce(s.next_turn_at, w.since) <= now()))
FROM tank.agent_sessions s
JOIN LATERAL (SELECT min(m.created_at) AS since FROM tank.agent_messages m WHERE m.session_id = s.session_id AND m.seq IS NULL) w
  ON w.since IS NOT NULL OR s.turn_started_at IS NOT NULL
WHERE s.status = 'OPEN'
UNION ALL
SELECT 'Telegram message', count(*) FILTER (WHERE next_attempt_at <= now()), NULL,
       count(*) FILTER (WHERE next_attempt_at > now()),
       extract(epoch FROM now() - min(next_attempt_at) FILTER (WHERE next_attempt_at <= now()))
FROM tank.telegram_messages WHERE direction = 'OUT' AND status = 'PENDING'
UNION ALL
SELECT 'price backfill', count(*) FILTER (WHERE backfill_status = 'PENDING'), count(*) FILTER (WHERE backfill_status = 'RUNNING'), 0,
       extract(epoch FROM now() - min(active_from) FILTER (WHERE backfill_status = 'PENDING'))
FROM tank.capture_targets WHERE expires_at IS NULL OR expires_at > now();

CREATE OR REPLACE VIEW tank_metrics.work_failed AS
SELECT observed_at AS at, 'news item' AS work, initcap(status) AS outcome FROM tank.items WHERE status IN ('FAILED', 'EXPIRED')
UNION ALL
SELECT closed_at, 'analyst session', 'Failed' FROM tank.agent_sessions WHERE status = 'FAILED'
UNION ALL
SELECT created_at, 'Telegram message', 'Failed' FROM tank.telegram_messages WHERE direction = 'OUT' AND status = 'FAILED';

GRANT SELECT ON tank_metrics.work_now, tank_metrics.work_failed TO tank_grafana_reader;
