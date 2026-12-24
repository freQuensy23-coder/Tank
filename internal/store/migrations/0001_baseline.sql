-- Tank, PostgreSQL 16: the complete baseline. One schema, "tank", 15 tables and 1 view.
-- The comments in this file are the contract for columns; rules that need several steps are in TARGET_SCHEMA.md.
--
-- How to run: in one transaction (psql -1), as a role that is NOT "tank" and has CREATE on the database, for
-- example tank_owner NOLOGIN through SET ROLE. That role owns the tables. The owner of a table can always change
-- its rows and its rights, so the promises below hold only if the application is not the owner.
--
-- Rules for all tables: times are UTC; token, source and instrument ids are keys of the YAML files and have
-- no foreign key; every writer of one event first locks its row in events with SELECT ... FOR NO KEY UPDATE.
-- (FOR UPDATE would also block every insert that only refers to the event.) Text from outside may contain
-- U+0000, which text and jsonb refuse: replace it before storing. Only agent_messages.content keeps it.

DO $$ BEGIN
  IF current_user = 'tank' THEN
    RAISE EXCEPTION 'run the baseline as the owner role, not as "tank": an owner cannot be denied UPDATE and DELETE';
  END IF;
  -- The administrator creates the roles first (deploy/postgres/init.sh); the owner role has no right to do it.
  IF (SELECT count(*) FROM pg_roles WHERE rolname IN ('tank', 'tank_agent', 'tank_replay_agent')) < 3 THEN
    RAISE EXCEPTION 'create the roles tank, tank_agent and tank_replay_agent first, as the administrator';
  END IF;
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname IN ('tank', 'tank_agent', 'tank_replay_agent') AND rolsuper) THEN
    RAISE EXCEPTION 'tank, tank_agent and tank_replay_agent must not be superusers: a superuser ignores every GRANT below';
  END IF;
END $$;

CREATE SCHEMA tank;

------------------------------------------------------------------------------------------------ 1 feeds
CREATE TABLE tank.feeds (
  source_id        text NOT NULL,
  feed             text NOT NULL,
  cursor           jsonb NOT NULL,
  reported_errors  jsonb NOT NULL DEFAULT '{}',
  last_poll_at     timestamptz,
  not_before       timestamptz,
  fast_until       timestamptz,
  last_ok_at       timestamptz,
  last_error       text,
  recent_reads     boolean[] NOT NULL DEFAULT '{}',
  PRIMARY KEY (source_id, feed),
  CONSTRAINT feeds_recent_reads_max CHECK (cardinality(recent_reads) <= 50)
);
COMMENT ON TABLE  tank.feeds IS 'One polled feed of a source. Its position survives a restart and moves in the same transaction as the items it found.';
COMMENT ON COLUMN tank.feeds.source_id IS 'Key in sources.yaml.';
COMMENT ON COLUMN tank.feeds.cursor IS 'Position in the feed; differs per source: etag, last id, page mark, instrument snapshot.';
COMMENT ON COLUMN tank.feeds.reported_errors IS 'Broken entries already reported to the operator: hash -> last seen. A successful run removes the keys of failed runs; other keys go 90 days after they were last seen.';
COMMENT ON COLUMN tank.feeds.last_poll_at IS 'The next poll time is calculated from this and not stored, so a switch to 15 s takes effect at once.';
COMMENT ON COLUMN tank.feeds.not_before IS 'Pause after "too many requests".';
COMMENT ON COLUMN tank.feeds.fast_until IS '15 s polling for 2 h after a MAJOR event. Only ever raised: SET fast_until = GREATEST(fast_until, $1).';
COMMENT ON COLUMN tank.feeds.last_ok_at IS 'Last successful read.';
COMMENT ON COLUMN tank.feeds.last_error IS 'Error of the last read; NULL after a successful one.';
COMMENT ON COLUMN tank.feeds.recent_reads IS 'Results of the last 50 reads, for the heartbeat.';

