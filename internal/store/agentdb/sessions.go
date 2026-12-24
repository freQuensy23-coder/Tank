package agentdb

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	sessionColumns = `session_id, event_id, status, status_reason, opened_at, last_input_at, closed_at, turn_started_at,
  turn_attempts, next_turn_at, reminders_sent, sheet_revisions, sandbox_spec, model, prompt_version`

	sessionSQL = `SELECT ` + sessionColumns + ` FROM tank.agent_sessions WHERE session_id = @session`

	openForSQL = `SELECT ` + sessionColumns + ` FROM tank.agent_sessions WHERE event_id = @event AND status = 'OPEN'`

	lockSessionsSQL = `SELECT ` + sessionColumns + ` FROM tank.agent_sessions
WHERE session_id = ANY(@sessions) ORDER BY session_id COLLATE "C" FOR NO KEY UPDATE`

	addSessionSQL = `INSERT INTO tank.agent_sessions (` + sessionColumns + `)
VALUES (@session, @event, @status, @reason, @opened, @last_input, @closed, @turn_started,
  @turn_attempts, @next_turn, @reminders, @sheets, @sandbox, @model, @prompt)`

	saveSessionSQL = `UPDATE tank.agent_sessions SET event_id = @event, status = @status, status_reason = @reason,
  last_input_at = @last_input, closed_at = @closed, turn_started_at = @turn_started, turn_attempts = @turn_attempts,
  next_turn_at = @next_turn, reminders_sent = @reminders, sandbox_spec = @sandbox, model = @model, prompt_version = @prompt
WHERE session_id = @session`

	runnableSQL = `WITH waiting AS (
  SELECT DISTINCT ON (session_id) session_id, priority, id FROM tank.agent_messages
  WHERE seq IS NULL ORDER BY session_id, priority, id)
SELECT s.session_id FROM tank.agent_sessions s LEFT JOIN waiting w USING (session_id)
WHERE s.status = 'OPEN' AND (s.turn_started_at IS NOT NULL OR w.id IS NOT NULL)
  AND (s.next_turn_at IS NULL OR s.next_turn_at <= @now::timestamptz) AND s.session_id <> ALL(@busy)
ORDER BY s.turn_started_at IS NULL, s.turn_started_at,
  CASE WHEN s.turn_started_at IS NULL THEN w.priority END, CASE WHEN s.turn_started_at IS NULL THEN w.id END, s.session_id
LIMIT @n`

	stallSQL = `SELECT
  (SELECT count(*) FROM tank.agent_messages m JOIN tank.agent_sessions s USING (session_id)
    WHERE m.seq IS NULL AND s.status = 'OPEN' AND s.turn_started_at IS NULL) AS waiting,
  (SELECT min(m.created_at) FROM tank.agent_messages m JOIN tank.agent_sessions s USING (session_id)
    WHERE m.seq IS NULL AND s.status = 'OPEN' AND s.turn_started_at IS NULL) AS oldest_waiting,
  (SELECT count(*) FROM tank.agent_sessions WHERE status = 'OPEN' AND turn_started_at IS NOT NULL) AS running,
  (SELECT min(turn_started_at) FROM tank.agent_sessions WHERE status = 'OPEN') AS running_since,
  (SELECT count(*) FROM tank.agent_messages
    WHERE kind IN ('ASSISTANT','SUMMARY') AND created_at >= @since::timestamptz) AS model_calls_within`
)

func Session(ctx context.Context, q store.Querier, sessionID string) (*rows.Session, error) {
	return single[rows.Session](ctx, q, sessionSQL, pgx.NamedArgs{"session": sessionID})
}

func OpenFor(ctx context.Context, q store.Querier, eventID string) (*rows.Session, error) {
	return single[rows.Session](ctx, q, openForSQL, pgx.NamedArgs{"event": eventID})
}

func LockSessions(ctx context.Context, tx store.Tx, ids ...string) (map[string]rows.Session, error) {
	found, err := store.Collect[rows.Session](ctx, tx, lockSessionsSQL, pgx.NamedArgs{"sessions": ids})
	if err != nil {
		return nil, err
	}
	locked := make(map[string]rows.Session, len(found))
	for _, session := range found {
		locked[session.SessionID] = session
	}
	return locked, nil
}

func AddSession(ctx context.Context, tx store.Tx, s rows.Session) error {
	_, err := store.Affected(ctx, tx, addSessionSQL, sessionArgs(s))
	return err
}

func SaveSession(ctx context.Context, tx store.Tx, s rows.Session) error {
	changed, err := store.Affected(ctx, tx, saveSessionSQL, sessionArgs(s))
	if err == nil && changed == 0 {
		return fault.Runtime("Agent session %s does not exist", s.SessionID)
	}
	return err
}

func sessionArgs(s rows.Session) pgx.NamedArgs {
	sheets := s.SheetRevisions
	if sheets == nil {
		sheets = map[string]int32{}
	}
	reason := s.StatusReason
	if reason != nil {
		clean := store.CleanText(*reason)
		reason = &clean
	}
	return pgx.NamedArgs{
		"session": s.SessionID, "event": s.EventID, "status": string(s.Status), "reason": reason,
		"opened": s.OpenedAt, "last_input": s.LastInputAt, "closed": s.ClosedAt, "turn_started": s.TurnStartedAt,
		"turn_attempts": s.TurnAttempts, "next_turn": s.NextTurnAt, "reminders": s.RemindersSent, "sheets": sheets,
		"sandbox": s.SandboxSpec, "model": s.Model, "prompt": s.PromptVersion,
	}
}

func Runnable(ctx context.Context, q store.Querier, now time.Time, busy []string, n int) ([]string, error) {
	if n <= 0 {
		return nil, nil
	}
	if busy == nil {
		busy = []string{}
	}
	return store.Collect[string](ctx, q, runnableSQL, pgx.NamedArgs{"now": now, "busy": busy, "n": n})
}

func Stall(ctx context.Context, q store.Querier, since time.Time) (StallFacts, error) {
	facts, _, err := store.One[StallFacts](ctx, q, stallSQL, pgx.NamedArgs{"since": since})
	return facts, err
}
