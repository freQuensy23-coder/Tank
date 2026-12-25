-- Walks one news item through the whole path on a DISPOSABLE database that holds only postgres.sql, then
-- tries every forbidden write. Any failed check raises an error and stops the script.
-- Run: psql -X -U postgres -d <db> -v ON_ERROR_STOP=1 -f smoke.sql      (superuser; local logins without password)
-- It creates the schema smoke and the extension dblink (a second connection, to test locks). Do not run it twice.
-- smoke_clickhouse.sql continues from its rows when <db> is named tank.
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
INSERT INTO tank.events (event_id, statement, lifecycle, stage, stage_verified, certainty, known_at, last_news_at)
SELECT 'old-' || i, 'statement ' || i, 'CLOSED', 'LIVE', true, 'HIGH', now() - i * interval '1 hour', now() - i * interval '1 hour'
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

\echo '== 3 session and messages'
BEGIN;
INSERT INTO tank.agent_sessions (session_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
VALUES ('se-1', 'OPEN', now(), now(), '{"AAVE":3}', 'm', 'p');
INSERT INTO tank.agent_messages (session_id, kind, dedup_key, content) VALUES ('se-1', 'INPUT', 'item:it-1', '{"item_id":"it-1"}');
UPDATE tank.items SET status = 'WITH_AGENT', session_id = 'se-1' WHERE item_id = 'it-1';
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

\echo '== 4 record_event: the effect and the tool result in one transaction'
BEGIN;
INSERT INTO tank.events (event_id, statement, token_ids, lifecycle, stage, stage_verified, certainty, known_at, last_news_at, public_at, public_precision)
VALUES ('ev-1', 'Aave fee switch is live', '{AAVE}', 'OPEN', 'PROPOSED', true, 'HIGH', now(), now(), now(), 'EXACT');
UPDATE tank.agent_sessions SET event_id = 'ev-1' WHERE session_id = 'se-1';
INSERT INTO tank.event_items (reading_id, event_id, item_id, link, public_basis, stage_after, facts)
VALUES ('rd-1', 'ev-1', 'it-1', 'ORIGIN', 'Earliest: https://x.io/plan, 2026-12-01, only a plan. Web search failed: timeout', 'LIVE', '[{"fact_id":"rd-1.1","type":"STATE","quote":"fee switch LIVE","state":"LIVE","verified":true}]');
UPDATE tank.events SET stage = 'LIVE' WHERE event_id = 'ev-1';
INSERT INTO tank.agent_messages (session_id, seq, kind, call_id, tool, tool_status, content) VALUES ('se-1', 3, 'TOOL_RESULT', 'c1', 'record_event', 'OK', '{"event_id":"ev-1"}');
COMMIT;
SELECT smoke.refused('the result of one tool call twice', 'agent_messages_one_result_idx',
  $$INSERT INTO tank.agent_messages (session_id, seq, kind, call_id, tool, tool_status, content) VALUES ('se-1', 4, 'TOOL_RESULT', 'c1', 'record_event', 'OK', '{}')$$);
SELECT smoke.refused('the repeated call together with its effect', 'agent_messages_one_result_idx',
  $$WITH e AS (INSERT INTO tank.event_items (reading_id, event_id, item_id, link) VALUES ('rd-dup', 'ev-1', 'it-1', 'ORIGIN') RETURNING 1)
    INSERT INTO tank.agent_messages (session_id, seq, kind, call_id, tool, tool_status, content) SELECT 'se-1', 4, 'TOOL_RESULT', 'c1', 'record_event', 'OK', '{}' FROM e$$);
SELECT smoke.ok(NOT EXISTS (SELECT 1 FROM tank.event_items WHERE reading_id = 'rd-dup'), 'and its effect is gone with it');
SELECT smoke.refused('a tool result without a call id', 'agent_messages_tool_check', $$INSERT INTO tank.agent_messages (session_id, seq, kind, tool, tool_status, content) VALUES ('se-1', 4, 'TOOL_RESULT', 'x', 'OK', '{}')$$);
SELECT smoke.refused('an unknown tool status', 'agent_messages_tool_status_check', $$INSERT INTO tank.agent_messages (session_id, seq, kind, call_id, tool, tool_status, content) VALUES ('se-1', 4, 'TOOL_RESULT', 'c9', 'x', 'FINE', '{}')$$);
SELECT smoke.refused('a second open session for the event', 'agent_sessions_one_open_idx',
  $$INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version) VALUES ('se-x', 'ev-1', 'OPEN', now(), now(), '{}', 'm', 'p')$$);
SELECT smoke.refused('a closed session without a closing time', 'agent_sessions_closed_check', $$UPDATE tank.agent_sessions SET status = 'CLOSED' WHERE session_id = 'se-1'$$);
SELECT smoke.refused('an unknown session status', 'agent_sessions_status_check', $$UPDATE tank.agent_sessions SET status = 'IDLE', closed_at = now() WHERE session_id = 'se-1'$$);
UPDATE tank.events SET class = 'MAJOR', major_at = coalesce(major_at, now()), assessment = '{"dims":{"magnitude":{"value":8}}}',
       beneficiaries = '{"layers":{"1":{"note":"direct","entries":[{"token_id":"AAVE","current":true}]}}}' WHERE event_id = 'ev-1';
UPDATE tank.feeds SET fast_until = GREATEST(fast_until, now() + interval '2 hours') WHERE source_id = 'S14';
SELECT smoke.refused('MAJOR without major_at', 'events_major_check', $$UPDATE tank.events SET major_at = NULL WHERE event_id = 'ev-1'$$);
SELECT smoke.refused('an unknown class', 'events_class_check', $$UPDATE tank.events SET class = 'HUGE' WHERE event_id = 'ev-1'$$);
SELECT smoke.refused('an unknown lifecycle', 'events_lifecycle_check', $$UPDATE tank.events SET lifecycle = 'ALERTED' WHERE event_id = 'ev-1'$$);
SELECT smoke.refused('an unknown certainty', 'events_certainty_check', $$UPDATE tank.events SET certainty = 'SURE' WHERE event_id = 'ev-1'$$);
SELECT smoke.refused('an unknown freshness', 'events_freshness_check', $$UPDATE tank.events SET freshness = 'NEW' WHERE event_id = 'ev-1'$$);
SELECT smoke.refused('an unknown negative marker', 'events_negative_marker_check', $$UPDATE tank.events SET negative_marker = 'BAD' WHERE event_id = 'ev-1'$$);
SELECT smoke.refused('an unknown event precision', 'events_public_precision_check', $$UPDATE tank.events SET public_precision = 'WEEK' WHERE event_id = 'ev-1'$$);
SELECT smoke.ok((SELECT count(*) BETWEEN 4 AND 6 AND bool_and(day BETWEEN current_date - 3 AND current_date + 5) FROM tank.preserved_market_days), 'the days around the MAJOR event are listed for raw trades');
INSERT INTO tank.events (event_id, statement, lifecycle, stage, stage_verified, certainty, known_at, last_news_at, class, major_at)  -- used by smoke_clickhouse.sql; MAJOR once, MATERIAL now
VALUES ('ev-60', 'a MAJOR event of 60 days ago', 'CLOSED', 'LIVE', true, 'HIGH', now() - interval '60 days', now() - interval '60 days', 'MATERIAL', now() - interval '60 days');

