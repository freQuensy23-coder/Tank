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
"parsed":[{"source_id":"S01","external_id":"a","title":"One","text":"About EVENT","meta":{"event_id":"EVENT","linked":["OTHER"]}}],
"routing":[{"source_id":"S01","external_id":"a","route":"NEW_SESSION","score":0.25,"event":null}]}`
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
		{`"text":"About =>"text":"About  `, "parsed.text", 1, Changed},
		{`"meta":{=>"meta":{"more":null,`, "parsed.meta.more", 1, Extra},
		{`"linked":["OTHER"]=>"linked":["OTHER","b"]`, "parsed.meta.linked[]", 1, Extra},
		{`"route":"NEW_SESSION"=>"route":"EXISTING"`, "routing.route", 2, Changed},
		{`"score":0.25=>"score":0.2500000001`, "routing.score", 2, Changed},
		{`"score":0.25=>"score":"0.25"`, "routing.score", 2, Changed},
		{`,"event":null=>`, "routing.event", 2, Missing},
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
		"one becomes two":       sample(newEvent, newOther, "About "+newEvent+"=>About "+newOther),
		"another number of ids": sample(newEvent, newOther, "About "+newEvent+"=>About nothing"),
	} {
		if found := Diff("case", old, parsed(t, fresh)); len(found) == 0 {
			t.Errorf("%s: no difference", name)
		}
	}
}

func TestRowsOfOneSideAreReported(t *testing.T) {
	full := parsed(t, `{"routing":[{"source_id":"S01","external_id":"a"},{"source_id":"S01","external_id":"b"}]}`)
	short := parsed(t, `{"routing":[{"source_id":"S01","external_id":"a"}]}`)
	if found := Diff("c", full, short); len(found) != 1 || found[0].Kind != Missing || found[0].Row != "S01 b" {
		t.Errorf("found %+v", found)
	}
	if found := Diff("c", short, full); len(found) != 1 || found[0].Kind != Extra || found[0].Row != "S01 b" {
		t.Errorf("found %+v", found)
	}
}

func TestRowsWithoutOwnKeyAreMatchedByContent(t *testing.T) {
	rows := func(first, second string) *Document {
		return parsed(t, `{"parsed":[{"source_id":"S01","external_id":"a","x":"`+first+`"},{"source_id":"S01","external_id":"a","x":"`+second+`"}]}`)
	}
	if found := Diff("c", rows("a", "b"), rows("b", "a")); len(found) != 0 {
		t.Errorf("found %+v", found)
	}
}

func TestListsInsideARow(t *testing.T) {
	list := func(text string) *Document {
		return parsed(t, `{"parsed":[{"source_id":"S01","external_id":"a","list":[`+text+`]}]}`)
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
			if found[i].Kind != kind || found[i].Path != "parsed.list[]" {
				t.Errorf("%s: %+v", one.fresh, found[i])
			}
		}
	}
}

func TestResultDocumentsAreChecked(t *testing.T) {
	for text, want := range map[string]string{
		`{"other":[]}`:          "A result document has an unknown list other",
		`{"routing":{}}`:        "The list routing of a result document is not a list",
		`{"routing":["entry"]}`: "An entry of routing in a result document is not an object",
	} {
		if _, err := ParseDocument([]byte(text)); err == nil || err.Error() != want {
			t.Errorf("%s: %v", text, err)
		}
	}
	d := NewDocument()
	if err := d.Add(Routing, record.Record{"source_id": "S01"}); err != nil {
		t.Fatal(err)
	}
	text, err := d.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if again := parsed(t, string(text)); len(again.Rows(Routing)) != 1 || len(Merge(d, again).Rows(Routing)) != 2 {
		t.Errorf("the document %s is not read again", text)
	}
}

func TestEntriesOfOneInstrumentAreComparedWithEachOther(t *testing.T) {
	list := func(text string) *Document {
		return parsed(t, `{"parsed":[{"source_id":"S01","external_id":"a","list":[`+text+`]}]}`)
	}
	found := Diff("c", list(`{"instrument_id":"a","x":1},{"instrument_id":"b","x":2}`),
		list(`{"instrument_id":"a","x":3},{"instrument_id":"b","x":2},{"instrument_id":"c","x":4}`))
	if len(found) != 2 || found[0].Path != "parsed.list[].x" || found[0].Kind != Changed || found[1].Kind != Extra {
		t.Errorf("found %+v", found)
	}
}
