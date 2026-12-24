package reaction

import (
	"slices"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func instant(value any) *time.Time {
	if value == nil {
		return nil
	}
	at, err := timeprec.ParseTime(value)
	if err != nil {
		panic(err)
	}
	return &at
}

func withoutReasons(values record.Object) record.Object {
	return slices.DeleteFunc(values, func(field record.Field) bool { return field.Key == "reasons" })
}

func benchmarkDocument(found record.Record) record.Record {
	var why any
	if found["r_raw"] == nil {
		why = "INCOMPLETE"
	}
	return record.Record{
		"r_raw": found["r_raw"], "r_raw_reason": why, "r_raw_method": "BASE_KLINE_CLOSE_LARGEST_SPOT_VENUE", "r_raw_venue": found["venue"],
		"price_start": found["price_start"], "price_start_observed_at": iso(found["price_start_observed_at"]),
		"price_end": found["price_end"], "price_end_observed_at": iso(found["price_end_observed_at"]),
		"not_applicable": []any{"r_btc_adj", "pctile", "spot_cvd", "oi", "funding", "liquidations"}, "reason": "NOT_APPLICABLE",
	}
}

func iso(value any) any {
	if value == nil {
		return nil
	}
	return timeprec.ISO(*instant(value))
}

func TestParity(t *testing.T) {
	one := func(fn func(args []any) any) func(golden.Case) (any, error) {
		return func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			return fn(args), nil
		}
	}
	golden.Run(t, "testdata/golden/reaction.jsonl.gz", map[string]func(golden.Case) (any, error){
		"anchor": one(func(args []any) any {
			event := args[0].(record.Record)
			at, kind := Anchor(rows.Event{
				EventTime: instant(event["event_time"]), StageVerified: event["stage_verified"] == true, PublicAt: instant(event["public_at"]),
				KnownAt: *instant(event["known_to_us_at"]),
			}, *instant(args[1]))
			return record.Object{{Key: "type", Value: kind}, {Key: "ts", Value: timeprec.ISO(at)}}
		}),
		"window": one(func(args []any) any {
			for _, point := range checkpoints {
				if point.name == args[1] {
					start, end := point.window(*instant(args[0]))
					return record.Object{{Key: "start", Value: timeprec.ISO(start)}, {Key: "end", Value: timeprec.ISO(end)}}
				}
			}
			return nil
		}),
		"values":    one(func(args []any) any { return withoutReasons(windowValues(args[0].(record.Record))) }),
		"benchmark": one(func(args []any) any { return benchmarkValues(benchmarkDocument(args[0].(record.Record))) }),
	}, golden.CompareOptions{})
}

func TestBybitLiquidationsBeforeTheConnectionAreUnknown(t *testing.T) {
	seen := 0
	for _, c := range golden.Load(t, "testdata/golden/reaction.jsonl.gz") {
		want, listed := map[string]any{
			"values-bybit-connected-before": nil, "values-bybit-connected-inside": "INCOMPLETE",
			"values-bybit-connected-a-second-late": "INCOMPLETE",
		}[c.Name]
		if !listed {
			continue
		}
		seen++
		args, err := golden.Args(c)
		if err != nil {
			t.Fatal(err)
		}
		values := windowValues(args[0].(record.Record))
		found, _ := values.Get("liquidations")
		short := record.Path(found.(record.Object).Record(), "complete_venues_total", "short")
		reasons, _ := values.Get("reasons")
		if why, _ := reasons.(record.Object).Get("liquidations"); why != want || (short == nil) != (want != nil) {
			t.Errorf("%s: total %v, reason %v, want %v", c.Name, short, why, want)
		}
	}
	if seen != 3 {
		t.Fatalf("read %d cases, want 3", seen)
	}
}
