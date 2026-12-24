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
	if derived.UntoldCalls, err = eventsdb.UntoldExpiredCalls(ctx, tx, found.Event.EventID); err != nil {
		return nil, err
	}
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
	result := record.Record{
		"event": eventdom.EventView(s, d), "event_observations": observations, "claims": claims,
		"state_changes": eventdom.StageChangeViews(s), "ems_assessments": assessmentViews(s.Event),
		"beneficiary_maps": []any{}, "beneficiary_edges": []any{},
	}
	if b := s.Event.Beneficiaries; b != nil {
		result["beneficiary_maps"] = []any{mapView(s.Event.EventID, *b)}
		result["beneficiary_edges"] = edgeViews(s.Event.EventID, b.Edges)
	}
	return result
}

func assessmentViews(e rows.Event) []any {
	if e.Assessment == nil {
		return []any{}
	}
	view := record.Record{
		"event_id": e.EventID, "dims": e.Assessment.Dims, "class": nil, "class_reasons": e.Assessment.ClassReasons,
		"impact_horizon": e.Assessment.Horizon, "cutoff": e.Assessment.AssessedAt,
	}
	if len(e.Assessment.Magnitude) > 0 {
		view["magnitude_basis"] = e.Assessment.Magnitude
	}
	if e.Class != nil {
		view["class"] = string(*e.Class)
	}
	return []any{view}
}

func mapView(eventID string, b rows.Beneficiaries) record.Record {
	layers := record.Record{}
	for name, layer := range b.Layers {
		note := ""
		if layer.Note != nil {
			note = *layer.Note
		}
		layers[name] = record.Record{"status": layer.Status, "edges": layer.Edges, "note": note}
	}
	view := record.Record{
		"event_id": eventID, "cutoff": b.MappedAt, "layers": layers, "analysis_set": b.AnalysisSet,
		"no_credible_secondary_reason": b.NoCredibleSecondaryReason,
	}
	if b.LeastRepriced != nil {
		view["least_repriced_edge"] = b.LeastRepriced.EdgeID
		view["least_repriced_reason"] = b.LeastRepriced.Reason
	}
	return view
}

func edgeViews(eventID string, edges []record.Record) []any {
	views := []any{}
	for _, edge := range edges {
		if !eventdom.IsCurrent(edge) {
			continue
		}
		view := record.CloneRecord(edge)
		delete(view, "current")
		view["event_id"] = eventID
		views = append(views, view)
	}
	return views
}
