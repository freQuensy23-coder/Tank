package eventtools

import (
	"context"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
)

const (
	recordEvent = "record_event"
	mergeInto   = "merge_into"
	publishCard = "publish_card"

	otherEvent   = "Analyst mutations must target the session bound event; record_event first for an unbound session"
	noSource     = "Merge requires a bound source event"
	absorbed     = "The current event was merged into another event and can no longer be changed"
	alreadyBound = "Use add_observation for the session event"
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
	case recordEvent:
		if call.EventID != "" {
			return boundRefusal(call.EventID)
		}
	case mergeInto:
		if call.EventID == "" {
			return scopeRefusal(noSource)
		}
	case "add_observation", "set_assessment", "set_beneficiaries", "get_market_truth", "get_decision", publishCard,
		"schedule_milestone", "set_watch_condition", "set_wake_schedule", "post_finding", "publish_research":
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
	}
	return nil, nil
}

func lockSession(ctx context.Context, tx store.Tx, call contracts.ToolCall) (record.Record, error) {
	locked, err := agentdb.LockSessions(ctx, tx, call.SessionID)
	if err != nil {
		return nil, err
	}
	if bound := locked[call.SessionID].EventID; bound != nil && call.Tool == recordEvent {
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
	case event.Lifecycle != rows.LifecycleMerged || tool == publishCard:
		return nil
	case tool == mergeInto:
		return scopeRefusal(noSource)
	}
	return scopeRefusal(absorbed)
}
