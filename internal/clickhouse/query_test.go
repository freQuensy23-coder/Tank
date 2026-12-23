package clickhouse

import (
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func arguments(t *testing.T, c golden.Case) []any {
	t.Helper()
	decoded, err := record.Decode(c.Args)
	if err != nil {
		t.Fatal(err)
	}
	return decoded.([]any)
}

func typed(t *testing.T, value any, kind string) any {
	t.Helper()
	var err error
	switch {
	case strings.HasPrefix(kind, "DateTime64"):
		value, err = timeprec.ParseTime(value)
	case kind == "Decimal":
		value, err = num.FromAny(value)
	}
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestParity_clickhouse(t *testing.T) {
	golden.Run(t, "testdata/golden/clickhouse.jsonl.gz", map[string]func(golden.Case) (any, error){
		"literal": func(c golden.Case) (any, error) {
			args := arguments(t, c)
			kind := args[1].(string)
			return Literal(typed(t, args[0], kind), kind)
		},
		"predicate": func(c golden.Case) (any, error) {
			var q Query
			for _, row := range arguments(t, c)[0].([]any) {
				part := row.([]any)
				kind := part[2].(string)
				q.Where(part[0].(string) + " " + q.Param(typed(t, part[1], kind), kind))
			}
			return map[string]any{"predicate": q.Predicate(), "params": q.Params()}, nil
		},
		"rewrite": func(c golden.Case) (any, error) {
			args := arguments(t, c)
			return rewrite(args[0].(string), args[1].(string)), nil
		},
	}, golden.CompareOptions{})
}

func TestAnUnsupportedValueNeverBorrowsAnotherParameter(t *testing.T) {
	var q Query
	broken := q.Param(nil, "String")
	good := q.Param("x", "String")
	list := q.Param([]any{nil}, "Array(String)")
	if broken != "{p0:String}" || good != "{p1:String}" || list != "{p2:Array(String)}" {
		t.Fatalf("%s %s %s", broken, good, list)
	}
	if len(q.Params()) != 1 || q.Params()["p1"] != "x" {
		t.Fatalf("%v", q.Params())
	}
}

func TestTimeAlwaysHasSixDigitsInUTC(t *testing.T) {
	at := time.Date(2026, 10, 27, 13, 0, 0, 250000000, time.FixedZone("", 3*3600))
	if got := Time(at); got != "2026-10-27 10:00:00.250000" {
		t.Fatal(got)
	}
}
