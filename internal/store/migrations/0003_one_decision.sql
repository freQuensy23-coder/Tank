-- Tank, PostgreSQL 16: one decision per piece of news. New: decisions, milestones and the story of an article.
--
-- How to run: as the baseline, in one transaction and as the owner role, never as "tank".
--
-- This migration only adds. The previous release runs on the result, because no table that it reads with SELECT *
-- gets a column and because the columns that this release does not write have a default. It converts no row: the
-- previous Tank still writes for some minutes after it. The deploy converts them while Tank is stopped
-- (scripts/deploy/schema.sh) and calls one of two functions:
--
--   tank.take_over()  before this release starts: the rows of the previous release become rows of this one;
--   tank.hand_back()  before the previous release starts again: the rows of this release become rows of that one.
--
-- Each touches only rows of the other form, so a second call changes nothing. The form is seen by items.event_id,
-- which only this release writes for an article with the agent, by telegram_messages.decision_id, and by the keys
-- of the inputs. The next migration drops the functions together with the tables cards, calls, event_items, watches
-- and the columns that only the previous release uses.

DO $$ BEGIN
  IF current_user = 'tank' THEN
    RAISE EXCEPTION 'run a migration as the owner role, not as "tank"';
  END IF;
END $$;

ALTER TABLE tank.items ADD COLUMN event_id text REFERENCES tank.events;
CREATE INDEX items_event_idx ON tank.items (event_id);
CREATE INDEX events_merged_into_idx ON tank.events (merged_into) WHERE merged_into IS NOT NULL;

CREATE TABLE tank.milestones (
  milestone_id  text PRIMARY KEY,
  event_id      text NOT NULL REFERENCES tank.events,
  text          text NOT NULL,
  source_id     text,
  due_at        timestamptz NOT NULL,
  status        text NOT NULL,
  fired_at      timestamptz,
  created_at    timestamptz NOT NULL,
  CONSTRAINT milestones_status_check CHECK (status IN ('ARMED','FIRED','CANCELLED')),
  CONSTRAINT milestones_fired_check CHECK ((status = 'FIRED') = (fired_at IS NOT NULL))
);
CREATE INDEX milestones_event_idx ON tank.milestones (event_id);
CREATE INDEX milestones_due_idx ON tank.milestones (due_at) WHERE status = 'ARMED';

CREATE TABLE tank.decisions (
  decision_id     text PRIMARY KEY,
  event_id        text NOT NULL REFERENCES tank.events,
  session_id      text NOT NULL REFERENCES tank.agent_sessions,
  news_key        text NOT NULL,
  item_id         text REFERENCES tank.items,
  milestone_id    text REFERENCES tank.milestones,
  send            boolean NOT NULL,
  text            text,
  source_url      text,
  reason          text NOT NULL,
  model           text NOT NULL,
  prompt_version  text NOT NULL,
  build           text NOT NULL,
  created_at      timestamptz NOT NULL,
  UNIQUE (session_id, news_key),
  CONSTRAINT decisions_text_check CHECK (send = (text IS NOT NULL)),
  CONSTRAINT decisions_source_check CHECK (send OR source_url IS NULL)
);
CREATE INDEX decisions_event_idx ON tank.decisions (event_id, created_at);
CREATE INDEX decisions_item_idx ON tank.decisions (item_id);
CREATE INDEX decisions_created_idx ON tank.decisions (created_at);

ALTER TABLE tank.telegram_messages
  ADD COLUMN decision_id text REFERENCES tank.decisions,
  DROP CONSTRAINT telegram_messages_kind_check,
  DROP CONSTRAINT telegram_messages_subject_check,
  ADD CONSTRAINT telegram_messages_kind_check CHECK (kind IN
    ('ALERT','CARD','ITEM','NOTICE','ANSWER','FILE','SHEET_PROPOSAL','QUESTION')),
  ADD CONSTRAINT telegram_messages_subject_check CHECK (
    CASE kind WHEN 'ALERT' THEN decision_id IS NOT NULL AND event_id IS NOT NULL
              WHEN 'CARD' THEN event_id IS NOT NULL AND card_version IS NOT NULL
              WHEN 'ITEM' THEN item_id IS NOT NULL
              WHEN 'SHEET_PROPOSAL' THEN sheet_id IS NOT NULL
              ELSE content IS NOT NULL END);
