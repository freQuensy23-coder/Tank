-- Walks one news item through the whole path on a DISPOSABLE database that holds only postgres.sql, then
-- tries every forbidden write. Any failed check raises an error and stops the script.
-- Run: psql -X -U postgres -d <db> -v ON_ERROR_STOP=1 -f smoke.sql      (superuser; local logins without password)
-- It creates the schema smoke and the extension dblink (a second connection, to test locks). Do not run it twice.
\set ON_ERROR_STOP 1
\set QUIET 1
\pset format unaligned
\pset tuples_only on
SET client_min_messages = warning;

CREATE EXTENSION dblink;
CREATE SCHEMA smoke;
GRANT USAGE ON SCHEMA smoke TO PUBLIC;
GRANT EXECUTE ON FUNCTION dblink_connect_u(text, text) TO tank;
CREATE FUNCTION smoke.ok(cond boolean, label text) RETURNS text LANGUAGE plpgsql AS $$
BEGIN
  IF cond IS NOT TRUE THEN RAISE EXCEPTION 'CHECK FAILED: %', label; END IF;
  RETURN 'ok      ' || label;
END $$;
-- Runs a statement with the rights of the caller and expects it to fail in exactly one way.
-- want: name of the constraint or unique index, or an SQLSTATE.
CREATE FUNCTION smoke.refused(label text, want text, stmt text) RETURNS text LANGUAGE plpgsql AS $$
DECLARE code text; con text; col text;
BEGIN
  BEGIN
    EXECUTE stmt;
    RAISE EXCEPTION USING errcode = 'ZZ999', message = 'accepted';
  EXCEPTION WHEN OTHERS THEN
    GET STACKED DIAGNOSTICS code = RETURNED_SQLSTATE, con = CONSTRAINT_NAME, col = COLUMN_NAME;
  END;
  IF want NOT IN (code, con, code || ':' || col) THEN
    RAISE EXCEPTION 'CHECK FAILED: % - wanted %, got % %', label, want, code, con;
  END IF;
  RETURN 'refused ' || label || '  [' || want || ']';
END $$;
CREATE FUNCTION smoke.plan(stmt text) RETURNS text LANGUAGE plpgsql AS $$
DECLARE r text; a text := '';
BEGIN FOR r IN EXECUTE 'EXPLAIN (COSTS OFF) ' || stmt LOOP a := a || '          ' || r || E'\n'; END LOOP; RETURN rtrim(a, E'\n'); END $$;
CREATE FUNCTION smoke.changed(stmt text) RETURNS int LANGUAGE plpgsql AS $$
DECLARE n int; BEGIN EXECUTE stmt; GET DIAGNOSTICS n = ROW_COUNT; RETURN n; END $$;

-- Background volume, so that the planner has a real choice: 30,000 old items, of which few are NEW.
INSERT INTO tank.items (item_id, source_id, external_id, title, body, content_hash, url, observed_at, status, next_attempt_at)
SELECT 'old-' || i, 'S01', 'old-' || i, 'title ' || i, 'word' || i || ' common', md5(i::text), 'https://x.io/' || i,
       now() - i * interval '1 minute', CASE WHEN i % 100 = 0 THEN 'NEW' ELSE 'DONE' END, now() + interval '1 day'
FROM generate_series(1, 30000) i;
INSERT INTO tank.events (event_id, statement, lifecycle, known_at, last_news_at)
SELECT 'old-' || i, 'statement ' || i, 'CLOSED', now() - i * interval '1 hour', now() - i * interval '1 hour'
FROM generate_series(1, 5000) i;
VACUUM ANALYZE tank.items; VACUUM ANALYZE tank.events;  -- as autovacuum does; it also flushes the pending lists of the GIN indexes

\c - tank
SET client_min_messages = warning;
\echo '== 1 feed poll: position and item in one transaction'
INSERT INTO tank.feeds (source_id, feed, cursor) VALUES ('S14', 'news', '{"etag":"a"}');
BEGIN;
UPDATE tank.feeds SET cursor = '{"etag":"b"}', last_poll_at = now(), last_ok_at = now(),
       recent_reads = (recent_reads || true)[greatest(1, cardinality(recent_reads) - 48):] WHERE source_id = 'S14' AND feed = 'news';
INSERT INTO tank.items (item_id, source_id, external_id, feed, url, title, body, content_hash, observed_at, status, priority)
VALUES ('it-1', 'S14', 'n-1', 'news', 'https://x.io/n1', 'Aave turns on the fee switch', 'AAVE holders vote fee switch LIVE', 'h1', now(), 'NEW', 0),
       ('it-2', 'S14', 'n-2', 'news', 'https://x.io/n2', 'Fee switch details', 'More about the fee switch', 'h2', now(), 'NEW', 0)
ON CONFLICT (source_id, external_id) DO NOTHING;
ROLLBACK;
SELECT smoke.ok((SELECT cursor->>'etag' = 'a' FROM tank.feeds WHERE source_id = 'S14') AND NOT EXISTS (SELECT 1 FROM tank.items WHERE source_id = 'S14'),
  'a crash before commit leaves neither the new position nor the items');
BEGIN;
UPDATE tank.feeds SET cursor = '{"etag":"b"}', last_poll_at = now(), last_ok_at = now(),
       recent_reads = (recent_reads || true)[greatest(1, cardinality(recent_reads) - 48):] WHERE source_id = 'S14' AND feed = 'news';
INSERT INTO tank.items (item_id, source_id, external_id, feed, url, title, body, content_hash, observed_at, status, priority)
VALUES ('it-1', 'S14', 'n-1', 'news', 'https://x.io/n1', 'Aave turns on the fee switch', 'AAVE holders vote fee switch LIVE', 'h1', now(), 'NEW', 0),
       ('it-2', 'S14', 'n-2', 'news', 'https://x.io/n2', 'Fee switch details', 'More about the fee switch', 'h2', now(), 'NEW', 0);
COMMIT;
SELECT smoke.refused('the same publication a second time', 'items_source_id_external_id_key',
  $$INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status) VALUES ('it-x', 'S14', 'n-1', now(), 'NEW')$$);
SELECT smoke.refused('an unknown item status', 'items_status_check', $$UPDATE tank.items SET status = 'QUEUED' WHERE item_id = 'it-1'$$);
SELECT smoke.refused('DUPLICATE without the original', 'items_duplicate_check', $$UPDATE tank.items SET status = 'DUPLICATE' WHERE item_id = 'it-1'$$);
SELECT smoke.refused('DUPLICATE of an item that does not exist', 'items_duplicate_of_fkey', $$UPDATE tank.items SET status = 'DUPLICATE', duplicate_of = 'nope' WHERE item_id = 'it-1'$$);
SELECT smoke.refused('an unknown time precision', 'items_published_precision_check', $$UPDATE tank.items SET published_precision = 'MINUTE' WHERE item_id = 'it-1'$$);
SELECT smoke.refused('more than 50 remembered reads', 'feeds_recent_reads_max', $$UPDATE tank.feeds SET recent_reads = array_fill(true, ARRAY[51])$$);
SELECT smoke.refused('the same feed twice', 'feeds_pkey', $$INSERT INTO tank.feeds (source_id, feed, cursor) VALUES ('S14', 'news', '{}')$$);