------------------------------------------------------------------------------------------------ 2 events
CREATE TABLE tank.events (
  event_id          text PRIMARY KEY,
  statement         text NOT NULL,
  token_ids         text[] NOT NULL DEFAULT '{}',
  entities          jsonb NOT NULL DEFAULT '[]',
  lifecycle         text NOT NULL,
  merged_into       text REFERENCES tank.events,
  stage             text NOT NULL,
  stage_verified    boolean NOT NULL,
  negative_marker   text,
  certainty         text NOT NULL,
  certainty_reason  text,
  freshness         text,
  event_time        timestamptz,
  public_at         timestamptz,
  public_precision  text,
  known_at          timestamptz NOT NULL,
  last_news_at      timestamptz NOT NULL,
  class             text,
  major_at          timestamptz,
  assessment        jsonb,
  beneficiaries     jsonb,
  reviews           jsonb NOT NULL DEFAULT '[]',
  CONSTRAINT events_lifecycle_check CHECK (lifecycle IN ('OPEN','CLOSED','INVALIDATED','MERGED')),
  CONSTRAINT events_merged_check CHECK ((lifecycle = 'MERGED') = (merged_into IS NOT NULL) AND merged_into <> event_id),
  CONSTRAINT events_negative_marker_check CHECK (negative_marker IN ('CANCELLED','REVERSED','REJECTED','PAUSED')),
  CONSTRAINT events_certainty_check CHECK (certainty IN ('HIGH','MEDIUM','LOW')),
  CONSTRAINT events_freshness_check CHECK (freshness IN ('FRESH','NORMAL','MEDIUM','POOR','OLD','STALE')),
  CONSTRAINT events_public_precision_check CHECK (public_precision IN ('EXACT','HOUR','DAY','UNKNOWN')),
  CONSTRAINT events_class_check CHECK (class IN ('LOW','MATERIAL','MAJOR','STRUCTURAL_SHOCK')),
  CONSTRAINT events_major_check CHECK (major_at IS NOT NULL OR class IS NULL OR class NOT IN ('MAJOR','STRUCTURAL_SHOCK'))
);
CREATE INDEX events_statement_idx ON tank.events USING gin (to_tsvector('simple', statement));
COMMENT ON TABLE  tank.events IS 'One real-world change: the centre that items, analyses, cards, calls and watches refer to.';
COMMENT ON COLUMN tank.events.token_ids IS 'Tokens mentioned or affected: every token named in assessment or beneficiaries is here too, because lookups by token use only this column.';
COMMENT ON COLUMN tank.events.entities IS 'Organisations, including names outside the registry.';
COMMENT ON COLUMN tank.events.lifecycle IS 'OPEN; CLOSED after 7 quiet days with nothing left to wait for; INVALIDATED by an official denial; MERGED into an earlier event.';
COMMENT ON COLUMN tank.events.event_time IS 'When it happened or will happen, only if the exact time is known; otherwise NULL and the date stays in a fact. It is the start of the market windows once stage_verified is true, so a date read as midnight would give wrong figures.';
COMMENT ON COLUMN tank.events.merged_into IS 'The earlier event that absorbed this one; set exactly when lifecycle is MERGED.';
COMMENT ON COLUMN tank.events.stage IS 'Current stage. Its history is event_items.stage_after in order of time.';
COMMENT ON COLUMN tank.events.negative_marker IS 'Officially cancelled, reversed, rejected or paused; NULL if none of these.';
COMMENT ON COLUMN tank.events.certainty IS 'How credible the event is (FR-E-05).';
COMMENT ON COLUMN tank.events.certainty_reason IS 'One sentence for the card and the Ops card.';
COMMENT ON COLUMN tank.events.public_at IS 'When it became public, from the earliest source found.';
COMMENT ON COLUMN tank.events.public_precision IS 'How exact public_at is.';
COMMENT ON COLUMN tank.events.freshness IS 'Grade of the time from public_at until Tank saw it: FRESH up to 1 h, NORMAL 4 h, MEDIUM 8 h, POOR 24 h, OLD 48 h, then STALE.';
COMMENT ON COLUMN tank.events.known_at IS 'When Tank first knew of it. May only move earlier: SET known_at = LEAST(known_at, $1).';
COMMENT ON COLUMN tank.events.last_news_at IS 'Start of the 3-day window in which routing offers this event to new items.';
COMMENT ON COLUMN tank.events.major_at IS 'First time the class was MAJOR or higher; never cleared. Raw trades around such events are kept for good, see preserved_market_days.';
COMMENT ON COLUMN tank.events.assessment IS 'Current assessment: seven scores with reasons, the reasons for the class (shown on the Ops card), timing, how value reaches each token.';
COMMENT ON COLUMN tank.events.beneficiaries IS 'Current map: eight layers with notes and entries. An entry no longer on the list gets current:false and stays while a call, a watch or a card refers to it.';
COMMENT ON COLUMN tank.events.reviews IS 'Human labels for an event without a card: appended {label, reason, at}.';

------------------------------------------------------------------------------------------------ 3 agent_sessions
CREATE TABLE tank.agent_sessions (
  session_id       text PRIMARY KEY,
  event_id         text REFERENCES tank.events,
  status           text NOT NULL,
  status_reason    text,
  opened_at        timestamptz NOT NULL,
  last_input_at    timestamptz NOT NULL,
  closed_at        timestamptz,
  turn_started_at  timestamptz,
  turn_attempts    smallint NOT NULL DEFAULT 0,
  next_turn_at     timestamptz,
  reminders_sent   smallint NOT NULL DEFAULT 0,
  sheet_revisions  jsonb NOT NULL,
  sandbox_spec     text,
  model            text NOT NULL,
  prompt_version   text NOT NULL,
  CONSTRAINT agent_sessions_status_check CHECK (status IN ('OPEN','CLOSED','FAILED')),
  CONSTRAINT agent_sessions_closed_check CHECK ((status = 'OPEN') = (closed_at IS NULL))
);
CREATE UNIQUE INDEX agent_sessions_one_open_idx ON tank.agent_sessions (event_id) WHERE status = 'OPEN';
COMMENT ON TABLE  tank.agent_sessions IS 'One conversation with the analyst. It starts before an event exists and may end without one; one event has at most one open session.';
COMMENT ON COLUMN tank.agent_sessions.event_id IS 'NULL until the analyst records an event.';
COMMENT ON COLUMN tank.agent_sessions.status_reason IS 'Why it was closed or failed; shown on the Ops card and to a reader whose reply is refused.';
COMMENT ON COLUMN tank.agent_sessions.last_input_at IS 'The session stays open at least 7 days after this.';
COMMENT ON COLUMN tank.agent_sessions.closed_at IS 'When it was closed or failed. Its messages are deleted 90 days after this.';
COMMENT ON COLUMN tank.agent_sessions.turn_started_at IS 'Set while a turn runs; still set after a crash.';
COMMENT ON COLUMN tank.agent_sessions.next_turn_at IS 'Pause before a failed turn is tried again.';
COMMENT ON COLUMN tank.agent_sessions.reminders_sent IS 'Reminders to finish an item, never reset; the last number is in the key reminder:<n>.';
COMMENT ON COLUMN tank.agent_sessions.sheet_revisions IS 'token -> fact sheet revision this session keeps, even if its sandbox is rebuilt.';
COMMENT ON COLUMN tank.agent_sessions.sandbox_spec IS 'Hash of the sandbox image and settings.';
COMMENT ON COLUMN tank.agent_sessions.model IS 'Model of the latest turn. A release can change it while the session is open.';
COMMENT ON COLUMN tank.agent_sessions.prompt_version IS 'Version of the instructions of the latest turn; same rule.';

