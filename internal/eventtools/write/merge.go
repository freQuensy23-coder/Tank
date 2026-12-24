package write

import (
	"context"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
)

func (s *Set) mergeInto(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, args record.Record, _ any,
) (any, error) {
	source, err := eventsdb.Load(ctx, tx, call.EventID)
	if err != nil {
		return nil, err
	}
	target, err := eventsdb.Load(ctx, tx, record.Str(args, "event_id"))
	if err != nil {
		return nil, err
	}
	survivor, absorbed := target.Event.EventID, source.Event.EventID
	if survivor == absorbed {
		return eventView(ctx, tx, survivor)
	}
	if target.Event.Lifecycle != rows.LifecycleOpen {
		return nil, fault.Value("Merge target must be an open event")
	}
	if target.Event.KnownAt.After(source.Event.KnownAt) {
		return nil, fault.Value("Merge target must be the earlier event")
	}
	readings, err := eventsdb.Merge(ctx, tx, survivor, absorbed)
	if err != nil {
		return nil, err
	}
	if err := s.Sessions.Merge(ctx, tx, survivor, absorbed, readings); err != nil {
		return nil, err
	}
	if err := s.OpsCards.Event(ctx, tx, survivor); err != nil {
		return nil, err
	}
	return eventView(ctx, tx, survivor)
}

func eventView(ctx context.Context, q store.Querier, eventID string) (record.Record, error) {
	snapshot, err := eventsdb.Load(ctx, q, eventID)
	if err != nil {
		return nil, err
	}
	calls, err := eventsdb.UntoldExpiredCalls(ctx, q, eventID)
	if err != nil {
		return nil, err
	}
	milestones, err := eventsdb.UntoldMilestones(ctx, q, eventID)
	if err != nil {
		return nil, err
	}
	return eventdom.EventView(snapshot, eventdom.Derived{UntoldCalls: calls, UntoldMilestones: milestones}), nil
}
