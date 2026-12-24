package write

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	milestoneWindow = 2 * time.Hour
	voteSource      = "S24"
	voteEnds        = "Snapshot vote ends"
	undeclared      = "CALLER_DID_NOT_DECLARE_DUE_PRECISION"

	clearRejection = `UPDATE tank.items SET outcome = NULL
WHERE item_id = @id AND status = 'DONE' AND starts_with(outcome, @prefix)`
)

func extractionFields() []string {
	return []string{
		"certainty", "certainty_reason", "checked_sources", "claims", "entities", "event_time", "freshness", "is_event",
		"item_id", "next_milestone", "public_at", "statement", "token_ids",
	}
}

func certainties() []string { return []string{"LOW", "MEDIUM", "HIGH"} }

type newEvent struct {
	event     rows.Event
	reading   rows.Reading
	milestone *rows.Watch
	claims    []any
}

func (s *Set) recordEvent(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, args record.Record, _ any,
) (any, error) {
	if err := checkExtraction(args); err != nil {
		return nil, err
	}
	item, err := itemOf(ctx, tx, record.Str(args, "item_id"))
	if err != nil {
		return nil, err
	}
	found, err := s.extracted(args, item, s.Clock.Now())
	if err != nil {
		return nil, err
	}
	if found == nil {
		outcome := newsdb.OutcomeNoEventPrefix + record.Str(args, "no_event_reason")
		if _, err := newsdb.Finish(ctx, tx, item.ItemID, rows.ItemDone, outcome); err != nil {
			return nil, err
		}
		return record.Record{"is_event": false}, s.OpsCards.Items(ctx, tx, item.ItemID)
	}
	eventID := found.event.EventID
	if err := eventsdb.Insert(ctx, tx, found.event); err != nil {
		return nil, err
	}
	if err := eventsdb.AddReading(ctx, tx, found.reading); err != nil {
		return nil, err
	}
	if err := s.Sessions.BindEvent(ctx, tx, call.SessionID, eventID); err != nil {
		return nil, err
	}
	if err := finishItem(ctx, tx, item.ItemID); err != nil {
		return nil, err
	}
	if found.milestone != nil {
		if err := eventsdb.AddWatch(ctx, tx, *found.milestone); err != nil {
			return nil, err
		}
	}
	return record.Record{"event_id": eventID, "accepted_claims": found.claims, "dropped_claims": []any{}},
		s.OpsCards.Event(ctx, tx, eventID)
}

func checkExtraction(args record.Record) error {
	missing := slices.DeleteFunc(extractionFields(), func(field string) bool {
		_, given := args[field]
		return given
	})
	if len(missing) > 0 {
		return fault.Value("Missing extraction fields: %s", strings.Join(missing, ","))
	}
	return nil
}

func (s *Set) extracted(args record.Record, item rows.Item, now time.Time) (*newEvent, error) {
	public, err := readPublic(args)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(certainties(), record.Str(args, "certainty")) || record.Str(args, "certainty_reason") == "" {
		return nil, fault.Value("certainty and reason required")
	}
	if isEvent, _ := record.Bool(args, "is_event"); !isEvent {
		return nil, nil
	}
	entities, tokens, err := s.identities(args)
	if err != nil {
		return nil, err
	}
	next := record.Map(args, "next_milestone")
	if len(next) > 0 && !s.registry.source(record.Str(next, "source_id")) {
		return nil, fault.Value("next_milestone.source_id must be a registered source_id")
	}
	eventID, readingID := s.IDs.NewID(rows.PrefixEvent), s.IDs.NewID(rows.PrefixReading)
	claims, err := acceptClaims(records(args, "claims"), item.ItemID, eventID, readingID, nil)
	if err != nil {
		return nil, err
	}
	happened, err := readEventTime(args)
	if err != nil {
		return nil, err
	}
	event := eventdom.WithTokens(rows.Event{
		EventID: eventID, Statement: record.Str(args, "statement"), Entities: entities, Lifecycle: rows.LifecycleOpen,
		Stage: eventdom.Stages()[0], Certainty: record.Str(args, "certainty"),
		CertaintyReason: record.StrPtr(args, "certainty_reason"), Freshness: record.StrPtr(args, "freshness"),
		EventTime: happened, PublicAt: public.at, PublicPrecision: public.precision, KnownAt: item.ObservedAt,
		LastNewsAt: now, Reviews: []rows.Review{},
	}, tokens)
	reading := rows.Reading{
		ReadingID: readingID, EventID: eventID, ItemID: item.ItemID, Link: rows.LinkOrigin, PublicAt: public.at,
		PublicPrecision: public.precision, Freshness: event.Freshness, Facts: claims.facts, CreatedAt: now,
		PublicBasis: basisText(public.basis, record.Strings(args, "checked_sources"), claims.facts,
			timingConfidence(args, *public.precision)),
	}
	event, err = eventdom.ApplyReadingWith(event, &reading, s.thesis(claims, nil))
	if err != nil {
		return nil, err
	}
	milestone, err := s.firstMilestone(eventID, item, next, len(claims.facts) > 0, now)
	if err != nil {
		return nil, err
	}
	return &newEvent{event: event, reading: reading, milestone: milestone, claims: claims.shown}, nil
}