------------------------------------------------------------------------------------------------ 4 agent_messages
CREATE TABLE tank.agent_messages (
  id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  session_id     text NOT NULL REFERENCES tank.agent_sessions,
  seq            int,
  kind           text NOT NULL,
  dedup_key      text,
  priority       smallint NOT NULL DEFAULT 1,
  call_id        text,
  tool           text,
  tool_status    text,
  content        json NOT NULL,
  replaces_to    int,
  tokens_in      int,
  tokens_out     int,
  created_at     timestamptz NOT NULL DEFAULT now(),
  UNIQUE (session_id, seq),
  UNIQUE (session_id, dedup_key),
  CONSTRAINT agent_messages_kind_check CHECK (kind IN ('INPUT','ASSISTANT','TOOL_RESULT','SUMMARY')),
  CONSTRAINT agent_messages_input_check CHECK (CASE WHEN kind = 'INPUT' THEN dedup_key IS NOT NULL ELSE seq IS NOT NULL END),
  CONSTRAINT agent_messages_tool_check CHECK (kind <> 'TOOL_RESULT' OR (call_id IS NOT NULL AND tool IS NOT NULL AND tool_status IS NOT NULL)),
  CONSTRAINT agent_messages_tool_status_check CHECK (tool_status IN ('OK','REFUSED','ERROR')),
  CONSTRAINT agent_messages_summary_check CHECK ((kind = 'SUMMARY') = (replaces_to IS NOT NULL))
);
CREATE UNIQUE INDEX agent_messages_one_result_idx ON tank.agent_messages (session_id, call_id) WHERE kind = 'TOOL_RESULT';
CREATE INDEX agent_messages_waiting_idx ON tank.agent_messages (priority, id) WHERE seq IS NULL;
CREATE INDEX agent_messages_usage_idx   ON tank.agent_messages (created_at) WHERE kind IN ('ASSISTANT','SUMMARY');
COMMENT ON TABLE  tank.agent_messages IS 'One message in a conversation, or one waiting to enter it. Enough to resume after a crash. A tool commits its effect and its TOOL_RESULT row together, so a call counts once.';
COMMENT ON COLUMN tank.agent_messages.kind IS 'INPUT: from Tank or a reader. ASSISTANT: answer of the model, with its tool calls. TOOL_RESULT: result of one call. SUMMARY: replaces older messages when the conversation gets too long.';
COMMENT ON COLUMN tank.agent_messages.seq IS 'Place in the conversation; NULL while an INPUT waits.';
COMMENT ON COLUMN tank.agent_messages.dedup_key IS 'INPUT, required: item:<id>, on re-analysis item:<id>:<n>, watch:<id>, for a milestone not confirmed in time also watch:<id>:missed, merge:<absorbed event>, telegram:<id>, call-expired:<id>, reminder:<n>. The same input enters a session once.';
COMMENT ON COLUMN tank.agent_messages.priority IS 'Smaller goes first.';
COMMENT ON COLUMN tank.agent_messages.call_id IS 'TOOL_RESULT: id that the model gave to the call.';
COMMENT ON COLUMN tank.agent_messages.tool_status IS 'REFUSED: a rule of Tank said no, the reason is in content. ERROR: the tool failed.';
COMMENT ON COLUMN tank.agent_messages.content IS 'json and not jsonb: jsonb refuses \u0000 and rewrites numbers. Read its fields in the program: ->> fails on a row that contains \u0000.';
COMMENT ON COLUMN tank.agent_messages.replaces_to IS 'SUMMARY: the last seq it stands for.';
COMMENT ON COLUMN tank.agent_messages.tokens_in IS 'Model usage, on ASSISTANT and SUMMARY rows: writing a summary is a model call too.';
COMMENT ON COLUMN tank.agent_messages.tokens_out IS 'Same rows as tokens_in.';

------------------------------------------------------------------------------------------------ 5 items
CREATE TABLE tank.items (
  item_id              text PRIMARY KEY,
  source_id            text NOT NULL,
  external_id          text NOT NULL,
  feed                 text,
  url                  text,
  title                text,
  body                 text,
  content_hash         text,
  meta                 jsonb NOT NULL DEFAULT '{}',
  published_at         timestamptz,
  published_precision  text,
  observed_at          timestamptz NOT NULL,
  status               text NOT NULL,
  outcome              text,
  duplicate_of         text REFERENCES tank.items,
  priority             smallint NOT NULL DEFAULT 1,
  attempts             smallint NOT NULL DEFAULT 0,
  next_attempt_at      timestamptz NOT NULL DEFAULT now(),
  relevance            double precision,
  route                jsonb,
  scoring_calls        smallint NOT NULL DEFAULT 0,
  scoring_tokens_in    int NOT NULL DEFAULT 0,
  scoring_tokens_out   int NOT NULL DEFAULT 0,
  scored_at            timestamptz,
  session_id           text REFERENCES tank.agent_sessions,
  search               tsvector GENERATED ALWAYS AS
                         (to_tsvector('simple', left(coalesce(title, ''), 1000) || ' ' || left(coalesce(body, ''), 100000))) STORED,
  UNIQUE (source_id, external_id),
  CONSTRAINT items_status_check CHECK (status IN ('BASELINE','EVIDENCE','NEW','DUPLICATE','FILTERED_OUT','WITH_AGENT','DONE','FAILED','EXPIRED')),
  CONSTRAINT items_published_precision_check CHECK (published_precision IN ('EXACT','HOUR','DAY','UNKNOWN')),
  CONSTRAINT items_duplicate_check CHECK ((status = 'DUPLICATE') = (duplicate_of IS NOT NULL) AND duplicate_of <> item_id)
);
CREATE INDEX items_claim_idx        ON tank.items (priority, next_attempt_at) WHERE status = 'NEW';
CREATE INDEX items_content_hash_idx ON tank.items (content_hash);
CREATE INDEX items_url_idx          ON tank.items USING hash (url);
CREATE INDEX items_observed_idx     ON tank.items (observed_at);
CREATE INDEX items_session_idx      ON tank.items (session_id);
CREATE INDEX items_search_idx       ON tank.items USING gin (search);
COMMENT ON TABLE  tank.items IS 'One piece of news. The unique key lets a publication in only once; the row is also the queue for filtering and routing.';
COMMENT ON COLUMN tank.items.source_id IS 'Key in sources.yaml, or WEB for a page the analyst read as evidence.';
COMMENT ON COLUMN tank.items.external_id IS 'Id given by the source; the code hashes one longer than 1000 characters (index limit). WEB: hash of address, content and session, so a changed page is a new row.';
COMMENT ON COLUMN tank.items.body IS 'The only copy of the text; NULL until the article page is fetched.';
COMMENT ON COLUMN tank.items.content_hash IS 'Hash of the complete text; NULL means the text is not fetched yet, and the item may not be filtered. Not unique: official notices repeat the same wording for different publications.';
COMMENT ON COLUMN tank.items.meta IS 'Source-specific: quoted posts, vote status, instrument details. For source WEB always evidence_kind: FETCHED_PAGE or SEARCH_RESULT; a search result cannot confirm a milestone.';
COMMENT ON COLUMN tank.items.published_precision IS 'How exact published_at is; freshness is judged from it.';
COMMENT ON COLUMN tank.items.status IS 'BASELINE: already in the feed at its first read. EVIDENCE: read by the analyst, not news. NEW: waits for filtering and routing.';
COMMENT ON COLUMN tank.items.outcome IS 'Why it stopped; shown on the Ops card.';
COMMENT ON COLUMN tank.items.duplicate_of IS 'The item stored first; set exactly when status is DUPLICATE.';
COMMENT ON COLUMN tank.items.priority IS 'Smaller goes first.';
COMMENT ON COLUMN tank.items.attempts IS 'Failed attempts of the current step; back to 0 when a step is done and on re-analysis. Filtering and routing end as EXPIRED after 30, which takes 6 hours with waits of 15 s doubling to 15 min.';
COMMENT ON COLUMN tank.items.next_attempt_at IS 'Due time. Now for a new row, so it is due at once; later after a failed attempt.';
COMMENT ON COLUMN tank.items.relevance IS 'Filter score. If present, the paid filter is not asked again. Not real: a stored 0.35 would then differ from 0.35.';
COMMENT ON COLUMN tank.items.route IS 'Routing decision, candidate events and their scores.';
COMMENT ON COLUMN tank.items.scoring_calls IS 'Usage of the paid filter model, for the heartbeat.';
COMMENT ON COLUMN tank.items.scoring_tokens_in IS 'Tokens sent to the filter model, all calls together.';
COMMENT ON COLUMN tank.items.scoring_tokens_out IS 'Tokens it answered with.';
COMMENT ON COLUMN tank.items.scored_at IS 'Time of the latest call; the heartbeat adds up one day by it.';
COMMENT ON COLUMN tank.items.session_id IS 'The conversation that received it. Changes together with its waiting message at a merge or after a failure.';
COMMENT ON COLUMN tank.items.search IS 'Whole words of the title and the first 100,000 characters of the text. A tsvector may not exceed 1 MB; a longer cut can fail the insert.';