\echo '== 2 filter and route: claim through the partial index'
\set claim 'SELECT item_id FROM tank.items WHERE status = ''NEW'' AND next_attempt_at <= now() ORDER BY priority, next_attempt_at LIMIT 1 FOR UPDATE SKIP LOCKED'
SELECT smoke.plan(:'claim');
SELECT smoke.ok(smoke.plan(:'claim') LIKE '%items_claim_idx%', 'the claim uses items_claim_idx');
SELECT dblink_connect_u('other', 'dbname=' || current_database() || ' user=tank') = 'OK' AS connected \gset
BEGIN;
:claim \gset first_
SELECT smoke.ok((SELECT item_id FROM dblink('other', :'claim') AS t(item_id text)) NOT IN (:'first_item_id'),
  'a second worker skips the locked row and gets the other item');
UPDATE tank.items SET relevance = 0.9, scoring_calls = 1, scoring_tokens_in = 900, scored_at = now(),
       route = '{"decision":"NEW_EVENT","candidates":[]}' WHERE item_id = :'first_item_id';
COMMIT;
SELECT smoke.ok((SELECT count(*) = 1 FROM tank.items WHERE source_id = 'S14' AND relevance = 0.9), 'the filter score is stored exactly, so it is not asked again');
\set words 'SELECT item_id FROM tank.items WHERE search @@ websearch_to_tsquery(''simple'', ''"fee switch" AAVE'')'
SELECT smoke.ok(smoke.plan(:'words') LIKE '%items_search_idx%' AND (SELECT string_agg(item_id, ',') = 'it-1' FROM (:words) q), 'search by words uses items_search_idx and finds the item');
\set byurl 'SELECT item_id FROM tank.items WHERE url = ''https://x.io/n1'''
SELECT smoke.ok(smoke.plan(:'byurl') LIKE '%items_url_idx%', 'lookup by address uses items_url_idx');
SELECT smoke.ok(smoke.changed(format($$UPDATE tank.items SET url = 'https://x.io/?' || (SELECT string_agg(md5(i::text), '') FROM generate_series(1, 200) i) WHERE item_id = 'old-1'$$)) = 1,
  'an address of 6,400 characters is stored');

\echo '== 3 story, session and messages'
BEGIN;
INSERT INTO tank.events (event_id, statement, token_ids, lifecycle, known_at, last_news_at) VALUES ('ev-1', 'Aave turns on the fee switch', '{AAVE}', 'OPEN', now(), now());
INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
VALUES ('se-1', 'ev-1', 'OPEN', now(), now(), '{"AAVE":3}', 'm', 'p');
INSERT INTO tank.agent_messages (session_id, kind, dedup_key, content) VALUES ('se-1', 'INPUT', 'item:it-1', '{"item_id":"it-1"}');
UPDATE tank.items SET status = 'WITH_AGENT', event_id = 'ev-1', session_id = 'se-1' WHERE item_id = 'it-1';
COMMIT;
SELECT smoke.refused('the same input in one session twice', 'agent_messages_session_id_dedup_key_key',
  $$INSERT INTO tank.agent_messages (session_id, kind, dedup_key, content) VALUES ('se-1', 'INPUT', 'item:it-1', '{}')$$);
SELECT smoke.refused('an input without a key', 'agent_messages_input_check', $$INSERT INTO tank.agent_messages (session_id, kind, content) VALUES ('se-1', 'INPUT', '{}')$$);
SELECT smoke.refused('a model answer without a place in the conversation', 'agent_messages_input_check', $$INSERT INTO tank.agent_messages (session_id, kind, content) VALUES ('se-1', 'ASSISTANT', '{}')$$);
UPDATE tank.agent_messages SET seq = 1 WHERE session_id = 'se-1' AND dedup_key = 'item:it-1';
INSERT INTO tank.agent_messages (session_id, seq, kind, content, tokens_in, tokens_out)
VALUES ('se-1', 2, 'ASSISTANT', '{"text":"nul \u0000 and 1.10 stay","calls":["c1"]}', 1000, 50);
SELECT smoke.ok((SELECT content::text LIKE '%\\u0000 and 1.10%' FROM tank.agent_messages WHERE session_id = 'se-1' AND seq = 2), 'content keeps \u0000 and the number exactly');
SELECT smoke.refused('jsonb would refuse the same text', '22P05', $$SELECT '{"text":"\u0000"}'::jsonb$$);
SELECT smoke.refused('two messages at one place', 'agent_messages_session_id_seq_key', $$INSERT INTO tank.agent_messages (session_id, seq, kind, content) VALUES ('se-1', 2, 'ASSISTANT', '{}')$$);
SELECT smoke.refused('a message of an unknown session', 'agent_messages_session_id_fkey', $$INSERT INTO tank.agent_messages (session_id, seq, kind, content) VALUES ('nope', 1, 'ASSISTANT', '{}')$$);
SELECT smoke.refused('an unknown message kind', 'agent_messages_kind_check', $$INSERT INTO tank.agent_messages (session_id, seq, kind, content) VALUES ('se-1', 9, 'NOTE', '{}')$$);
SELECT smoke.refused('a summary that does not say what it replaces', 'agent_messages_summary_check', $$INSERT INTO tank.agent_messages (session_id, seq, kind, content) VALUES ('se-1', 9, 'SUMMARY', '{}')$$);
SELECT smoke.refused('an item of an unknown story', 'items_event_id_fkey', $$UPDATE tank.items SET event_id = 'nope' WHERE item_id = 'it-1'$$);

\echo '== 4 decide: the decision, its message and the tool result in one transaction'
\set decided 'WITH d AS (INSERT INTO tank.decisions (decision_id, event_id, session_id, news_key, item_id, send, text, source_url, reason, model, prompt_version, build, created_at) VALUES (''de-1'', ''ev-1'', ''se-1'', ''item:it-1'', ''it-1'', true, ''Aave turned the fee switch on.'', ''https://x.io/n1'', ''new, large, clear'', ''m'', ''p'', ''b1'', now()) RETURNING decision_id, event_id, session_id) INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, event_id, decision_id, session_id, status, created_at) SELECT ''OUT'', ''ALERT'', ''alert:'' || decision_id, -100, event_id, decision_id, session_id, ''PENDING'', now() FROM d'
BEGIN;
SELECT smoke.changed(:'decided') AS n \gset
ROLLBACK;
SELECT smoke.ok(:n = 1 AND NOT EXISTS (SELECT 1 FROM tank.decisions) AND NOT EXISTS (SELECT 1 FROM tank.telegram_messages), 'a crash before commit leaves neither the decision nor the message');
BEGIN;
SELECT smoke.changed(:'decided') AS n \gset
UPDATE tank.events SET statement = 'Aave fee switch is live' WHERE event_id = 'ev-1';
INSERT INTO tank.agent_messages (session_id, seq, kind, call_id, tool, tool_status, content) VALUES ('se-1', 3, 'TOOL_RESULT', 'c1', 'decide', 'OK', '{"recorded":true}');
COMMIT;
SELECT smoke.refused('the result of one tool call twice', 'agent_messages_one_result_idx',
  $$INSERT INTO tank.agent_messages (session_id, seq, kind, call_id, tool, tool_status, content) VALUES ('se-1', 4, 'TOOL_RESULT', 'c1', 'decide', 'OK', '{}')$$);
