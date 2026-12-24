package points_test

import (
	"testing"

	"github.com/freQuensy23-coder/Tank/capture/internal/parity"
	"github.com/freQuensy23-coder/Tank/capture/internal/points"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
)

func TestParity_Tickers(t *testing.T) {
	golden.Run(t, "testdata/golden/tickers.jsonl.gz", map[string]func(golden.Case) (any, error){
		"ticker": func(c golden.Case) (any, error) {
			decoded, err := pyval.Decode(c.Args)
			if err != nil {
				return nil, err
			}
			args, found := pyval.List(decoded), &collected{}
			raw, err := pyval.Decode([]byte(args[2].(string)))
			if err != nil {
				return nil, err
			}
			p := points.New(&pytime.Fixed{T: pytime.MustParse(args[3])}, found.sink)
			if err := p.Ticker(venue.FromRegistry(pyval.Map(args[1])), pyval.Map(raw)); err != nil {
				return nil, err
			}
			rows := make([]any, len(found.rows))
			for i, row := range found.rows {
				if rows[i], err = parity.Wire(row); err != nil {
					return nil, err
				}
			}
			return rows, nil
		},
	}, golden.CompareOptions{})
}