------------------------------------------------------------------------------------------------ 6 event_items
CREATE TABLE tank.event_items (
  reading_id        text PRIMARY KEY,
  event_id          text NOT NULL REFERENCES tank.events,
  item_id           text NOT NULL REFERENCES tank.items,
  link              text NOT NULL,
  public_at         timestamptz,
  public_precision  text,
  public_basis      text,
  freshness         text,
  stage_after       text,
  facts             jsonb NOT NULL DEFAULT '[]',
  contradictions    jsonb NOT NULL DEFAULT '[]',
  created_at        timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT event_items_link_check CHECK (link IN ('ORIGIN','CORROBORATION','STATE_UPDATE','CONTRADICTION','DENIAL')),
  CONSTRAINT event_items_public_precision_check CHECK (public_precision IN ('EXACT','HOUR','DAY','UNKNOWN')),
  CONSTRAINT event_items_freshness_check CHECK (freshness IN ('FRESH','NORMAL','MEDIUM','POOR','OLD','STALE'))
);
CREATE INDEX event_items_event_idx ON tank.event_items (event_id);
CREATE INDEX event_items_item_idx  ON tank.event_items (item_id);
COMMENT ON TABLE  tank.event_items IS 'One reading of an item for an event, with its quoted facts. Rows are only added: a second reading is a second row. A merge changes event_id and nothing else.';
COMMENT ON COLUMN tank.event_items.link IS 'What the item does for the event: ORIGIN started it, CORROBORATION repeats it, STATE_UPDATE develops it, CONTRADICTION disputes it, DENIAL is an official denial.';
COMMENT ON COLUMN tank.event_items.public_at IS 'When the fact of this item became public.';
COMMENT ON COLUMN tank.event_items.public_precision IS 'How exact public_at is.';
COMMENT ON COLUMN tank.event_items.freshness IS 'Grade as in events.freshness, for this item.';
COMMENT ON COLUMN tank.event_items.public_basis IS 'Why public_at is that time: earlier sources with addresses and dates, and the history checks that failed (FR-E-03).';
COMMENT ON COLUMN tank.event_items.stage_after IS 'The stage this reading moved the event to, if it did.';
COMMENT ON COLUMN tank.event_items.facts IS '[{fact_id, type, subject, predicate, object, quote, evidence, state_claim, verified, verification_missing, directionality, evidence_class, approval_dependency, supersedes}]. fact_id is <reading_id>.<n>, unique also after a merge; a fact converted from an old claim keeps the claim id, because old cards name it. The outcome of a milestone is a fact of type MILESTONE.';
COMMENT ON COLUMN tank.event_items.contradictions IS '[{severity: FATAL or UNRESOLVED, token_id, text, fact_ids}].';

