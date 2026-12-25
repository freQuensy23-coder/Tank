package write

import (
	"context"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

func (s *Set) publishResearch(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, args record.Record, _ any,
) (any, error) {
	event, err := eventsdb.Get(ctx, tx, call.EventID)
	if err != nil {
		return nil, err
	}
	if event == nil {
		return nil, eventsdb.ErrNotFound
	}
	before, err := s.Cards.ShownClass(ctx, tx, call.EventID)
	if err != nil {
		return nil, err
	}
	if before == nil {
		before = event.Class
	}
	args["class_before"] = levelName(before)
	parts, err := s.Sessions.PublishReport(ctx, tx, call, args)
	if err != nil {
		return nil, err
	}
	if event.Lifecycle != rows.LifecycleMerged {
		now := s.Clock.Now()
		saved, feeds := s.graded(*event, rows.ClassNamed(record.Str(args, "class")), now)
		if err := eventsdb.Save(ctx, tx, saved); err != nil {
			return nil, err
		}
		if len(feeds) > 0 {
			if err := newsdb.RaiseFast(ctx, tx, feeds, now.Add(fastWindow)); err != nil {
				return nil, err
			}
		}
	}
	return record.Record{"published": true, "parts": int64(parts), "delivery_status": "QUEUED"},
		s.OpsCards.Event(ctx, tx, call.EventID)
}