\echo '== 5 a second reading, and the merge of two events'
INSERT INTO tank.event_items (reading_id, event_id, item_id, link, facts) VALUES ('rd-2', 'ev-1', 'it-1', 'STATE_UPDATE', '[{"fact_id":"rd-2.1","supersedes":["rd-1.1"]}]');
SELECT smoke.ok((SELECT count(*) = 2 FROM tank.event_items WHERE event_id = 'ev-1' AND item_id = 'it-1'), 'a second reading of the same item is a second row');
INSERT INTO tank.watches (watch_id, event_id, kind, origin, text, source_id, due_at, expires_at, status, created_at)
VALUES ('mi-0', 'ev-1', 'MILESTONE', 'ANALYST', 'VOTE_END', 'S14', now(), now() + interval '2 hours', 'ARMED', now() - interval '1 hour');
INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status) VALUES ('it-3', 'S14', 'n-3', now(), 'NEW');
SELECT smoke.refused('an unknown link', 'event_items_link_check', $$INSERT INTO tank.event_items (reading_id, event_id, item_id, link) VALUES ('r', 'ev-1', 'it-1', 'MENTION')$$);
SELECT smoke.refused('a reading of an unknown item', 'event_items_item_id_fkey', $$INSERT INTO tank.event_items (reading_id, event_id, item_id, link) VALUES ('r', 'ev-1', 'nope', 'ORIGIN')$$);
SELECT smoke.refused('a reading for an unknown event', 'event_items_event_id_fkey', $$INSERT INTO tank.event_items (reading_id, event_id, item_id, link) VALUES ('r', 'nope', 'it-1', 'ORIGIN')$$);
SELECT smoke.refused('an unknown reading precision', 'event_items_public_precision_check', $$INSERT INTO tank.event_items (reading_id, event_id, item_id, link, public_precision) VALUES ('r', 'ev-1', 'it-1', 'ORIGIN', 'WEEK')$$);
SELECT smoke.refused('an unknown reading freshness', 'event_items_freshness_check', $$INSERT INTO tank.event_items (reading_id, event_id, item_id, link, freshness) VALUES ('r', 'ev-1', 'it-1', 'ORIGIN', 'NEW')$$);
BEGIN;
INSERT INTO tank.events (event_id, statement, token_ids, lifecycle, stage, stage_verified, certainty, known_at, last_news_at)
VALUES ('ev-2', 'Fee switch, again', '{AAVE}', 'OPEN', 'LIVE', false, 'LOW', now() + interval '1 minute', now());
INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version) VALUES ('se-2', 'ev-2', 'OPEN', now(), now(), '{}', 'm', 'p');
INSERT INTO tank.agent_messages (session_id, kind, dedup_key, content) VALUES ('se-2', 'INPUT', 'item:it-2', '{"item_id":"it-2"}'), ('se-2', 'INPUT', 'telegram:9', '{"text":"a question to this conversation"}');
INSERT INTO tank.agent_messages (session_id, seq, kind, dedup_key, content) VALUES ('se-2', 1, 'INPUT', 'item:it-3', '{"item_id":"it-3"}');  -- already read
UPDATE tank.items SET status = 'WITH_AGENT', session_id = 'se-2' WHERE item_id IN ('it-2', 'it-3');
INSERT INTO tank.event_items (reading_id, event_id, item_id, link, facts) VALUES ('rd-3', 'ev-2', 'it-2', 'ORIGIN', '[{"fact_id":"rd-3.1"}]');
INSERT INTO tank.watches (watch_id, event_id, token_id, kind, origin, text, expr, expires_at, status, created_at)
VALUES ('wa-old', 'ev-2', 'AAVE', 'METRIC', 'DECISION', 'x', '{}', now() + interval '1 day', 'ARMED', now());
INSERT INTO tank.watches (watch_id, event_id, kind, origin, text, source_id, due_at, expires_at, status, created_at)
VALUES ('mi-1', 'ev-2', 'MILESTONE', 'ANALYST', 'VOTE_END', 'S14', now(), now() + interval '2 hours', 'ARMED', now());
COMMIT;
-- Rows here mean: refuse the merge. The reader has, or is about to get, a START that only this event can close.
\set merge_blocked 'SELECT 1 FROM tank.calls WHERE event_id = ''ev-2'' AND closed_at IS NULL UNION ALL SELECT 1 FROM tank.telegram_messages WHERE event_id = ''ev-2'' AND kind = ''CARD'' AND status = ''PENDING'''
BEGIN;
SELECT count(*) = 2 AS locked FROM (SELECT 1 FROM tank.events WHERE event_id IN ('ev-1', 'ev-2') ORDER BY event_id FOR NO KEY UPDATE) q \gset
SELECT smoke.ok(NOT EXISTS (:merge_blocked), 'the event may be merged: no open call, no card waiting to be sent');
SELECT count(*) = 2 AS locked FROM (SELECT 1 FROM tank.agent_sessions WHERE session_id IN ('se-1', 'se-2') ORDER BY session_id FOR NO KEY UPDATE) q \gset
UPDATE tank.events t SET known_at = LEAST(t.known_at, s.known_at), last_news_at = GREATEST(t.last_news_at, s.last_news_at) FROM tank.events s WHERE t.event_id = 'ev-1' AND s.event_id = 'ev-2';
UPDATE tank.event_items SET event_id = 'ev-1' WHERE event_id = 'ev-2';
UPDATE tank.watches SET status = 'CANCELLED' WHERE event_id = 'ev-2' AND kind = 'METRIC' AND status = 'ARMED';
UPDATE tank.watches SET event_id = 'ev-1' WHERE event_id = 'ev-2' AND kind <> 'METRIC';
UPDATE tank.watches o SET status = 'CANCELLED' WHERE o.event_id = 'ev-1' AND o.kind = 'MILESTONE' AND o.status IN ('ARMED', 'FIRED')  -- of one name only the newest stays
  AND EXISTS (SELECT 1 FROM tank.watches n WHERE n.event_id = o.event_id AND n.kind = 'MILESTONE' AND n.text = o.text AND n.status IN ('ARMED', 'FIRED') AND (n.created_at, n.watch_id) > (o.created_at, o.watch_id));
-- An item goes with its waiting message. One that the old session has already read stays with that session.
WITH moved AS (DELETE FROM tank.agent_messages WHERE session_id = 'se-2' AND seq IS NULL AND dedup_key NOT LIKE 'telegram:%' RETURNING kind, dedup_key, priority, content, created_at),
     put AS (INSERT INTO tank.agent_messages (session_id, kind, dedup_key, priority, content, created_at) SELECT 'se-1', kind, dedup_key, priority, content, created_at FROM moved ON CONFLICT (session_id, dedup_key) DO NOTHING)