------------------------------------------------------------------------------------------------ 7 token_analyses
CREATE TABLE tank.token_analyses (
  analysis_id      text PRIMARY KEY,
  event_id         text NOT NULL REFERENCES tank.events,
  token_id         text NOT NULL,
  cutoff           timestamptz NOT NULL,
  created_at       timestamptz NOT NULL,
  move_class       text,
  data_confidence  text,
  truth            jsonb NOT NULL,
  action           text,
  decision         jsonb,
  decided_at       timestamptz,
  build            text NOT NULL,
  CONSTRAINT token_analyses_decision_check CHECK (num_nulls(action, decision, decided_at) IN (0, 3))
);
CREATE INDEX token_analyses_event_idx ON tank.token_analyses (event_id, token_id, created_at DESC);
CREATE INDEX token_analyses_token_idx ON tank.token_analyses (token_id, created_at DESC);
COMMENT ON TABLE  tank.token_analyses IS 'One market calculation for an event and a token at one moment, with the decision based on exactly these numbers. A card uses the row with the latest decided_at. Rows no card uses are deleted after 90 days.';
COMMENT ON COLUMN tank.token_analyses.cutoff IS 'Only data known at this moment was used.';
COMMENT ON COLUMN tank.token_analyses.created_at IS 'Database time at which the calculation began to read, not the time of the insert: a backfill that finishes in between has a later time, so the calculation is repeated.';
COMMENT ON COLUMN tank.token_analyses.move_class IS 'What moves the price (FR-T-11), copied from truth.';
COMMENT ON COLUMN tank.token_analyses.data_confidence IS 'HIGH, MEDIUM or LOW (FR-T-12), copied from truth.';
COMMENT ON COLUMN tank.token_analyses.truth IS 'The full calculation; never updated.';
COMMENT ON COLUMN tank.token_analyses.action IS 'START, WAIT, EXIT and so on; NULL until a decision is asked for.';
COMMENT ON COLUMN tank.token_analyses.decision IS 'Grades, outlook, prices, reasons. Asking again overwrites it; a published one is frozen in cards.evidence.';
COMMENT ON COLUMN tank.token_analyses.build IS 'Version of the code and settings.';

------------------------------------------------------------------------------------------------ 8 cards
CREATE TABLE tank.cards (
  event_id        text NOT NULL REFERENCES tank.events,
  version         int NOT NULL,
  kind            text NOT NULL,
  class           text NOT NULL,
  token_ids       text[] NOT NULL,
  body            jsonb NOT NULL,
  analysis_ids    text[] NOT NULL,
  evidence        jsonb NOT NULL,
  immediate       boolean NOT NULL,
  session_id      text REFERENCES tank.agent_sessions,
  model           text,
  prompt_version  text,
  build           text NOT NULL,
  created_at      timestamptz NOT NULL,
  reviews         jsonb NOT NULL DEFAULT '[]',
  PRIMARY KEY (event_id, version),
  CONSTRAINT cards_kind_check CHECK (kind IN ('PRELIMINARY','PARTIAL','FULL','UPDATE')),
  CONSTRAINT cards_class_check CHECK (class IN ('LOW','MATERIAL','MAJOR','STRUCTURAL_SHOCK'))
);
COMMENT ON TABLE  tank.cards IS 'One published version of a card. Frozen: the application may change only reviews and may not delete. Inserted in one transaction with its row in telegram_messages.';
COMMENT ON COLUMN tank.cards.kind IS 'PRELIMINARY: a sourced lead before the analysis (FR-A-08). PARTIAL: first card of a STRUCTURAL_SHOCK within 3 minutes. FULL: complete card. UPDATE: a later change.';
COMMENT ON COLUMN tank.cards.body IS 'Exactly what is sent: text and Telegram layout.';
COMMENT ON COLUMN tank.cards.analysis_ids IS 'The calculations it shows. Those rows of token_analyses are kept for good; there is no foreign key from an array, so the 90-day deletion must exclude them.';
COMMENT ON COLUMN tank.cards.evidence IS 'Frozen copy of what can still change: event, assessment, beneficiaries, decisions, readings used.';
COMMENT ON COLUMN tank.cards.immediate IS 'Not held back by the 15-minute rule, and never replaced by a newer card before it is sent.';
COMMENT ON COLUMN tank.cards.model IS 'Copy from the session at this moment: the session row shows only its latest turn, and a card must be reproducible (PRD 7.3).';
COMMENT ON COLUMN tank.cards.prompt_version IS 'Same.';
COMMENT ON COLUMN tank.cards.build IS 'Version of the code and settings.';
COMMENT ON COLUMN tank.cards.reviews IS 'Human labels, appended {label, reason, at}: CATCH, LATE, FALSE_ALARM, NOISE.';

------------------------------------------------------------------------------------------------ 9 calls
CREATE TABLE tank.calls (
  call_id             text PRIMARY KEY,
  event_id            text NOT NULL,
  token_id            text NOT NULL,
  card_version        int NOT NULL,
  opened_at           timestamptz NOT NULL,
  entry_price         numeric,
  invalidation_price  numeric,
  closed_at           timestamptz,
  closed_by           text,
  FOREIGN KEY (event_id, card_version) REFERENCES tank.cards (event_id, version),
  CONSTRAINT calls_closed_by_check CHECK (closed_by IN ('EXIT','EXPIRED')),
  CONSTRAINT calls_closed_check CHECK ((closed_at IS NULL) = (closed_by IS NULL))
);
CREATE UNIQUE INDEX calls_one_open_idx ON tank.calls (event_id, token_id) WHERE closed_at IS NULL;
COMMENT ON TABLE  tank.calls IS 'One START that Tank follows. At most one open call per event and token; after EXIT a token can be started again. Opened and closed in the transaction that marks the card as sent.';
COMMENT ON COLUMN tank.calls.card_version IS 'The card that said START.';
COMMENT ON COLUMN tank.calls.opened_at IS 'When the reader got the START.';
COMMENT ON COLUMN tank.calls.entry_price IS 'Price in the decision of that card.';
COMMENT ON COLUMN tank.calls.invalidation_price IS 'Price at which the reason for the call no longer holds, from the same decision.';
COMMENT ON COLUMN tank.calls.closed_by IS 'EXPIRED after 7 days; the message to the analyst is in the same transaction.';

