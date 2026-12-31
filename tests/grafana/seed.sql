\set ON_ERROR_STOP on
BEGIN;
SET session_replication_role = replica;
INSERT INTO tank.feeds (source_id, feed, cursor, last_poll_at, last_ok_at, last_error, not_before, recent_reads) VALUES
    ('S01', 'rss', '{}', '2026-01-01 00:10Z', '2026-01-01 00:10Z', NULL, '2026-01-01 00:00Z', '{t,t,f,t}'),
    ('S02', 'page', '{}', '2026-01-01 00:11Z', NULL, 'HTTP 503', '2100-01-01 00:00Z', '{f,f}'),
    ('S03', 'json', '{}', NULL, NULL, NULL, NULL, '{}');
INSERT INTO tank.events (event_id, statement, lifecycle, known_at, last_news_at)
SELECT 'e' || n, 'e' || n, 'OPEN', '2026-01-01 00:00Z', '2026-01-01 00:00Z' FROM generate_series(1, 7) n;

INSERT INTO tank.agent_sessions (session_id, event_id, status, status_reason, opened_at, last_input_at, closed_at, turn_started_at, next_turn_at,
                                 sheet_revisions, model, prompt_version)
SELECT id, event, status, reason, at::timestamptz, at::timestamptz, closed::timestamptz, turn::timestamptz, next, '{}', 'm', 'p' FROM (VALUES
    ('idle',    'e1', 'OPEN',   NULL,         '2026-01-01 00:00Z', NULL,                NULL,                NULL::timestamptz),
    ('slow',    'e2', 'CLOSED', 'RETENTION',  '2026-01-01 00:01Z', '2026-01-02 00:00Z', NULL,                NULL),
    ('failed',  'e3', 'FAILED', 'model_rate_limited_error', '2026-01-01 00:10Z', '2026-01-01 00:12Z', NULL,  NULL),
    ('unknown', 'e4', 'FAILED', NULL,         '2026-01-01 00:11Z', '2026-01-01 00:13Z', NULL,                NULL),
    ('running', 'e5', 'OPEN',   NULL,         '2026-01-01 00:12Z', NULL,                '2026-01-01 00:12Z', NULL),
    ('waiting', 'e6', 'OPEN',   NULL,         '2026-01-01 00:13Z', NULL,                NULL,                NULL),
    ('retry',   'e7', 'OPEN',   NULL,         '2026-01-01 00:14Z', NULL,                NULL,                now() + interval '1 hour')
) AS s(id, event, status, reason, at, closed, turn, next);
INSERT INTO tank.agent_messages (session_id, seq, kind, dedup_key, content, created_at)
SELECT session, seq, kind, key, '{}', at::timestamptz FROM (VALUES
    ('idle',    1,    'INPUT',     'item:i5',    '2026-01-01 00:00Z'),
    ('idle',    2,    'ASSISTANT', NULL,         '2026-01-01 00:02Z'),
    ('idle',    3,    'ASSISTANT', NULL,         '2026-01-01 00:04Z'),
    ('idle',    4,    'INPUT',     'item:i7',    '2026-01-01 00:10:30Z'),
    ('idle',    5,    'ASSISTANT', NULL,         '2026-01-01 00:11Z'),
    ('idle',    6,    'INPUT',     'telegram:1', '2026-01-01 00:12Z'),
    ('slow',    1,    'INPUT',     'item:i8',    '2026-01-01 00:01Z'),
    ('slow',    2,    'ASSISTANT', NULL,         '2026-01-01 00:05Z'),
    ('failed',  1,    'INPUT',     'item:i9',    '2026-01-01 00:10Z'),
    ('waiting', NULL, 'INPUT',     'item:i10',   '2026-01-01 00:13Z'),
    ('retry',   NULL, 'INPUT',     'item:i11',   '2026-01-01 00:14Z')
) AS m(session, seq, kind, key, at);

INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status, outcome, event_id, next_attempt_at)
SELECT id, 'S01', id, at::timestamptz, status, outcome, event, now() + delay FROM (VALUES
    ('i1',  'NEW',        NULL,             NULL, '2026-01-01 00:05Z', interval '-10 seconds'),
    ('i2',  'NEW',        NULL,             NULL, '2026-01-01 00:05Z', interval '-20 seconds'),
    ('i3',  'NEW',        NULL,             NULL, '2026-01-01 00:05Z', interval '1 hour'),
    ('i4',  'EXPIRED',    'HTTP 503',       NULL, '2026-01-01 00:05Z', interval '0'),
    ('i5',  'DONE',       NULL,             'e1', '2026-01-01 00:05Z', interval '0'),
    ('i6',  'FAILED',     'HTTP 404',       NULL, '2026-01-01 00:05Z', interval '0'),
    ('i7',  'DONE',       NULL,             'e1', '2026-01-01 00:05Z', interval '0'),
    ('i8',  'DONE',       NULL,             'e2', '2026-01-01 00:05Z', interval '0'),
    ('i9',  'FAILED',     'SESSION_FAILED', 'e3', '2026-01-01 00:05Z', interval '0'),
    ('i10', 'WITH_AGENT', NULL,             'e6', '2025-12-31 23:00Z', interval '0'),
    ('i11', 'WITH_AGENT', NULL,             'e7', '2026-01-01 00:06Z', interval '0'),
    ('i12', 'FAILED',     'SESSION_FAILED', 'e4', '2025-12-31 23:00Z', interval '0')
) AS i(id, status, outcome, event, at, delay);
INSERT INTO tank.milestones (milestone_id, event_id, text, due_at, status, fired_at, created_at)
SELECT id, event, text, due::timestamptz, status, fired::timestamptz, '2026-01-01 00:05Z' FROM (VALUES
    ('m1', 'e1', 'vote ends', '2026-02-01 00:00Z', 'ARMED',     NULL),
    ('m2', 'e2', 'unlock',    '2026-01-20 00:00Z', 'ARMED',     NULL),
    ('m3', 'e2', 'hearing',   '2026-01-01 00:10Z', 'FIRED',     '2026-01-01 00:10Z'),
    ('m4', 'e2', 'old vote',  '2026-01-10 00:00Z', 'CANCELLED', NULL)
) AS m(id, event, text, due, status, fired);
INSERT INTO tank.decisions (decision_id, event_id, session_id, news_key, item_id, milestone_id, send, text, reason, model, prompt_version, build, created_at)
SELECT id, event, session, key, item, milestone, send, CASE WHEN send THEN id END, 'r', 'm', 'p', 'b', at::timestamptz FROM (VALUES
    ('d1', 'e1', 'idle', 'item:i5',      'i5', NULL, true,  '2026-01-01 00:08Z'),
    ('d2', 'e1', 'idle', 'telegram:1',   NULL, NULL, true,  '2026-01-01 00:09Z'),
    ('d3', 'e1', 'idle', 'item:i7',      'i7', NULL, false, '2026-01-01 00:12Z'),
    ('d4', 'e2', 'slow', 'milestone:m3', NULL, 'm3', false, '2026-01-01 00:13Z'),
    ('d5', 'e2', 'slow', 'item:i8',      'i8', NULL, true,  '2026-01-01 00:14Z')
) AS d(id, event, session, key, item, milestone, send, at);
INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, event_id, decision_id, content, status, next_attempt_at, created_at, sent_at)
SELECT 'OUT', kind, 'k' || row_number() OVER (), 1, message, event, decision, CASE kind WHEN 'NOTICE' THEN '{}'::jsonb END, status, next, at::timestamptz, sent::timestamptz FROM (VALUES
    ('ALERT',  1,    'e1', 'd1', 'SENT',    now(), '2026-01-01 00:08Z', '2026-01-01 00:08:20Z'),
    ('ALERT',  NULL, 'e1', 'd2', 'FAILED',  now(), '2026-01-01 00:09Z', NULL),
    ('ALERT',  NULL, 'e2', 'd5', 'PENDING', now() + interval '1 hour', '2026-01-01 00:14Z', NULL),
    ('NOTICE', NULL, NULL, NULL, 'PENDING', now() - interval '1 minute', '2026-01-01 00:06Z', NULL),
    ('NOTICE', NULL, NULL, NULL, 'PENDING', now() + interval '1 hour', '2026-01-01 00:06Z', NULL)
) AS t(kind, message, event, decision, status, next, at, sent);
INSERT INTO tank.capture_targets (event_id, token_id, active_from, expires_at, anchor, backfill_status) VALUES
    ('e1', 'a', now(), now() + interval '1 day', now(), 'PENDING'), ('e1', 'b', now(), now() + interval '1 day', now(), 'RUNNING'),
    ('e1', 'c', now(), now() - interval '1 day', now(), 'PENDING');
COMMIT;