CREATE UNIQUE INDEX telegram_messages_decision_idx ON tank.telegram_messages (decision_id) WHERE decision_id IS NOT NULL;

ALTER TABLE tank.token_sheets ADD COLUMN evidence_urls text[] NOT NULL DEFAULT '{}';

ALTER TABLE tank.events ALTER COLUMN stage SET DEFAULT 'RUMOR',
  ALTER COLUMN stage_verified SET DEFAULT false, ALTER COLUMN certainty SET DEFAULT 'LOW';
ALTER TABLE tank.capture_targets ALTER COLUMN priority SET DEFAULT 1;

CREATE OR REPLACE VIEW tank.preserved_market_days AS
SELECT DISTINCT d.day::date AS day
FROM (
  SELECT unnest(ARRAY[e.event_time, e.public_at, e.known_at]) AS at FROM tank.events e WHERE e.major_at IS NOT NULL
  UNION ALL
  SELECT unnest(ARRAY[e.known_at, c.created_at]) FROM tank.decisions c JOIN tank.events e USING (event_id) WHERE c.send
) t
CROSS JOIN LATERAL generate_series(
    date_trunc('day', t.at AT TIME ZONE 'UTC' - interval '24 hours'),
    date_trunc('day', t.at AT TIME ZONE 'UTC' + interval '72 hours'),
    interval '1 day') AS d(day);

CREATE FUNCTION tank.take_over() RETURNS void LANGUAGE plpgsql AS $$
DECLARE
  again text[];
  ended text[];