UPDATE tank.items i SET session_id = 'se-1' FROM moved m WHERE i.session_id = 'se-2' AND (m.dedup_key = 'item:' || i.item_id OR starts_with(m.dedup_key, 'item:' || i.item_id || ':'));
INSERT INTO tank.agent_messages (session_id, kind, dedup_key, content) VALUES ('se-1', 'INPUT', 'merge:ev-2', '{"event_id":"ev-2","readings":["rd-3"]}');
UPDATE tank.events SET lifecycle = 'MERGED', merged_into = 'ev-1' WHERE event_id = 'ev-2';
COMMIT;
SELECT smoke.ok((SELECT string_agg(f->>'fact_id', ',' ORDER BY f->>'fact_id') = 'rd-1.1,rd-2.1,rd-3.1' FROM tank.event_items r, jsonb_array_elements(r.facts) f WHERE r.event_id = 'ev-1'),
  'after the merge all facts are on one event, with their ids');
SELECT smoke.ok((SELECT string_agg(dedup_key, ',' ORDER BY id) = 'item:it-2,merge:ev-2' FROM tank.agent_messages WHERE session_id = 'se-1' AND seq IS NULL), 'the waiting news moved to the surviving conversation, which is told of the merge');
SELECT smoke.ok((SELECT s.status = 'OPEN' AND m.dedup_key = 'telegram:9' FROM tank.agent_sessions s JOIN tank.agent_messages m USING (session_id) WHERE session_id = 'se-2' AND m.seq IS NULL), 'the absorbed conversation stays open and keeps the reader''s question');
SELECT smoke.ok((SELECT string_agg(watch_id || ' ' || event_id || ' ' || status, ', ' ORDER BY watch_id) = 'mi-0 ev-1 CANCELLED, mi-1 ev-1 ARMED, wa-old ev-2 CANCELLED' FROM tank.watches), 'the milestone moved and is still polled, the older one of the same name is cancelled; the market condition is cancelled');
SELECT smoke.ok((SELECT string_agg(item_id || ' ' || session_id, ', ' ORDER BY item_id) = 'it-2 se-1, it-3 se-2' FROM tank.items WHERE item_id IN ('it-2', 'it-3')), 'the waiting item names the surviving conversation, the one already read keeps its own');
BEGIN;
INSERT INTO tank.events (event_id, statement, lifecycle, stage, stage_verified, certainty, known_at, last_news_at) VALUES ('ev-3', 'x', 'OPEN', 'LIVE', true, 'HIGH', now(), now());
SELECT 1 AS held FROM tank.events WHERE event_id = 'ev-1' FOR NO KEY UPDATE \gset
SELECT dblink_exec('other', 'BEGIN; SET LOCAL lock_timeout = ''500ms''; INSERT INTO tank.capture_targets (event_id, token_id, priority, active_from, anchor) VALUES (''ev-1'', ''X'', 1, now(), now()); ROLLBACK') IS NOT NULL AS done \gset
SELECT smoke.ok(:'done', 'while a writer holds the event, others can insert rows that refer to it');
SELECT 1 AS held FROM tank.events WHERE event_id = 'ev-1' FOR UPDATE \gset
SELECT smoke.refused('the same insert under FOR UPDATE: it waits until the time limit', '55P03',
  $$SELECT dblink_exec('other', 'BEGIN; SET LOCAL lock_timeout = ''500ms''; INSERT INTO tank.capture_targets (event_id, token_id, priority, active_from, anchor) VALUES (''ev-1'', ''X'', 1, now(), now()); ROLLBACK')$$);
ROLLBACK;
SELECT dblink_exec('other', 'ROLLBACK') IS NOT NULL AS done \gset
SELECT smoke.refused('MERGED without a target', 'events_merged_check', $$UPDATE tank.events SET lifecycle = 'MERGED' WHERE event_id = 'ev-1'$$);
SELECT smoke.refused('an event merged into itself', 'events_merged_check', $$UPDATE tank.events SET lifecycle = 'MERGED', merged_into = 'ev-1' WHERE event_id = 'ev-1'$$);

\echo '== 6 analysis, decision, card and its Telegram row'
INSERT INTO tank.token_analyses (analysis_id, event_id, token_id, cutoff, created_at, truth, build) VALUES ('an-1', 'ev-1', 'AAVE', now(), now(), '{"windows":{}}', 'b1');
SELECT smoke.refused('a calculation that does not say when it began to read', '23502:created_at', $$INSERT INTO tank.token_analyses (analysis_id, event_id, token_id, cutoff, truth, build) VALUES ('a', 'ev-1', 'AAVE', now(), '{}', 'b')$$);
SELECT smoke.refused('an action without its decision', 'token_analyses_decision_check', $$UPDATE tank.token_analyses SET action = 'START' WHERE analysis_id = 'an-1'$$);
UPDATE tank.token_analyses SET action = 'START', decision = '{"thesis":"A"}', decided_at = now() WHERE analysis_id = 'an-1';
INSERT INTO tank.token_analyses (analysis_id, event_id, token_id, cutoff, created_at, truth, build) VALUES ('an-2', 'ev-1', 'AAVE', now(), now() + interval '1 second', '{}', 'b1');
SELECT smoke.ok((SELECT analysis_id = 'an-1' FROM tank.token_analyses WHERE event_id = 'ev-1' AND token_id = 'AAVE' AND decided_at IS NOT NULL ORDER BY decided_at DESC LIMIT 1),
  'a newer calculation does not take the place of the decided one');
BEGIN;
INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, session_id, build, created_at)
SELECT 'ev-1', coalesce(max(version), 0) + 1, 'FULL', 'MAJOR', '{AAVE}', '{"text":"START AAVE"}', '{an-1}', '{"event":{}}', true, 'se-1', 'b1', now() FROM tank.cards WHERE event_id = 'ev-1';
INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, event_id, card_version, status, created_at)
VALUES ('OUT', 'CARD', 'card:ev-1:1', -100, 'ev-1', 1, 'PENDING', now());
COMMIT;
SELECT smoke.refused('the same card version twice', 'cards_pkey',
  $$INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, build, created_at) VALUES ('ev-1', 1, 'FULL', 'MAJOR', '{}', '{}', '{}', '{}', true, 'b', now())$$);
SELECT smoke.refused('an unknown card kind', 'cards_kind_check',
  $$INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, build, created_at) VALUES ('ev-1', 2, 'DRAFT', 'MAJOR', '{}', '{}', '{}', '{}', true, 'b', now())$$);
SELECT smoke.refused('an unknown card class', 'cards_class_check',
  $$INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, build, created_at) VALUES ('ev-1', 2, 'FULL', 'HUGE', '{}', '{}', '{}', '{}', true, 'b', now())$$);
SELECT smoke.refused('a second send of the same card', 'telegram_messages_dedup_key_key',
  $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, event_id, card_version, status, created_at) VALUES ('OUT', 'CARD', 'card:ev-1:1', -100, 'ev-1', 1, 'PENDING', now())$$);
SELECT smoke.refused('a message about a card that does not exist', 'telegram_messages_event_id_card_version_fkey',
  $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, event_id, card_version, status, created_at) VALUES ('OUT', 'CARD', 'card:ev-1:7', -100, 'ev-1', 7, 'PENDING', now())$$);