SELECT smoke.refused('the repeated call together with its effect', 'agent_messages_one_result_idx',
  $$WITH e AS (INSERT INTO tank.milestones (milestone_id, event_id, text, due_at, status, created_at) VALUES ('mi-dup', 'ev-1', 'x', now(), 'ARMED', now()) RETURNING 1)
    INSERT INTO tank.agent_messages (session_id, seq, kind, call_id, tool, tool_status, content) SELECT 'se-1', 4, 'TOOL_RESULT', 'c1', 'decide', 'OK', '{}' FROM e$$);
SELECT smoke.ok(NOT EXISTS (SELECT 1 FROM tank.milestones WHERE milestone_id = 'mi-dup'), 'and its effect is gone with it');
SELECT smoke.refused('a tool result without a call id', 'agent_messages_tool_check', $$INSERT INTO tank.agent_messages (session_id, seq, kind, tool, tool_status, content) VALUES ('se-1', 4, 'TOOL_RESULT', 'x', 'OK', '{}')$$);
SELECT smoke.refused('an unknown tool status', 'agent_messages_tool_status_check', $$INSERT INTO tank.agent_messages (session_id, seq, kind, call_id, tool, tool_status, content) VALUES ('se-1', 4, 'TOOL_RESULT', 'c9', 'x', 'FINE', '{}')$$);
SELECT smoke.refused('a decision: ' || label, want, 'INSERT INTO tank.decisions (decision_id, event_id, session_id, news_key, item_id, milestone_id, send, text, source_url, reason, model, prompt_version, build, created_at) VALUES (' || vals || ', ''r'', ''m'', ''p'', ''b'', now())') FROM (VALUES
  ('the second one on the same news', 'decisions_session_id_news_key_key', $$'de-x', 'ev-1', 'se-1', 'item:it-1', 'it-1', NULL, false, NULL, NULL$$),
  ('one id twice', 'decisions_pkey', $$'de-1', 'ev-1', 'se-1', 'item:x', NULL, NULL, false, NULL, NULL$$),
  ('to send without a text', 'decisions_text_check', $$'de-x', 'ev-1', 'se-1', 'item:x', NULL, NULL, true, NULL, 'https://x.io'$$),
  ('not to send, with a text', 'decisions_text_check', $$'de-x', 'ev-1', 'se-1', 'item:x', NULL, NULL, false, 'x', NULL$$),
  ('not to send, with a source', 'decisions_source_check', $$'de-x', 'ev-1', 'se-1', 'item:x', NULL, NULL, false, NULL, 'https://x.io'$$),
  ('about an unknown story', 'decisions_event_id_fkey', $$'de-x', 'nope', 'se-1', 'item:x', NULL, NULL, false, NULL, NULL$$),
  ('of an unknown session', 'decisions_session_id_fkey', $$'de-x', 'ev-1', 'nope', 'item:x', NULL, NULL, false, NULL, NULL$$),
  ('about an unknown item', 'decisions_item_id_fkey', $$'de-x', 'ev-1', 'se-1', 'item:x', 'nope', NULL, false, NULL, NULL$$),
  ('about an unknown date', 'decisions_milestone_id_fkey', $$'de-x', 'ev-1', 'se-1', 'item:x', NULL, 'nope', false, NULL, NULL$$)) v(label, want, vals);
SELECT smoke.refused('a decision without a reason', '23502:reason', $$INSERT INTO tank.decisions (decision_id, event_id, session_id, news_key, send, model, prompt_version, build, created_at) VALUES ('de-x', 'ev-1', 'se-1', 'item:x', false, 'm', 'p', 'b', now())$$);
SELECT smoke.refused('a second open session for the event', 'agent_sessions_one_open_idx',
  $$INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version) VALUES ('se-x', 'ev-1', 'OPEN', now(), now(), '{}', 'm', 'p')$$);
SELECT smoke.refused('a closed session without a closing time', 'agent_sessions_closed_check', $$UPDATE tank.agent_sessions SET status = 'CLOSED' WHERE session_id = 'se-1'$$);
SELECT smoke.refused('an unknown session status', 'agent_sessions_status_check', $$UPDATE tank.agent_sessions SET status = 'IDLE', closed_at = now() WHERE session_id = 'se-1'$$);
SELECT smoke.refused('an unknown lifecycle', 'events_lifecycle_check', $$UPDATE tank.events SET lifecycle = 'ALERTED' WHERE event_id = 'ev-1'$$);
SELECT smoke.ok((SELECT count(*) BETWEEN 4 AND 6 AND bool_and(day BETWEEN current_date - 3 AND current_date + 5) FROM tank.preserved_market_days), 'the days around a story with a sent message are listed for raw trades');

\echo '== 5 dates, and the merge of two stories'
INSERT INTO tank.milestones (milestone_id, event_id, text, source_id, due_at, status, created_at) VALUES ('mi-0', 'ev-1', 'VOTE_END', 'S14', now(), 'ARMED', now() - interval '1 hour');
SELECT smoke.refused('an unknown status of a date', 'milestones_status_check', $$UPDATE tank.milestones SET status = 'MISSED' WHERE milestone_id = 'mi-0'$$);
SELECT smoke.refused('FIRED without a time', 'milestones_fired_check', $$UPDATE tank.milestones SET status = 'FIRED' WHERE milestone_id = 'mi-0'$$);
SELECT smoke.refused('a time without FIRED', 'milestones_fired_check', $$UPDATE tank.milestones SET fired_at = now() WHERE milestone_id = 'mi-0'$$);
SELECT smoke.refused('a date of an unknown story', 'milestones_event_id_fkey', $$UPDATE tank.milestones SET event_id = 'nope' WHERE milestone_id = 'mi-0'$$);
SELECT smoke.refused('a named date without a time', '23502:due_at', $$INSERT INTO tank.milestones (milestone_id, event_id, text, status, created_at) VALUES ('mi-x', 'ev-1', 'x', 'ARMED', now())$$);
INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status) VALUES ('it-3', 'S14', 'n-3', now(), 'NEW');
BEGIN;
INSERT INTO tank.events (event_id, statement, token_ids, lifecycle, known_at, last_news_at) VALUES ('ev-2', 'Fee switch, again', '{AAVE}', 'OPEN', now() + interval '1 minute', now());
INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version) VALUES ('se-2', 'ev-2', 'OPEN', now(), now(), '{}', 'm', 'p');
INSERT INTO tank.agent_messages (session_id, kind, dedup_key, content) VALUES ('se-2', 'INPUT', 'item:it-2', '{"item_id":"it-2"}'), ('se-2', 'INPUT', 'telegram:9', '{"text":"a question to this conversation"}');
INSERT INTO tank.agent_messages (session_id, seq, kind, dedup_key, content) VALUES ('se-2', 1, 'INPUT', 'item:it-3', '{"item_id":"it-3"}');  -- already read
UPDATE tank.items SET status = 'WITH_AGENT', event_id = 'ev-2', session_id = 'se-2' WHERE item_id IN ('it-2', 'it-3');
INSERT INTO tank.decisions (decision_id, event_id, session_id, news_key, item_id, send, reason, model, prompt_version, build, created_at) VALUES ('de-2', 'ev-2', 'se-2', 'item:it-3', 'it-3', false, 'not new', 'm', 'p', 'b1', now());
INSERT INTO tank.milestones (milestone_id, event_id, text, source_id, due_at, status, created_at) VALUES ('mi-1', 'ev-2', 'VOTE_END', 'S14', now(), 'ARMED', now()), ('mi-2', 'ev-2', 'UNLOCK', NULL, now() + interval '1 day', 'ARMED', now());
COMMIT;
BEGIN;
SELECT count(*) = 2 AS locked FROM (SELECT 1 FROM tank.events WHERE event_id IN ('ev-1', 'ev-2') ORDER BY event_id FOR NO KEY UPDATE) q \gset
SELECT count(*) = 2 AS locked FROM (SELECT 1 FROM tank.agent_sessions WHERE session_id IN ('se-1', 'se-2') ORDER BY session_id FOR NO KEY UPDATE) q \gset
UPDATE tank.events t SET known_at = LEAST(t.known_at, s.known_at), last_news_at = GREATEST(t.last_news_at, s.last_news_at) FROM tank.events s WHERE t.event_id = 'ev-1' AND s.event_id = 'ev-2';
UPDATE tank.items SET event_id = 'ev-1' WHERE event_id = 'ev-2';
UPDATE tank.milestones SET event_id = 'ev-1' WHERE event_id = 'ev-2';
UPDATE tank.milestones o SET status = 'CANCELLED' WHERE o.event_id = 'ev-1' AND o.status = 'ARMED'  -- of one name only the newest stays
  AND EXISTS (SELECT 1 FROM tank.milestones n WHERE n.event_id = o.event_id AND n.text = o.text AND n.status = 'ARMED' AND (n.created_at, n.milestone_id) > (o.created_at, o.milestone_id));
