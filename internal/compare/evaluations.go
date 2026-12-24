package compare

import (
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/decision"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	feedOwn    = "own"
	feedPython = "python"
)

func evaluate(d *Document, gen *config.Generation, raw []byte) error {
	if len(raw) == 0 {
		return nil
	}
	engine, err := decision.New(decision.Deps{Generation: gen, IDs: clock.SystemIDs{}})
	if err != nil {
		return err
	}
	value, err := record.Decode(raw)
	entries, listed := value.([]any)
	if err != nil || !listed {
		return fault.Value("The recorded evaluations cannot be read")
	}
	for _, value := range entries {
		entry, _ := value.(record.Record)
		given := record.Map(entry, "input")
		in := contracts.DecisionInput{
			Event: record.Map(given, "event"), Assessment: record.Map(given, "assessment"),
			Beneficiary: record.Map(given, "beneficiary"), MarketTruth: record.Map(given, "market_truth"),
			OpenCall: record.Map(given, "open_call"),
		}
		for _, condition := range record.List(given, "conditions") {
			row, _ := condition.(record.Record)
			in.Conditions = append(in.Conditions, row)
		}
		row := record.Record{
			"feed": feedPython, "event": in.Event["event_id"], "token_id": in.Beneficiary["token_id"],
			"cutoff": in.MarketTruth["cutoff"],
		}
		if answer, err := engine.Evaluate(in); err != nil {
			row["refused"] = err.Error()
		} else {
			row["decision"] = without(answer, "provenance", "code_version", "config_version", "thresholds_version")
		}
		if err := d.Add(Decisions, row); err != nil {
			return err
		}
	}
	return nil
}
