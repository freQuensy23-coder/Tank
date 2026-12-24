package modelctx

import (
	"context"
	"errors"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

func (c *Context) Item(ctx context.Context, q store.Querier, itemID string) (record.Record, error) {
	item, err := newsdb.Get(ctx, q, itemID)
	if err != nil || item == nil {
		return nil, err
	}
	return items.WithSource(items.View(*item), c.sources[item.SourceID]), nil
}

func (c *Context) Event(ctx context.Context, q store.Querier, eventID string) (record.Record, error) {
	snapshot, err := eventsdb.Load(ctx, q, eventID)
	if errors.Is(err, eventsdb.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var untold eventdom.Derived
	if untold.UntoldCalls, err = eventsdb.UntoldExpiredCalls(ctx, q, eventID); err != nil {
		return nil, err
	}
	if untold.UntoldMilestones, err = eventsdb.UntoldMilestones(ctx, q, eventID); err != nil {
		return nil, err
	}
	view := eventdom.EventView(snapshot, untold)
	claims := []any{}
	for _, reading := range eventdom.Readings(snapshot) {
		for _, fact := range reading.Facts {
			if !eventdom.IsOutcome(fact) {
				claims = append(claims, claimView(eventID, reading.ReadingID, fact))
			}
		}
	}
	view["claims"] = claims
	return view, nil
}

func claimView(eventID, readingID string, fact rows.Fact) record.Record {
	view := eventdom.FactView(eventID, readingID, fact)
	if fact.State == nil {
		view["state_claim"] = nil
	}
	return view
}