SELECT smoke.refused('a card message that names no card', 'telegram_messages_subject_check',
  $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, status, created_at) VALUES ('OUT', 'CARD', 'k', -100, 'PENDING', now())$$);
SELECT smoke.refused('a card version without its event', 'telegram_messages_card_ref_check',
  $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, card_version, content, status, created_at) VALUES ('OUT', 'NOTICE', 'k', -100, 1, '{}', 'PENDING', now())$$);
SELECT smoke.refused('an unknown message kind', 'telegram_messages_kind_check',
  $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, content, status, created_at) VALUES ('OUT', 'POLL', 'k', -100, '{}', 'PENDING', now())$$);
SELECT smoke.refused('an incoming message with a status of the send queue', 'telegram_messages_status_check',
  $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, content, status, created_at) VALUES ('IN', 'QUESTION', 'k', -100, 5, '{}', 'PENDING', now())$$);
SELECT smoke.ok(EXISTS (SELECT 1 FROM tank.telegram_messages WHERE event_id = 'ev-1' AND kind = 'CARD' AND status = 'PENDING'), 'while this card waits, a merge of its event is refused');
SELECT smoke.refused('SENT without the id from Telegram', 'telegram_messages_delivered_check', $$UPDATE tank.telegram_messages SET status = 'SENT' WHERE dedup_key = 'card:ev-1:1'$$);
SELECT smoke.ok((SELECT dedup_key = 'card:ev-1:1' FROM tank.telegram_messages WHERE direction = 'OUT' AND status = 'PENDING' AND next_attempt_at <= now() ORDER BY next_attempt_at LIMIT 1), 'the sender finds the card');

\echo '== 7 sent: the call opens in the same transaction'
BEGIN;
UPDATE tank.telegram_messages SET status = 'SENT', message_id = 500, sent_at = now(), sent_rev = 1 WHERE dedup_key = 'card:ev-1:1';
INSERT INTO tank.calls (call_id, event_id, token_id, card_version, opened_at, entry_price, invalidation_price) VALUES ('ca-1', 'ev-1', 'AAVE', 1, now(), 300.5, 270);
COMMIT;
SELECT smoke.refused('a second open call on the event and token', 'calls_one_open_idx', $$INSERT INTO tank.calls (call_id, event_id, token_id, card_version, opened_at) VALUES ('ca-2', 'ev-1', 'AAVE', 1, now())$$);
SELECT smoke.refused('a call without a card', 'calls_event_id_card_version_fkey', $$INSERT INTO tank.calls (call_id, event_id, token_id, card_version, opened_at) VALUES ('ca-2', 'ev-1', 'CRV', 9, now())$$);
SELECT smoke.refused('a closed call that does not say why', 'calls_closed_check', $$UPDATE tank.calls SET closed_at = now() WHERE call_id = 'ca-1'$$);
SELECT smoke.refused('an unknown reason for closing', 'calls_closed_by_check', $$UPDATE tank.calls SET closed_at = now(), closed_by = 'STOP' WHERE call_id = 'ca-1'$$);
SELECT smoke.refused('a second message under one Telegram id', 'telegram_messages_chat_id_message_id_key',
  $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, content, status, created_at) VALUES ('IN', 'QUESTION', 'in:-100:500', -100, 500, '{}', 'NEW', now())$$);