func (s *Set) identities(args record.Record) ([]rows.Entity, []string, error) {
	given := records(args, "entities")
	words := []string{record.Str(args, "statement")}
	for _, entity := range given {
		if name := record.StrPtr(entity, "name"); name != nil {
			words = append(words, *name)
		}
	}
	names := record.Strings(args, "token_names")
	about := strings.Join(append(words, names...), " ")
	entities := make([]rows.Entity, len(given))
	for i, entity := range given {
		id, err := s.Identity.EntityIdentity(record.StrPtr(entity, "entity_id"), record.StrPtr(entity, "name"), about)
		if err != nil {
			return nil, nil, err
		}
		entities[i] = rows.Entity{EntityID: id, Role: record.Str(entity, "role")}
	}
	tokens, err := s.Identity.TokenIdentities(record.Strings(args, "token_ids"), names, about)
	return entities, tokens, err
}

func (s *Set) thesis(claims accepted, known []rows.Fact) eventdom.Thesis {
	return eventdom.Thesis{Approvals: claims.approvals, Known: known, Registered: s.registry.tokens()}
}

func (s *Set) firstMilestone(
	eventID string, item rows.Item, next record.Record, claimed bool, now time.Time,
) (*rows.Watch, error) {
	name, source, dated, field := record.Str(next, "kind"), record.Str(next, "source_id"), next, "due_at"
	if claimed && item.SourceID == voteSource && record.Truthy(item.Meta["end"]) {
		name, source, dated, field = voteEnds, voteSource, item.Meta, "end"
	} else if name == "" || source == "" || !record.Truthy(next["due_at"]) {
		return nil, nil
	}
	due, err := timeprec.Propagate(dated, field, timeprec.PropagateOptions{MissingReason: undeclared})
	if err != nil {
		return nil, err
	}
	expires := due.Time()
	if now.After(expires) {
		expires = now
	}
	return &rows.Watch{
		WatchID: s.IDs.NewID(rows.PrefixWatch), EventID: eventID, Kind: rows.WatchMilestone,
		Origin: eventdom.OriginAnalyst, Text: store.CleanText(name), SourceID: &source, DueAt: due.Value,
		ExpiresAt: expires.Add(milestoneWindow), Status: rows.WatchArmed, CreatedAt: now,
	}, nil
}

func itemOf(ctx context.Context, q store.Querier, itemID string) (rows.Item, error) {
	item, err := newsdb.Get(ctx, q, itemID)
	if err != nil {
		return rows.Item{}, err
	}
	if item == nil {
		return rows.Item{}, fault.Value("Missing ingest.source_items: %s", itemID)
	}
	return *item, nil
}

func finishItem(ctx context.Context, tx store.Tx, itemID string) error {
	if _, err := newsdb.Finish(ctx, tx, itemID, rows.ItemDone, ""); err != nil {
		return err
	}
	_, err := store.Affected(ctx, tx, clearRejection,
		pgx.NamedArgs{"id": itemID, "prefix": newsdb.OutcomeNoEventPrefix})
	return err
}
