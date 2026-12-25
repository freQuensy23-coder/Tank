package write

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	noEvent     = "NO_EVENT"
	sameAs      = "same_as"
	mergedNews  = "SAME_AS_OPEN_EVENT"
	resolved    = "MILESTONE_RESOLVED"
	factClaim   = "FACT"
	stageClaim  = "STATE"
	noDirection = "NONE"
)

var links = map[string]rows.EvidenceLink{
	"NEW_FACT": rows.LinkStateUpdate, "SAME_FACT": rows.LinkCorroboration, "CONTRADICTION": rows.LinkContradiction,
	"DENIAL": rows.LinkDenial, resolved: rows.LinkStateUpdate,
}

var explanations = map[string]string{
	"QUEUED": "The card is on its way to the reader. The deep research starts in a later turn of this session " +
		"once the card is delivered: end this turn now.",
	"UPDATE_QUEUED":     "A short update card is on its way to the reader.",
	"QUEUED_RATE_LIMIT": "A short update card is queued; it leaves at delivery_not_before, because updates have a minimum interval.",
	"ALREADY_QUEUED":    "A card that says this is already queued.",
	"LOW_CLASS":         "No card: the class is LOW.",
	"NO_LEAD": "No card: a MATERIAL event gets one only with a concrete lead worth digging into, and none was given. " +
		"This is a valid end; do not invent a lead.",
	"STALE":              "No card: this was known before and the source adds nothing new.",
	"NO_MATERIAL_CHANGE": "No update card: nothing changed that matters for the reader.",
	"INVALIDATED":        "No card: the event was officially denied, and the reader has no card to correct.",
	mergedNews:           "The source was added to the open event, whose own session decides what changes. End this turn now.",
}

type reported struct {
	call      contracts.ToolCall
	args      record.Record
	now       time.Time
	item      rows.Item
	incoming  bool
	sources   []source
	public    publicTime
	freshness string
	link      rows.EvidenceLink
	class     rows.EventClass
	entities  []rows.Entity
	tokens    []string
}

type outcome struct {
	event   rows.Event
	reading rows.Reading
	proven  bool
	reached *milestone
	next    *rows.Watch
	feeds   []string
}

func (s *Set) reportEvent(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, args record.Record, _ any,
) (any, error) {
	if record.Str(args, "outcome") == noEvent {
		return s.reject(ctx, tx, args)
	}
	given, err := s.read(ctx, tx, call, args)
	if err != nil {
		return nil, err
	}
	target := record.Str(args, sameAs)
	if call.EventID == "" && target == "" {
		twins, err := unseenTwins(ctx, tx, given)
		if err != nil {
			return nil, err
		}
		if len(twins) > 0 {
			return possiblyTheSame(twins), nil
		}
	}
	var found outcome
	if call.EventID == "" {
		found, err = s.begin(ctx, tx, given)
	} else {
		found, err = s.develop(ctx, tx, given)
	}
	if err != nil {
		return nil, err
	}
	if err := newsdb.Accept(ctx, tx, given.item.ItemID); err != nil {
		return nil, err
	}
	if target != "" {
		if err := s.merge(ctx, tx, found.event.EventID, target, call.EventID != ""); err != nil {
			return nil, err
		}
		return found.view(contracts.CardVerdict{Reason: mergedNews}), s.OpsCards.Event(ctx, tx, target)
	}
	if len(found.feeds) > 0 {
		if err := newsdb.RaiseFast(ctx, tx, found.feeds, given.now.Add(fastWindow)); err != nil {
			return nil, err
		}
	}
	call.EventID = found.event.EventID
	verdict, err := s.Cards.Announce(ctx, tx, call, s.news(given, found))
	if err != nil {
		return nil, err
	}
	if verdict.Published && found.event.Lifecycle == rows.LifecycleClosed {
		found.event.Lifecycle, found.event.LastNewsAt = rows.LifecycleOpen, given.now
		if err := eventsdb.Save(ctx, tx, found.event); err != nil {
			return nil, err
		}
	}
	return found.view(verdict), s.OpsCards.Event(ctx, tx, call.EventID)
}

func (s *Set) reject(ctx context.Context, tx store.Tx, args record.Record) (any, error) {
	itemID, reason := record.Str(args, "item_id"), pytext.Strip(record.Str(args, "no_event_reason"))
	if itemID == "" {
		return nil, fault.Value("NO_EVENT rejects the incoming source; this turn has none, so there is nothing to report")
	}
	if reason == "" {
		return nil, fault.Value("NO_EVENT requires no_event_reason")
	}
	if err := newsdb.Reject(ctx, tx, itemID, newsdb.OutcomeNoEventPrefix+reason); err != nil {
		return nil, err
	}
	return record.Record{"recorded": false}, s.OpsCards.Items(ctx, tx, itemID)
}

