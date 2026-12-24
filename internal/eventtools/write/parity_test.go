package write

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/identity"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	testEvent = "EVT-00000000000000000000000001"
	testItem  = "ITM-00000000000000000000000001"
	prior     = "OBS-OLD"
)

func newSet(t *testing.T) *Set {
	t.Helper()
	gen := testkit.Generation(t)
	names, err := identity.New(identity.Deps{Gen: gen})
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(Deps{Gen: gen, Identity: names, Clock: testkit.Clock(), IDs: clock.NewSeqIDs()})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (s Set) fresh() *Set {
	s.IDs = clock.NewSeqIDs()
	return &s
}

func given(t *testing.T, c golden.Case) []any {
	t.Helper()
	args, err := record.Decode(c.Args)
	if err != nil {
		t.Fatal(err)
	}
	return args.([]any)
}

func asRecords(value any) []record.Record {
	return records(record.Record{"list": value}, "list")
}

func itemFrom(value any) rows.Item {
	fields := value.(record.Record)
	item := rows.Item{ItemID: testItem, SourceID: "S01", ObservedAt: testkit.Now(), Meta: fields}
	if source := record.Str(fields, "source_id"); source != "" {
		item.SourceID = source
	}
	item.URL = record.StrPtr(fields, "url")
	return item
}

func snapshotOf(t *testing.T, stage string, claims, tokens, entities any) eventsdb.Snapshot {
	t.Helper()
	known, err := acceptClaims(asRecords(claims), testItem, testEvent, prior, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, claim := range asRecords(claims) {
		if claim["evidence"] == nil {
			known.facts[i].Evidence = nil
		}
	}
	event := rows.Event{
		EventID: testEvent, Statement: "Protocol launches", Stage: stage, Certainty: "HIGH",
		Lifecycle: rows.LifecycleOpen, KnownAt: testkit.Now(), LastNewsAt: testkit.Now(),
		TokenIDs: record.Strings(record.Record{"list": tokens}, "list"),
	}
	for _, id := range record.Strings(record.Record{"list": entities}, "list") {
		event.Entities = append(event.Entities, rows.Entity{EntityID: id, Role: "ACTOR"})
	}
	reading := rows.Reading{
		ReadingID: prior, EventID: testEvent, ItemID: testItem, Link: rows.LinkOrigin, Facts: known.facts,
		CreatedAt: testkit.Now(),
	}
	return eventsdb.Snapshot{Event: event, Readings: []rows.Reading{reading}}
}

func without(row record.Record, fields ...string) record.Record {
	kept := record.CloneRecord(row)
	for _, field := range fields {
		delete(kept, field)
	}
	return kept
}

func bare(claims []any) []any {
	shown := []any{}
	for _, claim := range claims {
		shown = append(shown, without(claim.(record.Record), "claim_id", "obs_id", "event_id"))
	}
	return shown
}

func TestParity_record_event(t *testing.T) {
	base := newSet(t)
	golden.Run(t, "testdata/golden/record_event.jsonl.gz", map[string]func(golden.Case) (any, error){
		"record_event": func(c golden.Case) (any, error) {
			args := given(t, c)
			extraction := args[0].(record.Record)
			extraction["item_id"] = testItem
			if err := checkExtraction(extraction); err != nil {
				return nil, err
			}
			found, err := base.fresh().extracted(extraction, itemFrom(args[1]), testkit.Now())
			if err != nil {
				return nil, err
			}
			if found == nil {
				return record.Record{
					"result": record.Record{"is_event": false}, "reason": record.Str(extraction, "no_event_reason"),
				}, nil
			}
			scheduled, happened := []any{}, any(nil)
			if w := found.milestone; w != nil {
				scheduled = append(scheduled, record.Record{
					"text": w.Text, "due_at": timeprec.ISO(*w.DueAt), "source_id": *w.SourceID,
				})
			}
			if found.event.EventTime != nil {
				happened = timeprec.ISO(*found.event.EventTime)
			}
			public := *found.event.PublicPrecision
			return record.Record{
				"entities": entitiesOf(found.event), "tokens": found.event.TokenIDs, "event_time": happened,
				"public_at": timeprec.ISO(*found.event.PublicAt), "timing_confidence": timingConfidence(extraction, public),
				"stage": found.event.Stage, "verified": found.event.StageVerified, "scheduled": scheduled,
				"claims": bare(found.claims), "dropped": []any{},
			}, nil
		},
	}, golden.CompareOptions{})
}

func entitiesOf(event rows.Event) []any {
	shown := []any{}
	for _, entity := range event.Entities {
		shown = append(shown, record.Record{"entity_id": entity.EntityID, "role": entity.Role})
	}
	return shown
}

func TestParity_add_observation(t *testing.T) {
	base := newSet(t)
	golden.Run(t, "testdata/golden/add_observation.jsonl.gz", map[string]func(golden.Case) (any, error){
		"add_observation": func(c golden.Case) (any, error) {
			args := given(t, c)
			snapshot := snapshotOf(t, "RUMOR", args[1], nil, nil)
			next := record.Map(args[3].(record.Record), "next_milestone")
			if next != nil {
				due, err := timeprec.ParseTime(next["due_at"])
				if err != nil {
					t.Fatal(err)
				}
				snapshot.Watches = []rows.Watch{{
					WatchID: "CND-1", Kind: rows.WatchMilestone, Status: rows.WatchArmed, Text: record.Str(next, "kind"),
					DueAt: &due, SourceID: record.StrPtr(next, "source_id"),
				}}
			}
			found, err := base.fresh().observed(snapshot, itemFrom(args[2]), args[0].(record.Record), testkit.Now())
			if err != nil {
				return nil, err
			}
			view := found.view()
			contradictions := []any{}
			for _, value := range view["contradictions"].([]any) {
				row := without(value.(record.Record), "contradiction_id", "event_id")
				numbers := []any{}
				for _, id := range record.Strings(row, "evidence") {
					_, n, _ := eventdom.ParseFactID(id)
					numbers = append(numbers, n)
				}
				row["evidence"] = numbers
				contradictions = append(contradictions, row)
			}
			resolutions := []any{}
			if found.reached != nil {
				quotes := []any{}
				for _, citation := range found.reached.fact.Evidence {
					quotes = append(quotes, citation.Quote)
				}
				resolutions = append(resolutions, record.Record{
					"kind": found.reached.fact.Subject, "outcome": found.reached.fact.Object, "quotes": quotes,
				})
			}
			var reason any
			if found.event.CertaintyReason != nil {
				reason = *found.event.CertaintyReason
			}
			return record.Record{
				"stage": view["event_state"], "certainty": found.event.Certainty, "certainty_reason": reason,
				"claims": bare(found.claims), "contradictions": contradictions, "resolutions": resolutions,
			}, nil
		},
	}, golden.CompareOptions{})
}

func TestParity_set_assessment(t *testing.T) {
	base := newSet(t)
	golden.Run(t, "testdata/golden/set_assessment.jsonl.gz", map[string]func(golden.Case) (any, error){
		"set_assessment": func(c golden.Case) (any, error) {
			args := given(t, c)
			snapshot := snapshotOf(t, args[0].(string), args[1], args[3], args[4])
			snapshot.Event.Statement = args[5].(string)
			found, err := base.fresh().assessed(snapshot, args[2].(record.Record), testkit.Now())
			if err != nil {
				return nil, err
			}
			return record.Record{
				"result": found.shown, "chains": found.event.Assessment.CaptureChains,
				"raised": append([]string{}, found.sources...),
			}, nil
		},
	}, golden.CompareOptions{IntEqFloat: true})
}

func TestParity_set_beneficiaries(t *testing.T) {
	base := newSet(t)
	golden.Run(t, "testdata/golden/set_beneficiaries.jsonl.gz", map[string]func(golden.Case) (any, error){
		"set_beneficiaries": func(c golden.Case) (any, error) {
			args := given(t, c)
			snapshot := snapshotOf(t, args[0].(string), args[1], args[3], args[4])
			snapshot.Event.Assessment = &rows.Assessment{CaptureChains: asRecords(args[2])}
			found, err := base.fresh().mapped(
				snapshot.Event, eventdom.Claims(snapshot), args[5].(record.Record), testkit.Now())
			if err != nil {
				return nil, err
			}
			numbers, edges := map[string]json.Number{}, []any{}
			for i, edge := range found.Edges {
				numbers[record.Str(edge, "edge_id")] = json.Number(strconv.Itoa(i + 1))
				edges = append(edges, without(edge, "edge_id"))
			}
			shown := shownMap(testEvent, found)
			for _, name := range layers() {
				layer := record.Map(record.Map(shown, "layers"), name)
				listed := []any{}
				for _, id := range layer["edges"].([]string) {
					listed = append(listed, numbers[id])
				}
				layer["edges"] = listed
			}
			return record.Record{"result": shown, "edges": edges}, nil
		},
	}, golden.CompareOptions{IntEqFloat: true})
}