\echo '== 8 watch: armed, fired once'
INSERT INTO tank.watches (watch_id, event_id, token_id, kind, origin, role, text, expr, expires_at, status, created_at)
VALUES ('wa-1', 'ev-1', 'AAVE', 'METRIC', 'DECISION', 'INVALIDATION', 'Hourly close below 270', '{"metric":"price.close_vs_level","op":"<","value":270}', now() + interval '7 days', 'ARMED', now());
\set fire 'WITH w AS (UPDATE tank.watches SET status = ''FIRED'', fired_at = now() WHERE watch_id = ''wa-1'' AND status = ''ARMED'' AND NOT needs_clear RETURNING watch_id) INSERT INTO tank.agent_messages (session_id, kind, dedup_key, priority, content) SELECT ''se-1'', ''INPUT'', ''watch:'' || watch_id, 0, ''{}'' FROM w'
SELECT smoke.ok(smoke.changed(:'fire') = 1, 'the watch fires and the analyst gets one message');
SELECT smoke.ok(smoke.changed(:'fire') = 0, 'firing again does nothing');
SELECT smoke.ok((SELECT dedup_key = 'watch:wa-1' FROM tank.agent_messages WHERE seq IS NULL ORDER BY priority, id LIMIT 1), 'the urgent message goes before the older waiting one');
UPDATE tank.watches SET consumed_at = now() WHERE watch_id = 'wa-1';
-- What a new decision wants. An equal condition that is armed stays, others made by a decision are cancelled, missing ones are added.
\set decide 'WITH wanted (watch_id, role, text, expr) AS (VALUES %s), armed AS (SELECT * FROM tank.watches WHERE event_id = ''ev-1'' AND token_id = ''AAVE'' AND kind = ''METRIC'' AND origin = ''DECISION'' AND status = ''ARMED''), kept AS (SELECT a.* FROM armed a JOIN wanted n ON (n.role, n.expr) = (a.role, a.expr) WHERE a.expires_at > now()), dropped AS (UPDATE tank.watches w SET status = ''CANCELLED'' FROM armed a WHERE w.watch_id = a.watch_id AND a.watch_id NOT IN (SELECT watch_id FROM kept)) INSERT INTO tank.watches (watch_id, event_id, token_id, kind, origin, role, text, expr, expires_at, status, needs_clear, created_at) SELECT n.watch_id, ''ev-1'', ''AAVE'', ''METRIC'', ''DECISION'', n.role, n.text, n.expr, now() + interval ''7 days'', ''ARMED'', EXISTS (SELECT 1 FROM tank.watches f WHERE f.event_id = ''ev-1'' AND f.token_id = ''AAVE'' AND f.status = ''FIRED'' AND (f.role, f.expr) = (n.role, n.expr)), now() FROM wanted n WHERE NOT EXISTS (SELECT 1 FROM kept k WHERE (k.role, k.expr) = (n.role, n.expr))'
\set same '(%L, ''INVALIDATION'', ''Hourly close below 270'', ''{"metric":"price.close_vs_level","op":"<","value":270}''::jsonb)'
SELECT smoke.ok(smoke.changed(format(:'decide', format(:'same', 'wa-2'))) = 1, 'the next decision asks for the condition that fired: armed again');
\set fire2 'UPDATE tank.watches SET status = ''FIRED'', fired_at = now() WHERE watch_id = ''wa-2'' AND status = ''ARMED'' AND NOT needs_clear'
SELECT smoke.ok(smoke.changed(:'fire2') = 0, 'the same condition, still true, does not fire again a minute later');
UPDATE tank.watches SET needs_clear = false WHERE watch_id = 'wa-2';  -- seen false once, with complete data
SELECT smoke.ok(smoke.changed(format(:'decide', format(:'same', 'wa-3'))) = 0, 'one more decision with the same condition keeps the armed watch and what it has seen');
BEGIN;
INSERT INTO tank.watches (watch_id, event_id, token_id, kind, origin, text, expr, expires_at, status, created_at) VALUES ('wa-own', 'ev-1', 'AAVE', 'METRIC', 'ANALYST', 'x', '{}', now() + interval '1 day', 'ARMED', now());
SELECT smoke.ok(smoke.changed(format(:'decide', $$('wa-4', 'UPGRADE', 'x', '{"value":330}'::jsonb)$$)) = 1, 'a decision with another condition');
SELECT smoke.ok((SELECT string_agg(watch_id || ' ' || status, ', ' ORDER BY watch_id) = 'wa-2 CANCELLED, wa-4 ARMED, wa-own ARMED' FROM tank.watches WHERE watch_id IN ('wa-2', 'wa-4', 'wa-own')), 'cancels its own old condition, not the one of the analyst');
ROLLBACK;
SELECT smoke.ok(smoke.changed(:'fire2') = 1, 'after it was false once it fires, also with a decision in between');
\set due 'SELECT watch_id FROM tank.watches WHERE (status = ''ARMED'' OR (status = ''FIRED'' AND kind = ''MILESTONE'')) AND (due_at <= now() OR due_at IS NULL)'
BEGIN;
UPDATE tank.watches SET status = 'FIRED', fired_at = now() WHERE watch_id = 'mi-1' AND status = 'ARMED';
INSERT INTO tank.agent_messages (session_id, kind, dedup_key, priority, content) VALUES ('se-1', 'INPUT', 'watch:mi-1', 0, '{}');
COMMIT;
SELECT smoke.ok((SELECT string_agg(watch_id, ',') = 'mi-1' FROM (:due) q), 'a fired milestone is still in the list of the minute timer');
BEGIN;
UPDATE tank.watches SET status = 'EXPIRED' WHERE watch_id = 'mi-1' AND status = 'FIRED';
INSERT INTO tank.agent_messages (session_id, kind, dedup_key, priority, content) VALUES ('se-1', 'INPUT', 'watch:mi-1:missed', 0, '{}');
COMMIT;
SELECT smoke.ok((SELECT count(*) = 2 FROM tank.agent_messages WHERE dedup_key LIKE 'watch:mi-1%'), 'both messages of a milestone reach the analyst');
SELECT smoke.refused('FIRED without a time', 'watches_fired_check', $$UPDATE tank.watches SET fired_at = NULL WHERE watch_id = 'wa-1'$$);
SELECT smoke.refused('a market condition without its expression', 'watches_condition_check', $$INSERT INTO tank.watches (watch_id, event_id, token_id, kind, origin, text, expires_at, status, created_at) VALUES ('w', 'ev-1', 'AAVE', 'METRIC', 'ANALYST', 'x', now(), 'ARMED', now())$$);
SELECT smoke.refused('a milestone without a time', 'watches_condition_check', $$INSERT INTO tank.watches (watch_id, event_id, kind, origin, text, expires_at, status, created_at) VALUES ('w', 'ev-1', 'MILESTONE', 'ANALYST', 'x', now(), 'ARMED', now())$$);
SELECT smoke.refused('an unknown watch kind', 'watches_kind_check', $$UPDATE tank.watches SET kind = 'TIMER', expr = NULL, due_at = now() WHERE watch_id = 'wa-1'$$);
SELECT smoke.refused('an unknown watch origin', 'watches_origin_check', $$UPDATE tank.watches SET origin = 'USER' WHERE watch_id = 'wa-1'$$);
SELECT smoke.refused('an unknown watch role', 'watches_role_check', $$UPDATE tank.watches SET role = 'EXIT' WHERE watch_id = 'wa-1'$$);
SELECT smoke.refused('an unknown watch status', 'watches_status_check', $$UPDATE tank.watches SET status = 'DONE' WHERE watch_id = 'wa-1'$$);
SELECT smoke.refused('a watch on an unknown event', 'watches_event_id_fkey', $$INSERT INTO tank.watches (watch_id, event_id, kind, origin, text, due_at, expires_at, status, created_at) VALUES ('w', 'nope', 'REVIEW', 'ANALYST', 'x', now(), now(), 'ARMED', now())$$);
SELECT smoke.changed($$UPDATE tank.calls SET closed_at = now(), closed_by = 'EXIT' WHERE call_id = 'ca-1' AND closed_at IS NULL$$) = 1 AS closed \gset
SELECT smoke.ok(:'closed'::boolean AND smoke.changed($$INSERT INTO tank.calls (call_id, event_id, token_id, card_version, opened_at) VALUES ('ca-3', 'ev-1', 'AAVE', 1, now())$$) = 1, 'after EXIT the token can be started again');

\echo '== 8b two cards waiting: order, replacement, late record'
BEGIN;
INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, build, created_at)
SELECT 'ev-1', v, 'UPDATE', 'MAJOR', '{AAVE}', '{}', '{}', '{}', v <> 2, 'b1', now() FROM generate_series(2, 4) v;
INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, event_id, card_version, status, created_at, next_attempt_at)
SELECT 'OUT', 'CARD', 'card:ev-1:' || v, -100, 'ev-1', v, 'PENDING', now(), CASE v WHEN 2 THEN now() + interval '15 minutes' WHEN 3 THEN now() + interval '4 seconds' ELSE now() END FROM generate_series(2, 4) v;
\set next_card 'SELECT m.card_version FROM tank.telegram_messages m WHERE m.direction = ''OUT'' AND m.kind = ''CARD'' AND m.status = ''PENDING'' AND m.next_attempt_at <= clock_timestamp() AND NOT EXISTS (SELECT 1 FROM tank.telegram_messages e WHERE e.direction = ''OUT'' AND e.kind = ''CARD'' AND e.event_id = m.event_id AND e.card_version < m.card_version AND e.status = ''PENDING'')'
\set supersede 'UPDATE tank.telegram_messages m SET status = ''SUPERSEDED'' FROM tank.cards c WHERE (c.event_id, c.version) = (m.event_id, m.card_version) AND m.direction = ''OUT'' AND m.kind = ''CARD'' AND m.status = ''PENDING'' AND m.event_id = %L AND m.card_version < %s AND c.kind IN (''UPDATE'', ''PRELIMINARY'') AND NOT c.immediate'
SELECT smoke.ok(smoke.changed(format(:'supersede', 'ev-1', 4)) = 1,
  'a newer card replaces the update held back by the 15-minute rule, not the START that waits for a retry');
