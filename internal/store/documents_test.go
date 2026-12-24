package store

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type label string

type inner struct {
	Shared string `json:"shared"`
}

type loose map[string]any

type sample struct {
	inner
	Skipped  string `json:"-"`
	Untagged int
	Text     label               `json:"text"`
	Ratio    float64             `json:"ratio"`
	Whole    int16               `json:"whole"`
	Missing  *string             `json:"missing"`
	None     []string            `json:"none"`
	Price    *pydec.Dec          `json:"price"`
	Raw      json.RawMessage     `json:"raw"`
	Tree     record.Record       `json:"tree"`
	Layers   map[string]*sample  `json:"layers,omitempty"`
	Any      any                 `json:"any"`
	Quiet    string              `json:"quiet,omitempty"`
	Loose    loose               `json:"loose"`
	Pair     [2]float64          `json:"pair"`
	At       *time.Time          `json:"at,omitempty"`
	Scores   map[label][]float64 `json:"scores"`
}

func TestRowDocumentsAreWrittenLikePythonValues(t *testing.T) {
	price := pydec.MustParse("1.50")
	moment := time.Date(2020, 2, 29, 23, 59, 59, 120000000, time.UTC)
	value := sample{
		inner: inner{Shared: "<s>"}, Skipped: "x", Untagged: 1, Text: "é\u2028", Ratio: 1, Whole: 2, Price: &price,
		Raw: json.RawMessage(`{"b": 1.50,"a":"\ud800"}`), Tree: record.Record{"b": 1e16, "a": 1.0},
		Layers: map[string]*sample{"z": nil}, Any: []any{2.0, 2, nil}, Loose: loose{"n": 3.0}, Pair: [2]float64{0, 0.1},
		At: &moment, Scores: map[label][]float64{"b": {1}, "a": {}},
	}
	const want = `{"shared":"<s>","Untagged":1,"text":"\u00e9\u2028","ratio":1.0,"whole":2,"missing":null,"none":null,"price":"1.50",` +
		`"raw":{"b": 1.50,"a":"\ud800"},"tree":{"a":1.0,"b":1e+16},"layers":{"z":null},"any":[2.0,2,null],"loose":{"n":3.0},"pair":[0.0,0.1],` +
		`"at":"2020-02-29T23:59:59.120000Z","scores":{"a":[],"b":[1.0]}}`
	got, err := marshalJSON(value)
	if err != nil || string(got) != want {
		t.Fatalf("%v\ngot  %s\nwant %s", err, got, want)
	}
	var back sample
	if err := unmarshalJSON(got, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back.Loose, value.Loose) || !reflect.DeepEqual(back.Tree, value.Tree) || string(back.Raw) != string(value.Raw) ||
		!reflect.DeepEqual(back.Any, []any{2.0, json.Number("2"), nil}) || back.Scores["b"][0] != 1 {
		t.Fatalf("%+v", back)
	}
	for _, broken := range []any{math.NaN(), []any{math.Inf(1)}, struct{ F float64 }{math.NaN()}} {
		if _, err := marshalJSONB(broken); fault.KindOf(err) != "ValueError" {
			t.Errorf("%v: %v", broken, err)
		}
	}
	if _, err := marshalJSON([]json.RawMessage{[]byte("{")}); err == nil {
		t.Error("invalid JSON was accepted")
	}
}
