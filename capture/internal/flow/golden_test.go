package flow_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/flow"
	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/parity"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func play(acc *flow.Accumulator, inst *venue.Instrument, step []any) error {
	text := func(i int) string { value, _ := step[i].(string); return value }
	at := func(i int) time.Time { return pytime.MustParse(step[i]) }
	switch step[0] {
	case "trade":
		raw, err := pyval.Decode([]byte(text(1)))
		if err != nil {
			return err
		}
		trade, err := normalize.NormalizeTrade(inst, raw, testkit.Now(), "WS", normalize.NewFX())
		if err != nil {
			return err
		}
		acc.Add(trade, true)
	case "prove":
		acc.ProveRange(inst.ID, at(1), at(2), step[3] == true, "GOLDEN", text(4), testkit.Now())
	case "empty":
		acc.EmptyMinute(inst, at(1))
	case "boundary":
		acc.RegisterBoundaries(inst.ID, []time.Time{at(1)})
	case "gap":
		acc.MarkGap(inst.ID, at(1), at(2), text(3))
	case "reference":
		last := &flow.TradePoint{TradeID: text(2), Price: flow.AmountOf(pydec.MustParse(text(3))), TS: at(4)}
		acc.References[flow.RefKey(inst.ID, at(1))] = flow.ExplicitReference(at(1), last, "GOLDEN_REST", testkit.Now())
	default:
		return fmt.Errorf("unknown step %v", step[0])
	}
	return nil
}

func TestParity_FlowAccumulatorRecord(t *testing.T) {
	golden.Run(t, "testdata/golden/bars.jsonl.gz", map[string]func(golden.Case) (any, error){
		"flow_bars": func(c golden.Case) (any, error) {
			inst, args, err := parity.VectorArgs(c.Args)
			if err != nil {
				return nil, err
			}
			acc := flow.New()
			for _, step := range pyval.List(args[0]) {
				if err := play(acc, inst, pyval.List(step)); err != nil {
					return nil, err
				}
			}
			keys := make([]flow.Key, 0, len(acc.Bars))
			for key := range acc.Bars {
				keys = append(keys, key)
			}
			slices.SortFunc(keys, func(a, b flow.Key) int { return int(a.Minute - b.Minute) })
			found := make([]any, len(keys))
			for i, key := range keys {
				minute := key.MinuteTime()
				complete := flow.Covered(minute, minute.Add(time.Minute), acc.Bars[key].Coverage)
				if found[i], err = parity.Wire(acc.Record(key, &complete, testkit.Now())); err != nil {
					return nil, err
				}
			}
			return found, nil
		},
	}, golden.CompareOptions{})
}