SELECT smoke.ok(NOT EXISTS (:next_card), 'the EXIT waits for the START before it');
UPDATE tank.telegram_messages SET next_attempt_at = now() WHERE dedup_key = 'card:ev-1:3';
SELECT smoke.ok((SELECT string_agg(card_version::text, ',') = '3' FROM (:next_card) q), 'the START goes first');
SELECT smoke.ok(smoke.changed($$UPDATE tank.telegram_messages SET status = 'SENT', message_id = 502, sent_at = now() WHERE dedup_key = 'card:ev-1:2' AND message_id IS NULL$$) = 1, 'a card replaced while it was being sent is still recorded as sent');
ROLLBACK;
BEGIN;
INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, build, created_at)
VALUES ('ev-60', 1, 'FULL', 'MAJOR', '{}', '{"text":"WAIT"}', '{}', '{}', false, 'b1', now()), ('ev-60', 2, 'UPDATE', 'MAJOR', '{}', '{}', '{}', '{}', false, 'b1', now());
INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, event_id, card_version, status, created_at) SELECT 'OUT', 'CARD', 'card:ev-60:' || v, -100, 'ev-60', v, 'PENDING', now() FROM generate_series(1, 2) v;
SELECT smoke.ok(smoke.changed(format(:'supersede', 'ev-60', 2)) = 0 AND (SELECT string_agg(card_version::text, ',') = '1' FROM (:next_card) q), 'a first FULL card that only waits is never replaced: the reader gets it before the update');
ROLLBACK;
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
VALUES ('IN', 'QUESTION', 'in:-100:501', -100, 501, 500, '{"text":"Why START?"}', 'NEW', now());
SELECT smoke.ok((SELECT c.session_id = 'se-1' AND m.card_version = 1 FROM tank.telegram_messages q JOIN tank.telegram_messages m ON (m.chat_id, m.message_id) = (q.chat_id, q.reply_to)
  JOIN tank.cards c ON (c.event_id, c.version) = (m.event_id, m.card_version) WHERE q.dedup_key = 'in:-100:501'), 'a reply leads through (chat_id, message_id) to the card and its session');
SELECT smoke.refused('an incoming message stored without its Telegram id', 'telegram_messages_delivered_check',
  $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, content, status, created_at) VALUES ('IN', 'QUESTION', 'k', -100, '{}', 'NEW', now())$$);
INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, item_id, status, wanted_rev, sent_rev, created_at) VALUES ('OUT', 'ITEM', 'item:it-1', -200, 7, 'it-1', 'PENDING', 2, 1, now());
UPDATE tank.telegram_messages SET wanted_rev = wanted_rev + 1, status = 'PENDING' WHERE dedup_key = 'item:it-1';  -- a change while revision 2 is being sent
UPDATE tank.telegram_messages SET sent_rev = 2, status = CASE WHEN wanted_rev = 2 THEN 'SENT' ELSE 'PENDING' END WHERE dedup_key = 'item:it-1';
SELECT smoke.ok((SELECT status = 'PENDING' AND wanted_rev = 3 AND sent_rev = 2 FROM tank.telegram_messages WHERE dedup_key = 'item:it-1'), 'a change made during sending is sent again');
SELECT smoke.refused('a sent revision that was never wanted', 'telegram_messages_rev_check', $$UPDATE tank.telegram_messages SET sent_rev = 9 WHERE dedup_key = 'item:it-1'$$);

\echo '== 10 fact sheet: proposal, approval, stale base'
INSERT INTO tank.token_sheets (token_id, base_revision, status, markdown, reason, event_id, fact_ids, created_at)
VALUES ('AAVE', 0, 'PROPOSED', '# v1', 'first', NULL, '{}', now()), ('AAVE', 0, 'PROPOSED', '# other v1', 'rival', 'ev-1', '{rd-1.1}', now());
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
INSERT INTO tank.capture_targets (event_id, token_id, priority, active_from, anchor) VALUES ('ev-1', 'AAVE', 1, now(), '2026-12-20 10:00+00');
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
SELECT smoke.refused('the same order twice', 'capture_targets_pkey', $$INSERT INTO tank.capture_targets (event_id, token_id, priority, active_from, anchor) VALUES ('ev-1', 'AAVE', 1, now(), now())$$);
-- Once a minute, for orders that have not expired. A token dropped by the limit of 15 is expired and must not come back here.
\set hot_expiry 'WITH n AS (SELECT t.event_id, t.token_id, CASE WHEN EXISTS (SELECT 1 FROM tank.calls c WHERE (c.event_id, c.token_id) = (t.event_id, t.token_id) AND c.closed_at IS NULL) OR EXISTS (SELECT 1 FROM tank.watches w WHERE (w.event_id, w.token_id) = (t.event_id, t.token_id) AND w.status = ''ARMED'' AND w.expires_at > now()) THEN NULL ELSE GREATEST(now(), coalesce(CASE WHEN e.stage_verified THEN e.event_time END, e.public_at, e.known_at) + interval ''72 hours'') END AS expires_at FROM tank.capture_targets t JOIN tank.events e USING (event_id) WHERE t.expires_at IS NULL OR t.expires_at > now()) UPDATE tank.capture_targets t SET expires_at = n.expires_at FROM n WHERE (t.event_id, t.token_id) = (n.event_id, n.token_id) AND t.expires_at IS DISTINCT FROM n.expires_at'
BEGIN;
INSERT INTO tank.capture_targets (event_id, token_id, priority, active_from, expires_at, anchor) VALUES ('ev-2', 'AAVE', 3, now(), NULL, now()), ('ev-60', 'AAVE', 3, now(), NULL, now()), ('ev-1', 'CRV', 3, now(), now() - interval '1 minute', now());
INSERT INTO tank.watches (watch_id, event_id, token_id, kind, origin, text, expr, expires_at, status, created_at) VALUES ('wa-crv', 'ev-1', 'CRV', 'METRIC', 'ANALYST', 'x', '{}', now() + interval '1 day', 'ARMED', now());
SELECT smoke.ok(smoke.changed(:'hot_expiry') = 2, 'the minute timer ends two orders that nothing needs any more');
SELECT smoke.ok((SELECT expires_at > now() + interval '71 hours' FROM tank.capture_targets WHERE event_id = 'ev-2') AND (SELECT expires_at = now() FROM tank.capture_targets WHERE event_id = 'ev-60'), 'the order of a merged event ends 72 h after its event, a much older one now');
SELECT smoke.ok((SELECT expires_at IS NULL FROM tank.capture_targets WHERE event_id = 'ev-1' AND token_id = 'AAVE') AND (SELECT expires_at < now() FROM tank.capture_targets WHERE token_id = 'CRV'), 'an open call keeps its order; a token dropped by the limit does not come back');
SELECT smoke.ok(smoke.changed(:'hot_expiry') = 0, 'the next minute changes nothing');
ROLLBACK;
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
INSERT INTO tank.agent_sessions (session_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version) VALUES ('se-4', 'OPEN', now(), now(), '{}', 'm', 'p');  -- one without an event
INSERT INTO tank.agent_messages (session_id, kind, dedup_key, content) VALUES ('se-4', 'INPUT', 'item:it-4', '{}');
INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status, session_id) VALUES ('it-4', 'S14', 'n-4', now(), 'WITH_AGENT', 'se-4');
UPDATE tank.agent_sessions SET status = 'FAILED', status_reason = 'x', closed_at = now() WHERE session_id = 'se-4';
WITH gone AS (DELETE FROM tank.agent_messages WHERE session_id = 'se-4' AND seq IS NULL RETURNING dedup_key)
UPDATE tank.items i SET status = 'NEW', session_id = NULL, attempts = 0, next_attempt_at = now() FROM gone g WHERE i.session_id = 'se-4' AND (g.dedup_key = 'item:' || i.item_id OR starts_with(g.dedup_key, 'item:' || i.item_id || ':'));
SELECT smoke.ok((SELECT status = 'NEW' AND session_id IS NULL FROM tank.items WHERE item_id = 'it-4') AND NOT EXISTS (SELECT 1 FROM tank.agent_messages WHERE session_id = 'se-4'), 'without an event the waiting item is routed again');
SELECT smoke.refused('reopening the failed session while its successor is open', 'agent_sessions_one_open_idx', $$UPDATE tank.agent_sessions SET status = 'OPEN', closed_at = NULL WHERE session_id = 'se-1'$$);
ROLLBACK;
BEGIN;
UPDATE tank.capture_targets SET backfill_finished_at = now() + interval '5 seconds' WHERE event_id = 'ev-1' AND token_id = 'AAVE';  -- after an-2 began to read
SELECT smoke.ok((SELECT count(*) = 1 FROM tank.capture_targets t CROSS JOIN LATERAL (SELECT max(created_at) AS began FROM tank.token_analyses a WHERE (a.event_id, a.token_id) = (t.event_id, t.token_id)) a WHERE t.backfill_finished_at > a.began),
  'the calculation that missed the end of the backfill is found and repeated');