-- An item goes with its waiting message. One that the old session has already read stays with that session.
WITH moved AS (DELETE FROM tank.agent_messages WHERE session_id = 'se-2' AND seq IS NULL AND dedup_key NOT LIKE 'telegram:%' RETURNING kind, dedup_key, priority, content, created_at),
     put AS (INSERT INTO tank.agent_messages (session_id, kind, dedup_key, priority, content, created_at) SELECT 'se-1', kind, dedup_key, priority, content, created_at FROM moved ON CONFLICT (session_id, dedup_key) DO NOTHING)
UPDATE tank.items i SET session_id = 'se-1' FROM moved m WHERE i.session_id = 'se-2' AND (m.dedup_key = 'item:' || i.item_id OR starts_with(m.dedup_key, 'item:' || i.item_id || ':'));
UPDATE tank.events SET lifecycle = 'MERGED', merged_into = 'ev-1' WHERE event_id = 'ev-2';
COMMIT;
\set story 'WITH RECURSIVE story AS (SELECT ''ev-1'' AS event_id UNION SELECT e.event_id FROM tank.events e JOIN story s ON e.merged_into = s.event_id) '
\set decisions 'SELECT string_agg(decision_id || '' '' || event_id, '', '' ORDER BY decision_id) AS found FROM tank.decisions JOIN story USING (event_id)'
SELECT smoke.ok((SELECT found = 'de-1 ev-1, de-2 ev-2' FROM (:story :decisions) q), 'after the merge the story has the decisions of both events, each still names its own');
SELECT smoke.ok((SELECT string_agg(item_id, ',' ORDER BY item_id) = 'it-1,it-2,it-3' FROM tank.items WHERE event_id = 'ev-1'), 'all articles are on one event');
SELECT smoke.ok((SELECT string_agg(dedup_key, ',' ORDER BY id) = 'item:it-2' FROM tank.agent_messages WHERE session_id = 'se-1' AND seq IS NULL), 'the waiting news moved to the surviving conversation');
SELECT smoke.ok((SELECT s.status = 'OPEN' AND m.dedup_key = 'telegram:9' FROM tank.agent_sessions s JOIN tank.agent_messages m USING (session_id) WHERE session_id = 'se-2' AND m.seq IS NULL), 'the absorbed conversation stays open and keeps the reader''s question');
SELECT smoke.ok((SELECT string_agg(milestone_id || ' ' || event_id || ' ' || status, ', ' ORDER BY milestone_id) = 'mi-0 ev-1 CANCELLED, mi-1 ev-1 ARMED, mi-2 ev-1 ARMED' FROM tank.milestones), 'the dates moved, the older one of the same name is cancelled');
SELECT smoke.ok((SELECT string_agg(item_id || ' ' || session_id, ', ' ORDER BY item_id) = 'it-2 se-1, it-3 se-2' FROM tank.items WHERE item_id IN ('it-2', 'it-3')), 'the waiting item names the surviving conversation, the one already read keeps its own');
BEGIN;
SELECT 1 AS held FROM tank.events WHERE event_id = 'ev-1' FOR NO KEY UPDATE \gset
SELECT dblink_exec('other', 'BEGIN; SET LOCAL lock_timeout = ''500ms''; INSERT INTO tank.capture_targets (event_id, token_id, active_from, anchor) VALUES (''ev-1'', ''X'', now(), now()); ROLLBACK') IS NOT NULL AS done \gset
SELECT smoke.ok(:'done', 'while a writer holds the event, others can insert rows that refer to it');
SELECT 1 AS held FROM tank.events WHERE event_id = 'ev-1' FOR UPDATE \gset
SELECT smoke.refused('the same insert under FOR UPDATE: it waits until the time limit', '55P03',
  $$SELECT dblink_exec('other', 'BEGIN; SET LOCAL lock_timeout = ''500ms''; INSERT INTO tank.capture_targets (event_id, token_id, active_from, anchor) VALUES (''ev-1'', ''X'', now(), now()); ROLLBACK')$$);
ROLLBACK;
SELECT dblink_exec('other', 'ROLLBACK') IS NOT NULL AS done \gset
SELECT smoke.refused('MERGED without a target', 'events_merged_check', $$UPDATE tank.events SET lifecycle = 'MERGED' WHERE event_id = 'ev-1'$$);
SELECT smoke.refused('an event merged into itself', 'events_merged_check', $$UPDATE tank.events SET lifecycle = 'MERGED', merged_into = 'ev-1' WHERE event_id = 'ev-1'$$);

\echo '== 6 analyses and the messages of decisions'
INSERT INTO tank.token_analyses (analysis_id, event_id, token_id, cutoff, created_at, truth, build) VALUES ('an-1', 'ev-1', 'AAVE', now(), now(), '{"windows":{}}', 'b1'), ('an-2', 'ev-1', 'AAVE', now(), now() + interval '1 second', '{}', 'b1');
SELECT smoke.refused('a calculation that does not say when it began to read', '23502:created_at', $$INSERT INTO tank.token_analyses (analysis_id, event_id, token_id, cutoff, truth, build) VALUES ('a', 'ev-1', 'AAVE', now(), '{}', 'b')$$);
SELECT smoke.refused('a second send of the same decision', 'telegram_messages_dedup_key_key',
  $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, event_id, decision_id, status, created_at) VALUES ('OUT', 'ALERT', 'alert:de-1', -100, 'ev-1', 'de-1', 'PENDING', now())$$);
SELECT smoke.refused('a second message of one decision under another key', 'telegram_messages_decision_idx',
  $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, event_id, decision_id, status, created_at) VALUES ('OUT', 'ALERT', 'k', -100, 'ev-1', 'de-1', 'PENDING', now())$$);
