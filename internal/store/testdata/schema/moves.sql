-- Our proof for rules 6, 10 and 11 of ARCHITECTURE_V2.md. Runs after smoke.sql in the same database and uses its functions.
-- Every change is made with the rights of role tank. Nothing stays: the script ends with ROLLBACK.
-- The two statements of smoke.sql that move waiting inputs lose an input when the target session already knows its key
-- (first check below). `move` is the statement the Go code uses.
\set ON_ERROR_STOP 1
\pset format unaligned
\pset tuples_only on

-- A key item:<id> that the target already has becomes the next free item:<id>:<n>. Only items whose input was inserted change.
-- %1$L from, %2$L to, %3$L pattern of the keys that stay (merge: '^(telegram|reminder):'; failure: '^reminder:').
\set move 'WITH moved AS (DELETE FROM tank.agent_messages WHERE session_id = %1$L AND seq IS NULL AND dedup_key !~ %3$L RETURNING id, kind, dedup_key, priority, content, created_at), parts AS (SELECT m.*, CASE WHEN dedup_key LIKE ''item:%%'' THEN split_part(dedup_key, '':'', 2) END AS item_id FROM moved m), keyed AS (SELECT p.*, CASE WHEN item_id IS NOT NULL AND EXISTS (SELECT 1 FROM tank.agent_messages t WHERE t.session_id = %2$L AND t.dedup_key = p.dedup_key) THEN ''item:'' || item_id || '':'' || (SELECT 1 + max(CASE WHEN t.dedup_key = ''item:'' || item_id THEN 0 ELSE split_part(t.dedup_key, '':'', 3)::int END) FROM tank.agent_messages t WHERE t.session_id = %2$L AND (t.dedup_key = ''item:'' || item_id OR starts_with(t.dedup_key, ''item:'' || item_id || '':''))) ELSE dedup_key END AS new_key FROM parts p), put AS (INSERT INTO tank.agent_messages (session_id, kind, dedup_key, priority, content, created_at) SELECT %2$L, kind, new_key, priority, content, created_at FROM keyed ORDER BY id ON CONFLICT (session_id, dedup_key) DO NOTHING RETURNING dedup_key) UPDATE tank.items i SET session_id = %2$L FROM keyed k JOIN put ON put.dedup_key = k.new_key WHERE i.item_id = k.item_id AND i.session_id = %1$L'

BEGIN;
SET LOCAL ROLE tank;
INSERT INTO tank.events (event_id, statement, lifecycle, stage, stage_verified, certainty, known_at, last_news_at)
SELECT 'mv-' || n, 'x', 'OPEN', 'LIVE', false, 'LOW', now(), now() FROM generate_series(1, 2) n;
INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version)
SELECT 'ms-' || n, 'mv-' || n, 'OPEN', now(), now(), '{}', 'm', 'p' FROM generate_series(1, 2) n;
INSERT INTO tank.items (item_id, source_id, external_id, observed_at, status, session_id)
SELECT 'mi-item-' || n, 'S14', 'mv-' || n, now(), 'WITH_AGENT', 'ms-2' FROM generate_series(1, 3) n;
-- The target has read item 1 twice before. Item 3 was read by the old session and is not finished.
INSERT INTO tank.agent_messages (session_id, seq, kind, dedup_key, content) VALUES
 ('ms-1', 1, 'INPUT', 'item:mi-item-1', '{}'), ('ms-1', 2, 'INPUT', 'item:mi-item-1:1', '{}'), ('ms-2', 1, 'INPUT', 'item:mi-item-3', '{}');
INSERT INTO tank.agent_messages (session_id, kind, dedup_key, priority, content, created_at) VALUES
 ('ms-2', 'INPUT', 'item:mi-item-2', 50, '{"n":2}', now() - interval '2 minutes'),
 ('ms-2', 'INPUT', 'item:mi-item-1', 50, '{"n":1}', now() - interval '1 minute'),
 ('ms-2', 'INPUT', 'reminder:1', 50, '{}', now()),
 ('ms-2', 'INPUT', 'telegram:77', 10, '{}', now());

SAVEPOINT old;
WITH moved AS (DELETE FROM tank.agent_messages WHERE session_id = 'ms-2' AND seq IS NULL AND dedup_key NOT LIKE 'telegram:%' RETURNING kind, dedup_key, priority, content, created_at),
     put AS (INSERT INTO tank.agent_messages (session_id, kind, dedup_key, priority, content, created_at) SELECT 'ms-1', kind, dedup_key, priority, content, created_at FROM moved ON CONFLICT (session_id, dedup_key) DO NOTHING)
UPDATE tank.items i SET session_id = 'ms-1' FROM moved m WHERE i.session_id = 'ms-2' AND (m.dedup_key = 'item:' || i.item_id OR starts_with(m.dedup_key, 'item:' || i.item_id || ':'));
SELECT smoke.ok((SELECT session_id = 'ms-1' FROM tank.items WHERE item_id = 'mi-item-1') AND NOT EXISTS (SELECT 1 FROM tank.agent_messages WHERE seq IS NULL AND dedup_key LIKE 'item:mi-item-1%')
  AND EXISTS (SELECT 1 FROM tank.agent_messages WHERE session_id = 'ms-1' AND dedup_key = 'reminder:1'), 'FINDING: the merge statement of smoke.sql leaves an item without its input and takes the reminder key of the target');