------------------------------------------------------------------------------------------------ 10 watches
CREATE TABLE tank.watches (
  watch_id         text PRIMARY KEY,
  event_id         text NOT NULL REFERENCES tank.events,
  token_id         text,
  kind             text NOT NULL,
  origin           text NOT NULL,
  role             text,
  text             text NOT NULL,
  expr             jsonb,
  source_id        text,
  due_at           timestamptz,
  expires_at       timestamptz NOT NULL,
  status           text NOT NULL,
  needs_clear      boolean NOT NULL DEFAULT false,
  fired_at         timestamptz,
  consumed_at      timestamptz,
  created_at       timestamptz NOT NULL,
  CONSTRAINT watches_kind_check CHECK (kind IN ('METRIC','REVIEW','MILESTONE')),
  CONSTRAINT watches_origin_check CHECK (origin IN ('DECISION','ANALYST')),
  CONSTRAINT watches_role_check CHECK (role IN ('UPGRADE','DOWNGRADE','INVALIDATION')),
  CONSTRAINT watches_status_check CHECK (status IN ('ARMED','FIRED','CONFIRMED','EXPIRED','CANCELLED')),
  CONSTRAINT watches_condition_check CHECK (CASE WHEN kind = 'METRIC' THEN expr IS NOT NULL AND token_id IS NOT NULL ELSE expr IS NULL AND due_at IS NOT NULL END),
  CONSTRAINT watches_fired_check CHECK (status <> 'FIRED' OR fired_at IS NOT NULL)
);
CREATE INDEX watches_event_idx ON tank.watches (event_id);
CREATE INDEX watches_live_idx  ON tank.watches (due_at) WHERE status = 'ARMED' OR (status = 'FIRED' AND kind = 'MILESTONE');
COMMENT ON TABLE  tank.watches IS 'One thing Tank waits for: a market condition, a review time or a milestone. Fires once: UPDATE ... WHERE status = ''ARMED'', in one transaction with the message to the analyst.';
COMMENT ON COLUMN tank.watches.kind IS 'METRIC: a market condition. REVIEW: a question to look at again at due_at. MILESTONE: a known date of the event.';
COMMENT ON COLUMN tank.watches.text IS 'The condition or question in words. MILESTONE: its name; one name is live at most once per event.';
COMMENT ON COLUMN tank.watches.token_id IS 'Set for METRIC; usually NULL for a review or a milestone.';
COMMENT ON COLUMN tank.watches.origin IS 'A new decision replaces only the watches of origin DECISION.';
COMMENT ON COLUMN tank.watches.expr IS 'METRIC: the condition tree. A leaf that must hold for N windows is checked against the last N closed windows after created_at in ClickHouse, each time anew; no counter is stored.';
COMMENT ON COLUMN tank.watches.source_id IS 'MILESTONE: the source to poll fast around due_at.';
COMMENT ON COLUMN tank.watches.expires_at IS 'MILESTONE: due time + 2 h.';
COMMENT ON COLUMN tank.watches.status IS 'MILESTONE: ARMED, FIRED at due_at, then CONFIRMED by an official fact (possible before due_at too) or EXPIRED at expires_at, which sends the second message. Only ARMED and FIRED milestones are polled fast.';
COMMENT ON COLUMN tank.watches.needs_clear IS 'Set when a new decision asks for a condition that has already fired and is not armed. An equal condition that is still armed stays as it is. It may not fire until one evaluation with complete data was false; that evaluation sets it to false. Without it the same condition fires every minute.';
COMMENT ON COLUMN tank.watches.fired_at IS 'When the condition was met or due_at was reached.';
COMMENT ON COLUMN tank.watches.consumed_at IS 'METRIC: a decision has used this firing. MILESTONE: a card sent to the reader has announced the outcome; CONFIRMED with NULL here allows an UPDATE card.';

------------------------------------------------------------------------------------------------ 12 token_sheets
CREATE TABLE tank.token_sheets (
  sheet_id       bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  token_id       text NOT NULL,
  revision       int,
  base_revision  int NOT NULL,
  status         text NOT NULL,
  markdown       text NOT NULL,
  reason         text,
  event_id       text REFERENCES tank.events,
  fact_ids       text[] NOT NULL DEFAULT '{}',
  created_at     timestamptz NOT NULL,
  decided_at     timestamptz,
  decided_by     bigint,
  CONSTRAINT token_sheets_status_check CHECK (status IN ('PROPOSED','APPROVED','REJECTED','STALE')),
  CONSTRAINT token_sheets_revision_check CHECK (CASE WHEN status = 'APPROVED' THEN revision IS NOT NULL AND revision = base_revision + 1 ELSE revision IS NULL END)
);
CREATE UNIQUE INDEX token_sheets_revision_idx ON tank.token_sheets (token_id, revision) WHERE status = 'APPROVED';
COMMENT ON TABLE  tank.token_sheets IS 'One revision of a token''s fact sheet; a proposal is a revision not approved yet. The current sheet is the highest approved revision. Old ones stay: a running conversation keeps the sheets it started with.';
COMMENT ON COLUMN tank.token_sheets.revision IS 'Given on approval, always base_revision + 1. With the unique index the database itself refuses a proposal whose base is no longer current.';
COMMENT ON COLUMN tank.token_sheets.base_revision IS 'The revision the text was written against; 0 for the first sheet.';
COMMENT ON COLUMN tank.token_sheets.event_id IS 'The news that caused the proposal.';
COMMENT ON COLUMN tank.token_sheets.decided_by IS 'Telegram user id of the administrator.';

