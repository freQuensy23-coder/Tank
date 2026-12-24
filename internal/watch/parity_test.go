package watch

import (
	"context"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/condexpr"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func instant(text string) time.Time {
	at, err := timeprec.ParseTime(text)
	if err != nil {
		panic(err)
	}
	return at
}

func arguments(c golden.Case) ([]any, error) {
	decoded, err := record.Decode(c.Args)
	if err != nil {
		return nil, err
	}
	return decoded.([]any), nil
}

func TestParity_metric_value(t *testing.T) {
	golden.Run(t, "testdata/golden/metrics.jsonl.gz", map[string]func(golden.Case) (any, error){
		"metric_value": func(c golden.Case) (any, error) {
			args, err := arguments(c)
			if err != nil {
				return nil, err
			}
			return MetricValue(args[0].(record.Record), args[1].(record.Record), args[2].(string), args[3].(string))
		},
		"depth_ratio": func(c golden.Case) (any, error) {
			args, err := arguments(c)
			if err != nil {
				return nil, err
			}
			return DepthRatio(args[0].(record.Record))
		},
		"funding_state": func(c golden.Case) (any, error) {
			args, err := arguments(c)
			if err != nil {
				return nil, err
			}
			return FundingState(args[0].(record.Record)), nil
		},
	}, golden.CompareOptions{})
}

func TestParity_eval_conditions(t *testing.T) {
	for _, file := range []string{"testdata/golden/conditions.jsonl.gz", "testdata/golden/shapes.jsonl.gz"} {
		golden.Run(t, file, map[string]func(golden.Case) (any, error){
			"conditions": func(c golden.Case) (any, error) {
				args, err := arguments(c)
				if err != nil {
					return nil, err
				}
				return replay(args)
			},
		}, golden.CompareOptions{})
	}
}

func replay(args []any) (any, error) {
	expr, err := condexpr.Parse(args[0])
	if err != nil {
		return nil, err
	}
	asked := condition{expr: expr, created: instant(args[1].(string)), needsClear: args[2].(bool)}
	series := map[time.Time]record.Record{}
	put := func(changes any) {
		for _, change := range changes.([]any) {
			pair := change.([]any)
			series[instant(pair[0].(string))] = pair[1].(record.Record)
		}
	}
	put(args[3])
	read := func(_ context.Context, at time.Time, _ bool) (reading, error) {
		found, truth := time.Time{}, record.Record{}
		for start, state := range series {
			if !start.After(at) && !start.Before(found) {
				found, truth = start, state
			}
		}
		return reading{at: at, truth: truth}, nil
	}
	results, cleared := []any{}, false
	for _, s := range args[4].([]any) {
		step := s.(record.Record)
		put(step["corrected"])
		asked.event = record.Record{"event_state": step["state"], "contradiction_fatal": false}
		got, err := asked.evaluate(context.Background(), instant(record.Str(step, "cutoff")), read)
		if err != nil {
			return nil, err
		}
		if got.cleared {
			cleared, asked.needsClear = true, false
		}
		result := record.Record{"status": "ARMED", "cleared": cleared}
		if got.fired {
			result["status"], result["counters"] = "FIRED", got.counters
			return append(results, result), nil
		}
		results = append(results, result)
	}
	return results, nil
}
