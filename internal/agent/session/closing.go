package session

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

const (
	closeEvery  = 5 * time.Minute
	stepTimeout = 5 * time.Minute
	sweepEvery  = 24 * time.Hour
	batch       = 100
	day         = 24 * time.Hour

	reasonRetention = "RETENTION"
	reasonReplay    = "REPLAY"

	closeSQL = `UPDATE tank.agent_sessions s
SET status = 'CLOSED', closed_at = @now::timestamptz, status_reason = coalesce(s.status_reason, @reason),
  turn_attempts = 0, next_turn_at = NULL
WHERE s.session_id IN (
  SELECT x.session_id FROM tank.agent_sessions x LEFT JOIN tank.events e USING (event_id)
  WHERE x.status <> 'CLOSED' AND x.turn_started_at IS NULL AND x.last_input_at <= @before::timestamptz
    AND (x.status = 'FAILED' OR x.event_id IS NULL OR e.lifecycle IN ('CLOSED','INVALIDATED','MERGED'))
    AND NOT EXISTS (SELECT 1 FROM tank.agent_messages m WHERE m.session_id = x.session_id AND m.seq IS NULL)
    AND NOT EXISTS (SELECT 1 FROM tank.items i WHERE i.session_id = x.session_id AND i.status = 'WITH_AGENT')
    AND (@replay OR NOT EXISTS (
      SELECT 1 FROM tank.telegram_messages t WHERE t.session_id = x.session_id AND t.direction = 'IN'))
    AND (@replay OR NOT EXISTS (
      SELECT 1 FROM tank.cards c JOIN tank.telegram_messages t
        ON t.dedup_key = 'card:' || c.event_id || ':' || c.version
      WHERE c.event_id = x.event_id AND t.status IN ('PENDING','SENT')))
    AND (x.status = 'FAILED' OR NOT EXISTS (
      SELECT 1 FROM tank.calls k WHERE k.event_id = x.event_id AND k.closed_at IS NULL))
    AND (x.status = 'FAILED' OR NOT EXISTS (
      SELECT 1 FROM tank.watches w WHERE w.event_id = x.event_id AND w.status = 'ARMED'))
  ORDER BY x.last_input_at, x.session_id COLLATE "C" LIMIT @n
  FOR NO KEY UPDATE OF x SKIP LOCKED)
RETURNING s.session_id`
)

func (s *Service) Steps() []workloop.Step {
	return []workloop.Step{{Name: "close sessions", Every: closeEvery, Timeout: stepTimeout, Run: s.closeStep}}
}

func (s *Service) closeStep(ctx context.Context, now time.Time) error {
	for {
		closed, err := s.closeBatch(ctx, now)
		if err != nil {
			return err
		}
		for _, sessionID := range closed {
			if err := s.Sandbox.Remove(ctx, sessionID); err != nil {
				if ctx.Err() != nil {
					return err
				}
				s.Log.Warn("The sandbox of a closed session was not removed",
					"session_id", sessionID, "error", fault.KindOf(err))
			}
		}
		if len(closed) < batch {
			return s.sweep(ctx, now)
		}
	}
}

func (s *Service) closeBatch(ctx context.Context, now time.Time) (closed []string, err error) {
	reason := reasonRetention
	if s.replay {
		reason = reasonReplay
	}
	err = s.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		closed, err = store.Collect[string](ctx, tx, closeSQL, pgx.NamedArgs{
			"now": now, "reason": reason, "before": now.Add(-time.Duration(s.keepDays * float64(day))),
			"replay": s.replay, "n": batch,
		})
		return err
	})
	return closed, err
}

func (s *Service) sweep(ctx context.Context, now time.Time) error {
	s.sweeping.Lock()
	defer s.sweeping.Unlock()
	if now.Before(s.nextSweep) {
		return nil
	}
	err := s.Sandbox.Sweep(ctx, func(ctx context.Context, sessionID string) (bool, error) {
		session, err := agentdb.Session(ctx, s.Store, sessionID)
		return session != nil && session.Status != rows.SessionClosed, err
	})
	if err != nil {
		return errors.Join(fault.Runtime("The sandboxes were not swept"), err)
	}
	s.nextSweep = now.Add(sweepEvery)
	return nil
}
