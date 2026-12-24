package eventsdb

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

type marshalled struct{}

func (marshalled) MarshalJSON() ([]byte, error) { return []byte(`{"own":1.50}`), nil }

func TestDocumentsAreWrittenExactly(t *testing.T) {
	price := pydec.MustParse("1.50")
	dims := record.Record{"whole": 14400, "real": 14400.0, "tiny": 1e-5, "stored": json.Number("2.0"), "none": nil}
	for name, c := range map[string]struct {
		in   any
		want any
	}{
		"absent assessment": {(*rows.Assessment)(nil), nil},
		"absent record":     {record.Record(nil), nil},
		"nothing":           {nil, nil},
		"JSON null":         {json.RawMessage(" null "), nil},
		"typed values in a record": {
			record.Record{"facts": []rows.Contradiction{{Severity: "FATAL"}}, "none": record.Record(nil)},
			`{"facts":[{"severity":"FATAL","token_id":null,"text":"","fact_ids":[]}],"none":{}}`,
		},
		"no facts": {[]rows.Fact(nil), `[]`},
		"numbers keep their kind": {
			rows.Assessment{Dims: dims, AssessedAt: "x"},
			`{"dims":{"none":null,"real":14400.0,"stored":2.0,"tiny":1e-05,"whole":14400},"class_reasons":[],"magnitude_basis":{},"horizon":{},"capture_chains":[],"assessed_at":"x","added_token_ids":[]}`,
		},
		"lists inside a fact": {
			rows.Fact{ID: "OBS-1.1", Quote: "a\x00b<&>\U0001f600\xed\xa0\x80"},
			`{"fact_id":"OBS-1.1","type":"","quote":"ab<&>\ud83d\ude00","subject":"","predicate":"","object":"","state_claim":null,"directionality":"","evidence_class":"","verified":false,"verification_missing":null,"evidence":[],"supersedes":[],"approval_dependency":null,"milestone_id":null}`,
		},
		"layers in order": {
			rows.Beneficiaries{Layers: map[string]rows.Layer{"B": {}, "A": {Edges: []string{"EDG-1"}}}},
			`{"mapped_at":"","layers":{"A":{"status":"","edges":["EDG-1"],"note":null},"B":{"status":"","edges":[],"note":null}},"analysis_set":[],"no_credible_secondary_reason":null,"least_repriced":null,"edges":[],"added_token_ids":[]}`,
		},
		"card decision": {
			&rows.CardDecision{EntryPrice: &price, Decision: record.Record{"at": time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)}},
			`{"analysis_id":"","action":"","entry_price":"1.50","invalidation_price":null,"tracking_ended":false,"actionable":false,"decision":{"at":"2020-01-02T03:04:05Z"}}`,
		},
		"raw layout":       {rows.CardBody{Text: "t", RichMessage: json.RawMessage(`{ "n": 1.10 }`)}, `{"text":"t","rich_message":{"n":1.10}}`},
		"no layout":        {rows.CardBody{Text: "t"}, `{"text":"t","rich_message":null}`},
		"optional fields":  {rows.Entity{EntityID: "e", Role: "SUBJECT"}, `{"entity_id":"e","role":"SUBJECT"}`},
		"own marshaller":   {marshalled{}, `{"own":1.50}`},
		"values of a list": {[]any{1, "x", nil, []string(nil), map[string]int{"b": 2, "a": 1}}, `[1,"x",null,[],{"a":1,"b":2}]`},
	} {
		var docs documents
		if got := docs.add(c.in); got != c.want || docs.err != nil {
			t.Errorf("%s:\ngot  %v (%v)\nwant %v", name, got, docs.err, c.want)
		}
	}
}

func TestADocumentThatIsNotJSONIsRefused(t *testing.T) {
	var docs documents
	for _, broken := range []any{
		record.Record{"x": math.NaN()}, []any{math.Inf(1)}, json.RawMessage(`{`), rows.CardBody{RichMessage: json.RawMessage(`]`)},
		map[string]any{"a": make(chan int)}, map[int]string{1: "x"}, struct{ A chan int }{},
	} {
		docs.err = nil
		if got := docs.add(broken); got != nil || docs.err == nil {
			t.Errorf("%#v gave %v", broken, got)
		}
	}
	first := docs.err
	docs.add(json.RawMessage(`{`))
	if docs.err != first {
		t.Errorf("the first error was replaced: %v", docs.err)
	}
}
