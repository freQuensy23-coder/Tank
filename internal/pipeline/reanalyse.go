package pipeline

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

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

func (p *Pipeline) Reanalyse(ctx context.Context, tx store.Tx, itemID, _ string) (contracts.Reanalysis, error) {
	none := contracts.Reanalysis{ItemID: itemID}
	item, found, err := store.One[struct {
		Status  rows.ItemStatus
		Outcome *string
		Route   *rows.Route
	}](ctx, tx, lockItemSQL, pgx.NamedArgs{"id": itemID})
	if err != nil {
		return none, err
	}
	if !found {
		return none, fault.Key(itemID)
	}
	if item.Status != rows.ItemFailed || !unfinished(item.Outcome) {
		return none, nil
	}
	number := 1
	if item.Route != nil {
		number += item.Route.Reanalysis
	}
	reopened, err := newsdb.Reopen(ctx, tx, itemID, number, p.Clock.Now())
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