BEGIN
  -- T1 a closed story for every session without one
  INSERT INTO tank.events (event_id, statement, lifecycle, known_at, last_news_at)
  SELECT 'EVT-' || substr(s.session_id, 5),
    coalesce(nullif(left(coalesce(i.title, i.body, i.url), 300), ''), 'Unknown story'),
    'CLOSED', coalesce(i.observed_at, s.opened_at), s.last_input_at
  FROM tank.agent_sessions s
  LEFT JOIN LATERAL (SELECT x.title, x.body, x.url, x.observed_at FROM tank.items x WHERE x.session_id = s.session_id
    ORDER BY x.observed_at, x.item_id COLLATE "C" LIMIT 1) i ON true
  WHERE s.event_id IS NULL
  ON CONFLICT DO NOTHING;
  UPDATE tank.agent_sessions SET event_id = 'EVT-' || substr(session_id, 5) WHERE event_id IS NULL;

  -- T2 articles that the agent has to see again: unfinished ones, and the newest one behind an unsent card
  SELECT coalesce(array_agg(item_id), '{}') INTO again FROM (
    SELECT item_id FROM tank.items WHERE status = 'WITH_AGENT' AND event_id IS NULL
    UNION
    SELECT r.item_id FROM tank.telegram_messages t CROSS JOIN LATERAL (
      SELECT x.item_id FROM tank.event_items x JOIN tank.items i USING (item_id)
      WHERE x.event_id = t.event_id AND i.status <> 'EVIDENCE'
      ORDER BY x.created_at DESC, x.reading_id COLLATE "C" DESC LIMIT 1) r
    WHERE t.kind = 'CARD' AND t.status = 'PENDING' AND t.decision_id IS NULL) found;

  -- T3 running turns of the old kinds
  SELECT coalesce(array_agg(s.session_id), '{}') INTO ended
  FROM tank.agent_sessions s CROSS JOIN LATERAL (
    SELECT m.dedup_key FROM tank.agent_messages m
    WHERE m.session_id = s.session_id AND m.kind = 'INPUT' AND m.seq IS NOT NULL ORDER BY m.seq DESC LIMIT 1) a
  WHERE (s.turn_started_at IS NOT NULL OR s.turn_attempts > 0 OR s.next_turn_at IS NOT NULL)
    AND a.dedup_key !~ '^(telegram|continue|milestone):'
    AND NOT EXISTS (SELECT 1 FROM tank.items i WHERE a.dedup_key LIKE 'item:%'
      AND i.item_id = split_part(a.dedup_key, ':', 2) AND i.status = 'WITH_AGENT' AND i.event_id IS NOT NULL);

  -- T4 dates
  INSERT INTO tank.milestones AS t (milestone_id, event_id, text, source_id, due_at, status, fired_at, created_at)
  SELECT w.watch_id, w.event_id, w.text, w.source_id, w.due_at,
    CASE WHEN l.live THEN 'ARMED' WHEN w.fired_at IS NOT NULL THEN 'FIRED' ELSE 'CANCELLED' END,
    CASE WHEN l.live THEN NULL ELSE w.fired_at END, w.created_at
  FROM tank.watches w
  JOIN tank.events e USING (event_id)
  CROSS JOIN LATERAL (SELECT e.lifecycle = 'OPEN' AND (w.status = 'ARMED' OR EXISTS (
    SELECT 1 FROM tank.agent_messages m WHERE m.kind = 'INPUT'
      AND m.dedup_key IN ('watch:' || w.watch_id, 'watch:' || w.watch_id || ':missed')
      AND (m.seq IS NULL OR m.session_id = ANY (ended) AND m.seq = (SELECT max(x.seq) FROM tank.agent_messages x
        WHERE x.session_id = m.session_id AND x.kind = 'INPUT')))) AS live) l
  WHERE w.kind = 'MILESTONE'
  ON CONFLICT (milestone_id) DO UPDATE SET event_id = excluded.event_id, due_at = excluded.due_at, status = 'ARMED', fired_at = NULL
    WHERE excluded.status = 'ARMED';
  UPDATE tank.watches SET status = 'CANCELLED' WHERE status = 'ARMED' OR status = 'FIRED' AND kind = 'MILESTONE';

  -- T5 what waits or runs in the old form
  DELETE FROM tank.agent_messages WHERE kind = 'INPUT' AND seq IS NULL
    AND (dedup_key ~ '^(watch|call-expired|reminder|research|wake|merge):'
      OR dedup_key LIKE 'item:%' AND split_part(dedup_key, ':', 2) = ANY (again));
  UPDATE tank.agent_sessions SET turn_started_at = NULL, next_turn_at = NULL, turn_attempts = 0 WHERE session_id = ANY (ended);

  -- T6 the story of an article
  UPDATE tank.items i SET event_id = coalesce(
      (SELECT x.event_id FROM tank.event_items x WHERE x.item_id = i.item_id
       ORDER BY x.created_at DESC, x.reading_id COLLATE "C" DESC LIMIT 1),
      (SELECT s.event_id FROM tank.agent_sessions s WHERE s.session_id = i.session_id))
  WHERE i.event_id IS NULL AND i.status <> 'NEW' AND i.item_id <> ALL (again)
    AND (i.session_id IS NOT NULL OR EXISTS (SELECT 1 FROM tank.event_items x WHERE x.item_id = i.item_id));
  UPDATE tank.items SET status = 'NEW', outcome = NULL, session_id = NULL, event_id = NULL, attempts = 0, next_attempt_at = now()
  WHERE item_id = ANY (again);

  -- T7 delivered cards become decisions, unsent ones go
  DELETE FROM tank.telegram_messages WHERE kind = 'CARD' AND status = 'PENDING' AND decision_id IS NULL;
  INSERT INTO tank.agent_sessions (session_id, event_id, status, status_reason, opened_at, last_input_at, closed_at,
    sheet_revisions, model, prompt_version)
  SELECT DISTINCT ON (c.event_id) 'SES-' || substr(c.event_id, 5), c.event_id, 'CLOSED', 'RETENTION',
    c.created_at, c.created_at, c.created_at, '{}', 'unknown', 'unknown'
  FROM tank.cards c JOIN tank.telegram_messages t ON t.event_id = c.event_id AND t.card_version = c.version
  WHERE t.kind = 'CARD' AND t.status = 'SENT' AND t.decision_id IS NULL AND c.session_id IS NULL
    AND NOT EXISTS (SELECT 1 FROM tank.agent_sessions s WHERE s.event_id = c.event_id)
  ORDER BY c.event_id, c.version;
  INSERT INTO tank.decisions (decision_id, event_id, session_id, news_key, item_id, send, text, source_url, reason,
    model, prompt_version, build, created_at)
  SELECT 'DEC-' || c.event_id || '-' || c.version, c.event_id,
    coalesce(c.session_id, (SELECT s.session_id FROM tank.agent_sessions s WHERE s.event_id = c.event_id
      ORDER BY s.opened_at DESC, s.session_id COLLATE "C" LIMIT 1)),
    'alert:' || c.event_id || ':' || c.version,
    (SELECT x.item_id FROM tank.event_items x JOIN tank.items i USING (item_id)
     WHERE x.event_id = c.event_id AND i.status <> 'EVIDENCE' AND i.observed_at <= c.created_at AND x.created_at <= c.created_at
     ORDER BY i.observed_at DESC, i.item_id COLLATE "C" LIMIT 1),
    true, coalesce(c.body->>'text', ''), c.body->'source'->>'url', 'No reason was recorded.',
    coalesce(c.model, 'unknown'), coalesce(c.prompt_version, 'unknown'), c.build, c.created_at
  FROM tank.cards c JOIN tank.telegram_messages t ON t.event_id = c.event_id AND t.card_version = c.version
  WHERE t.kind = 'CARD' AND t.status = 'SENT' AND t.decision_id IS NULL;
  UPDATE tank.telegram_messages SET decision_id = 'DEC-' || event_id || '-' || card_version
  WHERE kind = 'CARD' AND status = 'SENT' AND decision_id IS NULL;
  UPDATE tank.telegram_messages SET kind = 'ALERT' WHERE kind = 'CARD' AND decision_id IS NOT NULL;

  -- T8 other finished articles
  INSERT INTO tank.decisions (decision_id, event_id, session_id, news_key, item_id, send, reason, model, prompt_version, build, created_at)
  SELECT 'DEC-' || i.item_id, i.event_id, i.session_id, 'item:' || i.item_id, i.item_id, false,
    coalesce(nullif(regexp_replace(i.outcome, '^NO_EVENT: ?', ''), ''), 'No reason was recorded.'),
    s.model, s.prompt_version, 'unknown', coalesce((SELECT max(m.created_at) FROM tank.agent_messages m
      WHERE m.session_id = i.session_id AND m.kind = 'INPUT' AND split_part(m.dedup_key, ':', 2) = i.item_id), s.last_input_at)
  FROM tank.items i JOIN tank.agent_sessions s USING (session_id)
  WHERE i.status = 'DONE' AND i.event_id IS NOT NULL
    AND NOT EXISTS (SELECT 1 FROM tank.decisions d WHERE d.item_id = i.item_id)
  ON CONFLICT DO NOTHING;

  -- T9 values without a meaning in the new release
  UPDATE tank.events SET lifecycle = 'CLOSED' WHERE lifecycle = 'INVALIDATED';
  UPDATE tank.capture_targets SET expires_at = anchor + interval '72 hours' WHERE expires_at IS NULL;
