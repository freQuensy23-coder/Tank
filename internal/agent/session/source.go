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
	mostModelWait     = 2 * time.Minute
	modelPatience     = 6 * time.Hour

	headIsBackground = `coalesce((SELECT m.priority >= @background::smallint FROM tank.agent_messages m
  WHERE m.session_id = s.session_id AND m.kind = 'INPUT' AND (m.seq IS NULL) = (s.turn_started_at IS NULL)
  ORDER BY m.seq DESC, m.priority, m.id LIMIT 1), false)`

	headIsUndisturbed = `coalesce((SELECT m.content->'payload'->>'undisturbed' = 'true' FROM tank.agent_messages m
  WHERE m.session_id = s.session_id AND m.kind = 'INPUT' AND (m.seq IS NULL) = (s.turn_started_at IS NULL)
  ORDER BY m.seq DESC, m.priority, m.id LIMIT 1), false)`

	urgentWaits = `EXISTS (SELECT 1 FROM tank.agent_messages u
  WHERE u.session_id = s.session_id AND u.seq IS NULL
    AND u.priority < CASE WHEN ` + headIsUndisturbed + ` THEN @question::smallint + 1 ELSE @background::smallint END)`

	unfinishedSQL = `SELECT s.session_id, s.turn_attempts, s.next_turn_at, ` + headIsBackground + ` AND NOT ` + urgentWaits + ` AS background
FROM tank.agent_sessions s
WHERE s.status = 'OPEN' AND (s.turn_started_at IS NOT NULL OR s.turn_attempts > 0) AND s.session_id <> ALL(@busy::text[])
ORDER BY s.turn_started_at, s.session_id COLLATE "C"`

	backgroundBusySQL = `SELECT count(*) FROM tank.agent_sessions s
WHERE s.session_id = ANY(@busy::text[]) AND ` + headIsBackground

	nextInputsSQL = `WITH first AS (
  SELECT DISTINCT ON (m.session_id) m.session_id, m.priority, m.id
  FROM tank.agent_messages m JOIN tank.agent_sessions s USING (session_id)
  WHERE m.seq IS NULL AND s.status = 'OPEN' AND s.turn_started_at IS NULL AND s.turn_attempts = 0
    AND (m.priority < @background::smallint OR coalesce(s.next_turn_at <= @now::timestamptz, true))
    AND m.session_id <> ALL(@busy::text[])
  ORDER BY m.session_id, m.priority, m.id)
SELECT session_id, priority >= @background::smallint AS background FROM first
ORDER BY priority, session_id = @last::text DESC, id LIMIT @n::bigint`
)

type job struct {
	sessionID string
	attempts  int16
	idle      time.Duration
}

type unfinished struct {
	SessionID    string
	TurnAttempts int16
	NextTurnAt   *time.Time
	Background   bool
}

type next struct {
	SessionID  string
	Background bool
}

type source struct{ s *Service }

func (o source) Key(j *job) string { return j.sessionID }

func (o source) Due(ctx context.Context, now time.Time, busy []string, n int) ([]*job, error) {
	if busy == nil {
		busy = []string{}
	}
	args := pgx.NamedArgs{"busy": busy, "background": contracts.BackgroundPriority, "question": contracts.QuestionPriority}
	started, err := store.Collect[unfinished](ctx, o.s.Store, unfinishedSQL, args)
	if err != nil {
		return nil, err
	}
	room, err := o.backgroundRoom(ctx, args)
	if err != nil {
		return nil, err
	}
	var due []*job
	for _, turn := range started {
		if n == 0 {
			return due, nil
		}
		if turn.Background {
			if room == 0 {
				continue
			}
			room--
		}
		n--
		if turn.NextTurnAt == nil || !turn.NextTurnAt.After(now) {
			due = append(due, &job{sessionID: turn.SessionID, attempts: turn.TurnAttempts})
		}
	}
	if n == 0 {
		return due, nil
	}
	args["last"], args["n"], args["now"] = o.s.lastSession(), n, now
	waiting, err := store.Collect[next](ctx, o.s.Store, nextInputsSQL, args)
	if err != nil {
		return nil, err
	}
	for _, session := range waiting {
		if session.Background {
			if room == 0 {
				continue
			}
			room--
		}
		due = append(due, &job{sessionID: session.SessionID})
	}
	return due, nil
}

func (o source) backgroundRoom(ctx context.Context, args pgx.NamedArgs) (int, error) {
	running, _, err := store.One[int](ctx, o.s.Store, backgroundBusySQL, args)
	return max(max(o.s.loop.Slots-1, 1)-running, 0), err
}

func (o source) Do(ctx context.Context, j *job) workloop.Outcome {
	for next := firstOutageWait; ; next *= 2 {
		err := o.s.turn(ctx, j)
		if err == nil {
			return workloop.Done()
		}
		lost, noModel := modelOutage(err)
		noModel = noModel && !o.s.replay && j.idle < modelPatience
		if ctx.Err() != nil || !noModel && !outage(err) {
			return workloop.Retry(classified(err))
		}
		reason, most := "A turn waits for the database or the sandbox", mostOutageWait
		if noModel {
			reason, most = "A turn waits for the model", mostModelWait
		}
		next = min(next, most)
		if noModel {
			j.idle += lost + next
			if err := o.s.postpone(ctx, j.sessionID, lost+next); err != nil && ctx.Err() == nil {
				o.s.Log.Warn("The time without the model was not given back to the turn",
					"session_id", j.sessionID, "error", fault.KindOf(err))
			}
		}
		o.s.Log.Warn(reason, "session_id", j.sessionID, "error", fault.KindOf(classified(err)), "wait_s", next.Seconds())
		if err := o.s.Clock.Sleep(ctx, next); err != nil {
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

func modelOutage(err error) (lost time.Duration, found bool) {
	var failure *contracts.TurnFailure
	if !errors.As(err, &failure) || !failure.Unavailable {
		return 0, false
	}
	return failure.Lost, true
}

func (s *Service) postpone(ctx context.Context, sessionID string, idle time.Duration) error {
	return s.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		session, err := lockOpen(ctx, tx, sessionID)
		if err != nil || session == nil || session.TurnStartedAt == nil {
			return err
		}
		read, err := readInputs(ctx, tx, sessionID)
		if err != nil || len(read) == 0 {
			return err
		}
		active := read[len(read)-1]
		if !contracts.Background(active.Kind) {
			return nil
		}
		started := session.TurnStartedAt.Add(idle)
		session.TurnStartedAt = &started
		return agentdb.SaveSession(ctx, tx, *session)
	})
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
