package session

import (
	"context"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
)

func (s *Service) finish(ctx context.Context, sessionID string, active input, text, why string) error {
	if strings.TrimSpace(text) == "" {
		text = EmptyText
	}
	err := s.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		session, err := lockOpen(ctx, tx, sessionID)
		if err != nil || session == nil || session.TurnStartedAt == nil {
			return err
		}
		started := *session.TurnStartedAt
		endTurn(session)
		session.LastInputAt = later(session.LastInputAt, s.Clock.Now())
		if contracts.News(active.Kind) {
			if err := s.continueNews(ctx, tx, session, active, started, why); err != nil {
				return err
			}
		}
		if err := agentdb.SaveSession(ctx, tx, *session); err != nil {
			return err
		}
		if active.Kind == contracts.UserQuestion {
			if err := s.Answers.Record(ctx, tx, active.QuestionID, text, true); err != nil {
				return err
			}
		}
		return s.OpsCards.Session(ctx, tx, sessionID)
	})
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.last = sessionID
	return nil
}

func endTurn(session *rows.Session) {
	session.TurnStartedAt, session.TurnAttempts, session.NextTurnAt = nil, 0, nil
}
