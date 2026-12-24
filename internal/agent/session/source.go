package session

import (
	"context"
	"errors"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

const (
	pauseAfterFailure = time.Minute
	firstOutageWait   = 2 * time.Second
	mostOutageWait    = 30 * time.Second

	unfinishedSQL = `SELECT session_id, turn_attempts, next_turn_at FROM tank.agent_sessions
WHERE status = 'OPEN' AND (turn_started_at IS NOT NULL OR turn_attempts > 0) AND session_id <> ALL(@busy::text[])
ORDER BY turn_started_at, session_id COLLATE "C"`

	nextInputsSQL = `WITH first AS (
  SELECT DISTINCT ON (m.session_id) m.session_id, m.priority, m.id
  FROM tank.agent_messages m JOIN tank.agent_sessions s USING (session_id)
  WHERE m.seq IS NULL AND s.status = 'OPEN' AND s.turn_started_at IS NULL AND s.turn_attempts = 0
    AND m.session_id <> ALL(@busy::text[])
  ORDER BY m.session_id, m.priority, m.id)
SELECT session_id FROM first ORDER BY priority, session_id = @last::text DESC, id LIMIT @n::bigint`
)

type job struct {
	sessionID string
	attempts  int16
}

type unfinished struct {
	SessionID    string
	TurnAttempts int16
	NextTurnAt   *time.Time
}

type source struct{ s *Service }

func (o source) Key(j *job) string { return j.sessionID }

func (o source) Due(ctx context.Context, now time.Time, busy []string, n int) ([]*job, error) {
	if busy == nil {
		busy = []string{}
	}
	started, err := store.Collect[unfinished](ctx, o.s.Store, unfinishedSQL, pgx.NamedArgs{"busy": busy})
	if err != nil {
		return nil, err
	}
	var due []*job
	for _, turn := range started {
		if n == 0 {
			return due, nil
		}
		n--
		if turn.NextTurnAt == nil || !turn.NextTurnAt.After(now) {
			due = append(due, &job{sessionID: turn.SessionID, attempts: turn.TurnAttempts})
		}
	}
	if n == 0 {
		return due, nil
	}
	waiting, err := store.Collect[string](ctx, o.s.Store, nextInputsSQL,
		pgx.NamedArgs{"busy": busy, "last": o.s.lastSession(), "n": n})
	if err != nil {
		return nil, err
	}
	for _, sessionID := range waiting {
		due = append(due, &job{sessionID: sessionID})
	}
	return due, nil
}

func (o source) Do(ctx context.Context, j *job) workloop.Outcome {
	for wait := firstOutageWait; ; wait = min(2*wait, mostOutageWait) {
		err := o.s.turn(ctx, j)
		if err == nil {
			return workloop.Done()
		}
		if ctx.Err() != nil || !outage(err) {
			return workloop.Retry(classified(err))
		}
		o.s.Log.Warn("A turn waits for the database or the sandbox",
			"session_id", j.sessionID, "error", fault.KindOf(err), "wait_s", wait.Seconds())
		if err := o.s.Clock.Sleep(ctx, wait); err != nil {
			return workloop.Retry(err)
		}
	}
}

func (o source) Later(context.Context, *job, time.Time) error { return nil }

func (o source) Fail(ctx context.Context, j *job, class string, final bool, _ time.Duration) error {
	return o.s.fail(ctx, j, class, final)
}

func (s *Service) lastSession() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

type sandboxOutage struct{ cause error }

func (e *sandboxOutage) Error() string     { return e.cause.Error() }
func (e *sandboxOutage) Unwrap() error     { return e.cause }
func (e *sandboxOutage) ErrorKind() string { return "SandboxUnavailable" }

const noSpace = "no space left on device"

func exhausted(err error) bool {
	for _, reason := range []error{
		syscall.ENOSPC, syscall.EDQUOT, syscall.EROFS, syscall.EMFILE, syscall.ENFILE, syscall.ENOMEM,
	} {
		if errors.Is(err, reason) {
			return true
		}
	}
	for ; err != nil; err = errors.Unwrap(err) {
		if strings.Contains(err.Error(), noSpace) {
			return true
		}
	}
	return false
}

func outage(err error) bool {
	var sandbox *sandboxOutage
	return errors.As(err, &sandbox) || store.Outage(err)
}

type turnError struct {
	class string
	cause error
}

func (e *turnError) Error() string     { return e.cause.Error() }
func (e *turnError) Unwrap() error     { return e.cause }
func (e *turnError) ErrorKind() string { return e.class }

func classified(err error) error {
	var failure *contracts.TurnFailure
	if !errors.As(err, &failure) {
		return err
	}
	class := failure.Type
	if class == "" {
		class = failure.EventType
	}
	if class == "" {
		return err
	}
	return &turnError{class: class, cause: err}
}

func (s *Service) firstFailure(ctx context.Context, tx store.Tx, session rows.Session) error {
	next := s.Clock.Now().Add(pauseAfterFailure)
	session.TurnAttempts, session.NextTurnAt = 1, &next
	if err := agentdb.SaveSession(ctx, tx, session); err != nil {
		return err
	}
	return s.OpsCards.Session(ctx, tx, session.SessionID)
}
