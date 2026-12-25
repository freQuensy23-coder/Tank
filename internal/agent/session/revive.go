package session

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	reviveEvery  = 5 * time.Minute
	promiseLasts = 24 * time.Hour

	researchInput = `m.kind = 'INPUT' AND (m.dedup_key = 'research:' || e.event_id OR starts_with(m.dedup_key, 'research:' || e.event_id || ':'))`

	lostResearchSQL = `SELECT e.event_id, c.kind, t.sent_at
FROM tank.events e
JOIN tank.cards c ON c.event_id = e.event_id AND c.kind = 'FIRST'
JOIN tank.telegram_messages t ON t.dedup_key = 'card:' || c.event_id || ':' || c.version
WHERE e.lifecycle = 'OPEN' AND t.status = 'SENT' AND t.sent_at >= @since::timestamptz
  AND (@event::text IS NULL OR e.event_id = @event)
  AND NOT EXISTS (SELECT 1 FROM tank.telegram_messages r WHERE r.dedup_key = 'report:' || e.event_id || ':0')
  AND NOT EXISTS (SELECT 1 FROM tank.agent_sessions s JOIN tank.agent_messages m USING (session_id)
    WHERE s.event_id = e.event_id AND ` + researchInput + `
      AND (m.seq IS NULL OR m.content->'payload'->>'final' = 'true' OR s.turn_started_at IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM tank.agent_messages n WHERE n.session_id = m.session_id AND n.kind = 'INPUT' AND n.seq > m.seq)))
ORDER BY t.sent_at, e.event_id COLLATE "C"`

	lastResearchSQL = `SELECT m.id, m.session_id, m.seq, m.kind, m.dedup_key, m.priority, m.call_id, m.tool, m.tool_status, m.content,
  m.replaces_to, m.tokens_in, m.tokens_out, m.created_at
FROM tank.events e JOIN tank.agent_sessions s USING (event_id) JOIN tank.agent_messages m USING (session_id)
WHERE e.event_id = @event AND ` + researchInput + ` ORDER BY m.id DESC LIMIT 1`
)

type promise struct {
	EventID string
	Kind    rows.CardKind
	SentAt  time.Time
}

func (s *Service) reviveStep(ctx context.Context, now time.Time) error {
	if !s.background() {
		return nil
	}
	lost, err := lostResearch(ctx, s.Store, now, nil)
	if err != nil {
		return err
	}
	var failures []error
	for _, one := range lost {
		failures = append(failures, s.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			return s.revive(ctx, tx, one.EventID, now)
		}))
	}
	return errors.Join(failures...)
}

func lostResearch(ctx context.Context, q store.Querier, now time.Time, eventID *string) ([]promise, error) {
	return store.Collect[promise](ctx, q, lostResearchSQL, pgx.NamedArgs{"since": now.Add(-promiseLasts), "event": eventID})
}

func (s *Service) revive(ctx context.Context, tx store.Tx, eventID string, now time.Time) error {
	if _, err := lockEvents(ctx, tx, eventID); err != nil {
		return err
	}
	lost, err := lostResearch(ctx, tx, now, &eventID)
	if err != nil || len(lost) == 0 {
		return err
	}
	next, key := rows.ResearchPayload{
		Kind: string(contracts.Research), EventID: eventID, CardKind: string(lost[0].Kind), CardSentAt: timeprec.ISO(lost[0].SentAt),
	}, contracts.KeyResearch(eventID)
	last, begun, err := store.One[rows.Message](ctx, tx, lastResearchSQL, pgx.NamedArgs{"event": eventID})
	if err != nil {
		return err
	}
	if begun {
		var done rows.ResearchPayload
		if err := json.Unmarshal(readInput(last).raw, &done); err != nil {
			return err
		}
		next, key = *s.research.next(done, 0, true, true), contracts.KeyResearchResumed(eventID, last.ID)
	}
	target, err := s.openFor(ctx, tx, eventID)
	if err != nil {
		return err
	}
	added, err := s.add(ctx, tx, target, key, contracts.ResearchPriority, next)
	if err != nil {
		return err
	}
	if !added {
		s.Log.Warn("A lost research was not asked for again", "event_id", eventID, "session_id", target.SessionID, "key", key)
		return nil
	}
	s.Log.Warn("The research that a first card promised was lost and is asked for again", "event_id", eventID)
	return nil
}