------------------------------------------------------------------------------------------------ 11 telegram_messages
CREATE TABLE tank.telegram_messages (
  id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  direction        text NOT NULL,
  kind             text NOT NULL,
  dedup_key        text NOT NULL UNIQUE,
  chat_id          bigint NOT NULL,
  message_id       bigint,
  reply_to         bigint,
  event_id         text REFERENCES tank.events,
  card_version     int,
  item_id          text REFERENCES tank.items,
  session_id       text REFERENCES tank.agent_sessions,
  sheet_id         bigint REFERENCES tank.token_sheets,
  content          jsonb,
  status           text NOT NULL,
  wanted_rev       int NOT NULL DEFAULT 1,
  sent_rev         int NOT NULL DEFAULT 0,
  attempts         smallint NOT NULL DEFAULT 0,
  next_attempt_at  timestamptz NOT NULL DEFAULT now(),
  error            text,
  created_at       timestamptz NOT NULL,
  sent_at          timestamptz,
  FOREIGN KEY (event_id, card_version) REFERENCES tank.cards (event_id, version),
  UNIQUE (chat_id, message_id),
  CONSTRAINT telegram_messages_kind_check CHECK (kind IN ('CARD','ITEM','NOTICE','ANSWER','FILE','SHEET_PROPOSAL','QUESTION')),
  CONSTRAINT telegram_messages_status_check CHECK (
    (direction = 'OUT' AND status IN ('PENDING','SENT','FAILED','SUPERSEDED')) OR
    (direction = 'IN'  AND status IN ('NEW','HANDLED','REFUSED'))),
  CONSTRAINT telegram_messages_subject_check CHECK (
    CASE kind WHEN 'CARD' THEN event_id IS NOT NULL AND card_version IS NOT NULL
              WHEN 'ITEM' THEN item_id IS NOT NULL
              WHEN 'SHEET_PROPOSAL' THEN sheet_id IS NOT NULL
              ELSE content IS NOT NULL END),
  CONSTRAINT telegram_messages_card_ref_check CHECK (card_version IS NULL OR event_id IS NOT NULL),
  CONSTRAINT telegram_messages_delivered_check CHECK ((direction = 'OUT' AND status <> 'SENT') OR message_id IS NOT NULL),
  CONSTRAINT telegram_messages_rev_check CHECK (sent_rev <= wanted_rev)
);
CREATE INDEX telegram_messages_send_idx ON tank.telegram_messages (next_attempt_at) WHERE direction = 'OUT' AND status = 'PENDING';
COMMENT ON TABLE  tank.telegram_messages IS 'One Telegram message, sent or received: the send queue, and the only way from a Telegram message id back to what a reply is about.';
COMMENT ON COLUMN tank.telegram_messages.direction IS 'OUT: sent by Tank. IN: received.';
COMMENT ON COLUMN tank.telegram_messages.kind IS 'CARD: a card in Alerts. ITEM: the Ops card of one item. NOTICE: heartbeat, error report, stall alarm. ANSWER: one part of an answer. FILE: a file from the analyst. SHEET_PROPOSAL: a fact sheet waiting for approval. QUESTION: a message from a reader.';
COMMENT ON COLUMN tank.telegram_messages.card_version IS 'CARD: the version sent, together with event_id.';
COMMENT ON COLUMN tank.telegram_messages.dedup_key IS 'One key per intended message, for example card:<event>:<version>, item:<item>, answer:<session>:<seq>:<part>, stall:<start>, in:<chat>:<message>. The same message is queued, or accepted, once.';
COMMENT ON COLUMN tank.telegram_messages.message_id IS 'Given by Telegram; NULL until sent. An edited message goes back to PENDING and keeps it.';
COMMENT ON COLUMN tank.telegram_messages.reply_to IS 'Telegram message id in the same chat.';
COMMENT ON COLUMN tank.telegram_messages.content IS 'Text, stall episode, or for a FILE its path on Tank''s own disk, name, hash and caption (the sandbox may be gone at a retry). NULL for CARD and ITEM, which are rendered from their rows.';
COMMENT ON COLUMN tank.telegram_messages.status IS 'SUPERSEDED: a waiting UPDATE or PRELIMINARY card that was not immediate, replaced by a newer card. An answer in parts: when one part is FAILED, the parts after it become FAILED in the same transaction. Once Telegram has accepted a message it is recorded as SENT whatever the status is by then.';
COMMENT ON COLUMN tank.telegram_messages.wanted_rev IS 'Raised at every change of an ITEM card.';
COMMENT ON COLUMN tank.telegram_messages.sent_rev IS 'The revision the reader has seen. Below wanted_rev: something changed during sending, send again.';
COMMENT ON COLUMN tank.telegram_messages.next_attempt_at IS 'Due time. Also holds an update back for the 15-minute rule.';

------------------------------------------------------------------------------------------------ 13 capture_targets
CREATE TABLE tank.capture_targets (
  event_id              text NOT NULL REFERENCES tank.events,
  token_id              text NOT NULL,
  priority              smallint NOT NULL,
  active_from           timestamptz NOT NULL,
  expires_at            timestamptz,
  anchor                timestamptz NOT NULL,
  backfill_status       text NOT NULL DEFAULT 'PENDING',
  backfill_reason       text,
  backfill_finished_at  timestamptz,
  PRIMARY KEY (event_id, token_id),
  CONSTRAINT capture_targets_backfill_status_check CHECK (backfill_status IN ('PENDING','RUNNING','COMPLETE','PARTIAL','FAILED')),
  CONSTRAINT capture_targets_backfill_finished_check CHECK ((backfill_status IN ('COMPLETE','PARTIAL','FAILED')) = (backfill_finished_at IS NOT NULL))
);
COMMENT ON TABLE  tank.capture_targets IS 'One token to watch closely for one event: the lasting order from Tank to tank-capture. Tank writes the first six columns, tank-capture the backfill_* columns. Rows are deleted 90 days after they expire.';
COMMENT ON COLUMN tank.capture_targets.priority IS 'From the class of the event: LOW 1 to STRUCTURAL_SHOCK 4. Larger is kept first when more than 15 tokens are wanted.';
COMMENT ON COLUMN tank.capture_targets.active_from IS 'When close watching really began.';
COMMENT ON COLUMN tank.capture_targets.expires_at IS 'NULL while an open call or an armed watch of this event and token needs it, otherwise the event''s own time + 72 h. The minute timer calculates it again for rows that have not expired; at a merge nothing else ends the order.';
COMMENT ON COLUMN tank.capture_targets.anchor IS 'The 24 h before this moment must be loaded. Whoever changes it sets backfill_status = PENDING, backfill_reason and backfill_finished_at = NULL in the same UPDATE.';
COMMENT ON COLUMN tank.capture_targets.backfill_status IS 'tank-capture records RUNNING and a finish only with WHERE anchor = <the anchor it loaded>.';
COMMENT ON COLUMN tank.capture_targets.backfill_reason IS 'Why it is PARTIAL or FAILED.';
COMMENT ON COLUMN tank.capture_targets.backfill_finished_at IS 'Database time of the end. Later than token_analyses.created_at: that calculation is repeated.';