END $$;

CREATE FUNCTION tank.hand_back() RETURNS void LANGUAGE plpgsql AS $$
DECLARE
  again text[];
BEGIN
  -- H1 unfinished articles
  SELECT coalesce(array_agg(item_id), '{}') INTO again FROM tank.items WHERE status = 'WITH_AGENT' AND event_id IS NOT NULL;

  -- H2 running turns of the new kinds
  UPDATE tank.agent_sessions s SET turn_started_at = NULL, next_turn_at = NULL, turn_attempts = 0
  FROM (SELECT DISTINCT ON (m.session_id) m.session_id, m.dedup_key FROM tank.agent_messages m
        WHERE m.kind = 'INPUT' AND m.seq IS NOT NULL ORDER BY m.session_id, m.seq DESC) a
  WHERE a.session_id = s.session_id AND (s.turn_started_at IS NOT NULL OR s.turn_attempts > 0 OR s.next_turn_at IS NOT NULL)
    AND (a.dedup_key ~ '^(continue|milestone):'
      OR a.dedup_key LIKE 'item:%' AND split_part(a.dedup_key, ':', 2) = ANY (again)
      OR EXISTS (SELECT 1 FROM tank.decisions d WHERE d.session_id = s.session_id AND d.news_key = a.dedup_key));

  -- H3 waiting inputs of the new kinds
  DELETE FROM tank.agent_messages WHERE kind = 'INPUT' AND seq IS NULL
    AND (dedup_key ~ '^(continue|milestone):' OR dedup_key LIKE 'item:%' AND split_part(dedup_key, ':', 2) = ANY (again));
  UPDATE tank.items SET status = 'NEW', outcome = NULL, session_id = NULL, attempts = 0, next_attempt_at = now()
  WHERE item_id = ANY (again);
  UPDATE tank.items SET event_id = NULL WHERE event_id IS NOT NULL AND status <> 'DONE';

  -- H4 dates
  WITH live AS (
    UPDATE tank.milestones m SET status = 'CANCELLED', fired_at = NULL
    WHERE m.status = 'ARMED' OR m.status = 'FIRED' AND m.fired_at > now() - interval '24 hours'
      AND NOT EXISTS (SELECT 1 FROM tank.watches w WHERE w.watch_id = m.milestone_id AND w.fired_at = m.fired_at)
      AND NOT EXISTS (SELECT 1 FROM tank.decisions d WHERE d.milestone_id = m.milestone_id)
    RETURNING m.*)
  INSERT INTO tank.watches (watch_id, event_id, kind, origin, text, source_id, due_at, expires_at, status, created_at)
  SELECT milestone_id, event_id, 'MILESTONE', 'ANALYST', text, source_id, due_at, greatest(due_at, now()) + interval '2 hours',
    'ARMED', created_at FROM live
  ON CONFLICT (watch_id) DO UPDATE SET event_id = excluded.event_id, due_at = excluded.due_at,
    expires_at = excluded.expires_at, status = 'ARMED', fired_at = NULL;

  -- H5 alerts
  WITH fresh AS (
    SELECT t.id, t.event_id, d.decision_id, row_number() OVER (PARTITION BY t.event_id ORDER BY t.id)
      + coalesce((SELECT max(c.version) FROM tank.cards c WHERE c.event_id = t.event_id), 0) AS version
    FROM tank.telegram_messages t JOIN tank.decisions d USING (decision_id)
    WHERE t.kind = 'ALERT' AND t.card_version IS NULL),
  cards AS (
    INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence, immediate, session_id,
      model, prompt_version, build, created_at)
    SELECT f.event_id, f.version, 'FULL', 'MATERIAL', e.token_ids,
      jsonb_build_object('text', d.text, 'source', jsonb_build_object('text', 'Source', 'url', d.source_url)),
      '{}', '{}', true, d.session_id, d.model, d.prompt_version, d.build, d.created_at
    FROM fresh f JOIN tank.decisions d USING (decision_id) JOIN tank.events e ON e.event_id = f.event_id
    RETURNING event_id)
  UPDATE tank.telegram_messages t SET card_version = f.version, dedup_key = 'card:' || f.event_id || ':' || f.version
  FROM fresh f WHERE f.id = t.id;
  UPDATE tank.telegram_messages SET kind = 'CARD' WHERE kind = 'ALERT';

  -- H6 what the old release reads about a story and an article
  UPDATE tank.events e SET class = 'LOW' WHERE e.class IS NULL
    AND NOT EXISTS (SELECT 1 FROM tank.event_items x WHERE x.event_id = e.event_id);
  UPDATE tank.items i SET outcome = 'NO_EVENT: ' || d.reason
  FROM tank.decisions d WHERE d.item_id = i.item_id AND NOT d.send AND i.status = 'DONE' AND i.outcome IS NULL
    AND NOT EXISTS (SELECT 1 FROM tank.event_items x WHERE x.item_id = i.item_id);