ROLLBACK;

\echo '== 12 the application role: what it may not do'
SELECT smoke.refused('change ' || what, '42501', stmt) FROM (VALUES
  ('the body of a published card', $$UPDATE tank.cards SET body = '{}'$$),
  ('the evidence of a published card', $$UPDATE tank.cards SET evidence = '{}'$$),
  ('a published card by deleting it', $$DELETE FROM tank.cards$$),
  ('the facts of a reading', $$UPDATE tank.event_items SET facts = '[]'$$),
  ('a reading by deleting it', $$DELETE FROM tank.event_items$$),
  ('a market calculation', $$UPDATE tank.token_analyses SET truth = '{}'$$),
  ('a message in a conversation', $$UPDATE tank.agent_messages SET content = '{}'$$),
  ('the entry price of a call', $$UPDATE tank.calls SET entry_price = 1$$),
  ('a call by deleting it', $$DELETE FROM tank.calls$$),
  ('the text of a fact sheet', $$UPDATE tank.token_sheets SET markdown = 'x'$$),
  ('a fact sheet by deleting it', $$DELETE FROM tank.token_sheets$$),
  ('a supply reading', $$UPDATE tank.supply_obs SET payload = '{}'$$),
  ('an event by deleting it', $$DELETE FROM tank.events$$),
  ('an item by deleting it', $$DELETE FROM tank.items$$),
  ('a session by deleting it', $$DELETE FROM tank.agent_sessions$$),
  ('a watch by deleting it', $$DELETE FROM tank.watches$$),
  ('a delivery record by deleting it', $$DELETE FROM tank.telegram_messages$$),
  ('a feed by deleting it', $$DELETE FROM tank.feeds$$),
  ('the list of migrations', $$INSERT INTO tank.schema_migrations (version) VALUES ('x')$$),
  ('a table by emptying it', $$TRUNCATE tank.supply_obs$$),
  ('the schema', $$CREATE TABLE tank.extra (a int)$$),
  ('its own rights', $$SET ROLE postgres$$)) v(what, stmt);
SELECT smoke.refused('change the definition of a table', '42501', $$ALTER TABLE tank.cards DROP COLUMN body$$);
SELECT smoke.ok(smoke.changed($$UPDATE tank.cards SET reviews = reviews || '{"label":"CATCH","at":"2026-12-24"}'::jsonb$$) = 1, 'a review can be added to a card');
SELECT smoke.ok((SELECT count(*) = 1 FROM (SELECT 1 FROM tank.cards FOR UPDATE) q), 'a card row can be locked');
BEGIN;
SELECT smoke.ok(smoke.changed($$DELETE FROM tank.token_analyses a WHERE NOT EXISTS (SELECT 1 FROM tank.cards c WHERE c.event_id = a.event_id AND a.analysis_id = ANY (c.analysis_ids))$$) = 1, 'one analysis is on no card and is deleted');
SELECT smoke.ok((SELECT string_agg(analysis_id, ',') = 'an-1' FROM tank.token_analyses), 'the retention of analyses keeps the one a card shows');
SELECT smoke.ok(smoke.changed($$DELETE FROM tank.agent_messages WHERE session_id = 'se-1'$$) > 0 AND smoke.changed($$DELETE FROM tank.supply_obs$$) = 1 AND smoke.changed($$DELETE FROM tank.capture_targets$$) = 1,
  'rows with a lifetime can be deleted');
ROLLBACK;

\c - tank_agent
SET client_min_messages = warning;
\echo '== 13 the analyst role: reads what it may look up, writes nothing'
SELECT smoke.ok((SELECT count(*) = 1 FROM tank.cards) AND (SELECT count(*) > 0 FROM tank.items) AND (SELECT count(*) = 2 FROM tank.events WHERE token_ids @> '{AAVE}') AND (SELECT count(*) = 3 FROM tank.event_items)
  AND (SELECT count(*) = 2 FROM tank.calls) AND (SELECT count(*) = 5 FROM tank.watches) AND (SELECT count(*) = 1 FROM tank.supply_obs) AND (SELECT count(*) = 2 FROM tank.token_analyses), 'it reads the eight tables');
SELECT smoke.refused('write in its read-only session', '25006', $$UPDATE tank.events SET class = 'LOW'$$);
SET default_transaction_read_only = off;
SELECT smoke.refused('analyst: ' || stmt, '42501', stmt) FROM (VALUES
  ($$UPDATE tank.events SET class = 'LOW'$$), ($$DELETE FROM tank.items$$), ($$INSERT INTO tank.supply_obs VALUES ('A','UNLOCKS','',now(),null,'{}')$$),
  ($$SELECT * FROM tank.feeds$$), ($$SELECT * FROM tank.agent_sessions$$), ($$SELECT * FROM tank.agent_messages$$), ($$SELECT * FROM tank.telegram_messages$$), ($$SELECT * FROM tank.token_sheets$$),
  ($$SELECT * FROM tank.capture_targets$$), ($$SELECT * FROM tank.schema_migrations$$)) v(stmt);
