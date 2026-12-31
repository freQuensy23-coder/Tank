package eventtools

import (
	"context"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
)

const absorbed = "The current event was merged into another event and can no longer be changed"

func scopeRefusal(text string) record.Record {
	return record.Record{"accepted": false, "reason": "EVENT_SCOPE", "error": text}
}

func lock(
	ctx context.Context, tx store.Tx, tool contracts.Tool, call contracts.ToolCall, args record.Record,
) (record.Record, error) {
	switch tool.Lock {
	case contracts.LockEvent:
		return lockEvents(ctx, tx, call.EventID, "")
	case contracts.LockPair:
		return lockEvents(ctx, tx, call.EventID, record.Str(args, "same_story_as"))
	}
	return nil, nil
}

func lockEvents(ctx context.Context, tx store.Tx, current, other string) (record.Record, error) {
	ids := []string{current}
	if other != "" {
		ids = append(ids, other)
	}
	locked, err := eventsdb.Lock(ctx, tx, ids...)
	if err != nil {
		return nil, err
	}
	return mergedAway(locked[current]), nil
}

func (d *Dispatcher) mergedBefore(
	ctx context.Context, tool contracts.Tool, call contracts.ToolCall,
) (record.Record, error) {
	if tool.Lock != contracts.LockEvent && tool.Lock != contracts.LockPair {
		return nil, nil
	}
	event, err := eventsdb.Get(ctx, d.store, call.EventID)
	if event == nil || err != nil {
		return nil, err
	}
	return mergedAway(*event), nil
}

func mergedAway(event rows.Event) record.Record {
	if event.Lifecycle != rows.LifecycleMerged {
		return nil
	}
	return scopeRefusal(absorbed)
}
