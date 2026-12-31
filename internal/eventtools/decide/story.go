package decide

import (
	"context"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
)

func (s *Set) handOver(ctx context.Context, tx store.Tx, item rows.Item, target string) (any, error) {
	other, err := eventsdb.Get(ctx, tx, target)
	if err != nil {
		return nil, err
	}
	if other == nil {
		return nil, fault.Key(target)
	}
	story := *item.EventID
	switch {
	case target == story:
		return nil, &contracts.Refusal{Reason: "same_story_as names the story of this session"}
	case other.Lifecycle != rows.LifecycleOpen:
		return nil, &contracts.Refusal{Reason: "This story is closed. Decide about the news here"}
	case item.Route != nil && item.Route.HandedFrom != "":
		return nil, &contracts.Refusal{Reason: "This article was already handed to this story. Decide about it here"}
	}
	whole, err := eventsdb.OnlyArticle(ctx, tx, story, item.ItemID)
	if err != nil {
		return nil, err
	}
	if whole {
		if err := eventsdb.Merge(ctx, tx, target, story); err != nil {
			return nil, err
		}
	}
	if err := s.Sessions.HandOver(ctx, tx, item.ItemID, story, target, whole); err != nil {
		return nil, err
	}
	return contracts.Ended{Value: record.Record{"recorded": false, "handed_to": other.Statement}}, nil
}