\c - tank_replay_agent
SET client_min_messages = warning;
SELECT smoke.ok((SELECT count(*) = 1 FROM tank.cards), 'the role of the replay sandbox reads the same tables');
SELECT smoke.refused('write in the replay sandbox', '25006', $$UPDATE tank.events SET class = 'LOW'$$);
\c - postgres
\echo '== 14 the remaining keys and references'
SELECT smoke.refused(label, want, stmt) FROM (VALUES
  ('one item id twice', 'items_pkey', $$INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status) VALUES ('it-1', 'S', 'new', now(), 'NEW')$$),
  ('one event id twice', 'events_pkey', $$INSERT INTO tank.events (event_id, statement, lifecycle, stage, stage_verified, certainty, known_at, last_news_at) VALUES ('ev-1', 'x', 'OPEN', 'LIVE', true, 'LOW', now(), now())$$),
  ('one session id twice', 'agent_sessions_pkey', $$INSERT INTO tank.agent_sessions (session_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version) VALUES ('se-1', 'OPEN', now(), now(), '{}', 'm', 'p')$$),
  ('one message id twice', 'agent_messages_pkey', $$INSERT INTO tank.agent_messages (id, session_id, seq, kind, content) OVERRIDING SYSTEM VALUE SELECT id, session_id, 99, 'ASSISTANT', '{}' FROM tank.agent_messages WHERE session_id = 'se-1' AND seq = 1$$),
  ('one reading id twice', 'event_items_pkey', $$INSERT INTO tank.event_items (reading_id, event_id, item_id, link) VALUES ('rd-1', 'ev-1', 'it-1', 'ORIGIN')$$),
  ('one analysis id twice', 'token_analyses_pkey', $$INSERT INTO tank.token_analyses (analysis_id, event_id, token_id, cutoff, created_at, truth, build) VALUES ('an-1', 'ev-1', 'AAVE', now(), now(), '{}', 'b')$$),
  ('one call id twice', 'calls_pkey', $$INSERT INTO tank.calls (call_id, event_id, token_id, card_version, opened_at) VALUES ('ca-1', 'ev-1', 'UNI', 1, now())$$),
  ('one watch id twice', 'watches_pkey', $$INSERT INTO tank.watches (watch_id, event_id, kind, origin, text, due_at, expires_at, status, created_at) VALUES ('wa-1', 'ev-1', 'REVIEW', 'ANALYST', 'x', now(), now(), 'ARMED', now())$$),
  ('one sheet id twice', 'token_sheets_pkey', $$INSERT INTO tank.token_sheets (sheet_id, token_id, base_revision, status, markdown, created_at) OVERRIDING SYSTEM VALUE SELECT sheet_id, 'UNI', 0, 'PROPOSED', 'x', now() FROM tank.token_sheets LIMIT 1$$),
  ('one Telegram row id twice', 'telegram_messages_pkey', $$INSERT INTO tank.telegram_messages (id, direction, kind, dedup_key, chat_id, content, status, created_at) OVERRIDING SYSTEM VALUE SELECT id, 'OUT', 'NOTICE', 'k', 1, '{}', 'PENDING', now() FROM tank.telegram_messages LIMIT 1$$),
  ('one migration twice', 'schema_migrations_pkey', $$INSERT INTO tank.schema_migrations (version) VALUES ('001'), ('001')$$),
  ('a merge into an unknown event', 'events_merged_into_fkey', $$UPDATE tank.events SET lifecycle = 'MERGED', merged_into = 'nope' WHERE event_id = 'ev-1'$$),
  ('a session of an unknown event', 'agent_sessions_event_id_fkey', $$UPDATE tank.agent_sessions SET event_id = 'nope' WHERE session_id = 'se-1'$$),
  ('an item in an unknown session', 'items_session_id_fkey', $$UPDATE tank.items SET session_id = 'nope' WHERE item_id = 'it-1'$$),
  ('an analysis of an unknown event', 'token_analyses_event_id_fkey', $$INSERT INTO tank.token_analyses (analysis_id, event_id, token_id, cutoff, created_at, truth, build) VALUES ('a', 'nope', 'AAVE', now(), now(), '{}', 'b')$$),
  ('a card of an unknown event', 'cards_event_id_fkey', $$INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, build, created_at) VALUES ('nope', 1, 'FULL', 'MAJOR', '{}', '{}', '{}', '{}', true, 'b', now())$$),
  ('a card from an unknown session', 'cards_session_id_fkey', $$INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, session_id, build, created_at) VALUES ('ev-1', 2, 'FULL', 'MAJOR', '{}', '{}', '{}', '{}', true, 'nope', 'b', now())$$),
  ('a card without its evidence', '23502:evidence', $$INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, immediate, build, created_at) VALUES ('ev-1', 2, 'FULL', 'MAJOR', '{}', '{}', '{}', true, 'b', now())$$),
  ('a capture order for an unknown event', 'capture_targets_event_id_fkey', $$INSERT INTO tank.capture_targets (event_id, token_id, priority, active_from, anchor) VALUES ('nope', 'AAVE', 1, now(), now())$$),
  ('a fact sheet caused by an unknown event', 'token_sheets_event_id_fkey', $$INSERT INTO tank.token_sheets (token_id, base_revision, status, markdown, event_id, created_at) VALUES ('UNI', 0, 'PROPOSED', 'x', 'nope', now())$$),
  ('a notice about an unknown event', 'telegram_messages_event_id_fkey', $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, event_id, content, status, created_at) VALUES ('OUT', 'NOTICE', 'k', 1, 'nope', '{}', 'PENDING', now())$$),
  ('an Ops card of an unknown item', 'telegram_messages_item_id_fkey', $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, item_id, status, created_at) VALUES ('OUT', 'ITEM', 'k', 1, 'nope', 'PENDING', now())$$),
  ('an answer from an unknown session', 'telegram_messages_session_id_fkey', $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, session_id, content, status, created_at) VALUES ('OUT', 'ANSWER', 'k', 1, 'nope', '{}', 'PENDING', now())$$),
  ('a message about an unknown fact sheet', 'telegram_messages_sheet_id_fkey', $$INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, sheet_id, status, created_at) VALUES ('OUT', 'SHEET_PROPOSAL', 'k', 1, 999999, 'PENDING', now())$$)
) v(label, want, stmt);
\echo '== 15 kept days and indexes'
BEGIN;
UPDATE tank.events SET major_at = NULL, class = NULL;
INSERT INTO tank.events (event_id, statement, lifecycle, stage, stage_verified, certainty, event_time, known_at, last_news_at, class, major_at)
VALUES ('ev-far', 'takes effect in a year', 'OPEN', 'APPROVED', true, 'HIGH', now() + interval '1 year', now(), now(), 'MAJOR', now());
SELECT smoke.ok((SELECT count(*) = 10 FROM tank.preserved_market_days), 'an event dated a year ahead keeps 10 days of trades, not a year');
ROLLBACK;
BEGIN;
SET LOCAL enable_seqscan = off;  -- the table is tiny here
SELECT smoke.ok(smoke.plan($$SELECT watch_id FROM tank.watches WHERE status = 'ARMED' OR (status = 'FIRED' AND kind = 'MILESTONE')$$) LIKE '%watches_live_idx%', 'the minute timer can use watches_live_idx');
SELECT smoke.ok(smoke.plan($$SELECT sum(tokens_in) FROM tank.agent_messages WHERE kind IN ('ASSISTANT','SUMMARY') AND created_at > now() - interval '1 day'$$) LIKE '%agent_messages_usage_idx%', 'model usage of a day: agent_messages_usage_idx');
SELECT smoke.ok(smoke.plan(:'next_card') LIKE '%telegram_messages_send_idx%', 'the next card: telegram_messages_send_idx');
ROLLBACK;
SELECT smoke.ok(smoke.plan($$SELECT 1 FROM tank.events WHERE to_tsvector('simple', statement) @@ to_tsquery('simple', 'fee & switch')$$) LIKE '%events_statement_idx%', 'events by words: events_statement_idx');
\echo 'ALL CHECKS PASSED'
