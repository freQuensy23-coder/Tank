package condexpr

import (
	"encoding/json"
	"math"
	"slices"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func arguments(t *testing.T, raw json.RawMessage) []any {
	t.Helper()
	decoded, err := record.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	return decoded.([]any)
}

func TestParity_condexpr(t *testing.T) {
	golden.Run(t, "testdata/golden/condexpr.jsonl.gz", map[string]func(golden.Case) (any, error){
		"metrics": func(golden.Case) (any, error) {
			categorical := []string{}
			for _, metric := range append(SupportedMetrics(), "milestone.outcome", "liq.unknown") {
				if Categorical(metric) {
					categorical = append(categorical, metric)
				}
			}
			slices.Sort(categorical)
			return map[string]any{"supported": SupportedMetrics(), "categorical": categorical}, nil
		},
		"compare": func(c golden.Case) (any, error) {
			args := arguments(t, c.Args)
			return Compare(args[0], args[1].(string), args[2])
		},
		"requirements": func(c golden.Case) (any, error) {
			expr, err := Parse(arguments(t, c.Args)[0])
			if err != nil {
				return nil, err
			}
			out := [][]string{}
			for _, r := range expr.Requirements() {
				out = append(out, []string{r.Metric, r.Window})
			}
			return out, nil
		},
	}, golden.CompareOptions{})
}

func parse(t *testing.T, text string) Expr {
	t.Helper()
	raw, err := record.Decode([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	expr, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !record.Equal(expr.Raw, raw) {
		t.Fatalf("raw expression changed: %v", expr.Raw)
	}
	return expr
}

func TestNestedExpressionsKeepTheirCounterPaths(t *testing.T) {
	expr := parse(t, `{"all":[
		{"metric":"liq.spread_ratio","op":">","value":2,"persist":{"count":3,"unit":"consecutive_windows"}},
		{"all":[{"metric":"event.state","op":"==","value":"X","persist":{"count":4}},{"metric":"dc.class","window":"W4H","op":"in","value":["A"]}]}]}`)
	if want := []string{"root0", "root10", "root11"}; !slices.Equal(expr.Paths(), want) {
		t.Fatalf("paths %v, want %v", expr.Paths(), want)
	}
	if got := []int{expr.All[0].Persist, expr.All[1].Persist, expr.All[2].Persist}; !slices.Equal(got, []int{3, 1, 1}) {
		t.Fatalf("persistence %v", got)
	}
	if expr.All[0].Window != "W1H" || expr.All[2].Window != "W4H" || !expr.All[1].ReadsEvent() || expr.All[0].ReadsEvent() {
		t.Fatalf("leaves %+v", expr.All)
	}
}

func TestSingleLeafUsesTheRootPath(t *testing.T) {
	expr := parse(t, `{"metric":"dc.class","op":"==","value":"HIGH"}`)
	if !slices.Equal(expr.Paths(), []string{"root"}) || expr.Timed || expr.Milestone() {
		t.Fatalf("%+v", expr)
	}
}

func TestTimedReviewAndLegacyMilestone(t *testing.T) {
	timed := parse(t, `{"review_at":"2026-10-30T06:00:00Z","review_question":"Shipped?"}`)
	if !timed.Timed || timed.DueAt != "2026-10-30T06:00:00Z" || timed.Reason != "Shipped?" || len(timed.All) != 0 {
		t.Fatalf("%+v", timed)
	}
	legacy := parse(t, `{"milestone":{"kind":"launch"}}`)
	if !legacy.Milestone() || len(legacy.Requirements()) != 0 {
		t.Fatalf("%+v", legacy)
	}
}

func TestIncompleteLeafNamesTheMissingKey(t *testing.T) {
	for _, key := range []string{"metric", "op", "value"} {
		leaf := record.Record{"metric": "dc.class", "op": "==", "value": "HIGH"}
		delete(leaf, key)
		_, err := Parse(record.Record{"all": []any{leaf}})
		if fault.KindOf(err) != "KeyError" || err.Error() != "'"+key+"'" {
			t.Errorf("%s: %v", key, err)
		}
	}
	for _, raw := range []any{nil, "text", json.Number("1"), record.Record{"all": "x"}} {
		if _, err := Parse(raw); fault.KindOf(err) != "TypeError" {
			t.Errorf("%v: %v", raw, err)
		}
	}
}

func TestCompareAcceptsValuesBuiltInMemory(t *testing.T) {
	for _, c := range []struct {
		actual any
		op     string
		target any
		want   bool
	}{
		{math.NaN(), "==", math.NaN(), false},
		{math.Inf(1), ">", 1.0, false},
		{int64(3), ">=", 3, true},
		{"SELL", "in", []string{"BUY", "SELL"}, true},
		{record.Object{{Key: "kind", Value: "EXACT_STRICT_MAJORITY"}, {Key: "strict_majority", Value: true}}, ">", "0.50", true},
	} {
		if got, err := Compare(c.actual, c.op, c.target); err != nil || got != c.want {
			t.Errorf("%v %s %v: %v %v", c.actual, c.op, c.target, got, err)
		}
	}
}
