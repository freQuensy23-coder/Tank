package watch

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/condexpr"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type reading struct {
	at    time.Time
	truth record.Record
}

type marketReader func(ctx context.Context, at time.Time, exact bool) (reading, error)

type condition struct {
	expr       condexpr.Expr
	created    time.Time
	needsClear bool
	event      record.Record
}

type verdict struct {
	fired, cleared bool
	counters       record.Record
}

type observation struct {
	matched bool
	view    record.Record
}

func (c condition) newest(cutoff time.Time) (marketCutoff time.Time, exact bool, lengths []time.Duration, err error) {
	lengths = make([]time.Duration, len(c.expr.All))
	var longest time.Duration
	for i, leaf := range c.expr.All {
		if lengths[i], err = windowLength(leaf.Window); err != nil {
			return cutoff, false, nil, err
		}
		if persistent(leaf) {
			longest = max(longest, lengths[i])
		}
	}
	if longest > 0 {
		return floor(cutoff, longest), true, lengths, nil
	}
	return cutoff, false, lengths, nil
}

func (c condition) reads(marketCutoff time.Time) bool {
	return slices.ContainsFunc(c.expr.All, func(leaf condexpr.Leaf) bool {
		return !leaf.ReadsEvent() && (!persistent(leaf) || marketCutoff.After(c.created))
	})
}

func (c condition) evaluate(ctx context.Context, cutoff time.Time, read marketReader) (verdict, error) {
	marketCutoff, exact, lengths, err := c.newest(cutoff)
	if err != nil {
		return verdict{}, err
	}
	latest := make([]observation, len(c.expr.All))
	allMatched, allObserved, allAvailable := true, true, true
	for i, leaf := range c.expr.All {
		if persistent(leaf) && !marketCutoff.After(c.created) {
			allMatched, allObserved = false, false
			continue
		}
		at := reading{at: cutoff}
		if !leaf.ReadsEvent() {
			var err error
			if at, err = read(ctx, marketCutoff, exact); err != nil {
				return verdict{}, err
			}
		}
		seen, err := c.observe(leaf, lengths[i], at)
		if err != nil {
			return verdict{}, err
		}
		latest[i] = seen
		allMatched = allMatched && seen.matched
		allAvailable = allAvailable && seen.view["data_available"] == true
	}
	if c.needsClear {
		return verdict{cleared: len(latest) > 0 && allObserved && allAvailable && !allMatched}, nil
	}
	if !allMatched {
		return verdict{}, nil
	}
	counters := record.Record{}
	for i, path := range c.expr.Paths() {
		leaf, view := c.expr.All[i], latest[i].view
		view["count"] = max(leaf.Persist, 1)
		if persistent(leaf) {
			history := []any{historyRow(latest[i])}
			for back := 1; back < leaf.Persist; back++ {
				end := marketCutoff.Add(-time.Duration(back) * lengths[i])
				if !end.After(c.created) {
					return verdict{}, nil
				}
				at, err := read(ctx, end, true)
				if err != nil {
					return verdict{}, err
				}
				seen, err := c.observe(leaf, lengths[i], at)
				if err != nil || !seen.matched {
					return verdict{}, err
				}
				history = append(history, historyRow(seen))
			}
			slices.Reverse(history)
			view["matched"], view["history"] = true, history
		}
		counters[path] = view
	}
	return verdict{fired: true, counters: counters}, nil
}

func persistent(leaf condexpr.Leaf) bool { return !leaf.ReadsEvent() && leaf.Persist > 1 }

func (c condition) observe(leaf condexpr.Leaf, length time.Duration, at reading) (observation, error) {
	value, err := MetricValue(at.truth, c.event, leaf.Metric, leaf.Window)
	if err != nil {
		return observation{}, err
	}
	matched, err := condexpr.Compare(value, leaf.Op, leaf.Value)
	if err != nil {
		return observation{}, err
	}
	view := record.Record{
		"window": floorDivide(at.at.Unix(), int64(length/time.Second)), "value": value,
		"data_available": value != nil, "unavailable_reason": nil, "cutoff": timeprec.ISO(at.at),
	}
	if value == nil {
		view["unavailable_reason"] = missingReason(at.truth, leaf)
	}
	return observation{matched: matched, view: view}, nil
}

func historyRow(seen observation) record.Record {
	row := record.Record{"matched": seen.matched}
	for _, name := range []string{"window", "value", "data_available", "unavailable_reason", "cutoff"} {
		row[name] = seen.view[name]
	}
	return row
}

func missingReason(truth record.Record, leaf condexpr.Leaf) string {
	for _, row := range record.List(record.Map(truth, "_condition_evaluation"), "proofs") {
		proof, _ := row.(record.Record)
		window := "W1H"
		if given, ok := proof["window"]; ok {
			window, _ = given.(string)
		}
		if proof["metric"] == leaf.Metric && window == leaf.Window {
			if reason := record.Str(proof, "reason"); reason != "" {
				return reason
			}
			break
		}
	}
	return "INCOMPLETE"
}

func windowLength(window string) (time.Duration, error) {
	text := strings.ToLower(strings.TrimLeft(window, "W"))
	if text != "" {
		unit, known := map[byte]time.Duration{'m': time.Minute, 'h': time.Hour, 'd': 24 * time.Hour}[text[len(text)-1]]
		count, err := strconv.ParseInt(text[:len(text)-1], 10, 32)
		if known && err == nil && count > 0 {
			return time.Duration(count) * unit, nil
		}
	}
	return 0, fault.Value("Unknown watch window")
}

func floor(at time.Time, length time.Duration) time.Time {
	seconds := int64(length / time.Second)
	return time.Unix(floorDivide(at.Unix(), seconds)*seconds, 0).UTC()
}

func floorDivide(a, b int64) int64 {
	quotient := a / b
	if a%b < 0 {
		quotient--
	}
	return quotient
}