SELECT smoke.refused('a message of a decision that does not exist', 'telegram_messages_decision_id_fkey',
  $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, event_id, decision_id, status, created_at) VALUES ('OUT', 'ALERT', 'k', -100, 'ev-1', 'nope', 'PENDING', now())$$);
SELECT smoke.refused('an alert that names no decision', 'telegram_messages_subject_check',
  $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, event_id, status, created_at) VALUES ('OUT', 'ALERT', 'k', -100, 'ev-1', 'PENDING', now())$$);
SELECT smoke.refused('an alert that names no story', 'telegram_messages_subject_check',
  $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, decision_id, status, created_at) VALUES ('OUT', 'ALERT', 'k', -100, 'de-2', 'PENDING', now())$$);
SELECT smoke.refused('a notice without its text', 'telegram_messages_subject_check',
  $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, status, created_at) VALUES ('OUT', 'NOTICE', 'k', -100, 'PENDING', now())$$);
SELECT smoke.refused('an unknown message kind', 'telegram_messages_kind_check',
  $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, content, status, created_at) VALUES ('OUT', 'POLL', 'k', -100, '{}', 'PENDING', now())$$);
SELECT smoke.refused('an incoming message with a status of the send queue', 'telegram_messages_status_check',
  $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, content, status, created_at) VALUES ('IN', 'QUESTION', 'k', -100, 5, '{}', 'PENDING', now())$$);
SELECT smoke.refused('SENT without the id from Telegram', 'telegram_messages_delivered_check', $$UPDATE tank.telegram_messages SET status = 'SENT' WHERE dedup_key = 'alert:de-1'$$);
\set next_alert 'SELECT m.decision_id FROM tank.telegram_messages m WHERE m.direction = ''OUT'' AND m.kind = ''ALERT'' AND m.status = ''PENDING'' AND m.next_attempt_at <= clock_timestamp() AND NOT EXISTS (SELECT 1 FROM tank.telegram_messages e WHERE e.direction = ''OUT'' AND e.kind = ''ALERT'' AND e.event_id = m.event_id AND e.status = ''PENDING'' AND e.id < m.id)'
SELECT smoke.ok((SELECT string_agg(decision_id, ',') = 'de-1' FROM (:next_alert) q), 'the sender finds the alert');
BEGIN;
INSERT INTO tank.decisions (decision_id, event_id, session_id, news_key, send, text, source_url, reason, model, prompt_version, build, created_at) VALUES ('de-3', 'ev-1', 'se-1', 'telegram:8', true, 'Correction', 'https://x.io/n1', 'r', 'm', 'p', 'b1', now());
INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, event_id, decision_id, status, created_at) VALUES ('OUT', 'ALERT', 'alert:de-3', -100, 'ev-1', 'de-3', 'PENDING', now());
UPDATE tank.telegram_messages SET next_attempt_at = now() + interval '4 seconds' WHERE dedup_key = 'alert:de-1';
SELECT smoke.ok(NOT EXISTS (:next_alert), 'a later alert of the story waits for the earlier one, also while that one waits for a retry');
UPDATE tank.telegram_messages SET status = 'FAILED', error = 'HTTP 400' WHERE dedup_key = 'alert:de-1';
SELECT smoke.ok((SELECT string_agg(decision_id, ',') = 'de-3' FROM (:next_alert) q), 'an alert that failed for good holds nothing back');
ROLLBACK;

\echo '== 7 sent'
UPDATE tank.telegram_messages SET status = 'SENT', message_id = 500, sent_at = now(), sent_rev = 1 WHERE dedup_key = 'alert:de-1';
SELECT smoke.refused('a second message under one Telegram id', 'telegram_messages_chat_id_message_id_key',
  $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, content, status, created_at) VALUES ('IN', 'QUESTION', 'in:-100:500', -100, 500, '{}', 'NEW', now())$$);
\set delivery 'SELECT string_agg(d.decision_id || '' '' || coalesce(m.status, ''none''), '', '' ORDER BY d.decision_id) AS found FROM tank.decisions d JOIN story USING (event_id) LEFT JOIN tank.telegram_messages m USING (decision_id)'
SELECT smoke.ok((SELECT found = 'de-1 SENT, de-2 none' FROM (:story :delivery) q), 'the story shows what the reader has read');

\echo '== 8 a date: armed, fired once'
\set fire 'WITH m AS (UPDATE tank.milestones SET status = ''FIRED'', fired_at = now() WHERE milestone_id = ''mi-1'' AND status = ''ARMED'' RETURNING milestone_id) INSERT INTO tank.agent_messages (session_id, kind, dedup_key, priority, content) SELECT ''se-1'', ''INPUT'', ''milestone:'' || milestone_id, 2, ''{}'' FROM m'
\set due 'SELECT milestone_id FROM tank.milestones WHERE status = ''ARMED'' AND due_at <= now()'
SELECT smoke.ok((SELECT string_agg(milestone_id, ',') = 'mi-1' FROM (:due) q), 'the timer finds the date that has come, not the cancelled and not the later one');
SELECT smoke.ok(smoke.changed(:'fire') = 1, 'the date fires and the analyst gets one message');
SELECT smoke.ok(smoke.changed(:'fire') = 0 AND NOT EXISTS (:due), 'firing again does nothing');
SELECT smoke.refused('the same date a second time in one conversation', 'agent_messages_session_id_dedup_key_key', $$INSERT INTO tank.agent_messages (session_id, kind, dedup_key, content) VALUES ('se-1', 'INPUT', 'milestone:mi-1', '{}')$$);
INSERT INTO tank.agent_messages (session_id, kind, dedup_key, priority, content) VALUES ('se-1', 'INPUT', 'telegram:10', 0, '{}');
SELECT smoke.ok((SELECT dedup_key = 'telegram:10' FROM tank.agent_messages WHERE seq IS NULL ORDER BY priority, id LIMIT 1), 'the question goes before the older waiting news');
BEGIN;
INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, session_id, content, status, created_at) SELECT 'OUT', 'ANSWER', 'answer:se-1:7:' || part, -100, 'se-1', '{}', 'PENDING', now() FROM generate_series(1, 3) part ORDER BY part;
\set next_part 'SELECT m.dedup_key FROM tank.telegram_messages m WHERE m.direction = ''OUT'' AND m.kind = ''ANSWER'' AND m.status = ''PENDING'' AND NOT EXISTS (SELECT 1 FROM tank.telegram_messages e WHERE e.direction = ''OUT'' AND e.kind = ''ANSWER'' AND e.status = ''PENDING'' AND e.id < m.id AND regexp_replace(e.dedup_key, ''[^:]+$'', '''') = regexp_replace(m.dedup_key, ''[^:]+$'', ''''))'
SELECT smoke.ok((SELECT string_agg(dedup_key, ',') = 'answer:se-1:7:1' FROM (:next_part) q), 'of an answer in parts only the first may go');
UPDATE tank.telegram_messages SET status = 'SENT', message_id = 600, sent_at = now() WHERE dedup_key = 'answer:se-1:7:1';
SELECT smoke.ok(smoke.changed($$UPDATE tank.telegram_messages SET status = 'FAILED', error = CASE dedup_key WHEN 'answer:se-1:7:2' THEN 'HTTP 400' ELSE 'part 2 failed' END WHERE direction = 'OUT' AND kind = 'ANSWER' AND status = 'PENDING' AND starts_with(dedup_key, 'answer:se-1:7:') AND id >= (SELECT id FROM tank.telegram_messages WHERE dedup_key = 'answer:se-1:7:2')$$) = 2,
  'when a part fails for good, the parts after it fail with it and nothing waits for ever');
