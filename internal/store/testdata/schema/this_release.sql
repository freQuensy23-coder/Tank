INSERT INTO tank.events (event_id, statement, lifecycle, known_at, last_news_at) VALUES
  ('EVT-N1', 'a message waits', 'OPEN', now(), now()), ('EVT-N2', 'in research', 'OPEN', now(), now()),
  ('EVT-N3', 'not sent', 'OPEN', now(), now()), ('EVT-N4', 'a question runs', 'OPEN', now(), now());
INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, turn_started_at, sheet_revisions, model, prompt_version) VALUES
  ('SES-N1', 'EVT-N1', 'OPEN', now(), now(), NULL, '{}', 'm', 'p'), ('SES-N2', 'EVT-N2', 'OPEN', now(), now(), now(), '{}', 'm', 'p'),
  ('SES-N3', 'EVT-N3', 'OPEN', now(), now(), NULL, '{}', 'm', 'p'), ('SES-N4', 'EVT-N4', 'OPEN', now(), now(), now(), '{}', 'm', 'p');
UPDATE tank.agent_sessions SET turn_started_at = now() WHERE session_id = 'SES-1';
INSERT INTO tank.items (item_id, source_id, external_id, title, observed_at, status, session_id, event_id) VALUES
  ('ITM-N1', 's', 'n1', 'a', now(), 'DONE', 'SES-N1', 'EVT-N1'), ('ITM-N2', 's', 'n2', 'b', now(), 'WITH_AGENT', 'SES-N2', 'EVT-N2'),
  ('ITM-N3', 's', 'n3', 'c', now(), 'DONE', 'SES-N3', 'EVT-N3'), ('ITM-N4', 's', 'n4', 'd', now(), 'WITH_AGENT', 'SES-N1', 'EVT-N1');
INSERT INTO tank.agent_messages (session_id, seq, kind, dedup_key, content) VALUES
  ('SES-N1', 1, 'INPUT', 'item:ITM-N1', '{}'), ('SES-N1', NULL, 'INPUT', 'item:ITM-N4', '{}'), ('SES-N1', NULL, 'INPUT', 'telegram:78', '{}'),
  ('SES-N2', 1, 'INPUT', 'item:ITM-N2', '{}'), ('SES-N2', NULL, 'INPUT', 'continue:2', '{}'), ('SES-N3', 1, 'INPUT', 'item:ITM-N3', '{}'),
  ('SES-N4', 1, 'INPUT', 'telegram:9', '{}'), ('SES-1', 3, 'INPUT', 'milestone:CND-1', '{}');
UPDATE tank.milestones SET status = 'FIRED', fired_at = now() WHERE milestone_id = 'CND-1';
INSERT INTO tank.milestones (milestone_id, event_id, text, source_id, due_at, status, fired_at, created_at) VALUES
  ('MST-1', 'EVT-N1', 'end', 'src', now() + interval '1d', 'ARMED', NULL, now()),
  ('MST-2', 'EVT-N1', 'begin', NULL, now() - interval '30h', 'FIRED', now() - interval '30h', now() - interval '40h');
INSERT INTO tank.decisions (decision_id, event_id, session_id, news_key, item_id, send, text, source_url, reason, model, prompt_version, build, created_at) VALUES
  ('DEC-A', 'EVT-N1', 'SES-N1', 'item:ITM-N1', 'ITM-N1', true, 'alert text', 'https://p', 'r', 'm', 'p', 'b', now()),
  ('DEC-B', 'EVT-N3', 'SES-N3', 'item:ITM-N3', 'ITM-N3', false, NULL, NULL, 'not new', 'm', 'p', 'b', now()),
  ('DEC-C', 'EVT-1', 'SES-1', 'telegram:6', NULL, true, 'later alert', 'https://q', 'r', 'm', 'p', 'b', now());
INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, event_id, decision_id, session_id, status, created_at, sent_at) VALUES
  ('OUT', 'ALERT', 'alert:DEC-A', 1, NULL, 'EVT-N1', 'DEC-A', 'SES-N1', 'PENDING', now(), NULL),
  ('OUT', 'ALERT', 'alert:DEC-C', 1, 21, 'EVT-1', 'DEC-C', 'SES-1', 'SENT', now(), now());
INSERT INTO tank.capture_targets (event_id, token_id, active_from, expires_at, anchor) VALUES ('EVT-N1', 't', now(), now() + interval '72 hours', now());
