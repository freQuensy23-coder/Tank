package session

import (
	"context"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

func (s *Service) limit(active input) time.Duration { return s.limits.Left(active.news()) }

func (s *Service) continueNews(
	ctx context.Context, tx store.Tx, session *rows.Session, active input, started time.Time, why string,
) error {
	next := active.news()
	done, err := settled(ctx, tx, *session, next)
	if err != nil || done {
		return err
	}
	next.SpentSeconds += max(s.Clock.Now().Sub(started), 0).Seconds()
	if why == contracts.WhyInterrupted && s.limits.Left(next) <= 0 {
		why = contracts.WhyTimeLimit
	}
	next.Why = why
	if why != contracts.WhyInterrupted {
		if slices.Contains(next.Used, why) {
			return s.giveUp(ctx, tx, *session, active)
		}
		next.Used = append(slices.Clone(next.Used), why)
	}
	key := contracts.KeyContinue(active.row.ID)
	added, err := s.add(ctx, tx, *session, key, rows.ContinuePriority, next)
	if err == nil && !added {
		return fault.Runtime("Agent session %s already has input %s", session.SessionID, key)
	}
	return err
}

func settled(ctx context.Context, tx store.Tx, session rows.Session, news rows.ContinuePayload) (bool, error) {
	decision, err := eventsdb.DecisionOn(ctx, tx, session.SessionID, news.NewsKey)
	if err != nil || decision != nil || news.ItemID == "" {
		return decision != nil, err
	}
	item, err := newsdb.Get(ctx, tx, news.ItemID)
	if err != nil {
		return false, err
	}
	return item == nil || item.EventID == nil || *item.EventID != session.EventID, nil
}

func (s *Service) giveUp(ctx context.Context, tx store.Tx, session rows.Session, active input) error {
	s.Log.Warn("The agent ended its work on a piece of news without a decision",
		"session_id", session.SessionID, "news_key", active.newsKey())
	if active.ItemID != "" {
		if _, err := newsdb.Finish(ctx, tx, active.ItemID, rows.ItemFailed, newsdb.OutcomeAgentIncomplete); err != nil {
			return err
		}
	}
	return s.Notices.InputFailed(ctx, tx, session.SessionID, active.Kind, newsdb.OutcomeAgentIncomplete)
}
