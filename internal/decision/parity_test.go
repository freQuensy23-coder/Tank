package decision

import (
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/decision/doc"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func engine(t *testing.T) *Engine {
	t.Helper()
	e, err := New(Deps{Generation: testkit.Generation(t), IDs: clock.NewSeqIDs()})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestParity_evaluate(t *testing.T) {
	e := engine(t)
	golden.Run(t, "testdata/golden/decisions.jsonl.gz", map[string]func(golden.Case) (any, error){
		"evaluate": func(c golden.Case) (any, error) {
			args, err := golden.Decode(c.Args)
			if err != nil {
				return nil, err
			}
			in := doc.Map(args)
			return e.Evaluate(contracts.DecisionInput{
				Event:       record.Map(in, "event"),
				Assessment:  record.Map(in, "assessment"),
				Beneficiary: record.Map(in, "beneficiary"),
				MarketTruth: record.Map(in, "market_truth"),
				OpenCall:    record.Map(in, "open_call"),
				Conditions:  doc.Records(in, "conditions"),
			})
		},
	}, golden.CompareOptions{
		Ignore: []string{"cond_id", "dec_id", "thresholds_version", "config_version", "code_version"},
	})
}