ROLLBACK;

\echo '== 9 a reply finds what it is about; edits are not lost'
INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, reply_to, content, status, created_at)
VALUES ('IN', 'QUESTION', 'in:-100:501', -100, 501, 500, '{"text":"Why now?"}', 'NEW', now());
SELECT smoke.ok((SELECT m.session_id = 'se-1' AND m.decision_id = 'de-1' FROM tank.telegram_messages q JOIN tank.telegram_messages m ON (m.chat_id, m.message_id) = (q.chat_id, q.reply_to)
  WHERE q.dedup_key = 'in:-100:501'), 'a reply leads through (chat_id, message_id) to the decision and its session');
SELECT smoke.refused('an incoming message stored without its Telegram id', 'telegram_messages_delivered_check',
  $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, content, status, created_at) VALUES ('IN', 'QUESTION', 'k', -100, '{}', 'NEW', now())$$);
INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, item_id, status, wanted_rev, sent_rev, created_at) VALUES ('OUT', 'ITEM', 'item:it-1', -200, 7, 'it-1', 'PENDING', 2, 1, now());
UPDATE tank.telegram_messages SET wanted_rev = wanted_rev + 1, status = 'PENDING' WHERE dedup_key = 'item:it-1';  -- a change while revision 2 is being sent
UPDATE tank.telegram_messages SET sent_rev = 2, status = CASE WHEN wanted_rev = 2 THEN 'SENT' ELSE 'PENDING' END WHERE dedup_key = 'item:it-1';
SELECT smoke.ok((SELECT status = 'PENDING' AND wanted_rev = 3 AND sent_rev = 2 FROM tank.telegram_messages WHERE dedup_key = 'item:it-1'), 'a change made during sending is sent again');
SELECT smoke.refused('a sent revision that was never wanted', 'telegram_messages_rev_check', $$UPDATE tank.telegram_messages SET sent_rev = 9 WHERE dedup_key = 'item:it-1'$$);

\echo '== 10 fact sheet: proposal, approval, stale base'
INSERT INTO tank.token_sheets (token_id, base_revision, status, markdown, reason, event_id, evidence_urls, created_at)
VALUES ('AAVE', 0, 'PROPOSED', '# v1', 'first', NULL, '{}', now()), ('AAVE', 0, 'PROPOSED', '# other v1', 'rival', 'ev-1', '{https://x.io/n1}', now());
SELECT min(sheet_id) AS sheet_a, max(sheet_id) AS sheet_b FROM tank.token_sheets \gset
\set approve 'UPDATE tank.token_sheets s SET status = ''APPROVED'', revision = base_revision + 1, decided_at = now(), decided_by = 42 WHERE status = ''PROPOSED'' AND base_revision = (SELECT coalesce(max(revision), 0) FROM tank.token_sheets a WHERE a.token_id = s.token_id AND a.status = ''APPROVED'') AND sheet_id = '
SELECT smoke.ok(smoke.changed(:'approve' || :sheet_a) = 1, 'the first proposal is approved');
SELECT smoke.ok(smoke.changed(:'approve' || :sheet_a) = 0, 'a second click does nothing');
SELECT smoke.ok(smoke.changed(:'approve' || :sheet_b) = 0, 'the rival proposal has a stale base and is not approved');
SELECT smoke.refused('approval of a stale base without the check in the code', 'token_sheets_revision_idx', 'UPDATE tank.token_sheets SET status = ''APPROVED'', revision = base_revision + 1 WHERE sheet_id = ' || :sheet_b);
SELECT smoke.refused('approval with a revision that skips the base', 'token_sheets_revision_check', 'UPDATE tank.token_sheets SET status = ''APPROVED'', revision = 5 WHERE sheet_id = ' || :sheet_b);
SELECT smoke.refused('approval without a revision', 'token_sheets_revision_check', 'UPDATE tank.token_sheets SET status = ''APPROVED'' WHERE sheet_id = ' || :sheet_b);
SELECT smoke.refused('an unknown sheet status', 'token_sheets_status_check', 'UPDATE tank.token_sheets SET status = ''OPEN'' WHERE sheet_id = ' || :sheet_b);

\echo '== 11 capture order: the anchor moves while the old backfill runs'
SELECT dblink_exec('other', 'LISTEN tank_capture') = 'LISTEN' AS listening \gset
INSERT INTO tank.capture_targets (event_id, token_id, active_from, anchor) VALUES ('ev-1', 'AAVE', now(), '2026-12-20 10:00+00');
SELECT answered FROM dblink('other', 'SELECT 1') AS t(answered int) \gset
SELECT smoke.ok((SELECT count(*) = 1 AND min(extra) = 'capture_targets' FROM dblink_get_notify('other')), 'NOTIFY tank_capture reaches a listener');
UPDATE tank.capture_targets SET backfill_status = 'RUNNING' WHERE event_id = 'ev-1' AND token_id = 'AAVE' AND anchor = '2026-12-20 10:00+00';
SELECT answered FROM dblink('other', 'SELECT 1') AS t(answered int) \gset
SELECT smoke.ok((SELECT count(*) = 0 FROM dblink_get_notify('other')), 'capture does not wake itself with backfill_*');
UPDATE tank.capture_targets SET anchor = '2026-12-20 04:00+00', backfill_status = 'PENDING', backfill_reason = NULL, backfill_finished_at = NULL WHERE event_id = 'ev-1' AND token_id = 'AAVE';
\set finish 'UPDATE tank.capture_targets SET backfill_status = ''COMPLETE'', backfill_finished_at = now() WHERE event_id = ''ev-1'' AND token_id = ''AAVE'' AND anchor = '
SELECT smoke.ok(smoke.changed(:'finish' || quote_literal('2026-12-20 10:00+00')) = 0, 'the finish of the old anchor is not recorded');
SELECT smoke.ok((SELECT backfill_status = 'PENDING' FROM tank.capture_targets), 'the new anchor still waits for its backfill');
SELECT smoke.ok(smoke.changed(:'finish' || quote_literal('2026-12-20 04:00+00')) = 1, 'the finish of the new anchor is recorded');
SELECT smoke.refused('back to PENDING with the old finish time', 'capture_targets_backfill_finished_check', $$UPDATE tank.capture_targets SET backfill_status = 'PENDING'$$);
SELECT smoke.refused('an unknown backfill status', 'capture_targets_backfill_status_check', $$UPDATE tank.capture_targets SET backfill_status = 'DONE', backfill_finished_at = NULL$$);
SELECT smoke.refused('the same order twice', 'capture_targets_pkey', $$INSERT INTO tank.capture_targets (event_id, token_id, active_from, anchor) VALUES ('ev-1', 'AAVE', now(), now())$$);
INSERT INTO tank.supply_obs (token_id, kind, ts, payload) VALUES ('AAVE', 'UNLOCKS', '2026-12-20', '{"unlocks":[]}');
SELECT smoke.refused('one supply reading twice', 'supply_obs_pkey', $$INSERT INTO tank.supply_obs (token_id, kind, ts, payload) VALUES ('AAVE', 'UNLOCKS', '2026-12-20', '{}')$$);
SELECT smoke.refused('an unknown supply kind', 'supply_obs_kind_check', $$INSERT INTO tank.supply_obs (token_id, kind, ts, payload) VALUES ('AAVE', 'BURNS', now(), '{}')$$);
SELECT dblink_disconnect('other') = 'OK' AS off \gset

