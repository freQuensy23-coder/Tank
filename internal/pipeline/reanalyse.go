package pipeline

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

const reasonReanalysed = "REANALYSED"

type Unfinished struct {
	ItemID, Outcome string
	ObservedAt      time.Time
	Number          int
}

func UnfinishedItems(ctx context.Context, q store.Querier, itemIDs []string, limit int) ([]Unfinished, error) {
	if len(itemIDs) == 0 {
		itemIDs = nil
	}
	return store.Collect[Unfinished](ctx, q, unfinishedSQL, pgx.NamedArgs{
		"outcomes": []string{newsdb.OutcomeAgentIncomplete, newsdb.OutcomeSessionFailed}, "ids": itemIDs, "n": limit,
	})
}

func (p *Pipeline) Reanalyse(ctx context.Context, tx store.Tx, itemID, reason string) (contracts.Reanalysis, error) {
	none := contracts.Reanalysis{ItemID: itemID}
	known, err := newsdb.Get(ctx, tx, itemID)
	if err != nil {
		return none, err
	}
	if known == nil {
		return none, fault.Key(itemID)
	}
	var session *rows.Session
	if known.SessionID != nil {
		locked, err := agentdb.LockSessions(ctx, tx, *known.SessionID)
		if err != nil {
			return none, err
		}
		if found, ok := locked[*known.SessionID]; ok {
			session = &found
		}
	}
	type state struct {
		Status             rows.ItemStatus
		Outcome, SessionID *string
		Route              *rows.Route
	}
	item, found, err := store.One[state](ctx, tx, lockItemSQL, pgx.NamedArgs{"id": itemID})
	if err != nil || !found {
		return none, err
	}
	if item.Status != rows.ItemFailed || !unfinished(item.Outcome) || !samePointer(item.SessionID, known.SessionID) {
		return none, nil
	}
	now := p.Clock.Now()
	if session != nil {
		if err := retire(ctx, tx, *session, reason, now); err != nil {
			return none, err
		}
	}
	number := 1
	if item.Route != nil {
		number += item.Route.Reanalysis
	}
	reopened, err := newsdb.Reopen(ctx, tx, itemID, number, now)
	if err != nil || !reopened {
		return none, err
	}
	if err := p.OpsCards.Items(ctx, tx, itemID); err != nil {
		return none, err
	}
	tx.AfterCommit(func(context.Context) { p.Wake() })
	return contracts.Reanalysis{ItemID: itemID, Number: number}, nil
}

func unfinished(outcome *string) bool {
	return outcome != nil && (*outcome == newsdb.OutcomeAgentIncomplete || *outcome == newsdb.OutcomeSessionFailed)
}

func samePointer(a, b *string) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

func retire(ctx context.Context, tx store.Tx, session rows.Session, reason string, now time.Time) error {
	if session.Status != rows.SessionOpen || session.EventID != nil || session.TurnStartedAt != nil {
		return nil
	}
	waiting, err := agentdb.Waiting(ctx, tx, session.SessionID)
	if err != nil || len(waiting) > 0 {
		return err
	}
	if reason == "" {
		reason = reasonReanalysed
	}
	session.Status, session.StatusReason, session.ClosedAt = rows.SessionClosed, &reason, &now
	session.TurnAttempts, session.NextTurnAt = 0, nil
	return agentdb.SaveSession(ctx, tx, session)
}
