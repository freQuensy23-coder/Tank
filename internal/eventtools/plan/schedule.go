package plan

import (
	"context"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
)

const (
	MinEveryMinutes = 20

	NotDeliveredText = "A wake-up can be armed only after the first card of this event is delivered to Telegram: " +
		"publish the card first, then arm wake-ups in the RESEARCH turn that follows it"
)

func (s *Set) delivered(ctx context.Context, tx store.Tx, eventID string) error {
	if s.replay {
		return nil
	}
	card, err := telegramdb.ThreadCard(ctx, tx, eventID)
	if err == nil && card == nil {
		return fault.Value(NotDeliveredText)
	}
	return err
}

func (s *Set) setWakeSchedule(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, args record.Record, _ any,
) (any, error) {
	snapshot, err := eventsdb.Load(ctx, tx, call.EventID)
	if err != nil {
		return nil, err
	}
	now := s.Clock.Now()
	var live *rows.Watch
	if i := slices.IndexFunc(snapshot.Watches, func(w rows.Watch) bool {
		return w.Kind == rows.WatchSchedule && w.Status == rows.WatchArmed
	}); i >= 0 {
		live = &snapshot.Watches[i]
	}
	if record.Str(args, "action") == "OFF" {
		if live == nil {
			return record.Record{"accepted": false, "reason": "NO_SCHEDULE"}, nil
		}
		return record.Record{"accepted": true, "status": string(rows.WatchCancelled)}, cancel(ctx, tx, live.WatchID, now)
	}
	asked, err := schedule(snapshot.Event, args, now)
	if err != nil {
		return nil, err
	}
	if err := s.delivered(ctx, tx, call.EventID); err != nil {
		return nil, err
	}
	answer := record.Record{"accepted": true}
	if live != nil {
		if err := cancel(ctx, tx, live.WatchID, now); err != nil {
			return nil, err
		}
		answer["replaced_previous"] = true
	}
	asked.WatchID = s.IDs.NewID(rows.PrefixWatch)
	if err := eventsdb.AddWatch(ctx, tx, asked); err != nil {
		return nil, err
	}
	answer["schedule"] = eventdom.WatchView(asked)
	return answer, nil
}

func cancel(ctx context.Context, tx store.Tx, watchID string, now time.Time) error {
	if _, err := eventsdb.SetWatch(ctx, tx, watchID, []rows.WatchStatus{rows.WatchArmed}, rows.WatchCancelled, now); err != nil {
		return err
	}
	return agentdb.DropWaitingKeys(ctx, tx, contracts.KeyScheduleWakes(watchID))
}

func schedule(event rows.Event, args record.Record, now time.Time) (rows.Watch, error) {
	watch := armed(event, args, now)
	if event.Lifecycle != rows.LifecycleOpen {
		return watch, fault.Value("Cannot set a wake schedule for a terminal event")
	}
	question := pytext.Strip(record.Str(args, "question"))
	every, given := record.Int(args, "every_minutes")
	if question == "" || !given {
		return watch, fault.Value("SET requires every_minutes and question")
	}
	if every < MinEveryMinutes {
		return watch, fault.Value("every_minutes must be at least %d", MinEveryMinutes)
	}
	step := time.Duration(every) * time.Minute
	due := now.Add(step)
	if !due.Before(watch.ExpiresAt) {
		return watch, fault.Value("every_minutes must be shorter than the lifetime of the schedule")
	}
	interval := int32(every)
	watch.Kind, watch.Text, watch.DueAt, watch.EveryMin = rows.WatchSchedule, store.CleanText(question), &due, &interval
	return watch, nil
}