func needed() []string {
	return []string{
		"certainty", "class", "entities", "known_before", "sources", "token_ids", "what_happened",
		"why_it_matters",
	}
}

func (s *Set) read(ctx context.Context, q store.Querier, call contracts.ToolCall, args record.Record) (g reported, err error) {
	missing := slices.DeleteFunc(needed(), func(field string) bool { return args[field] != nil })
	if len(missing) > 0 {
		return g, fault.Value("EVENT requires %s", strings.Join(missing, ", "))
	}
	g = reported{call: call, args: args, now: s.Clock.Now(), class: rows.ClassNamed(record.Str(args, "class")), link: rows.LinkOrigin}
	if call.EventID != "" {
		known := false
		if g.link, known = links[record.Str(args, "relation")]; !known {
			return g, fault.Value("This session already has an event: relation must say how the source relates to it " +
				"(NEW_FACT, SAME_FACT, CONTRADICTION, DENIAL or MILESTONE_RESOLVED)")
		}
	}
	if err := s.documents(ctx, q, &g); err != nil {
		return g, err
	}
	if g.link == rows.LinkDenial && !g.verified() {
		return g, fault.Value("DENIAL needs a source with verified true: a statement of the organization concerned that " +
			"you have read. Report a denial that nobody has verified as CONTRADICTION")
	}
	if g.public, err = readPublic(args); err != nil {
		return g, err
	}
	known, _ := record.Bool(args, "known_before")
	g.freshness = freshness(g.public, g.item.ObservedAt, known)
	g.entities, g.tokens, err = s.identities(args)
	return g, err
}

func (g reported) text(name string) string { return pytext.CollapseSpace(record.Str(g.args, name)) }

func (g reported) verified() bool {
	return slices.ContainsFunc(g.sources, func(one source) bool { return one.verified })
}

