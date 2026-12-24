package decision

import (
	"reflect"
	"slices"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/decision/doc"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func sample() contracts.DecisionInput {
	return contracts.DecisionInput{
		Event: record.Record{
			"event_id": "e", "event_state": "LIVE", "state_verified": true, "next_milestone": record.Record{"name": "vote"},
		},
		Assessment:  record.Record{"class": "MAJOR", "certainty": "HIGH"},
		Beneficiary: record.Record{"token_id": "a:A", "role": "PRIMARY", "credible": true, "capture_class": "DIRECT"},
		MarketTruth: record.Record{
			"move_class":      "ORGANIC_MIXED",
			"data_confidence": record.Record{"class": "HIGH"},
			"liquidity":       record.Record{"liquidity_state": "NORMAL"},
			"relative":        record.Record{"repricing_band": "EARLY", "anchor": record.Record{"ref_price": "10"}},
		},
	}
}

func evaluate(t *testing.T, in contracts.DecisionInput) record.Record {
	t.Helper()
	out, err := engine(t).Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMilestoneConditionsAreLeftOut(t *testing.T) {
	conditions := doc.Records(evaluate(t, sample()), "conditions")
	if len(conditions) != 4 {
		t.Fatalf("%d conditions", len(conditions))
	}
	for _, condition := range conditions {
		if record.Path(condition, "expr", "metric") == "milestone.outcome" {
			t.Errorf("milestone condition %v", condition)
		}
	}
}

func TestDecisionCarriesVersionsAndOwnIDs(t *testing.T) {
	out := evaluate(t, sample())
	generation := testkit.Generation(t)
	want := []any{generation.Thresholds()["version"], generation.ConfigVersion(), generation.CodeVersion()}
	if got := []any{out["thresholds_version"], out["config_version"], out["code_version"]}; !reflect.DeepEqual(got, want) {
		t.Errorf("versions %v, want %v", got, want)
	}
	ids := []string{record.Str(out, "dec_id")}
	for _, condition := range doc.Records(out, "conditions") {
		ids = append(ids, record.Str(condition, "cond_id"))
	}
	slices.Sort(ids)
	if ids[0] == "" || len(slices.Compact(ids)) != 5 {
		t.Errorf("ids %v", ids)
	}
}

func TestEvaluateLeavesItsInputsAlone(t *testing.T) {
	in := sample()
	evaluate(t, in)
	if !reflect.DeepEqual(in, sample()) {
		t.Error("an input was changed")
	}
}

func TestNullContainersReadAsAbsent(t *testing.T) {
	in := sample()
	in.Event["contradictions"] = nil
	in.MarketTruth["relative"] = nil
	in.MarketTruth["spot"] = record.Record{"W4H": nil}
	if out := evaluate(t, in); out["action_rule"] != "A9" {
		t.Errorf("rule %v", out["action_rule"])
	}
}

func TestAnUnknownEntryPriceLeavesTheAnchorAsInvalidation(t *testing.T) {
	in := sample()
	relative := record.Map(in.MarketTruth, "relative")
	relative["entry_ref_price"] = nil
	relative["windows"] = record.Record{"EVENT": record.Record{"r_btc_adj": 0.01, "entry_ref_price": nil}}
	for _, condition := range doc.Records(evaluate(t, in), "conditions") {
		if condition["role"] == "INVALIDATION" && record.Path(condition, "expr", "metric") == "price.close_vs_level" {
			if level := record.Path(condition, "expr", "value"); level != "10" {
				t.Errorf("level %v", level)
			}
			return
		}
	}
	t.Error("no invalidation price")
}

func TestUnreadableNumbersAreRefused(t *testing.T) {
	for name, change := range map[string]func(in contracts.DecisionInput){
		"share": func(in contracts.DecisionInput) {
			in.MarketTruth["spot"] = record.Record{"W4H": record.Record{"cw_breadth": record.Record{"sell": "x"}}}
		},
		"anchor": func(in contracts.DecisionInput) {
			record.Map(in.MarketTruth, "relative")["anchor"] = record.Record{"ref_price": "x"}
		},
		"entry": func(in contracts.DecisionInput) { record.Map(in.MarketTruth, "relative")["entry_ref_price"] = "x" },
		"interest": func(in contracts.DecisionInput) {
			in.MarketTruth["derivatives"] = record.Record{"synchronized": record.Record{"native_beyond": true, "oi_native_chg_pct": "x"}}
		},
		"return": func(in contracts.DecisionInput) {
			in.Assessment["class"] = "STRUCTURAL_SHOCK"
			record.Map(in.MarketTruth, "relative")["windows"] = record.Record{"EVENT": record.Record{"r_btc_adj": "x"}}
		},
		"cutoff": func(in contracts.DecisionInput) { in.MarketTruth["cutoff"] = "x" },
	} {
		in := sample()
		change(in)
		if _, err := engine(t).Evaluate(in); err == nil {
			t.Errorf("%s was accepted", name)
		} else if kind := fault.KindOf(err); kind == "" {
			t.Errorf("%s: error without a kind: %v", name, err)
		}
	}
}

func TestIsPositive(t *testing.T) {
	e := engine(t)
	for action, want := range map[string]bool{
		"START": true, "WATCH_TO_START": true, "ADD": true, "HOLD": true, "WAIT": false, "DONT_CHASE": false, "REDUCE": false, "EXIT": false, "": false,
	} {
		if e.IsPositive(action) != want {
			t.Errorf("%q", action)
		}
	}
}

func TestNewNeedsItsDependencies(t *testing.T) {
	for _, deps := range []Deps{{}, {IDs: clock.NewSeqIDs()}, {Generation: testkit.Generation(t)}} {
		if _, err := New(deps); err == nil {
			t.Errorf("%+v was accepted", deps)
		}
	}
}
