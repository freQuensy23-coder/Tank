package write

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"time"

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
	fastWindow    = 2 * time.Hour
	firstCardTime = 3 * time.Minute

	implementation = "implementation"
)

func dimensions() []string {
	return []string{
		"economic_directness", "magnitude", "permanence", "distribution_expansion", "mechanical_flows", "surprise",
		implementation,
	}
}

func classes() []rows.EventClass {
	return []rows.EventClass{rows.ClassLow, rows.ClassMaterial, rows.ClassMajor, rows.ClassShock}
}

func implementationScore(stage string) json.Number {
	scores := []int{0, 4, 6, 6, 7, 8, 10}
	return json.Number(strconv.Itoa(scores[stageRank(stage)]))
}

func stageRank(stage string) int { return slices.Index(eventdom.Stages(), stage) }

type assessed struct {
	event   rows.Event
	shown   record.Record
	sources []string
}

func (s *Set) setAssessment(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, args record.Record, _ any,
) (any, error) {
	snapshot, err := eventsdb.Load(ctx, tx, call.EventID)
	if err != nil {
		return nil, err
	}
	now := s.Clock.Now()
	found, err := s.assessed(snapshot, record.Map(args, "assessment"), now)
	if err != nil {
		return nil, err
	}
	if err := eventsdb.Save(ctx, tx, found.event); err != nil {
		return nil, err
	}
	if len(found.sources) > 0 {
		if err := newsdb.RaiseFast(ctx, tx, found.sources, now.Add(fastWindow)); err != nil {
			return nil, err
		}
	}
	return found.shown, s.OpsCards.Event(ctx, tx, call.EventID)
}

func (s *Set) assessed(snapshot eventsdb.Snapshot, given record.Record, now time.Time) (assessed, error) {
	event := snapshot.Event
	shown, chains, err := assess(event.Stage, eventdom.Claims(snapshot), given, now)
	if err != nil {
		return assessed{}, err
	}
	class := rows.EventClass(record.Str(shown, "class"))
	found := assessed{shown: shown}
	mentioned := eventdom.Mentioned(event)
	if class == rows.ClassMajor || class == rows.ClassShock {
		entities := make([]string, len(event.Entities))
		for i, entity := range event.Entities {
			entities[i] = entity.EntityID
		}
		found.sources = s.registry.officialSources(entities, s.concerned(event, mentioned))
		if event.MajorAt == nil {
			event.MajorAt = &now
		}
	}
	event.Class = &class
	event.Assessment = &rows.Assessment{
		Dims: record.Map(shown, "dims"), ClassReasons: append([]string{}, record.Strings(shown, "class_reasons")...),
		Magnitude: record.Map(shown, "magnitude_basis"), Horizon: record.Map(shown, "impact_horizon"), CaptureChains: currentChains(event.Assessment, chains),
		AssessedAt: timeprec.ISO(now),
	}
	if event.Lifecycle == rows.LifecycleClosed {
		event.Lifecycle, event.LastNewsAt = rows.LifecycleOpen, now
	}
	found.event = eventdom.WithTokens(event, mentioned)
	shown["event_id"], shown["cutoff"] = event.EventID, timeprec.ISO(now)
	if class == rows.ClassShock {
		shown["partial_required"] = true
		shown["first_card_deadline"] = timeprec.ISO(event.KnownAt.Add(firstCardTime))
	}
	return found, nil
}

func (s *Set) concerned(event rows.Event, mentioned []string) []string {
	given := make([]any, len(mentioned))
	for i, token := range mentioned {
		given[i] = token
	}
	var tokens []string
	for _, value := range s.Identity.ResolveTokens(given, event.Statement) {
		if token, ok := value.(string); ok {
			tokens = append(tokens, token)
		}
	}
	if event.Beneficiaries == nil {
		return tokens
	}
	for _, edge := range event.Beneficiaries.Edges {
		if token := record.Str(edge, "token_id"); token != "" && eventdom.IsCurrent(edge) {
			tokens = append(tokens, token)
		}
	}
	return tokens
}

func assess(
	stage string, claims []rows.Fact, given record.Record, now time.Time,
) (shown record.Record, chains []record.Record, err error) {
	shown = record.CloneRecord(given)
	if !slices.Contains(classes(), rows.EventClass(record.Str(shown, "class"))) {
		return nil, nil, fault.Value("Invalid EMS class")
	}
	known := factsByID(claims)
	dims := record.Map(shown, "dims")
	if derived := record.Map(dims, implementation); derived != nil {
		support := []any{}
		for _, claim := range claims {
			if claim.State != nil && *claim.State == stage {
				support = append(support, claim.ID)
			}
		}
		derived["value"], derived["evidence"], derived["reason"] = implementationScore(stage), support, nil
	}
	for _, name := range dimensions() {
		if err := checkDimension(name, record.Map(dims, name), known); err != nil {
			return nil, nil, err
		}
	}
	if err := checkHorizon(record.Map(shown, "impact_horizon"), stage, known, now); err != nil {
		return nil, nil, err
	}
	for _, chain := range records(shown, "capture_chains") {
		chains = append(chains, capped(chain, known))
	}
	delete(shown, "capture_chains")
	if shown["class_reasons"] == nil {
		shown["class_reasons"] = []any{}
	}
	return shown, chains, nil
}

func checkDimension(name string, d record.Record, known map[string]rows.Fact) error {
	if d == nil {
		return fault.Value("Every dimension requires value, rationale and evidence")
	}
	value := d["value"]
	if value != nil {
		if score, isNumber := number(value); !isNumber || score < 0 || score > 10 {
			return fault.Value("Dimension outside 0..10")
		}
	}
	evidence := record.List(d, "evidence")
	if !record.Truthy(d["rationale"]) || !allKnown(evidence, known) {
		return fault.Value("Dimension evidence/rationale invalid")
	}
	if name != implementation && value != nil && len(evidence) == 0 {
		return fault.Value("Numeric dimension requires accepted claim evidence: %s", name)
	}
	if value == nil && !record.Truthy(d["reason"]) {
		return fault.Value("Missing score requires reason")
	}
	return nil
}

func number(value any) (float64, bool) {
	switch value.(type) {
	case string, bool, nil:
		return 0, false
	}
	return record.Float(record.Record{"n": value}, "n")
}

func allKnown(ids []any, known map[string]rows.Fact) bool {
	return !slices.ContainsFunc(ids, func(value any) bool {
		id, _ := value.(string)
		_, found := known[id]
		return !found
	})
}

func currentChains(before *rows.Assessment, chains []record.Record) []record.Record {
	named := map[string]int{}
	for i, chain := range chains {
		named[record.Str(chain, "token_id")] = i
	}
	kept := []record.Record{}
	if before != nil {
		for _, chain := range before.CaptureChains {
			if _, replaced := named[record.Str(chain, "token_id")]; !replaced {
				kept = append(kept, chain)
			}
		}
	}
	for i, chain := range chains {
		if named[record.Str(chain, "token_id")] == i {
			kept = append(kept, chain)
		}
	}
	return kept
}
