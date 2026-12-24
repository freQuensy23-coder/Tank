package truth

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/condexpr"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/truth/condition"
	"github.com/freQuensy23-coder/Tank/internal/truth/flow"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
	"github.com/freQuensy23-coder/Tank/internal/truth/quality"
)

func worlds(t *testing.T) []flow.Input {
	t.Helper()
	var inputs []flow.Input
	for _, c := range golden.Load(t, "testdata/golden/worlds.jsonl.gz") {
		if c.Error == nil {
			in, _ := inputOf(t, c)
			inputs = append(inputs, in)
		}
	}
	return inputs
}

func text(t *testing.T, document record.Record) []byte {
	t.Helper()
	encoded, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

func measured(t *testing.T, in flow.Input) record.Record {
	t.Helper()
	truth, err := document(in)
	if err != nil {
		t.Fatal(err)
	}
	return truth
}

func TestLowConfidenceNeverNamesAMove(t *testing.T) {
	low := 0
	for _, in := range worlds(t) {
		truth := measured(t, in)
		if record.Path(truth, "data_confidence", "class") != quality.Low {
			continue
		}
		low++
		if truth["move_class"] != condition.Unknown || truth["class_confidence"] != quality.Low {
			t.Errorf("%v %v", truth["move_class"], truth["class_confidence"])
		}
	}
	if low == 0 {
		t.Fatal("no world has a low confidence")
	}
}

func TestAtMostThreeFactsAndEachIsMeasured(t *testing.T) {
	for _, in := range worlds(t) {
		truth := measured(t, in)
		texts, _ := truth["decisive_facts"].([]any)
		details, _ := truth["decisive_fact_details"].([]any)
		if len(texts) > 3 || len(texts) != len(details) {
			t.Fatalf("%d texts, %d details", len(texts), len(details))
		}
		for i, given := range details {
			detail := given.(record.Record)
			said := texts[i].(string)
			unit, window := record.Str(detail, "unit"), record.Str(detail, "window")
			if detail["value"] == nil || unit == "" || window == "" || !strings.Contains(said, unit) || !strings.Contains(said, window) {
				t.Errorf("%v", detail)
			}
		}
	}
}

func TestACalculationIsRepeatableAndDoesNotChangeItsInput(t *testing.T) {
	for _, in := range worlds(t) {
		first := text(t, measured(t, in))
		if _, err := condition.Values(in, []condexpr.Requirement{{Metric: "mt.move_class"}, {Metric: "dc.class"}}); err != nil && err.Error() != "anchor must precede cutoff" {
			t.Fatal(err)
		}
		if !bytes.Equal(first, text(t, measured(t, in))) {
			t.Fatal("the second calculation differs")
		}
	}
}

func TestCalculationsWithOtherThresholdsDoNotAffectEachOther(t *testing.T) {
	strict, err := model.NewParams(record.Record{"min_spot_venues": 3, "significant_flow_sigma": 1000000})
	if err != nil {
		t.Fatal(err)
	}
	inputs := worlds(t)
	inputs = inputs[:min(len(inputs), 12)]
	alone := make([][2][]byte, len(inputs))
	differ := false
	for i, in := range inputs {
		other := in
		other.Params = strict
		alone[i] = [2][]byte{text(t, measured(t, in)), text(t, measured(t, other))}
		differ = differ || !bytes.Equal(alone[i][0], alone[i][1])
	}
	if !differ {
		t.Fatal("the thresholds change nothing")
	}
	var group sync.WaitGroup
	for i, in := range inputs {
		for side, params := range []model.Params{in.Params, strict} {
			group.Go(func() {
				own := in
				own.Params = params
				truth, err := document(own)
				if err != nil {
					t.Error(err)
					return
				}
				if encoded, err := json.Marshal(truth); err != nil || !bytes.Equal(encoded, alone[i][side]) {
					t.Errorf("world %d differs beside others: %v", i, err)
				}
			})
		}
	}
	group.Wait()
}

func TestAConditionEqualsTheSameFieldOfTheWholeTruth(t *testing.T) {
	compared := 0
	for _, in := range worlds(t) {
		if in.Snapshot.AnchorTime() == nil {
			continue
		}
		whole := measured(t, in)
		values, err := condition.Values(in, []condexpr.Requirement{{Metric: "mt.move_class", Window: model.W1H}, {Metric: "mt.divergence_state", Window: model.W1H}})
		if err != nil {
			t.Fatal(err)
		}
		if values["move_class"] == nil {
			continue
		}
		compared++
		if values["divergence"] == nil || values["move_class"] != whole["move_class"] || !reflect.DeepEqual(values["divergence"], whole["divergence"]) {
			t.Errorf("%v %v, whole %v %v", values["move_class"], values["divergence"], whole["move_class"], whole["divergence"])
		}
	}
	if compared == 0 {
		t.Fatal("nothing was compared")
	}
}
