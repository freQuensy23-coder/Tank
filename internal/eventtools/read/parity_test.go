package read

import (
	"math"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestParity_rules(t *testing.T) {
	s := tools(t, noMarket{})
	golden.Run(t, "testdata/golden/rules.jsonl.gz", map[string]func(golden.Case) (any, error){
		"relevance": given(func(args []any) (any, error) {
			terms := queryTerms(text(args[0]))
			return record.Record{"terms": append([]string{}, terms...), "relevance": relevance(terms, text(args[1]))}, nil
		}),
		"series":  given(func(args []any) (any, error) { return compactSeries(args[0]), nil }),
		"unlocks": given(unlocks),
		"volume": given(func(args []any) (any, error) {
			return volume(s.registry, text(args[0]), args[1].(record.Record)), nil
		}),
		"registry": given(func(args []any) (any, error) {
			filters := args[0].(record.Record)
			result := s.registry.view(filters)
			if len(filters) > 0 {
				delete(result, "dependency_map")
			}
			return result, nil
		}),
	}, golden.CompareOptions{})
}

func unlocks(args []any) (any, error) {
	list := newestSchedule([]rows.SupplyObs{
		{Kind: rows.SupplyLending, Payload: record.Record{"unlocks": []any{record.Record{"label": "wrong"}}}},
		{
			TokenID: "uniswap:UNI", Kind: rows.SupplyUnlocks, TS: testkit.Now().Add(-time.Hour),
			Payload: record.Record{"unlocks": args[0]},
		},
	})
	shown, err := list.around(testkit.Now())
	if err != nil {
		return nil, err
	}
	summary, err := list.summary(testkit.Now())
	return record.Record{"unlocks": shown, "summary": summary}, err
}

func volume(known registry, token string, given record.Record) record.Record {
	found := map[string]ticker{}
	for id, value := range given {
		row := record.Record{"age": value.([]any)[2]}
		age, _ := record.Float(row, "age")
		reading := ticker{
			at:     testkit.Now().Add(-time.Duration(math.Round(age*1e6)) * time.Microsecond),
			native: pydec.MustParse(text(value.([]any)[0])),
		}
		if usd := text(value.([]any)[1]); usd != "" {
			reading.usd = ptr(pydec.MustParse(usd))
		}
		found[id] = reading
	}
	return coveredVolume(token, known.spots(token), found, testkit.Now()).view
}
