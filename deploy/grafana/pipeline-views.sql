CREATE OR REPLACE VIEW tank_metrics.feed_health AS
SELECT source_id, feed, last_poll_at, last_ok_at, last_error, not_before,
       (SELECT count(*) FILTER (WHERE ok) FROM unnest(recent_reads) ok) AS ok_reads,
       (SELECT count(*) FILTER (WHERE NOT ok) FROM unnest(recent_reads) ok) AS failed_reads
FROM tank.feeds;

CREATE OR REPLACE VIEW tank_metrics.sessions AS
SELECT s.opened_at, s.status, s.status_reason,
       CASE WHEN s.status = 'FAILED' THEN 'Execution error'
            WHEN s.status = 'OPEN' AND (s.turn_started_at IS NOT NULL OR EXISTS (
                 SELECT FROM tank.agent_messages m WHERE m.session_id = s.session_id AND m.seq IS NULL)) THEN 'Pending / running'
            WHEN s.status_reason IS NOT NULL THEN s.status_reason
            ELSE 'Idle or finished' END AS outcome
FROM tank.agent_sessions s;

CREATE OR REPLACE VIEW tank_metrics.model_turns AS
SELECT created_at AS at, tokens_in, tokens_out FROM tank.agent_messages WHERE kind = 'ASSISTANT';

CREATE OR REPLACE VIEW tank_metrics.research_waits AS
SELECT m.created_at AS routed_at, extract(epoch FROM a.started_at - m.created_at) AS seconds_to_start
FROM tank.agent_messages m
JOIN tank.agent_sessions s ON s.session_id = m.session_id
CROSS JOIN LATERAL (SELECT min(r.created_at) AS started_at FROM tank.agent_messages r
    WHERE r.session_id = m.session_id AND r.kind = 'ASSISTANT' AND r.seq > m.seq) a
WHERE m.kind = 'INPUT' AND starts_with(m.dedup_key, 'item:') AND (a.started_at IS NOT NULL OR s.status = 'OPEN');

CREATE OR REPLACE VIEW tank_metrics.decisions AS
SELECT d.created_at, d.event_id, d.send, extract(epoch FROM d.created_at - i.observed_at) AS seconds_to_decision,
       t.status AS delivery, t.sent_at
FROM tank.decisions d
LEFT JOIN tank.items i ON i.item_id = d.item_id
LEFT JOIN tank.telegram_messages t ON t.decision_id = d.decision_id;

CREATE OR REPLACE VIEW tank_metrics.undecided_articles AS
SELECT observed_at, status, outcome FROM tank.items WHERE status IN ('WITH_AGENT', 'FAILED') AND event_id IS NOT NULL;

CREATE OR REPLACE VIEW tank_metrics.milestones AS
SELECT event_id, text, status, due_at, fired_at, created_at FROM tank.milestones;

GRANT SELECT ON tank_metrics.feed_health, tank_metrics.sessions, tank_metrics.model_turns, tank_metrics.research_waits,
                tank_metrics.decisions, tank_metrics.undecided_articles, tank_metrics.milestones TO tank_grafana_reader;
