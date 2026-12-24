package pipeline

import (
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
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
