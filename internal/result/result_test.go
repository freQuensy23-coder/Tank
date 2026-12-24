package result_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/result"
)

const (
	eventA = "EVT-01MAJNHX000000000000000001"
	eventB = "EVT-01MAJNHX000000000000000002"
	itemA  = "ITM-01MAJNHX000000000000000003"
	itemB  = "ITM-01MAJNHX000000000000000004"
	fact   = "OBS-01MAJNHX000000000000000005.1"
	webA   = "web-0123456789abcdef0123456789abcdef"
)

func parse(t *testing.T, text string) *result.Document {
	t.Helper()
	d, err := result.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func canonical(t *testing.T, d *result.Document) string {
	t.Helper()
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func document(rows map[string]string) string {
	var parts []string
	for _, name := range []string{"items", "events", "analyses", "cards", "watches", "calls", "tool_results"} {
		parts = append(parts, `"`+name+`":[`+rows[name]+`]`)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func sample(first, second string) string {
	return document(map[string]string{
		"items": `{"ref":"` + itemB + `","source_id":"S02","external_id":"b","duplicate_of":"` + itemA + `","event":null},
			{"ref":"` + itemA + `","source_id":"S01","external_id":"a","duplicate_of":null,"event":"` + first + `"}`,
		"events": `{"event_id":"` + first + `","known_at":"2026-01-02T00:00:00Z","statement":"later","facts":[{"fact_id":"` + fact + `","supersedes":[]}]},
			{"event_id":"` + second + `","known_at":"2026-01-01T00:00:00Z","statement":"earlier","facts":[]}`,
		"cards": `{"event":"` + first + `","version":10,"text":"b"},{"event":"` + first + `","version":9,"text":"a"},{"event":"` + second + `","version":1,"text":"c"}`,
		"tool_results": `{"n":2,"tool":"x","status":"REFUSED","result":"Unknown fact ` + fact + ` of ` + first + `"},
			{"n":1,"tool":"record_event","status":"OK","result":{"event_id":"` + first + `","claim_ids":["` + fact + `"],"item_ids":["` + webA + `"],"events":{"` + second + `":2,"` + first + `":1}}}`,
	})
}

func TestIdentifiersAreRenamedByFirstAppearanceInTheOrderOfContent(t *testing.T) {
	got := canonical(t, result.Canonical(parse(t, sample(eventA, eventB))))
	want := `{"analyses":[],"calls":[],"cards":[{"event":"@event:2","text":"c","version":1},` +
		`{"event":"@event:1","text":"a","version":9},{"event":"@event:1","text":"b","version":10}],` +
		`"events":[{"event_id":"@event:2","facts":[],"known_at":"2026-01-01T00:00:00Z","statement":"earlier"},` +
		`{"event_id":"@event:1","facts":[{"fact_id":"@fact:1","supersedes":[]}],"known_at":"2026-01-02T00:00:00Z","statement":"later"}],` +
		`"items":[{"duplicate_of":null,"event":"@event:1","external_id":"a","ref":"@item:1","source_id":"S01"},` +
		`{"duplicate_of":"@item:1","event":null,"external_id":"b","ref":"@item:2","source_id":"S02"}],` +
		`"tool_results":[{"n":1,"result":{"claim_ids":["@fact:1"],"event_id":"@event:1","events":{"@event:1":1,"@event:2":2},` +
		`"item_ids":["@item:3"]},"status":"OK","tool":"record_event"},` +
		`{"n":2,"result":"Unknown fact @fact:1 of @event:1","status":"REFUSED","tool":"x"}],"watches":[]}`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestDocumentsWithOtherIdentifiersAndRowOrderAreEqual(t *testing.T) {
	a := canonical(t, result.Canonical(parse(t, sample(eventA, eventB))))
	b := canonical(t, result.Canonical(parse(t, sample(eventB, eventA))))
	if a != b {
		t.Fatalf("%s\n%s", a, b)
	}
	if again := canonical(t, result.Canonical(parse(t, a))); again != a {
		t.Fatalf("a canonical document changed: %s", again)
	}
}

func TestOneChangedDigitIsNotLost(t *testing.T) {
	changed := strings.Replace(sample(eventA, eventB), `"version":9`, `"version":8`, 1)
	if canonical(t, result.Canonical(parse(t, sample(eventA, eventB)))) == canonical(t, result.Canonical(parse(t, changed))) {
		t.Fatal("the documents are equal")
	}
}

func TestCanonicalLeavesItsArgumentAlone(t *testing.T) {
	d := parse(t, sample(eventA, eventB))
	before := canonical(t, d)
	result.Canonical(d)
	result.Semantic(d)
	if after := canonical(t, d); after != before {
		t.Fatalf("%s\n%s", before, after)
	}
}

func TestSemanticIgnoresProseAndSessions(t *testing.T) {
	one := document(map[string]string{
		"cards":        `{"event":"` + eventA + `","version":1,"kind":"FULL","text":"one","telegram":{"a":1}}`,
		"tool_results": `{"n":1,"tool":"publish_card","status":"OK","result":{"session_id":"SES-1","card_text":"one","removed_prose":["x"],"state":"QUEUED"}}`,
	})
	two := document(map[string]string{
		"cards":        `{"event":"` + eventB + `","version":1,"kind":"FULL","text":"two","telegram":{"a":2}}`,
		"tool_results": `{"n":1,"tool":"publish_card","status":"OK","result":{"session_id":"SES-2","card_text":"two","state":"QUEUED"}}`,
	})
	if a, b := canonical(t, result.Semantic(parse(t, one))), canonical(t, result.Semantic(parse(t, two))); a != b {
		t.Fatalf("%s\n%s", a, b)
	}
	other := strings.Replace(two, `"QUEUED"`, `"SENT"`, 1)
	if a, b := canonical(t, result.Semantic(parse(t, one))), canonical(t, result.Semantic(parse(t, other))); a == b {
		t.Fatal("a different state is equal")
	}
}

func TestWrongDocumentsAreRefused(t *testing.T) {
	for text, want := range map[string]string{
		`{}`: "The result document has no list items",
		strings.Replace(document(nil), `"items":[]`, `"items":[1]`, 1):      "An entry of items in the result document is not an object",
		strings.Replace(document(nil), `{"items"`, `{"rows":[],"items"`, 1): "The result document has an unknown list rows",
	} {
		if _, err := result.Parse([]byte(text)); err == nil || err.Error() != want {
			t.Errorf("%s: %v", text, err)
		}
	}
}

func TestShownKeepsTextThatIsNotJSON(t *testing.T) {
	if got := result.Shown("not json"); got != "not json" {
		t.Fatal(got)
	}
	if got, ok := result.Shown(`{"a":1}`).(record.Record); !ok || got["a"] == nil {
		t.Fatal(got)
	}
}
