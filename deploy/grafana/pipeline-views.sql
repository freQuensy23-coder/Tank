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
            ELSE 'Idle or finished' END AS outcome,
       extract(epoch FROM grade.at - s.opened_at) AS seconds_to_importance,
       extract(epoch FROM card.at - s.opened_at) AS seconds_to_card
FROM tank.agent_sessions s
LEFT JOIN LATERAL (SELECT min(m.created_at) AS at FROM tank.agent_messages m
    WHERE m.session_id = s.session_id AND m.kind = 'TOOL_RESULT' AND m.tool IN ('report_event', 'set_assessment') AND m.tool_status = 'OK'
          AND (m.tool = 'set_assessment' OR strpos(m.content::text, '"class') > 0)) grade ON true
LEFT JOIN LATERAL (SELECT t.sent_at AS at, k.session_id FROM tank.telegram_messages t
    JOIN tank.cards k ON k.event_id = t.event_id AND k.version = t.card_version
    WHERE t.event_id = s.event_id AND t.kind = 'CARD' AND t.sent_at IS NOT NULL
    ORDER BY t.sent_at, k.version LIMIT 1) card ON card.session_id = s.session_id;

CREATE OR REPLACE VIEW tank_metrics.model_turns AS
SELECT created_at AS at, tokens_in, tokens_out FROM tank.agent_messages WHERE kind = 'ASSISTANT';

CREATE OR REPLACE VIEW tank_metrics.analyst_watches AS
SELECT kind, status, created_at, fired_at, consumed_at IS NOT NULL AS used_by_a_decision FROM tank.watches WHERE origin = 'ANALYST';

CREATE OR REPLACE VIEW tank_metrics.card_activity AS
SELECT k.created_at, k.kind, k.class, k.session_id IS NOT NULL AS session_linked, t.status AS delivery, t.sent_at, t.attempts
FROM tank.cards k
LEFT JOIN tank.telegram_messages t ON t.event_id = k.event_id AND t.card_version = k.version AND t.kind = 'CARD';

CREATE OR REPLACE VIEW tank_metrics.publish_calls AS
SELECT m.created_at AS at,
       CASE WHEN m.tool_status <> 'OK' THEN m.tool_status
            WHEN r.published = 'true' THEN 'PUBLISHED'
            WHEN r.published = 'false' THEN 'NOT PUBLISHED'
            ELSE 'Unknown' END AS disposition,
       coalesce(r.reason, 'Unknown / unclassified') AS reason
FROM tank.agent_messages m
CROSS JOIN LATERAL (SELECT CASE WHEN strpos(m.content::text, '\u0000') = 0 AND json_typeof(m.content) = 'object'
    THEN m.content END AS content) c
CROSS JOIN LATERAL (SELECT CASE WHEN c.content ->> 'text' IS JSON OBJECT THEN (c.content ->> 'text')::json END AS shown) s
CROSS JOIN LATERAL (SELECT coalesce(s.shown ->> 'published', c.content ->> 'published') AS published,
    coalesce(s.shown ->> 'reason', c.content ->> 'reason') AS reason) r
WHERE m.kind = 'TOOL_RESULT' AND (m.tool = 'publish_card' OR m.tool = 'report_event' AND r.published IS NOT NULL);

GRANT SELECT ON tank_metrics.feed_health, tank_metrics.sessions, tank_metrics.model_turns, tank_metrics.analyst_watches,
                tank_metrics.card_activity, tank_metrics.publish_calls TO tank_grafana_reader;
