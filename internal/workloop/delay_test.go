package workloop_test

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

func TestParity_retry_delay(t *testing.T) {
	golden.Run(t, "testdata/golden/delay.jsonl.gz", map[string]func(golden.Case) (any, error){
		"retry_delay": func(c golden.Case) (any, error) {
			var kind string
			var attempts int
			if err := json.Unmarshal(c.Args, &[]any{&kind, &attempts}); err != nil {
				return nil, err
			}
			first, most := 2*time.Second, 60*time.Second
			if kind == "FILTER_ITEM" || kind == "ROUTE_ITEM" {
				first, most = 15*time.Second, 900*time.Second
			}
			return int(workloop.Delay(attempts, first, most) / time.Second), nil
		},
	}, golden.CompareOptions{})
}

func TestDelayNeverPassesTheLargestValue(t *testing.T) {
	for _, tc := range []struct {
		attempt           int
		first, most, want time.Duration
	}{
		{-3, time.Second, time.Minute, time.Second},
		{0, time.Second, time.Minute, time.Second},
		{1, 15 * time.Second, 15 * time.Minute, 15 * time.Second},
		{7, 15 * time.Second, 15 * time.Minute, 15 * time.Minute},
		{1, time.Hour, time.Minute, time.Minute},
		{math.MaxInt, time.Second, math.MaxInt64, math.MaxInt64},
		{math.MaxInt, 0, time.Minute, 0},
		{40, time.Second, 24 * time.Hour, 24 * time.Hour},
	} {
		if got := workloop.Delay(tc.attempt, tc.first, tc.most); got != tc.want {
			t.Errorf("%+v: %v", tc, got)
		}
	}
}
