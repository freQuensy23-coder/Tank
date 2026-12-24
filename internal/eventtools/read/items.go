package read

import (
	"context"
	"encoding/json"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

const (
	mostHits  = 20
	hitsBytes = 39_000
)

func (s *Set) getItem(
	ctx context.Context, tx store.Tx, _ contracts.ToolCall, args record.Record, _ any,
) (any, error) {
	id := record.Str(args, "item_id")
	item, err := newsdb.Get(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if item == nil {
		return nil, fault.Value("Missing ingest.source_items: %s", id)
	}
	return s.itemView(*item), nil
}

func (s *Set) itemView(item rows.Item) record.Record {
	return items.WithSource(items.View(item), s.sources[item.SourceID])
}

func (s *Set) searchItems(
	ctx context.Context, tx store.Tx, _ contracts.ToolCall, args record.Record, _ any,
) (any, error) {
	if _, given := args["days"]; !given {
		args["days"] = json.Number("90")
	}
	from, err := since(s.clock.Now(), args)
	if err != nil {
		return nil, err
	}
	found, err := items.Search(ctx, tx, items.Query{
		Text: record.Str(args, "query"), SourceIDs: record.Strings(args, "source_ids"), Since: &from, Limit: mostHits,
	})
	if err != nil {
		return nil, err
	}
	views := make([]record.Record, len(found))
	for i, item := range found {
		views[i] = s.itemView(item)
	}
	return record.Record{"items": items.ClipHits(views, hitsBytes)}, nil
}