func (s *Set) identities(args record.Record) ([]rows.Entity, []string, error) {
	given := records(args, "entities")
	words := []string{record.Str(args, "what_happened")}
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

func (g reported) facts(readingID string) []rows.Fact {
	kind, stage := factClaim, record.StrPtr(g.args, "stage")
	if stage != nil {
		kind = stageClaim
	}
	facts := make([]rows.Fact, len(g.sources))
	for i, one := range g.sources {
		facts[i] = rows.Fact{
			ID: eventdom.FactID(readingID, i+1), Type: kind, Object: g.text("what_happened"), Quote: one.quote, State: stage,
			Directionality: noDirection, EvidenceClass: evidenceClass(one.class), Verified: one.verified,
			Evidence: []rows.Citation{{ItemID: one.itemID, Quote: one.quote, URL: one.cited}}, Supersedes: []string{},
		}
		if missing := g.text("not_confirmed"); missing != "" && !one.verified {
			facts[i].VerificationMissing = &missing
		}
	}
	return facts
}

func (s *Set) reading(g reported, eventID string) rows.Reading {
	id := s.IDs.NewID(rows.PrefixReading)
	return rows.Reading{
		ReadingID: id, EventID: eventID, ItemID: g.item.ItemID, Link: g.link, PublicAt: g.public.at,
		PublicPrecision: g.public.precision, PublicBasis: g.public.basis, Freshness: &g.freshness, Facts: g.facts(id),
		CreatedAt: g.now,
	}
}

func (s *Set) begin(ctx context.Context, tx store.Tx, g reported) (o outcome, err error) {
	o.reading = s.reading(g, s.IDs.NewID(rows.PrefixEvent))
	event := eventdom.WithTokens(rows.Event{
		EventID: o.reading.EventID, Statement: g.text("what_happened"), Entities: g.entities, Lifecycle: rows.LifecycleOpen,
		Stage: eventdom.Stages()[0], Certainty: record.Str(g.args, "certainty"), Freshness: &g.freshness,
		PublicAt: g.public.at, PublicPrecision: g.public.precision, KnownAt: g.item.ObservedAt, LastNewsAt: g.now,
		Reviews: []rows.Review{},
	}, g.tokens)
	if o.event, err = eventdom.ApplyReading(event, &o.reading); err != nil {
		return o, err
	}
	o.event, o.feeds = s.graded(o.event, g.class, g.now)
	if o.next, err = s.voteEnds(o.event.EventID, g); err != nil {
		return o, err
	}
	if err := eventsdb.Insert(ctx, tx, o.event); err != nil {
		return o, err
	}
	if err := eventsdb.AddReading(ctx, tx, o.reading); err != nil {
		return o, err
	}
	if err := s.Sessions.BindEvent(ctx, tx, g.call.SessionID, o.event.EventID); err != nil || o.next == nil {
		return o, err
	}
	return o, eventsdb.AddWatch(ctx, tx, *o.next)
}

func (s *Set) develop(ctx context.Context, tx store.Tx, g reported) (o outcome, err error) {
	snapshot, err := eventsdb.Load(ctx, tx, g.call.EventID)
	if err != nil {
		return o, err
	}
	event := snapshot.Event
	o.reading, o.proven = s.reading(g, event.EventID), g.link == rows.LinkCorroboration && proven(snapshot)
	if g.link != rows.LinkDenial {
		if certainty := record.Str(g.args, "certainty"); certainty != event.Certainty {
			event.Certainty, event.CertaintyReason = certainty, nil
		}
		event.Entities = withEntities(event.Entities, g.entities)
		event = eventdom.WithTokens(event, append(eventdom.Mentioned(event), g.tokens...))
	}
	if o.event, err = eventdom.ApplyReading(event, &o.reading); err != nil {
		return o, err
	}
	if g.link == rows.LinkContradiction && g.verified() {
		for i := range o.reading.Contradictions {
			o.reading.Contradictions[i].Severity = eventdom.SeverityFatal
			o.reading.Contradictions[i].Text = g.text("what_happened")
		}
	}
	if g.link != rows.LinkDenial {
		if o.event.Lifecycle == rows.LifecycleClosed && higher(g.class, event.Class) {
			o.event.Lifecycle, o.event.LastNewsAt = rows.LifecycleOpen, g.now
		}
		o.event, o.feeds = s.graded(o.event, g.class, g.now)
	}
	if o.reached, err = s.registry.reached(eventdom.LiveMilestones(snapshot), g, o); err != nil {
		return o, err
	}
	if o.reached != nil {
		o.reached.fact.ID = eventdom.FactID(o.reading.ReadingID, len(o.reading.Facts)+1)
		o.reading.Facts = append(o.reading.Facts, o.reached.fact)
	}
	if err := eventsdb.AddReading(ctx, tx, o.reading); err != nil {
		return o, err
	}
	if err := eventsdb.Save(ctx, tx, o.event); err != nil || o.reached == nil {
		return o, err
	}
	live := []rows.WatchStatus{rows.WatchArmed, rows.WatchFired}
	_, err = eventsdb.SetWatch(ctx, tx, o.reached.watchID, live, rows.WatchConfirmed, g.now)
	return o, err
}

func proven(known eventsdb.Snapshot) bool {
	return slices.ContainsFunc(eventdom.Readings(known), func(reading rows.Reading) bool {
		return reading.Link != rows.LinkContradiction && reading.Link != rows.LinkDenial &&
			slices.ContainsFunc(reading.Facts, func(fact rows.Fact) bool { return fact.Verified })
	})
}

func withEntities(known, more []rows.Entity) []rows.Entity {
	all := slices.Clone(known)
	for _, entity := range more {
		if !slices.ContainsFunc(all, func(other rows.Entity) bool { return other.EntityID == entity.EntityID }) {
			all = append(all, entity)
		}
	}
	return all
}

func (s *Set) news(g reported, o outcome) contracts.CardNews {
	known, _ := record.Bool(g.args, "known_before")
	news := contracts.CardNews{
		What: g.text("what_happened"), Why: g.text("why_it_matters"), NotConfirmed: g.text("not_confirmed"),
		Lead: g.text("lead"), KnownBefore: known, Verified: g.verified() || o.proven, Link: g.link,
		At: g.item.ObservedAt, Precision: rows.PrecisionExact,
	}
	if g.public.at != nil && *g.public.precision != rows.PrecisionUnknown {
		news.At, news.Precision = *g.public.at, *g.public.precision
	}
	if g.freshness == oldGrade {
		news.OldSince = g.public.at
	}
	shown := g.sources[max(0, slices.IndexFunc(g.sources, func(one source) bool { return one.verified }))]
	news.Source = contracts.CardSource{
		ItemID: shown.itemID, SourceID: shown.sourceID, Class: shown.class, URL: shown.address, Author: shown.author,
	}
	return news
}

func (o outcome) view(verdict contracts.CardVerdict) record.Record {
	shown := record.Record{
		"recorded": true, "event_id": o.event.EventID, "event_state": o.event.Stage,
		"state_verified": o.event.StageVerified, "certainty": o.event.Certainty, "class": levelName(o.event.Class), "freshness": *o.reading.Freshness,
		"published": verdict.Published, "reason": verdict.Reason, "explanation": explanations[verdict.Reason],
	}
	if verdict.Published {
		shown["delivery_not_before"] = timeprec.ISO(verdict.NotBefore)
	}
	return shown
}