CREATE FUNCTION tank.notify_capture() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM pg_notify('tank_capture', TG_TABLE_NAME);
  RETURN NULL;
END $$;
COMMENT ON FUNCTION tank.notify_capture() IS 'Wakes tank-capture after commit; it then reads the whole table. A lost signal costs only the time to its next periodic read.';
CREATE TRIGGER capture_targets_notify
  AFTER INSERT OR DELETE OR UPDATE OF priority, active_from, expires_at, anchor ON tank.capture_targets
  FOR EACH STATEMENT EXECUTE FUNCTION tank.notify_capture();
COMMENT ON TRIGGER capture_targets_notify ON tank.capture_targets IS 'Not on backfill_*: tank-capture must not wake itself.';

------------------------------------------------------------------------------------------------ 14 supply_obs
CREATE TABLE tank.supply_obs (
  token_id   text NOT NULL,
  kind       text NOT NULL,
  chain      text NOT NULL DEFAULT '',
  ts         timestamptz NOT NULL,
  reason     text,
  payload    jsonb NOT NULL,
  PRIMARY KEY (token_id, kind, chain, ts),
  CONSTRAINT supply_obs_kind_check CHECK (kind IN ('EXCHANGE_INVENTORY','WALLET_FLOWS','UNLOCKS','LENDING','CHAIN_LIQUIDITY','FUNDAMENTALS'))
);
COMMENT ON TABLE  tank.supply_obs IS 'One supply reading of a token. Exchange balances of past days cannot be fetched again and their 90-day normal range is needed. EXCHANGE_INVENTORY is kept 90 days, the other kinds 7 days: only their newest rows are read.';
COMMENT ON COLUMN tank.supply_obs.kind IS 'EXCHANGE_INVENTORY: balances of exchange wallets. WALLET_FLOWS: transfers to and from them. UNLOCKS: release schedule. LENDING, CHAIN_LIQUIDITY: lending markets and on-chain pools. FUNDAMENTALS: fees and revenue.';
COMMENT ON COLUMN tank.supply_obs.chain IS 'Empty when the reading is not about one chain.';
COMMENT ON COLUMN tank.supply_obs.ts IS 'When it was read.';
COMMENT ON COLUMN tank.supply_obs.reason IS 'Why nothing could be read; NULL means that the reading is available.';
COMMENT ON COLUMN tank.supply_obs.payload IS 'Differs per kind: balances per wallet list, pools, the whole unlock schedule with past dates, the last 8 days of a daily series (stablecoins, fundamentals).';

------------------------------------------------------------------------------------------------ 15 schema_migrations
CREATE TABLE tank.schema_migrations (
  version     text PRIMARY KEY,
  applied_at  timestamptz NOT NULL DEFAULT now()
);
COMMENT ON TABLE tank.schema_migrations IS 'One applied migration. Written by the owner role in the transaction of the migration; the application only reads it.';

------------------------------------------------------------------------------------------------ view for ClickHouse
CREATE VIEW tank.preserved_market_days AS
SELECT DISTINCT d.day::date AS day
FROM tank.events e
CROSS JOIN LATERAL unnest(ARRAY[e.event_time, e.public_at, e.known_at]) AS t(at)
CROSS JOIN LATERAL generate_series(
    date_trunc('day', t.at AT TIME ZONE 'UTC' - interval '24 hours'),
    date_trunc('day', t.at AT TIME ZONE 'UTC' + interval '72 hours'),
    interval '1 day'
) AS d(day)
WHERE e.major_at IS NOT NULL;
COMMENT ON VIEW tank.preserved_market_days IS 'UTC days from 24 h before to 72 h after each known time of an event that was ever MAJOR or higher; the days between two distant times are not included. ClickHouse copies it every 5 minutes; mkt.trades of these days are kept for good, others 30 days. The days are cut here and not in ClickHouse, which misreads timestamptz when the session time zone is not UTC.';

------------------------------------------------------------------------------------------------ rights
-- tank: tank serve and tank-capture. It gets exactly the changes the design allows; there is no DELETE
-- except where rows have a lifetime. A column list after UPDATE means: the other columns never change.
GRANT USAGE ON SCHEMA tank TO tank, tank_agent, tank_replay_agent;

GRANT SELECT ON ALL TABLES IN SCHEMA tank TO tank;
GRANT INSERT, UPDATE ON tank.feeds, tank.items, tank.events, tank.agent_sessions, tank.watches, tank.telegram_messages TO tank;
GRANT INSERT, UPDATE (seq), DELETE                          ON tank.agent_messages  TO tank;
GRANT INSERT, UPDATE (event_id)                             ON tank.event_items     TO tank;
GRANT INSERT, UPDATE (action, decision, decided_at), DELETE ON tank.token_analyses  TO tank;
GRANT INSERT, UPDATE (reviews)                              ON tank.cards           TO tank;
GRANT INSERT, UPDATE (closed_at, closed_by)                 ON tank.calls           TO tank;
GRANT INSERT, UPDATE (revision, status, decided_at, decided_by) ON tank.token_sheets TO tank;
GRANT INSERT, UPDATE, DELETE                                ON tank.capture_targets TO tank;
GRANT INSERT, DELETE                                        ON tank.supply_obs      TO tank;

-- tank_agent, and in the replay database tank_replay_agent: scripts in the analyst's sandbox. SELECT only, and
-- only what the analyst may look up. Not granted: feeds, sessions and messages, Telegram, fact sheets (given as
-- files), capture orders.
GRANT SELECT ON tank.items, tank.events, tank.event_items, tank.token_analyses, tank.cards, tank.calls,
                tank.watches, tank.supply_obs TO tank_agent, tank_replay_agent;

-- Tables of later migrations get no rights by themselves: each migration grants what its table needs.
REVOKE ALL ON SCHEMA tank FROM PUBLIC;
REVOKE ALL ON ALL TABLES IN SCHEMA tank FROM PUBLIC;
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA tank FROM PUBLIC;
