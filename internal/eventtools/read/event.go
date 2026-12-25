package read

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const observedTimes = `SELECT item_id, observed_at FROM tank.items WHERE item_id = ANY(@ids::text[])`

func getEvent(ctx context.Context, tx store.Tx, _ contracts.ToolCall, args record.Record, _ any) (any, error) {
	found, err := eventsdb.Load(ctx, tx, record.Str(args, "event_id"))
	if err != nil {
		return nil, err
	}
	var derived eventdom.Derived
	if derived.UntoldMilestones, err = eventsdb.UntoldMilestones(ctx, tx, found.Event.EventID); err != nil {
		return nil, err
	}
	observed, err := observedAt(ctx, tx, found.Readings)
	if err != nil {
		return nil, err
	}
	return eventResult(found, derived, observed), nil
}

func observedAt(ctx context.Context, q store.Querier, readings []rows.Reading) (map[string]time.Time, error) {
	ids := make([]string, len(readings))
	for i, reading := range readings {
		ids[i] = reading.ItemID
	}
	type observation struct {
		ItemID     string
		ObservedAt time.Time
	}
	found, err := store.Collect[observation](ctx, q, observedTimes, pgx.NamedArgs{"ids": ids})
	times := make(map[string]time.Time, len(found))
	for _, item := range found {
		times[item.ItemID] = item.ObservedAt
	}
	return times, err
}

func eventResult(s eventsdb.Snapshot, d eventdom.Derived, observed map[string]time.Time) record.Record {
	observations, claims := []any{}, []any{}
	for _, reading := range eventdom.Readings(s) {
		view := eventdom.ReadingView(reading)
		if at, known := observed[reading.ItemID]; known {
			view["observed_at"] = timeprec.ISO(at)
		}
		observations = append(observations, view)
		for _, fact := range reading.Facts {
			if !eventdom.IsOutcome(fact) {
				claims = append(claims, eventdom.FactView(s.Event.EventID, reading.ReadingID, fact))
			}
		}
	}
	return record.Record{
		"event": eventdom.EventView(s, d), "event_observations": observations, "claims": claims,
		"state_changes": eventdom.StageChangeViews(s),
	}
}