END $$;

COMMENT ON TABLE  tank.decisions IS 'What the agent decided about one piece of news: send one message to the reader, or do not. Rows are only added; a correction is a new row. Inserted in one transaction with its row in telegram_messages.';
COMMENT ON COLUMN tank.decisions.event_id IS 'The story at the time of the decision. A merge does not change it: the decisions of a story are those of the event and of every event merged into it.';
COMMENT ON COLUMN tank.decisions.session_id IS 'The conversation that decided.';
COMMENT ON COLUMN tank.decisions.news_key IS 'Key of the input that was decided: item:<id>, item:<id>:<n>, milestone:<id> or telegram:<id>. One decision per key and session. alert:<event>:<version> is only in rows made from messages of the release before this one.';
COMMENT ON COLUMN tank.decisions.item_id IS 'The article, if the news was one.';
COMMENT ON COLUMN tank.decisions.milestone_id IS 'The date, if the news was one.';
COMMENT ON COLUMN tank.decisions.send IS 'true: text went to the reader as one message. false: nothing was sent.';
COMMENT ON COLUMN tank.decisions.text IS 'The message as the reader gets it, without the link; set exactly when send is true.';
COMMENT ON COLUMN tank.decisions.source_url IS 'Address of the primary source, shown under the text.';
COMMENT ON COLUMN tank.decisions.reason IS 'Why, for the operators; shown on the Ops card and never to the reader.';
COMMENT ON COLUMN tank.decisions.model IS 'Model of the turn that decided.';
COMMENT ON COLUMN tank.decisions.prompt_version IS 'Version of the instructions of that turn.';
COMMENT ON COLUMN tank.decisions.build IS 'Release that wrote the row.';
COMMENT ON TABLE  tank.milestones IS 'A named date of a story. At due_at it wakes the session of the story once: UPDATE ... WHERE status = ''ARMED'', in one transaction with the message to the agent.';
COMMENT ON COLUMN tank.milestones.event_id IS 'The story. A merge moves the date to the event that stays.';
COMMENT ON COLUMN tank.milestones.text IS 'Its name; one name is armed at most once per story.';
COMMENT ON COLUMN tank.milestones.source_id IS 'Source that publishes the outcome, if known. It is read every 15 s from 5 minutes before due_at to 2 hours after it.';
COMMENT ON COLUMN tank.milestones.status IS 'ARMED: waits for due_at. FIRED: the agent was told. CANCELLED: switched off, or replaced by a new date with the same name.';
COMMENT ON COLUMN tank.milestones.fired_at IS 'Set exactly when status is FIRED.';
COMMENT ON COLUMN tank.items.event_id IS 'The story the article belongs to. Written together with session_id when the agent gets the article; changes at a merge or when the article is handed to another story. NULL before routing.';
COMMENT ON COLUMN tank.items.session_id IS 'The conversation that received it. Changes together with its waiting message at a merge, at a hand-over or after a failure.';
COMMENT ON COLUMN tank.items.route IS 'Routing decision, candidate events and their scores; handed_from: the event that gave the article to this one, at most once.';
COMMENT ON COLUMN tank.telegram_messages.decision_id IS 'ALERT: the decision it delivers. A decision has at most one message.';
COMMENT ON COLUMN tank.telegram_messages.kind IS 'ALERT: the message of one decision in Alerts. ITEM: the Ops card of one item. NOTICE: heartbeat, error report, stall alarm. ANSWER: one part of an answer. FILE: a file from the agent. SHEET_PROPOSAL: a fact sheet waiting for approval. QUESTION: a message from a reader. CARD: only the release before this one writes it.';
COMMENT ON COLUMN tank.telegram_messages.dedup_key IS 'One key per intended message, for example alert:<decision>, item:<item>, answer:<question>:<part>, file:<session>:<call>, stall:<start>, in:<chat>:<message>. The same message is queued, or accepted, once.';
COMMENT ON COLUMN tank.telegram_messages.content IS 'Text, stall episode, or for a FILE its path on Tank''s own disk, name, hash and caption (the sandbox may be gone at a retry). NULL for ALERT and ITEM, which are rendered from their rows.';
COMMENT ON COLUMN tank.telegram_messages.next_attempt_at IS 'Due time.';
COMMENT ON COLUMN tank.token_sheets.evidence_urls IS 'Addresses of the pages the proposal relies on.';
COMMENT ON TABLE  tank.events IS 'One real-world story: the centre that items, decisions, milestones, analyses and sessions refer to. The router opens it with the first article.';
COMMENT ON COLUMN tank.events.statement IS 'One sentence that says what the story is about: first the title of its first article, then the sentence of the latest decision.';
COMMENT ON COLUMN tank.events.token_ids IS 'Tokens the story is about; lookups by token use only this column.';
COMMENT ON COLUMN tank.events.entities IS 'Organisations of the registry that the first article names. Written by code only.';
COMMENT ON COLUMN tank.events.lifecycle IS 'OPEN; CLOSED after 7 quiet days without an armed date; MERGED into another event. INVALIDATED: only the release before this one writes it.';
COMMENT ON COLUMN tank.events.merged_into IS 'The event that absorbed this one; set exactly when lifecycle is MERGED.';
COMMENT ON COLUMN tank.agent_sessions.event_id IS 'The story of the conversation. NULL only in rows of the release before this one, until take_over().';
COMMENT ON TABLE  tank.agent_sessions IS 'One conversation with the agent about one story. A story has at most one open session.';
COMMENT ON COLUMN tank.agent_sessions.next_turn_at IS 'Pause before a failed turn is tried again.';
COMMENT ON COLUMN tank.agent_messages.dedup_key IS 'INPUT, required: item:<id>, on re-analysis or in a session that already has this key item:<id>:<n>, milestone:<id>, telegram:<id>, continue:<id of the ended input>. The same input enters a session once.';
COMMENT ON COLUMN tank.agent_messages.priority IS 'Smaller goes first: 0 a question of a person, 1 the continuation of a started research, 2 and 3 news: items.priority + 1. News never takes the last free place of the session runner.';
COMMENT ON COLUMN tank.capture_targets.priority IS 'Not used by this release, which keeps the tokens of stories with a sent message first and then the newest anchors.';
COMMENT ON COLUMN tank.capture_targets.expires_at IS 'anchor + 72 h, or earlier when more than 15 tokens are wanted. NULL only in rows of the release before this one, until take_over().';
COMMENT ON VIEW tank.preserved_market_days IS 'UTC days from 24 h before to 72 h after the first knowledge of a story and after each message sent about it, and around the known times of events that were MAJOR or higher in the release before this one; the days between two distant times are not included. ClickHouse copies it every 5 minutes; mkt.trades of these days are kept for good, others 30 days. The days are cut here and not in ClickHouse, which misreads timestamptz when the session time zone is not UTC.';
COMMENT ON FUNCTION tank.take_over() IS 'Makes the rows of the release before this one rows of this one. Called while Tank is stopped, at every deploy.';
COMMENT ON FUNCTION tank.hand_back() IS 'The way back: makes the rows of this release rows of the one before it. Called while Tank is stopped, in a rollback.';

REVOKE ALL ON FUNCTION tank.take_over(), tank.hand_back() FROM PUBLIC;
GRANT SELECT, INSERT ON tank.decisions TO tank;
GRANT SELECT, INSERT, UPDATE (event_id, status, fired_at) ON tank.milestones TO tank;
GRANT SELECT ON tank.decisions, tank.milestones TO tank_agent, tank_replay_agent;
