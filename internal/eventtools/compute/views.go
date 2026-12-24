package compute

import (
	"context"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func AssessmentView(e rows.Event, tool string) (record.Record, error) {
	if e.Assessment == nil || e.Class == nil {
		return nil, fault.Value("%s needs set_assessment for this event first", tool)
	}
	return record.Record{
		"event_id": e.EventID, "dims": e.Assessment.Dims, "class": string(*e.Class),
		"class_reasons": e.Assessment.ClassReasons, "impact_horizon": e.Assessment.Horizon,
		"cutoff": e.Assessment.AssessedAt,
	}, nil
}

func WithPrecision(view record.Record, e rows.Event) record.Record {
	view["known_to_us_at_prec"], view["public_at_prec"] = timeprec.CollectionOnly, nil
	if e.PublicPrecision == nil {
		return view
	}
	switch *e.PublicPrecision {
	case rows.PrecisionExact:
		view["public_at_prec"] = timeprec.Exact
	case rows.PrecisionHour:
		view["public_at_prec"] = "BUCKET(1h)"
	case rows.PrecisionDay:
		view["public_at_prec"] = "BUCKET(1d)"
	}
	return view
}

func TruthView(a rows.Analysis) record.Record {
	view := record.CloneRecord(a.Truth)
	if view == nil {
		view = record.Record{}
	}
	if view["cutoff"] == nil {
		view["cutoff"] = timeprec.ISO(a.Cutoff)
	}
	view["mta_id"], view["event_id"], view["token_id"] = a.AnalysisID, a.EventID, a.TokenID
	return view
}

func EdgeView(eventID string, edge record.Record) record.Record {
	view := record.CloneRecord(edge)
	delete(view, "current")
	view["event_id"] = eventID
	return view
}

func ContradictionViews(s eventsdb.Snapshot) []any {
	views := []any{}
	for _, reading := range eventdom.Readings(s) {
		views = append(views, eventdom.ContradictionViews(reading, reading.Contradictions)...)
	}
	return views
}

func ManagedTokens(ctx context.Context, q store.Querier, eventID string) (map[string]bool, error) {
	managed := map[string]bool{}
	open, err := eventsdb.OpenCalls(ctx, q, eventID)
	if err != nil {
		return nil, err
	}
	untold, err := eventsdb.UntoldExpiredCalls(ctx, q, eventID)
	if err != nil {
		return nil, err
	}
	for _, call := range append(open, untold...) {
		managed[call.TokenID] = true
	}
	cards, err := eventsdb.Cards(ctx, q, eventID)
	if err != nil {
		return nil, err
	}
	for _, card := range cards {
		if card.Kind != rows.CardFull {
			continue
		}
		for _, token := range card.TokenIDs {
			managed[token] = true
		}
		break
	}
	return managed, nil
}
