package pipeline

import (
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func testViews(t *testing.T) *Views {
	t.Helper()
	views, err := NewViews(testkit.Generation(t))
	if err != nil {
		t.Fatal(err)
	}
	return views
}

func withArgs(run func(args []any) any) func(golden.Case) (any, error) {
	return func(c golden.Case) (any, error) {
		args, err := golden.Args(c)
		if err != nil {
			return nil, err
		}
		return run(args), nil
	}
}

func TestParity_views(t *testing.T) {
	views := testViews(t)
	golden.Run(t, "testdata/golden/views.jsonl.gz", map[string]func(golden.Case) (any, error){
		"item_view":  withArgs(func(args []any) any { return itemView(args[0].(record.Record)) }),
		"event_view": withArgs(func(args []any) any { return views.registry.eventView(args[0].(record.Record)) }),
		"identities": withArgs(func(args []any) any {
			ids := []string{}
			for id := range views.registry.identities(args[0].(record.Record)) {
				ids = append(ids, id)
			}
			slices.Sort(ids)
			return ids
		}),
		"repository": withArgs(func(args []any) any {
			feed, _ := args[0].(string)
			return Repository(feed)
		}),
		"assets": withArgs(func(args []any) any {
			return list(InstrumentAssets(args[0].(string), args[1].(string)))
		}),
		"truncate": withArgs(func(args []any) any { return truncate(args[0].(string)) }),
	}, golden.CompareOptions{})
}

func TestCandidatesAreSortedAndShareAnIdentity(t *testing.T) {
	views := testViews(t)
	event := func(id, entity string) record.Record {
		return record.Record{"event_id": id, "entities": []any{entity}, "lifecycle": "OPEN"}
	}
	got := views.Candidates(record.Record{"title": "Aave vote"},
		[]record.Record{event("b", "aave"), event("x", "near"), event("a", "aave")})
	if strings.Join(got, " ") != "a b" {
		t.Fatal(got)
	}
}

func TestStatesNameTheItemAndTheEventInThisOrder(t *testing.T) {
	views := testViews(t)
	state := views.RouteState(record.Record{"source": "Reuters", "title": "Aave vote", "author": "Jane"},
		record.Record{"statement": "Aave votes", "entities": []any{"aave"}, "tokens_mentioned": []any{"aave:AAVE"}, "event_state": "LIVE"})
	got, err := record.Dumps(state, record.Style{Compact: true})
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"item":{"source":"Reuters","author":"Jane","title":"Aave vote"},"event":{"statement":"Aave votes","entities":["Aave"],"tokens":["AAVE"],"stage":"live"}}`
	if string(got) != want {
		t.Fatal(string(got))
	}
}

func TestStoredRowsBecomeTheItemAndTheEventOfTheQuestion(t *testing.T) {
	views := testViews(t)
	title, body, feed := "v2.14.0", "Release  notes for validators", "https://github.com/near/nearcore/releases.atom"
	item := views.Item(rows.Item{
		ItemID: "i", SourceID: "S25", Title: &title, Body: &body, Feed: &feed,
		Meta: record.Record{"repository": "near/nearcore", "quoted": "Earlier text", "author": "Jane"},
	})
	event := Event(rows.Event{
		EventID: "e", Statement: "NEAR releases", Entities: []rows.Entity{{EntityID: "near", Role: "SUBJECT"}},
		TokenIDs: []string{"near:NEAR", "aave:AAVE", "uniswap:UNI"}, Stage: "LIVE",
		Assessment:    &rows.Assessment{AddedTokenIDs: []string{"aave:AAVE"}},
		Beneficiaries: &rows.Beneficiaries{AddedTokenIDs: []string{"uniswap:UNI"}},
	})
	got, err := record.Dumps(views.RouteState(item, event), record.Style{Compact: true})
	if err != nil {
		t.Fatal(err)
	}
	name := record.Str(views.sources["S25"], "name")
	want := `{"item":{"source":"` + name + `","author":"Jane","title":"v2.14.0","text":"Release notes for validators","quoted":"Earlier text"},` +
		`"event":{"statement":"NEAR releases","entities":["NEAR Protocol"],"tokens":["NEAR"],"stage":"live"}}`
	if name == "" || string(got) != want {
		t.Fatal(string(got))
	}
	aave := views.Item(rows.Item{ItemID: "j", SourceID: "S30", Title: ptrTo("Aave vote")})
	if views.Candidates(item, []record.Record{event}) == nil || views.Candidates(aave, []record.Record{event}) != nil {
		t.Fatal("an affected token made the event a candidate, or its own entity did not")
	}
}

func ptrTo(text string) *string { return &text }

func TestPort_every_s25_repository_resolves_one_registry_entity_and_its_token(t *testing.T) {
	views := testViews(t)
	feeds := records(views.sources[releaseSource], "feeds")
	if len(feeds) == 0 {
		t.Fatal("no feeds")
	}
	for _, feed := range feeds {
		address := record.Str(feed, "url")
		var owners []entity
		for _, row := range views.registry.entities {
			if slices.Contains(row.repositories, Repository(address)) {
				owners = append(owners, row)
			}
		}
		if len(owners) != 1 {
			t.Fatal(address, owners)
		}
		found := views.registry.identities(record.Record{"feed": address, "title": "v1.0.0"})
		want := append([]string{owners[0].id}, owners[0].tokens...)
		if len(found) != len(want) || slices.ContainsFunc(want, func(id string) bool { return !found[id] }) {
			t.Error(address, found, want)
		}
	}
}
