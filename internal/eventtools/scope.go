package eventtools

import (
	"context"
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
)

const (
	reportEvent = "report_event"
	mergeInto   = "merge_into"

	otherEvent   = "This tool works on the event of the session; an unbound session records it with report_event first"
	noSource     = "Merge requires a bound source event"
	absorbed     = "The current event was merged into another event and can no longer be changed"
	alreadyBound = "This session got its event meanwhile: call report_event again and give relation"
)

func scopeRefusal(text string) record.Record {
	return record.Record{"accepted": false, "reason": "EVENT_SCOPE", "error": text}
}

func boundRefusal(eventID string) record.Record {
	return record.Record{
		"accepted": false, "reason": "EVENT_ALREADY_BOUND", "event_id": eventID, "error": alreadyBound,
	}
}

func outOfScope(call contracts.ToolCall, args record.Record) record.Record {
	switch call.Tool {
	case mergeInto:
		if call.EventID == "" {
			return scopeRefusal(noSource)
		}
	case "get_market_truth", "schedule_milestone", "set_watch_condition", "set_wake_schedule", "post_finding", "publish_research":
		if call.EventID == "" || record.Str(args, "event_id") != call.EventID {
			return scopeRefusal(otherEvent)
		}
	}
	return nil
}

func lock(
	ctx context.Context, tx store.Tx, tool contracts.Tool, call contracts.ToolCall, args record.Record,
) (record.Record, error) {
	switch tool.Lock {
	case contracts.LockSession:
		return lockSession(ctx, tx, call)
	case contracts.LockEvent:
		return lockEvents(ctx, tx, call, call.EventID)
	case contracts.LockPair:
		return lockEvents(ctx, tx, call, call.EventID, record.Str(args, "event_id"))
	case contracts.LockReport:
		return lockReport(ctx, tx, call, record.Str(args, "same_as"))
	}
	return nil, nil
}

func lockReport(ctx context.Context, tx store.Tx, call contracts.ToolCall, target string) (record.Record, error) {
	ids := slices.DeleteFunc([]string{call.EventID, target}, func(id string) bool { return id == "" })
	if len(ids) > 0 {
		if refused, err := lockEvents(ctx, tx, call, ids...); refused != nil || err != nil {
			return refused, err
		}
	}
	if call.EventID != "" {
		return nil, nil
	}
	return lockSession(ctx, tx, call)
}

func lockSession(ctx context.Context, tx store.Tx, call contracts.ToolCall) (record.Record, error) {
	locked, err := agentdb.LockSessions(ctx, tx, call.SessionID)
	if err != nil {
		return nil, err
	}
	if bound := locked[call.SessionID].EventID; bound != nil && call.Tool == reportEvent {
		return boundRefusal(*bound), nil
	}
	return nil, nil
}

func lockEvents(ctx context.Context, tx store.Tx, call contracts.ToolCall, ids ...string) (record.Record, error) {
	locked, err := eventsdb.Lock(ctx, tx, ids...)
	if err != nil {
		return nil, err
	}
	return mergedAway(call.Tool, locked[call.EventID]), nil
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
	return mergedAway(call.Tool, *event), nil
}

func mergedAway(tool string, event rows.Event) record.Record {
	switch {
	case event.Lifecycle != rows.LifecycleMerged:
		return nil
	case tool == mergeInto:
		return scopeRefusal(noSource)
	}
	return scopeRefusal(absorbed)
}
