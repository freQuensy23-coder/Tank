package compute

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const expiredCalls = `SELECT call_id, closed_at FROM tank.calls
WHERE event_id = @event_id AND token_id = @token_id AND closed_by = 'EXPIRED' ORDER BY call_id COLLATE "C"`

type expiredCall struct {
	CallID   string
	ClosedAt time.Time
}

func (s *Set) expired(ctx context.Context, q store.Querier, on subject) ([]expiredCall, error) {
	eventID := on.snapshot.Event.EventID
	closed, err := store.Collect[expiredCall](ctx, q, expiredCalls, pgx.NamedArgs{"event_id": eventID, "token_id": on.token})
	if err != nil || len(closed) == 0 {
		return nil, err
	}
	untold, err := eventsdb.UntoldExpiredCalls(ctx, q, eventID)
	if err != nil {
		return nil, err
	}
	if len(untold) > 0 {
		closed = slices.DeleteFunc(closed, func(call expiredCall) bool {
			return !slices.ContainsFunc(untold, func(other rows.Call) bool { return other.CallID == call.CallID })
		})
	}
	if len(closed) == 0 || newsAfter(on.snapshot.Readings, closed) {
		return nil, nil
	}
	return closed, nil
}

func newsAfter(readings []rows.Reading, closed []expiredCall) bool {
	latest := slices.MaxFunc(closed, func(a, b expiredCall) int { return a.ClosedAt.Compare(b.ClosedAt) }).ClosedAt
	return slices.ContainsFunc(readings, func(reading rows.Reading) bool {
		material := reading.Link == rows.LinkStateUpdate || reading.Link == rows.LinkDenial ||
			reading.Link == rows.LinkContradiction
		return material && len(reading.Facts) > 0 && reading.CreatedAt.After(latest)
	})
}

func (s *Set) freeze(
	ctx context.Context, q store.Querier, on subject, expired []expiredCall,
) (rows.Analysis, record.Record, error) {
	decided, err := eventsdb.NewestDecision(ctx, q, on.snapshot.Event.EventID, on.token)
	if err != nil {
		return rows.Analysis{}, nil, err
	}
	if decided == nil {
		return rows.Analysis{}, nil, fault.Value("Expired call requires its frozen decision")
	}
	ids := make([]any, len(expired))
	for i, call := range expired {
		ids[i] = call.CallID
	}
	decision := record.CloneRecord(decided.Decision)
	previous := decision["dec_id"]
	if decided.Action != nil {
		decision["action"] = *decided.Action
	}
	timeprec.CollectionClock(on.now).Into(decision, "cutoff")
	decision["dec_id"], decision["previous_decision_id"] = s.IDs.NewID(decisionID), previous
	decision["tracking_ended"], decision["actionable"] = true, false
	decision["conditions"], decision["expired_call_ids"] = []any{}, ids
	addProvenance(decision, on.provenance)
	return *decided, decision, nil
}

func (s *Set) reconcile(ctx context.Context, tx store.Tx, on subject, decision record.Record, open *rows.Call) error {
	used := make([]string, len(on.fired))
	for i, watch := range on.fired {
		used[i] = watch.WatchID
	}
	if err := eventsdb.ConsumeWatches(ctx, tx, used, on.now); err != nil {
		return err
	}
	expires := on.now.Add(callLife)
	if open != nil && open.OpenedAt.Add(callLife).Before(expires) {
		expires = open.OpenedAt.Add(callLife)
	}
	asked := proposed(decision, on.token, expires)
	existing := ofToken(on.snapshot.Watches, on.token)
	plan := eventdom.Reconcile(asked, existing, on.now)
	kept := slices.DeleteFunc(slices.Clone(existing), func(watch rows.Watch) bool {
		return !slices.Contains(plan.Keep, watch.WatchID)
	})
	for _, id := range plan.Cancel {
		if _, err := eventsdb.SetWatch(
			ctx, tx, id, []rows.WatchStatus{rows.WatchArmed}, rows.WatchCancelled, on.now,
		); err != nil {
			return err
		}
	}
	for _, watch := range plan.Add {
		watch.WatchID, watch.EventID = s.IDs.NewID(rows.PrefixWatch), on.snapshot.Event.EventID
		if err := eventsdb.AddWatch(ctx, tx, watch); err != nil {
			return err
		}
		kept = append(kept, watch)
	}
	showConditions(decision, inOrder(asked, kept))
	return nil
}

func proposed(decision record.Record, token string, expires time.Time) []eventdom.Condition {
	var asked []eventdom.Condition
	for _, value := range record.List(decision, "conditions") {
		if condition, ok := value.(record.Record); ok {
			asked = append(asked, eventdom.Condition{
				TokenID: token, Role: record.Str(condition, "role"), Text: record.Str(condition, "human_text"),
				Expr: record.Map(condition, "expr"), ExpiresAt: expires,
			})
		}
	}
	return asked
}

func inOrder(asked []eventdom.Condition, kept []rows.Watch) []rows.Watch {
	var ordered []rows.Watch
	for _, condition := range asked {
		same := func(watch rows.Watch) bool { return eventdom.SameCondition(watch, condition) }
		if at := slices.IndexFunc(kept, same); at >= 0 && !slices.ContainsFunc(ordered, same) {
			ordered = append(ordered, kept[at])
		}
	}
	return ordered
}

func showConditions(decision record.Record, watches []rows.Watch) {
	views, ids := []any{}, []any{}
	byRole := map[string][]any{"UPGRADE": {}, "DOWNGRADE": {}}
	for _, watch := range watches {
		views, ids = append(views, eventdom.WatchView(watch)), append(ids, watch.WatchID)
		if watch.Role != nil {
			byRole[*watch.Role] = append(byRole[*watch.Role], watch.WatchID)
		}
	}
	decision["conditions"], decision["conditions_shown"] = views, ids[:min(2, len(ids))]
	if outlook := record.Map(decision, "outlook"); outlook != nil {
		outlook["conditions"] = record.Record{"upgrade": byRole["UPGRADE"], "downgrade": byRole["DOWNGRADE"]}
	}
}
