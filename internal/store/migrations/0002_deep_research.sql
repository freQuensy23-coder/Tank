-- Tank, PostgreSQL 16: the short first card, the research that follows it and the recurring wake schedule.
--
-- How to run: as the baseline, in one transaction and as the owner role, never as "tank".
--
-- A watch of the new kind SCHEDULE wakes the analyst of its event every every_min minutes with one stored
-- question, until it expires, is switched off or the event stops being OPEN. due_at is the next tick.
--
-- A card of the new kind FIRST is the one short card of an event; the research report replies to it. Nothing here
-- is dropped: the columns of the old scores, maps, decisions and calls stay readable, but nothing writes them any
-- more. The conditions that the old decisions armed are cancelled, and so are those on price.repricing_band, which
-- Tank no longer measures: here and once more at every start of Tank, because the previous release may arm others
-- while this migration runs.
--
-- The previous release runs against the result, but it knows neither the inputs RESEARCH and SCHEDULE_WAKE nor the
-- watch SCHEDULE. A rollback therefore stops Tank, deletes the waiting inputs of these kinds and cancels the armed
-- schedules before the previous release starts (scripts/deploy/schema.sh). The next release that knows them asks
-- again for the research that a first card of the last 24 hours promised.

DO $$ BEGIN
  IF current_user = 'tank' THEN
    RAISE EXCEPTION 'run a migration as the owner role, not as "tank"';
  END IF;
END $$;

ALTER TABLE tank.watches ADD COLUMN every_min integer;
ALTER TABLE tank.watches DROP CONSTRAINT watches_kind_check;
ALTER TABLE tank.watches ADD CONSTRAINT watches_kind_check CHECK (kind IN ('METRIC','REVIEW','MILESTONE','SCHEDULE'));
ALTER TABLE tank.watches ADD CONSTRAINT watches_schedule_check CHECK (CASE WHEN kind = 'SCHEDULE' THEN every_min IS NOT NULL AND every_min >= 20 AND status IN ('ARMED','EXPIRED','CANCELLED') ELSE every_min IS NULL END);
CREATE UNIQUE INDEX watches_one_schedule_idx ON tank.watches (event_id) WHERE kind = 'SCHEDULE' AND status = 'ARMED';

ALTER TABLE tank.cards DROP CONSTRAINT cards_kind_check;
ALTER TABLE tank.cards ADD CONSTRAINT cards_kind_check CHECK (kind IN ('PRELIMINARY','PARTIAL','FULL','UPDATE','FIRST'));

UPDATE tank.watches SET status = 'CANCELLED'
WHERE status = 'ARMED' AND (origin = 'DECISION' OR kind = 'METRIC' AND strpos(expr::text, '"price.repricing_band"') > 0);

COMMENT ON COLUMN tank.cards.kind IS 'FIRST: the one short card of an event, the research report replies to it. UPDATE: a later material change. Only in old rows: PRELIMINARY (a sourced lead), PARTIAL (first card of a STRUCTURAL_SHOCK), FULL (complete card).';
COMMENT ON COLUMN tank.cards.analysis_ids IS 'Only in old rows: the calculations the card shows. Those rows of token_analyses are kept for good; there is no foreign key from an array, so the 90-day deletion must exclude them. Empty in new cards.';
COMMENT ON COLUMN tank.cards.evidence IS 'Frozen copy of what can still change: event, readings used, what the analyst reported. assessment, beneficiaries and decisions are filled only in old rows.';
COMMENT ON COLUMN tank.events.assessment IS 'Only in old rows: the seven scores and the capture chains. Nothing writes it any more.';
COMMENT ON COLUMN tank.events.beneficiaries IS 'Only in old rows: the beneficiary map. Nothing writes it any more.';
COMMENT ON COLUMN tank.watches.origin IS 'ANALYST. DECISION is only in old rows: conditions of the former automatic decision, cancelled.';
COMMENT ON TABLE  tank.watches IS 'One thing Tank waits for: a market condition, a review time, a milestone or a recurring wake schedule. All but a schedule fire once: UPDATE ... WHERE status = ''ARMED'', in one transaction with the message to the analyst.';
COMMENT ON COLUMN tank.watches.kind IS 'METRIC: a market condition. REVIEW: a question to look at again at due_at. MILESTONE: a known date of the event. SCHEDULE: a question to look at every every_min minutes; an event has at most one ARMED schedule.';
COMMENT ON COLUMN tank.watches.text IS 'The condition or question in words. MILESTONE: its name; one name is live at most once per event.';
COMMENT ON COLUMN tank.watches.every_min IS 'SCHEDULE only: minutes between two ticks, 20 at least. due_at is the next tick. A tick posts one SCHEDULE_WAKE input only when the session of the event runs no turn and has no waiting input; otherwise the tick is skipped, not queued. After either, due_at is one interval after that tick. The schedule stays ARMED until expires_at (EXPIRED) or until the analyst switches it off, a new schedule replaces it or the event stops being OPEN (CANCELLED); its waiting wake is deleted with it.';
COMMENT ON COLUMN tank.agent_sessions.next_turn_at IS 'Pause before a failed turn is tried again. With turn_attempts = 0 it holds back only waiting background inputs: the pause before the final turn of a research that failed.';
COMMENT ON COLUMN tank.agent_messages.dedup_key IS 'INPUT, required: item:<id>, on re-analysis item:<id>:<n>, watch:<id>, for a milestone not confirmed in time also watch:<id>:missed, merge:<absorbed event>, telegram:<id>, call-expired:<id>, reminder:<n>, research:<event> once after the first delivered card, research:<event>:<id of the ended input> for its continuation or its final turn, wake:<schedule watch>:<tick minute>. The same input enters a session once.';
COMMENT ON COLUMN tank.agent_messages.priority IS 'Smaller goes first: 0 a question of a person, 1 ordinary, 2 deferred; 3 and above are background work: 3 SCHEDULE_WAKE, 4 RESEARCH. A background input never takes the last free slot of the session runner, and its running turn is ended when a smaller priority waits in its session.';
COMMENT ON COLUMN tank.telegram_messages.dedup_key IS 'One key per intended message, for example card:<event>:<version>, item:<item>, answer:<session>:<seq>:<part>, finding:<session>:<call>:<part>, report:<event>:<part>, stall:<start>, in:<chat>:<message>. The same message is queued, or accepted, once.';

GRANT INSERT, UPDATE ON tank.watches TO tank;