\echo '== 11b a session fails; a backfill ends during a calculation'
BEGIN;
UPDATE tank.agent_sessions SET status = 'FAILED', status_reason = 'x', closed_at = now() WHERE session_id = 'se-1';
INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version) VALUES ('se-3', 'ev-1', 'OPEN', now(), now(), '{}', 'm', 'p');
WITH moved AS (DELETE FROM tank.agent_messages WHERE session_id = 'se-1' AND seq IS NULL RETURNING kind, dedup_key, priority, content, created_at),
     put AS (INSERT INTO tank.agent_messages (session_id, kind, dedup_key, priority, content, created_at) SELECT 'se-3', kind, dedup_key, priority, content, created_at FROM moved)
UPDATE tank.items i SET session_id = 'se-3' FROM moved m WHERE i.session_id = 'se-1' AND (m.dedup_key = 'item:' || i.item_id OR starts_with(m.dedup_key, 'item:' || i.item_id || ':'));
UPDATE tank.items SET status = 'FAILED', outcome = 'SESSION_FAILED' WHERE session_id = 'se-1' AND status = 'WITH_AGENT';
SELECT smoke.ok((SELECT string_agg(item_id || ' ' || session_id || ' ' || status, ', ' ORDER BY item_id) = 'it-1 se-1 FAILED, it-2 se-3 WITH_AGENT' FROM tank.items WHERE item_id IN ('it-1', 'it-2')), 'the waiting item follows its message; the one the failed session had read is FAILED');
SELECT smoke.ok((SELECT count(*) > 0 AND bool_and(session_id IN ('se-2', 'se-3')) FROM tank.agent_messages WHERE seq IS NULL), 'no input stays behind in the failed session');
SELECT smoke.refused('reopening the failed session while its successor is open', 'agent_sessions_one_open_idx', $$UPDATE tank.agent_sessions SET status = 'OPEN', closed_at = NULL WHERE session_id = 'se-1'$$);
ROLLBACK;
BEGIN;
UPDATE tank.capture_targets SET backfill_finished_at = now() + interval '5 seconds' WHERE event_id = 'ev-1' AND token_id = 'AAVE';  -- after an-2 began to read
SELECT smoke.ok((SELECT count(*) = 1 FROM tank.capture_targets t CROSS JOIN LATERAL (SELECT max(created_at) AS began FROM tank.token_analyses a WHERE (a.event_id, a.token_id) = (t.event_id, t.token_id)) a WHERE t.backfill_finished_at > a.began),
  'the calculation that missed the end of the backfill is found and repeated');
ROLLBACK;

\echo '== 12 the application role: what it may not do'
SELECT smoke.refused('change ' || what, '42501', stmt) FROM (VALUES
  ('the text of a decision', $$UPDATE tank.decisions SET text = 'x'$$),
  ('the story of a decision', $$UPDATE tank.decisions SET event_id = 'ev-2'$$),
  ('a decision by deleting it', $$DELETE FROM tank.decisions$$),
  ('the time of a date', $$UPDATE tank.milestones SET due_at = now()$$),
  ('the name of a date', $$UPDATE tank.milestones SET text = 'x'$$),
  ('a date by deleting it', $$DELETE FROM tank.milestones$$),
  ('rows as at a deploy', $$SELECT tank.take_over()$$),
  ('rows as at a rollback', $$SELECT tank.hand_back()$$),
  ('a market calculation', $$UPDATE tank.token_analyses SET truth = '{}'$$),
  ('a message in a conversation', $$UPDATE tank.agent_messages SET content = '{}'$$),
  ('the text of a fact sheet', $$UPDATE tank.token_sheets SET markdown = 'x'$$),
  ('a fact sheet by deleting it', $$DELETE FROM tank.token_sheets$$),
  ('a supply reading', $$UPDATE tank.supply_obs SET payload = '{}'$$),
  ('an event by deleting it', $$DELETE FROM tank.events$$),
  ('an item by deleting it', $$DELETE FROM tank.items$$),
  ('a session by deleting it', $$DELETE FROM tank.agent_sessions$$),
  ('a delivery record by deleting it', $$DELETE FROM tank.telegram_messages$$),
  ('a feed by deleting it', $$DELETE FROM tank.feeds$$),
  ('the list of migrations', $$INSERT INTO tank.schema_migrations (version) VALUES ('x')$$),
  ('a table by emptying it', $$TRUNCATE tank.supply_obs$$),
  ('the schema', $$CREATE TABLE tank.extra (a int)$$),
  ('its own rights', $$SET ROLE postgres$$)) v(what, stmt);
SELECT smoke.refused('change the definition of a table', '42501', $$ALTER TABLE tank.decisions DROP COLUMN reason$$);
BEGIN;
SELECT smoke.ok(smoke.changed($$DELETE FROM tank.token_analyses WHERE analysis_id = 'an-1'$$) = 1, 'an old analysis can be deleted');
SELECT smoke.ok(smoke.changed($$DELETE FROM tank.agent_messages WHERE session_id = 'se-1'$$) > 0 AND smoke.changed($$DELETE FROM tank.supply_obs$$) = 1 AND smoke.changed($$DELETE FROM tank.capture_targets$$) = 1,
  'rows with a lifetime can be deleted');
ROLLBACK;

\c - tank_agent
SET client_min_messages = warning;
\echo '== 13 the analyst role: reads what it may look up, writes nothing'
SELECT smoke.ok((SELECT count(*) = 2 FROM tank.decisions) AND (SELECT count(*) = 3 FROM tank.milestones) AND (SELECT count(*) > 0 FROM tank.items) AND (SELECT count(*) = 2 FROM tank.events WHERE token_ids @> '{AAVE}')
  AND (SELECT count(*) = 1 FROM tank.supply_obs) AND (SELECT count(*) = 2 FROM tank.token_analyses), 'it reads what it may look up');
SELECT smoke.refused('write in its read-only session', '25006', $$UPDATE tank.events SET statement = 'x'$$);
SET default_transaction_read_only = off;
SELECT smoke.refused('analyst: ' || stmt, '42501', stmt) FROM (VALUES
  ($$UPDATE tank.events SET statement = 'x'$$), ($$DELETE FROM tank.items$$), ($$DELETE FROM tank.decisions$$), ($$UPDATE tank.milestones SET status = 'CANCELLED'$$), ($$SELECT tank.take_over()$$), ($$INSERT INTO tank.supply_obs VALUES ('A','UNLOCKS','',now(),null,'{}')$$),
  ($$SELECT * FROM tank.feeds$$), ($$SELECT * FROM tank.agent_sessions$$), ($$SELECT * FROM tank.agent_messages$$), ($$SELECT * FROM tank.telegram_messages$$), ($$SELECT * FROM tank.token_sheets$$),
  ($$SELECT * FROM tank.capture_targets$$), ($$SELECT * FROM tank.schema_migrations$$)) v(stmt);
