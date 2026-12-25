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
	survivor := record.Str(args, "event_id")
	if err := s.merge(ctx, tx, call.EventID, survivor, true); err != nil {
		return nil, err
	}
	return eventView(ctx, tx, survivor)
}

func (s *Set) merge(ctx context.Context, tx store.Tx, absorbed, survivor string, onlyEarlier bool) error {
	source, err := eventsdb.Load(ctx, tx, absorbed)
	if err != nil {
		return err
	}
	target, err := eventsdb.Load(ctx, tx, survivor)
	if err != nil || survivor == absorbed {
		return err
	}
	if target.Event.Lifecycle != rows.LifecycleOpen {
		return fault.Value("Merge target must be an open event")
	}
	if onlyEarlier && target.Event.KnownAt.After(source.Event.KnownAt) {
		return fault.Value("Merge target must be the earlier event")
	}
	readings, err := eventsdb.Merge(ctx, tx, survivor, absorbed)
	if err != nil {
		return err
	}
	return s.Sessions.Merge(ctx, tx, survivor, absorbed, readings)
}

func eventView(ctx context.Context, q store.Querier, eventID string) (record.Record, error) {
	snapshot, err := eventsdb.Load(ctx, q, eventID)
	if err != nil {
		return nil, err
	}
	milestones, err := eventsdb.UntoldMilestones(ctx, q, eventID)
	if err != nil {
		return nil, err
	}
	return eventdom.EventView(snapshot, eventdom.Derived{UntoldMilestones: milestones}), nil
}
