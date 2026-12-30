package read

import (
	"context"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
)

func getEvent(ctx context.Context, tx store.Tx, _ contracts.ToolCall, args record.Record, _ any) (any, error) {
	story, err := eventsdb.Load(ctx, tx, record.Str(args, "event_id"))
	if err != nil {
		return nil, err
	}
	return eventdom.View(story), nil
}
