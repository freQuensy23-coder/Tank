-- Tank, PostgreSQL 16: the recurring wake schedule of an event.
--
-- How to run: as the baseline, in one transaction and as the owner role, never as "tank".
--
-- A watch of the new kind SCHEDULE wakes the analyst of its event every every_min minutes with one stored
-- question, until it expires, is switched off or the event stops being OPEN. due_at is the next tick.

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

COMMENT ON TABLE  tank.watches IS 'One thing Tank waits for: a market condition, a review time, a milestone or a recurring wake schedule. All but a schedule fire once: UPDATE ... WHERE status = ''ARMED'', in one transaction with the message to the analyst.';
COMMENT ON COLUMN tank.watches.kind IS 'METRIC: a market condition. REVIEW: a question to look at again at due_at. MILESTONE: a known date of the event. SCHEDULE: a question to look at every every_min minutes; an event has at most one ARMED schedule.';
COMMENT ON COLUMN tank.watches.text IS 'The condition or question in words. MILESTONE: its name; one name is live at most once per event.';
COMMENT ON COLUMN tank.watches.every_min IS 'SCHEDULE only: minutes between two ticks, 20 at least. due_at is the next tick. A tick posts one SCHEDULE_WAKE input only when the session of the event runs no turn and has no waiting input; otherwise the tick is skipped, not queued. After either, due_at is one interval after that tick. The schedule stays ARMED until expires_at (EXPIRED) or until the analyst switches it off, a new schedule replaces it or the event stops being OPEN (CANCELLED); its waiting wake is deleted with it.';
COMMENT ON COLUMN tank.agent_messages.dedup_key IS 'INPUT, required: item:<id>, on re-analysis item:<id>:<n>, watch:<id>, for a milestone not confirmed in time also watch:<id>:missed, merge:<absorbed event>, telegram:<id>, call-expired:<id>, reminder:<n>, research:<event> once after the first delivered card, research:<event>:<seq of the interrupted input> for its continuation, wake:<schedule watch>:<tick minute>. The same input enters a session once.';
COMMENT ON COLUMN tank.agent_messages.priority IS 'Smaller goes first: 0 a question of a person, 1 ordinary, 2 deferred; 3 and above are background work: 3 SCHEDULE_WAKE, 4 RESEARCH. A background input never takes the last free slot of the session runner, and its running turn is ended when a smaller priority waits in its session.';
COMMENT ON COLUMN tank.telegram_messages.dedup_key IS 'One key per intended message, for example card:<event>:<version>, item:<item>, answer:<session>:<seq>:<part>, finding:<session>:<call>:<part>, report:<event>:<part>, stall:<start>, in:<chat>:<message>. The same message is queued, or accepted, once.';

GRANT INSERT, UPDATE ON tank.watches TO tank;