ROLLBACK TO old;

SAVEPOINT merge;
SELECT smoke.changed(format(:'move', 'ms-2', 'ms-1', '^(telegram|reminder):')) AS n \gset
SELECT smoke.ok(:n = 2, 'merge: two items change their session');
SELECT smoke.ok((SELECT string_agg(dedup_key || ' ' || priority || ' ' || content, ', ' ORDER BY id) = 'item:mi-item-2 50 {"n":2}, item:mi-item-1:2 50 {"n":1}' FROM tank.agent_messages WHERE session_id = 'ms-1' AND seq IS NULL), 'both inputs wait in the target, in the old order, the known item under its next free key');
SELECT smoke.ok((SELECT string_agg(dedup_key, ', ' ORDER BY id) = 'reminder:1, telegram:77' FROM tank.agent_messages WHERE session_id = 'ms-2' AND seq IS NULL), 'the reminder and the question stay with the absorbed session, which keeps its own unfinished item');
SELECT smoke.ok((SELECT session_id = 'ms-2' FROM tank.items WHERE item_id = 'mi-item-3'), 'an item that was already read stays with its session');
SELECT smoke.ok(smoke.changed($$INSERT INTO tank.agent_messages (session_id, kind, dedup_key, content) VALUES ('ms-1', 'INPUT', 'reminder:1', '{}') ON CONFLICT (session_id, dedup_key) DO NOTHING$$) = 1, 'the target can store its own first reminder');
ROLLBACK TO merge;

SAVEPOINT failure;
UPDATE tank.agent_sessions SET status = 'FAILED', status_reason = 'x', closed_at = now() WHERE session_id = 'ms-2';
INSERT INTO tank.agent_sessions (session_id, event_id, status, opened_at, last_input_at, sheet_revisions, model, prompt_version) VALUES ('ms-3', 'mv-2', 'OPEN', now(), now(), '{}', 'm', 'p');
DELETE FROM tank.agent_messages WHERE session_id = 'ms-2' AND seq IS NULL AND dedup_key LIKE 'reminder:%';
SELECT smoke.changed(format(:'move', 'ms-2', 'ms-3', '^reminder:')) AS n \gset
UPDATE tank.items SET status = 'FAILED', outcome = 'SESSION_FAILED' WHERE session_id = 'ms-2' AND status = 'WITH_AGENT';
SELECT smoke.ok((SELECT string_agg(dedup_key, ', ' ORDER BY id) = 'item:mi-item-2, item:mi-item-1, telegram:77' FROM tank.agent_messages WHERE session_id = 'ms-3' AND seq IS NULL)
  AND NOT EXISTS (SELECT 1 FROM tank.agent_messages WHERE session_id = 'ms-2' AND seq IS NULL), 'failure: everything but the reminder moves, and nothing waits in the failed session');
SELECT smoke.ok((SELECT string_agg(item_id || ' ' || session_id || ' ' || status, ', ' ORDER BY item_id) = 'mi-item-1 ms-3 WITH_AGENT, mi-item-2 ms-3 WITH_AGENT, mi-item-3 ms-2 FAILED' FROM tank.items WHERE item_id LIKE 'mi-item-%'), 'waiting items follow their inputs, the one that was read is FAILED');
ROLLBACK TO failure;

-- Taking an input: its content changes, so the row is written again (UPDATE is granted on seq only). The id changes.
WITH t AS (DELETE FROM tank.agent_messages WHERE session_id = 'ms-2' AND dedup_key = 'item:mi-item-2' AND seq IS NULL RETURNING *)
INSERT INTO tank.agent_messages (session_id, seq, kind, dedup_key, priority, content, created_at)
SELECT session_id, (SELECT max(seq) + 1 FROM tank.agent_messages m WHERE m.session_id = t.session_id), kind, dedup_key, priority, '{"payload":{"n":2},"text":"what the model reads"}', created_at FROM t;
SELECT smoke.ok((SELECT seq = 2 AND content->>'text' = 'what the model reads' AND created_at < now() FROM tank.agent_messages WHERE session_id = 'ms-2' AND dedup_key = 'item:mi-item-2'), 'a taken input holds the text that the model reads and keeps its key and age');

-- A sent card marks the milestones named in its evidence as told, once.
INSERT INTO tank.watches (watch_id, event_id, kind, origin, text, due_at, expires_at, status, created_at) VALUES ('mw-1', 'mv-1', 'MILESTONE', 'ANALYST', 'VOTE_END', now(), now(), 'CONFIRMED', now());
\set told 'UPDATE tank.watches SET consumed_at = now() WHERE watch_id = ANY (ARRAY[''mw-1'']) AND kind = ''MILESTONE'' AND consumed_at IS NULL'
SELECT smoke.ok(smoke.changed(:'told') = 1, 'the sent card marks its milestone as told');
SELECT smoke.ok(smoke.changed(:'told') = 0 AND NOT EXISTS (SELECT 1 FROM tank.watches WHERE event_id = 'mv-1' AND kind = 'MILESTONE' AND status = 'CONFIRMED' AND consumed_at IS NULL), 'it allows no second UPDATE card');
ROLLBACK;
