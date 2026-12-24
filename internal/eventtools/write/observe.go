package write

import (
	"context"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

const (
	earlyProof = 5 * time.Minute
	webSource  = "WEB"
	searchHit  = "SEARCH_RESULT"
)

func observationLinks() []rows.EvidenceLink {
	return []rows.EvidenceLink{rows.LinkCorroboration, rows.LinkStateUpdate, rows.LinkContradiction, rows.LinkDenial}
}

type observation struct {
	event   rows.Event
	reading rows.Reading
	reached *outcome
	claims  []any
}

func (s *Set) addObservation(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, args record.Record, _ any,
) (any, error) {
	snapshot, err := eventsdb.Load(ctx, tx, call.EventID)
	if err != nil {
		return nil, err
	}
	item, err := itemOf(ctx, tx, record.Str(args, "item_id"))
	if err != nil {
		return nil, err
	}
	now := s.Clock.Now()
	found, err := s.observed(snapshot, item, args, now)
	if err != nil {
		return nil, err
	}
	if err := eventsdb.AddReading(ctx, tx, found.reading); err != nil {
		return nil, err
	}
	if err := eventsdb.Save(ctx, tx, found.event); err != nil {
		return nil, err
	}
	if err := newsdb.Accept(ctx, tx, item.ItemID); err != nil {
		return nil, err
	}
	if found.reached != nil {
		live := []rows.WatchStatus{rows.WatchArmed, rows.WatchFired}
		if _, err := eventsdb.SetWatch(ctx, tx, found.reached.watchID, live, rows.WatchConfirmed, now); err != nil {
			return nil, err
		}
	}
	return found.view(), s.OpsCards.Event(ctx, tx, call.EventID)
}

func (o observation) view() record.Record {
	return record.Record{
		"event_state": o.event.Stage, "accepted_claims": o.claims, "dropped_claims": []any{},
		"contradictions": eventdom.ContradictionViews(o.reading, eventdom.LinkContradictions(o.reading)),
		"link_type":      string(o.reading.Link),
	}
}

func (s *Set) observed(
	snapshot eventsdb.Snapshot, item rows.Item, args record.Record, now time.Time,
) (observation, error) {
	link := rows.EvidenceLink(record.Str(args, "link"))
	if !slices.Contains(observationLinks(), link) {
		return observation{}, fault.Value("Invalid observation link")
	}
	_, dated := args["public_at"]
	if _, graded := args["freshness"]; !dated || !graded {
		return observation{}, fault.Value("V7 observation public_at and freshness required")
	}
	public, err := readPublic(args)
	if err != nil {
		return observation{}, err
	}
	eventID, readingID, known := snapshot.Event.EventID, s.IDs.NewID(rows.PrefixReading), eventdom.Claims(snapshot)
	claims, err := acceptClaims(records(args, "claims"), item.ItemID, eventID, readingID, known)
	if err != nil {
		return observation{}, err
	}
	event, err := judged(snapshot.Event, args)
	if err != nil {
		return observation{}, err
	}
	reading := rows.Reading{
		ReadingID: readingID, EventID: eventID, ItemID: item.ItemID, Link: link, PublicAt: public.at,
		PublicPrecision: public.precision, Freshness: record.StrPtr(args, "freshness"), Facts: claims.facts,
		CreatedAt:   now,
		PublicBasis: basisText(public.basis, nil, claims.facts, record.Str(args, "timing_confidence")),
	}
	event, err = eventdom.ApplyReadingWith(event, &reading, s.thesis(claims, known))
	if err != nil {
		return observation{}, err
	}
	reached := s.registry.reached(eventdom.LiveMilestones(snapshot), item, proof{
		claims: claims.facts, denied: link == rows.LinkDenial, moved: reading.StageAfter != nil, stage: event.Stage,
		explicit: record.Map(args, "milestone_outcome"),
	})
	if reached != nil {
		reached.fact.ID = eventdom.FactID(readingID, len(reading.Facts)+1)
		reading.Facts = append(slices.Clone(reading.Facts), reached.fact)
	}
	return observation{event: event, reading: reading, reached: reached, claims: claims.shown}, nil
}

func judged(event rows.Event, args record.Record) (rows.Event, error) {
	given, reassessed := args["certainty"]
	if !reassessed {
		return event, nil
	}
	certainty, _ := given.(string)
	if !slices.Contains(certainties(), certainty) {
		return event, fault.Value("Invalid certainty")
	}
	event.Certainty = certainty
	if _, explained := args["certainty_reason"]; explained {
		event.CertaintyReason = record.StrPtr(args, "certainty_reason")
	}
	return event, nil
}

type proof struct {
	claims        []rows.Fact
	denied, moved bool
	stage         string
	explicit      record.Record
}

type outcome struct {
	watchID string
	fact    rows.Fact
}

func (r registry) reached(live []rows.Watch, item rows.Item, p proof) *outcome {
	quotes, verified := []rows.Citation{}, false
	for _, claim := range p.claims {
		if claim.Verified {
			verified = true
			quotes = append(quotes, claim.Evidence...)
		}
	}
	if !verified || !p.moved && !p.denied && len(p.explicit) == 0 {
		return nil
	}
	result := p.stage
	if p.denied {
		result = "Official denial"
	}
	if len(p.explicit) > 0 {
		result = record.Str(p.explicit, "outcome")
		quotes = []rows.Citation{{ItemID: item.ItemID, Quote: record.Str(p.explicit, "quote")}}
	}
	for _, watch := range live {
		if r.speaksFor(item, watch) && !item.ObservedAt.Before(watch.DueAt.Add(-earlyProof)) {
			return &outcome{watchID: watch.WatchID, fact: eventdom.NewMilestoneFact(watch, result, quotes)}
		}
	}
	return nil
}

func (r registry) speaksFor(item rows.Item, watch rows.Watch) bool {
	if watch.SourceID == nil {
		return false
	}
	if item.SourceID != webSource || record.Str(item.Meta, "evidence_kind") == searchHit {
		return item.SourceID == *watch.SourceID
	}
	address := ""
	if item.URL != nil {
		address = *item.URL
	}
	return slices.Contains(r.hosts[*watch.SourceID], hostOf(address))
}
