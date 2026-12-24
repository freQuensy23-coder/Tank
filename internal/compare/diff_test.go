package compare

import (
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	oldEvent = "EVT-01M46PPMX0000000000000000A"
	oldOther = "EVT-01M46PPMX0000000000000000B"
	newEvent = "EVT-01M46PPMX0000000000000000C"
	newOther = "EVT-01M46PPMX0000000000000000D"
)

func parsed(t *testing.T, text string) *Document {
	t.Helper()
	d, err := ParseDocument([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func sample(event, other, planted string) string {
	text := `{
"parsed":[{"source_id":"S01","external_id":"a","title":"One"}],
"routing":[{"source_id":"S01","external_id":"a","route":"NEW_SESSION","score":0.25}],
"truths":[{"token_id":"t","cutoff":"c","event":"EVENT","truth":{"move":1.5,"class":"LARGE"}}],
"decisions":[{"feed":"own","token_id":"t","cutoff":"c","action":"START"}],
"cards":[{"version":1,"text":"Card of EVENT"}],
"tool_results":[{"n":1,"tool":"get_event","result":{"event_id":"EVENT","linked":["OTHER"]}}],
"watches":[{"token_id":"t","origin":"ANALYST","role":null,"text":"w","created_at":"c","fired_at":"m"}],
"calls":[{"token_id":"t","opened_at":"c","closed_at":null}],
"telegram":[{"n":1,"chat":"-1","reply_to":null,"rich":{"blocks":["Card"]}}],
"ops_cards":[{"source_id":"S01","external_id":"a","html":"<b>x</b>"}]}`
	text = strings.NewReplacer("EVENT", event, "OTHER", other).Replace(text)
	if planted == "" {
		return text
	}
	before, after, _ := strings.Cut(strings.NewReplacer("EVENT", event, "OTHER", other).Replace(planted), "=>")
	return strings.Replace(text, before, after, 1)
}

func TestPlantedDifferenceOfEveryResultKindIsFound(t *testing.T) {
	for _, one := range []struct {
		planted, path string
		level         int
		kind          Kind
	}{
		{`"title":"One"=>"title":"Two"`, "parsed.title", 1, Changed},
		{`"route":"NEW_SESSION"=>"route":"EXISTING"`, "routing.route", 2, Changed},
		{`"score":0.25=>"score":0.2500000001`, "routing.score", 2, Changed},
		{`"move":1.5=>"move":1.50001`, "truths.truth.move", 3, Changed},
		{`"class":"LARGE"=>"class":"SMALL"`, "truths.truth.class", 3, Changed},
		{`"action":"START"=>"action":"WATCH"`, "decisions.action", 4, Changed},
		{`"text":"Card of =>"text":"Card  of `, "cards.text", 5, Changed},
		{`"tool":"get_event","result":{=>"tool":"get_event","result":{"more":null,`, "tool_results.get_event.result.more", 6, Extra},
		{`,"fired_at":"m"=>`, "watches.fired_at", 7, Missing},
		{`"closed_at":null=>"closed_at":"z"`, "calls.closed_at", 7, Changed},
		{`"blocks":["Card"]=>"blocks":["Card "]`, "telegram.rich.blocks[]", 5, Changed},
		{`"result":{"event_id":"EVENT","linked":["OTHER"]}=>"result":{"accepted":false,"error":"No"}`, "tool_results.get_event.result", 6, Changed},
		{`<b>x</b>=><b>y</b>`, "ops_cards.html", 8, Changed},
	} {
		t.Run(one.path, func(t *testing.T) {
			old, fresh := parsed(t, sample(oldEvent, oldOther, "")), parsed(t, sample(newEvent, newOther, one.planted))
			found := Diff("case", old, fresh)
			if len(found) != 1 {
				t.Fatalf("found %+v", found)
			}
			if d := found[0]; d.Level != one.level || d.Path != one.path || d.Kind != one.kind || d.Case != "case" {
				t.Errorf("found %+v", d)
			}
		})
	}
}

func TestAnotherMilestoneIsOneDifference(t *testing.T) {
	answer := `{"tool_results":[{"n":1,"tool":"get_event","result":{"next_milestone":{"kind":"Vote","due_at":"DUE","status":"MISSED"}}}]}`
	later := strings.NewReplacer("DUE", "2026-12-25", "MISSED", "ARMED").Replace(answer)
	for changed, path := range map[string]string{
		later: "tool_results.get_event.result.next_milestone",
		strings.Replace(answer, "MISSED", "GONE", 1): "tool_results.get_event.result.next_milestone.status",
	} {
		if found := Diff("case", parsed(t, answer), parsed(t, changed)); len(found) != 1 || found[0].Path != path {
			t.Errorf("found %+v", found)
		}
	}
}

func TestTwoRefusalsAreComparedFieldByField(t *testing.T) {
	answer := `{"tool_results":[{"n":1,"tool":"merge_into","result":{"accepted":false,"error":"TEXT","reason":"EVENT_SCOPE"}}]}`
	found := Diff("case", parsed(t, answer), parsed(t, strings.Replace(answer, "TEXT", "Other", 1)))
	if len(found) != 1 || found[0].Path != "tool_results.merge_into.result.error" || found[0].New != "Other" {
		t.Errorf("found %+v", found)
	}
}

func TestRenamedIdentifiersAreEqual(t *testing.T) {
	old, fresh := parsed(t, sample(oldEvent, oldOther, "")), parsed(t, sample(newEvent, newOther, ""))
	if found := Diff("case", old, fresh); len(found) != 0 {
		t.Errorf("found %+v", found)
	}
}

func TestIdentifiersKeepTheirMeaning(t *testing.T) {
	old := parsed(t, sample(oldEvent, oldOther, ""))
	for name, fresh := range map[string]string{
		"two become one":        sample(newEvent, newEvent, ""),
		"one becomes two":       sample(newEvent, newOther, "Card of "+newEvent+"=>Card of "+newOther),
		"another number of ids": sample(newEvent, newOther, "Card of "+newEvent+"=>Card of nothing"),
	} {
		if found := Diff("case", old, parsed(t, fresh)); len(found) == 0 {
			t.Errorf("%s: no difference", name)
		}
	}
}

func TestMarketTruthAllowsOnlyRoundingOfNumbers(t *testing.T) {
	old := parsed(t, sample(oldEvent, oldOther, ""))
	if found := Diff("c", old, parsed(t, sample(newEvent, newOther, `"move":1.5=>"move":1.5000000000000002`))); len(found) != 0 {
		t.Errorf("a rounding is reported: %+v", found)
	}
	for _, planted := range []string{`"move":1.5=>"move":"1.5"`, `"move":1.5=>"move":1.50001`} {
		if found := Diff("c", old, parsed(t, sample(newEvent, newOther, planted))); len(found) != 1 {
			t.Errorf("%s: found %+v", planted, found)
		}
	}
	text := parsed(t, sample(newEvent, newOther, `"move":1.5=>"move":"2.50"`))
	if found := Diff("c", text, parsed(t, sample(newEvent, newOther, `"move":1.5=>"move":"2.5000000000000001"`))); len(found) != 0 {
		t.Errorf("a rounding of a decimal text is reported: %+v", found)
	}
	if found := Diff("c", text, parsed(t, sample(newEvent, newOther, `"move":1.5=>"move":"2.5 USD"`))); len(found) != 1 {
		t.Errorf("another text is not reported: %+v", found)
	}
}

func TestRowsOfOneSideAreReported(t *testing.T) {
	full := parsed(t, `{"cards":[{"version":1,"text":"a"},{"version":2,"text":"b"}]}`)
	short := parsed(t, `{"cards":[{"version":1,"text":"a"}]}`)
	if found := Diff("c", full, short); len(found) != 1 || found[0].Kind != Missing || found[0].Row != "2" {
		t.Errorf("found %+v", found)
	}
	if found := Diff("c", short, full); len(found) != 1 || found[0].Kind != Extra || found[0].Row != "2" {
		t.Errorf("found %+v", found)
	}
}

func TestRowsWithoutOwnKeyAreMatchedByContent(t *testing.T) {
	rows := func(first, second string) *Document {
		return parsed(t, `{"calls":[{"token_id":"t","opened_at":"c","x":"`+first+`"},{"token_id":"t","opened_at":"c","x":"`+second+`"}]}`)
	}
	if found := Diff("c", rows("a", "b"), rows("b", "a")); len(found) != 0 {
		t.Errorf("found %+v", found)
	}
}

func TestListsInsideAResult(t *testing.T) {
	list := func(text string) *Document {
		return parsed(t, `{"tool_results":[{"n":1,"tool":"x","result":[`+text+`]}]}`)
	}
	for _, one := range []struct {
		fresh string
		kinds []Kind
	}{
		{`"a","b","c"`, nil},
		{`"b","a","c"`, []Kind{Order}},
		{`"a","c"`, []Kind{Missing}},
		{`"a","b","c","d"`, []Kind{Extra}},
		{`"a","b","d"`, []Kind{Changed}},
	} {
		found := Diff("c", list(`"a","b","c"`), list(one.fresh))
		if len(found) != len(one.kinds) {
			t.Errorf("%s: %+v", one.fresh, found)
			continue
		}
		for i, kind := range one.kinds {
			if found[i].Kind != kind || found[i].Path != "tool_results.x.result[]" {
				t.Errorf("%s: %+v", one.fresh, found[i])
			}
		}
	}
}

func TestResultDocumentsAreChecked(t *testing.T) {
	for text, want := range map[string]string{
		`{"other":[]}`:        "A result document has an unknown list other",
		`{"cards":{}}`:        "The list cards of a result document is not a list",
		`{"cards":["entry"]}`: "An entry of cards in a result document is not an object",
	} {
		if _, err := ParseDocument([]byte(text)); err == nil || err.Error() != want {
			t.Errorf("%s: %v", text, err)
		}
	}
	d := NewDocument()
	if err := d.Add(Cards, record.Record{"version": 1}); err != nil {
		t.Fatal(err)
	}
	text, err := d.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if again := parsed(t, string(text)); len(again.Rows(Cards)) != 1 || len(Merge(d, again).Rows(Cards)) != 2 {
		t.Errorf("the document %s is not read again", text)
	}
}

func TestEntriesOfOneInstrumentAreComparedWithEachOther(t *testing.T) {
	list := func(text string) *Document {
		return parsed(t, `{"truths":[{"token_id":"t","cutoff":"c","list":[`+text+`]}]}`)
	}
	found := Diff("c", list(`{"instrument_id":"a","x":1},{"instrument_id":"b","x":2.0}`),
		list(`{"instrument_id":"a","x":3},{"instrument_id":"b","x":2},{"instrument_id":"c","x":4}`))
	if len(found) != 2 || found[0].Path != "truths.list[].x" || found[0].Kind != Changed || found[1].Kind != Extra {
		t.Errorf("found %+v", found)
	}
}
