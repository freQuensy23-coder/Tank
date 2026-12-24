package plan

import (
	"context"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	milestoneWindow = 2 * time.Hour
	undeclared      = "CALLER_DID_NOT_DECLARE_DUE_PRECISION"
)

func (s *Set) scheduleMilestone(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, args record.Record, _ any,
) (any, error) {
	due, err := timeprec.Propagate(args, "due_at", timeprec.PropagateOptions{MissingReason: undeclared})
	if err != nil {
		return nil, err
	}
	err = s.Schedule(ctx, tx, call.EventID, record.Str(args, "milestone"), due.Time(), record.Str(args, "source_id"))
	if err != nil {
		return nil, err
	}
	return record.Record{}, nil
}

func (s *Set) Schedule(
	ctx context.Context, tx store.Tx, eventID, name string, due time.Time, sourceID string,
) error {
	if !s.sources[sourceID] {
		return fault.Value("Milestone source_id must be a registered source")
	}
	snapshot, err := eventsdb.Load(ctx, tx, eventID)
	if err != nil {
		return err
	}
	now := s.Clock.Now()
	added := rows.Watch{
		EventID: eventID, Kind: rows.WatchMilestone, Origin: eventdom.OriginAnalyst, Text: store.CleanText(name), SourceID: &sourceID, DueAt: &due,
		ExpiresAt: later(due, now).Add(milestoneWindow), Status: rows.WatchArmed, CreatedAt: now,
	}
	for _, watch := range snapshot.Watches {
		if handled(watch, added) {
			return nil
		}
	}
	live := []rows.WatchStatus{rows.WatchArmed, rows.WatchFired}
	for _, watch := range eventdom.LiveMilestones(snapshot) {
		if !eventdom.SameMilestone(watch.Text, added.Text) {
			continue
		}
		if _, err := eventsdb.SetWatch(ctx, tx, watch.WatchID, live, rows.WatchCancelled, now); err != nil {
			return err
		}
	}
	added.WatchID = s.IDs.NewID(rows.PrefixWatch)
	return eventsdb.AddWatch(ctx, tx, added)
}

func handled(known, asked rows.Watch) bool {
	if known.Kind != rows.WatchMilestone || !eventdom.SameMilestone(known.Text, asked.Text) || !known.DueAt.Equal(*asked.DueAt) ||
		known.SourceID == nil || *known.SourceID != *asked.SourceID {
		return false
	}
	switch known.Status {
	case rows.WatchArmed, rows.WatchFired, rows.WatchExpired:
		return true
	case rows.WatchConfirmed:
		return known.FiredAt != nil
	}
	return false
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
