\set ON_ERROR_STOP on
BEGIN;
SET session_replication_role = replica;
INSERT INTO tank.feeds (source_id, feed, cursor, last_poll_at, last_ok_at, last_error, not_before, recent_reads) VALUES
    ('S01', 'rss', '{}', '2026-01-01 00:10Z', '2026-01-01 00:10Z', NULL, '2026-01-01 00:00Z', '{t,t,f,t}'),
    ('S02', 'page', '{}', '2026-01-01 00:11Z', NULL, 'HTTP 503', '2100-01-01 00:00Z', '{f,f}'),
    ('S03', 'json', '{}', NULL, NULL, NULL, NULL, '{}');
INSERT INTO tank.events (event_id, statement, lifecycle, stage, stage_verified, certainty, known_at, last_news_at)
SELECT id, id, 'OPEN', 'x', true, 'HIGH', '2026-01-01 00:00Z', '2026-01-01 00:00Z' FROM unnest(ARRAY['e1','e2','e3']) id;

INSERT INTO tank.agent_sessions (session_id, event_id, status, status_reason, opened_at, last_input_at, closed_at, turn_started_at, next_turn_at,
                                 sheet_revisions, model, prompt_version)
SELECT id, event, status, reason, at::timestamptz, at::timestamptz, closed::timestamptz, turn::timestamptz, next, '{}', 'm', 'p' FROM (VALUES
    ('idle',    'e1', 'OPEN',   NULL,         '2026-01-01 00:00Z', NULL,                NULL,                NULL::timestamptz),
    ('slow',    'e2', 'CLOSED', 'INCOMPLETE', '2026-01-01 00:01Z', '2026-01-02 00:00Z', NULL,                NULL),
    ('failed',  NULL, 'FAILED', 'model_rate_limited_error', '2026-01-01 00:10Z', '2026-01-01 00:12Z', NULL,  NULL),
    ('unknown', NULL, 'FAILED', NULL,         '2026-01-01 00:11Z', '2026-01-01 00:13Z', NULL,                NULL),
    ('running', NULL, 'OPEN',   NULL,         '2026-01-01 00:12Z', NULL,                '2026-01-01 00:12Z', NULL),
    ('waiting', NULL, 'OPEN',   NULL,         '2026-01-01 00:13Z', NULL,                NULL,                NULL),
    ('retry',   NULL, 'OPEN',   NULL,         '2026-01-01 00:14Z', NULL,                NULL,                now() + interval '1 hour')
) AS s(id, event, status, reason, at, closed, turn, next);
INSERT INTO tank.agent_messages (session_id, seq, kind, dedup_key, call_id, tool, tool_status, content, created_at)
SELECT session, seq, kind, CASE WHEN kind = 'INPUT' THEN 'item:1' END, call, tool, state, content::json, at::timestamptz FROM (VALUES
    ('waiting', NULL, 'INPUT',       NULL, NULL,             NULL,      '{}', '2026-01-01 00:13Z'),
    ('retry',   NULL, 'INPUT',       NULL, NULL,             NULL,      '{}', '2026-01-01 00:14Z'),
    ('idle',    1,    'ASSISTANT',   NULL, NULL,             NULL,      '{}', '2026-01-01 00:00:10Z'),
    ('idle',    2,    'TOOL_RESULT', 'a',  'set_assessment', 'REFUSED', '{}', '2026-01-01 00:00:20Z'),
    ('idle',    3,    'TOOL_RESULT', 'b',  'set_assessment', 'OK',      '{}', '2026-01-01 00:01Z'),
    ('idle',    4,    'TOOL_RESULT', 'c',  'set_assessment', 'OK',      '{}', '2026-01-01 00:02Z'),
    ('idle',    5,    'ASSISTANT',   NULL, NULL,             NULL,      '{}', '2026-01-01 00:11Z'),
    ('idle',    6,    'TOOL_RESULT', 'd',  'publish_card',   'OK',      '{"published":true,"reason":"FIRST_CARD"}', '2026-01-01 00:03Z'),
    ('idle',    7,    'TOOL_RESULT', 'e',  'publish_card',   'OK',      '{"published":false,"reason":"BELOW_MAJOR"}', '2026-01-01 00:04Z'),
    ('idle',    8,    'TOOL_RESULT', 'f',  'publish_card',   'REFUSED', '{"error":"no decision"}', '2026-01-01 00:05Z'),
    ('idle',    9,    'TOOL_RESULT', 'g',  'publish_card',   'OK',      '{"published":true,"reason":"a\u0000b"}', '2026-01-01 00:06Z'),
    ('slow',    1,    'TOOL_RESULT', 'a',  'set_assessment', 'OK',      '{}', '2026-01-01 00:04Z'),
    ('slow',    2,    'TOOL_RESULT', 'b',  'report_event',   'OK',      '{"text":"{\"class\":\"LOW\",\"published\":false,\"reason\":\"LOW_CLASS\"}"}', '2026-01-01 00:05Z'),
    ('slow',    3,    'TOOL_RESULT', 'c',  'report_event',   'OK',      '{"text":"{\"recorded\":true}"}', '2026-01-01 00:06Z')
) AS m(session, seq, kind, call, tool, state, content, at);

INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, session_id, build, created_at) VALUES
    ('e1', 1, 'FULL', 'MAJOR', '{}', '{}', '{}', '{}', true, 'idle', 'b', '2026-01-01 00:03Z'),
    ('e1', 2, 'UPDATE', 'MAJOR', '{}', '{}', '{}', '{}', true, 'idle', 'b', '2026-01-01 00:05Z'),
    ('e2', 1, 'FULL', 'MAJOR', '{}', '{}', '{}', '{}', true, NULL, 'b', '2026-01-01 00:02Z'),
    ('e2', 2, 'UPDATE', 'MAJOR', '{}', '{}', '{}', '{}', true, 'slow', 'b', '2026-01-01 00:06Z'),
    ('e3', 1, 'FULL', 'MAJOR', '{}', '{}', '{}', '{}', true, NULL, 'b', '2026-01-01 00:07Z');
INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, event_id, card_version, content, status, next_attempt_at, created_at, sent_at)
SELECT direction, kind, 'k' || row_number() OVER (), 1, message, event, version, CASE kind WHEN 'NOTICE' THEN '{}'::jsonb END, status, next, at::timestamptz, sent::timestamptz FROM (VALUES
    ('OUT', 'CARD',   1,    'e1', 1,    'SENT',    now(), '2026-01-01 00:03Z', '2026-01-01 00:03:20Z'),
    ('OUT', 'CARD',   2,    'e1', 2,    'SENT',    now(), '2026-01-01 00:05Z', '2026-01-01 00:05:20Z'),
    ('OUT', 'CARD',   3,    'e2', 1,    'SENT',    now(), '2026-01-01 00:02Z', '2026-01-01 00:02:20Z'),
    ('OUT', 'CARD',   NULL, 'e2', 2,    'FAILED',  now(), '2026-01-01 00:06Z', NULL),
    ('OUT', 'NOTICE', NULL, NULL, NULL, 'PENDING', now() - interval '1 minute', '2026-01-01 00:06Z', NULL),
    ('OUT', 'NOTICE', NULL, NULL, NULL, 'PENDING', now() + interval '1 hour', '2026-01-01 00:06Z', NULL)
) AS t(direction, kind, message, event, version, status, next, at, sent);

INSERT INTO tank.watches (watch_id, event_id, token_id, kind, origin, text, expr, due_at, expires_at, status, fired_at, consumed_at, created_at)
SELECT id, 'e1', 't', kind, origin, id, expr::jsonb, '2026-01-01 00:10Z', '2026-01-01 02:00Z', status, fired::timestamptz, used::timestamptz,
       '2026-01-01 00:05Z' FROM (VALUES
    ('w1', 'METRIC',    'ANALYST',  '{}', 'ARMED',     NULL,                NULL),
    ('w2', 'REVIEW',    'ANALYST',  NULL, 'FIRED',     '2026-01-01 00:10Z', NULL),
    ('w3', 'METRIC',    'ANALYST',  '{}', 'FIRED',     '2026-01-01 00:11Z', '2026-01-01 00:12Z'),
    ('w4', 'MILESTONE', 'ANALYST',  NULL, 'CONFIRMED', NULL,                NULL),
    ('w5', 'MILESTONE', 'ANALYST',  NULL, 'EXPIRED',   NULL,                NULL),
    ('w6', 'METRIC',    'DECISION', '{}', 'FIRED',     '2026-01-01 00:11Z', NULL)
) AS w(id, kind, origin, expr, status, fired, used);
INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status, next_attempt_at)
SELECT id, 'S01', id, '2026-01-01 00:05Z', status, now() + delay FROM (VALUES
    ('i1', 'NEW',     interval '-10 seconds'), ('i2', 'NEW',  interval '-20 seconds'), ('i3', 'NEW', interval '1 hour'),
    ('i4', 'EXPIRED', interval '0'),           ('i5', 'DONE', interval '0'),           ('i6', 'FAILED', interval '0')
) AS i(id, status, delay);
INSERT INTO tank.capture_targets (event_id, token_id, priority, active_from, expires_at, anchor, backfill_status) VALUES
    ('e1', 'a', 1, now(), NULL, now(), 'PENDING'), ('e1', 'b', 1, now(), now() + interval '1 day', now(), 'RUNNING'),
    ('e1', 'c', 1, now(), now() - interval '1 day', now(), 'PENDING');
COMMIT;