\c - tank_replay_agent
SET client_min_messages = warning;
SELECT smoke.ok((SELECT count(*) = 2 FROM tank.decisions), 'the role of the replay sandbox reads the same tables');
SELECT smoke.refused('write in the replay sandbox', '25006', $$UPDATE tank.events SET statement = 'x'$$);
\c - postgres
\echo '== 14 the remaining keys and references'
SELECT smoke.refused(label, want, stmt) FROM (VALUES
  ('one item id twice', 'items_pkey', $$INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status) VALUES ('it-1', 'S', 'new', now(), 'NEW')$$),
  ('one event id twice', 'events_pkey', $$INSERT INTO tank.events (event_id, statement, lifecycle, known_at, last_news_at) VALUES ('ev-1', 'x', 'OPEN', now(), now())$$),
  ('one session id twice', 'agent_sessions_pkey', $$INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version) VALUES ('se-1', 'old-1', 'OPEN', now(), now(), '{}', 'm', 'p')$$),
  ('one message id twice', 'agent_messages_pkey', $$INSERT INTO tank.agent_messages (id, session_id, seq, kind, content) OVERRIDING SYSTEM VALUE SELECT id, session_id, 99, 'ASSISTANT', '{}' FROM tank.agent_messages WHERE session_id = 'se-1' AND seq = 1$$),
  ('one analysis id twice', 'token_analyses_pkey', $$INSERT INTO tank.token_analyses (analysis_id, event_id, token_id, cutoff, created_at, truth, build) VALUES ('an-1', 'ev-1', 'AAVE', now(), now(), '{}', 'b')$$),
  ('one date id twice', 'milestones_pkey', $$INSERT INTO tank.milestones (milestone_id, event_id, text, due_at, status, created_at) VALUES ('mi-1', 'ev-1', 'x', now(), 'ARMED', now())$$),
  ('one sheet id twice', 'token_sheets_pkey', $$INSERT INTO tank.token_sheets (sheet_id, token_id, base_revision, status, markdown, created_at) OVERRIDING SYSTEM VALUE SELECT sheet_id, 'UNI', 0, 'PROPOSED', 'x', now() FROM tank.token_sheets LIMIT 1$$),
  ('one Telegram row id twice', 'telegram_messages_pkey', $$INSERT INTO tank.telegram_messages (id, direction, kind, dedup_key, chat_id, content, status, created_at) OVERRIDING SYSTEM VALUE SELECT id, 'OUT', 'NOTICE', 'k', 1, '{}', 'PENDING', now() FROM tank.telegram_messages LIMIT 1$$),
  ('one migration twice', 'schema_migrations_pkey', $$INSERT INTO tank.schema_migrations (version) VALUES ('001'), ('001')$$),
  ('a merge into an unknown event', 'events_merged_into_fkey', $$UPDATE tank.events SET lifecycle = 'MERGED', merged_into = 'nope' WHERE event_id = 'ev-1'$$),
  ('a session of an unknown event', 'agent_sessions_event_id_fkey', $$UPDATE tank.agent_sessions SET event_id = 'nope' WHERE session_id = 'se-1'$$),
  ('an item in an unknown session', 'items_session_id_fkey', $$UPDATE tank.items SET session_id = 'nope' WHERE item_id = 'it-1'$$),
  ('an analysis of an unknown event', 'token_analyses_event_id_fkey', $$INSERT INTO tank.token_analyses (analysis_id, event_id, token_id, cutoff, created_at, truth, build) VALUES ('a', 'nope', 'AAVE', now(), now(), '{}', 'b')$$),
  ('a capture order for an unknown event', 'capture_targets_event_id_fkey', $$INSERT INTO tank.capture_targets (event_id, token_id, active_from, anchor) VALUES ('nope', 'AAVE', now(), now())$$),
  ('a fact sheet caused by an unknown event', 'token_sheets_event_id_fkey', $$INSERT INTO tank.token_sheets (token_id, base_revision, status, markdown, event_id, created_at) VALUES ('UNI', 0, 'PROPOSED', 'x', 'nope', now())$$),
  ('a notice about an unknown event', 'telegram_messages_event_id_fkey', $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, event_id, content, status, created_at) VALUES ('OUT', 'NOTICE', 'k', 1, 'nope', '{}', 'PENDING', now())$$),
  ('an Ops card of an unknown item', 'telegram_messages_item_id_fkey', $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, item_id, status, created_at) VALUES ('OUT', 'ITEM', 'k', 1, 'nope', 'PENDING', now())$$),
  ('an answer from an unknown session', 'telegram_messages_session_id_fkey', $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, session_id, content, status, created_at) VALUES ('OUT', 'ANSWER', 'k', 1, 'nope', '{}', 'PENDING', now())$$),
  ('a message about an unknown fact sheet', 'telegram_messages_sheet_id_fkey', $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, sheet_id, status, created_at) VALUES ('OUT', 'SHEET_PROPOSAL', 'k', 1, 999999, 'PENDING', now())$$)
) v(label, want, stmt);
\echo '== 15 kept days and indexes'
BEGIN;
INSERT INTO tank.events (event_id, statement, lifecycle, known_at, last_news_at) VALUES ('ev-far', 'known for a year', 'OPEN', now() - interval '1 year', now());
INSERT INTO tank.decisions (decision_id, event_id, session_id, news_key, send, reason, model, prompt_version, build, created_at) VALUES ('de-far', 'ev-far', 'se-1', 'item:far', false, 'r', 'm', 'p', 'b', now());
SELECT smoke.ok((SELECT min(day) >= current_date - 3 FROM tank.preserved_market_days), 'a story without a sent message keeps no days');
INSERT INTO tank.decisions (decision_id, event_id, session_id, news_key, send, text, reason, model, prompt_version, build, created_at) VALUES ('de-year', 'ev-far', 'se-1', 'item:year', true, 'x', 'r', 'm', 'p', 'b', now());
SELECT smoke.ok((SELECT count(*) FILTER (WHERE day < current_date - 300) = 5 AND count(*) BETWEEN 10 AND 11 FROM tank.preserved_market_days), 'a message about a story known for a year keeps the days around both times, not a year');
ROLLBACK;
BEGIN;
SET LOCAL enable_seqscan = off;  -- the table is tiny here
SELECT smoke.ok(smoke.plan(:'due') LIKE '%milestones_due_idx%', 'the timer can use milestones_due_idx');
SELECT smoke.ok(smoke.plan($$SELECT sum(tokens_in) FROM tank.agent_messages WHERE kind IN ('ASSISTANT','SUMMARY') AND created_at > now() - interval '1 day'$$) LIKE '%agent_messages_usage_idx%', 'model usage of a day: agent_messages_usage_idx');
SELECT smoke.ok(smoke.plan(:'next_alert') LIKE '%telegram_messages_send_idx%', 'the next alert: telegram_messages_send_idx');
ROLLBACK;
SELECT smoke.ok(smoke.plan($$SELECT item_id FROM tank.items WHERE event_id = 'ev-1'$$) LIKE '%items_event_idx%', 'the articles of a story: items_event_idx');
SELECT smoke.ok(smoke.plan($$SELECT 1 FROM tank.events WHERE to_tsvector('simple', statement) @@ to_tsquery('simple', 'fee & switch')$$) LIKE '%events_statement_idx%', 'events by words: events_statement_idx');
\echo 'ALL CHECKS PASSED'
