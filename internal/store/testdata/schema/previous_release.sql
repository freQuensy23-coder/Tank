INSERT INTO tank.events (event_id, statement, lifecycle, stage, stage_verified, certainty, known_at, last_news_at, class) VALUES
  ('EVT-1', 'one', 'OPEN', 'LIVE', true, 'HIGH', now() - interval '2h', now(), 'MATERIAL'),
  ('EVT-2', 'two, card not sent', 'OPEN', 'LIVE', true, 'HIGH', now() - interval '2h', now(), 'LOW'),
  ('EVT-3', 'three, no session', 'INVALIDATED', 'LIVE', true, 'HIGH', now() - interval '9d', now() - interval '9d', 'LOW'),
  ('EVT-4', 'four, a question runs', 'OPEN', 'LIVE', true, 'HIGH', now() - interval '9h', now() - interval '1h', 'LOW');
INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, turn_started_at, turn_attempts, sheet_revisions, model, prompt_version) VALUES
  ('SES-1', 'EVT-1', 'OPEN', now(), now(), now(), 0, '{}', 'm', 'p'),
  ('SES-2', 'EVT-2', 'OPEN', now(), now(), NULL, 1, '{}', 'm', 'p'),
  ('SES-4', 'EVT-4', 'OPEN', now(), now(), now(), 0, '{}', 'm', 'p'),
  ('SES-5', NULL, 'OPEN', now(), now(), now(), 0, '{}', 'm', 'p'),
  ('SES-6', NULL, 'OPEN', now(), now(), NULL, 0, '{}', 'm', 'p'),
  ('SES-7', NULL, 'OPEN', now(), now(), NULL, 0, '{}', 'm', 'p');
INSERT INTO tank.items (item_id, source_id, external_id, title, observed_at, status, session_id, outcome, relevance) VALUES
  ('ITM-1', 's', '1', 'a', now() - interval '1h', 'DONE', 'SES-1', NULL, .9),
  ('ITM-2', 's', '2', 'b', now() - interval '1h', 'DONE', 'SES-2', NULL, .9),
  ('ITM-3', 's', '3', 'c', now() - interval '9d', 'DONE', NULL, NULL, .9),
  ('ITM-5', 's', '5', 'running', now(), 'WITH_AGENT', 'SES-5', NULL, .9),
  ('ITM-6', 's', '6', 'junk', now(), 'DONE', 'SES-6', 'NO_EVENT: old news', .9),
  ('ITM-7', 's', '7', 'waits', now(), 'WITH_AGENT', 'SES-1', NULL, .9),
  ('ITM-8', 's', '8', 'fresh', now(), 'NEW', NULL, NULL, NULL),
  ('WEB-1', 'WEB', 'w1', 'a page read for card one', now() - interval '10min', 'EVIDENCE', 'SES-1', NULL, NULL),
  ('WEB-2', 'WEB', 'w2', 'a page read for card two', now() - interval '10min', 'EVIDENCE', 'SES-2', NULL, NULL),
  ('ITM-9', 's', '9', 'told after card one', now() - interval '50min', 'DONE', 'SES-1', NULL, .9);
INSERT INTO tank.event_items (reading_id, event_id, item_id, link, created_at) VALUES
  ('OBS-1', 'EVT-1', 'ITM-1', 'ORIGIN', now() - interval '20min'), ('OBS-2', 'EVT-2', 'ITM-2', 'ORIGIN', now() - interval '20min'),
  ('OBS-3', 'EVT-3', 'ITM-3', 'ORIGIN', now() - interval '9d'), ('OBS-4', 'EVT-1', 'WEB-1', 'STATE_UPDATE', now() - interval '5min'),
  ('OBS-5', 'EVT-2', 'WEB-2', 'STATE_UPDATE', now() - interval '5min'), ('OBS-6', 'EVT-1', 'ITM-9', 'CORROBORATION', now() + interval '1min');
INSERT INTO tank.agent_messages (session_id, seq, kind, dedup_key, content) VALUES
  ('SES-1', 1, 'INPUT', 'item:ITM-1', '{}'), ('SES-1', 2, 'INPUT', 'research:EVT-1', '{}'),
  ('SES-1', NULL, 'INPUT', 'item:ITM-7', '{}'), ('SES-1', NULL, 'INPUT', 'watch:CND-1', '{}'), ('SES-1', NULL, 'INPUT', 'telegram:77', '{}'),
  ('SES-2', 1, 'INPUT', 'watch:CND-6', '{}'), ('SES-2', NULL, 'INPUT', 'wake:CND-4:1', '{}'),
  ('SES-4', 1, 'INPUT', 'telegram:5', '{}'), ('SES-5', 1, 'INPUT', 'item:ITM-5', '{}');
INSERT INTO tank.agent_messages (session_id, seq, kind, dedup_key, content, created_at) VALUES
  ('SES-6', 1, 'INPUT', 'item:ITM-6', '{}', now() - interval '3h'), ('SES-6', 2, 'INPUT', 'telegram:6', '{}', now());
INSERT INTO tank.watches (watch_id, event_id, token_id, kind, origin, text, expr, due_at, expires_at, status, fired_at, created_at, every_min) VALUES
  ('CND-1', 'EVT-1', NULL, 'MILESTONE', 'ANALYST', 'vote', NULL, now(), now() + interval '2h', 'FIRED', now(), now(), NULL),
  ('CND-2', 'EVT-1', NULL, 'MILESTONE', 'ANALYST', 'unlock', NULL, now() + interval '3d', now() + interval '4d', 'ARMED', NULL, now(), NULL),
  ('CND-3', 'EVT-1', 't', 'METRIC', 'ANALYST', 'price', '{}', NULL, now() + interval '4d', 'ARMED', NULL, now(), NULL),
  ('CND-4', 'EVT-2', NULL, 'SCHEDULE', 'ANALYST', 'question', NULL, now(), now() + interval '4d', 'ARMED', NULL, now(), 30),
  ('CND-5', 'EVT-1', NULL, 'MILESTONE', 'ANALYST', 'past', NULL, now() - interval '3h', now(), 'CONFIRMED', now() - interval '3h', now(), NULL),
  ('CND-6', 'EVT-2', NULL, 'MILESTONE', 'ANALYST', 'in work', NULL, now(), now() + interval '2h', 'FIRED', now(), now(), NULL);
INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, session_id, build, created_at) VALUES
  ('EVT-1', 1, 'FIRST', 'MATERIAL', '{}', '{"text":"card one","source":{"text":"S","url":"https://x"}}', '{}', '{}', true, 'SES-1', 'b', now()),
  ('EVT-2', 1, 'FIRST', 'LOW', '{}', '{"text":"card two"}', '{}', '{}', true, 'SES-2', 'b', now()),
  ('EVT-3', 1, 'FULL', 'LOW', '{}', '{"text":"card three"}', '{}', '{}', true, NULL, 'b', now() - interval '9d' + interval '1h');
INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, event_id, card_version, status, created_at, sent_at) VALUES
  ('OUT', 'CARD', 'card:EVT-1:1', 1, 10, 'EVT-1', 1, 'SENT', now(), now()),
  ('OUT', 'CARD', 'card:EVT-2:1', 1, NULL, 'EVT-2', 1, 'PENDING', now(), NULL),
  ('OUT', 'CARD', 'card:EVT-3:1', 1, 11, 'EVT-3', 1, 'SENT', now(), now());
INSERT INTO tank.capture_targets (event_id, token_id, priority, active_from, anchor) VALUES ('EVT-1', 't', 1, now(), now());
