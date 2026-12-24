package card

import (
	"os"
	"reflect"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/decision/doc"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func file(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestPort_test_literal_prd_card_template(t *testing.T) {
	documents, err := record.DecodeRecord(file(t, "prd-card.json"))
	if err != nil {
		t.Fatal(err)
	}
	in := input(documents)
	in.Kind, in.Verdict = "FULL", "Approval changes access."
	in.Why = []string{"The approval is confirmed", "not estimable"}
	got, err := New().Compose(in)
	if err != nil {
		t.Fatal(err)
	}
	if want := string(file(t, "prd-card.txt")); got+"\n" != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func arguments(t *testing.T, c golden.Case) record.Record {
	t.Helper()
	args, err := golden.Decode(c.Args)
	if err != nil {
		t.Fatal(err)
	}
	return doc.Map(args)
}

func TestInputsAreNotChanged(t *testing.T) {
	cards := New()
	for _, c := range golden.Load(t, "testdata/golden/cards.jsonl.gz") {
		in := arguments(t, c)
		text, err := cards.Compose(input(in))
		if err == nil {
			_, err = cards.RichMessage(text, record.Map(in, "assessment"))
		}
		if (err != nil) != (c.Error != nil) {
			t.Fatalf("%s: %v", c.Name, err)
		}
		if !reflect.DeepEqual(in, arguments(t, c)) {
			t.Errorf("%s: an input of the card was changed", c.Name)
		}
	}
	for _, c := range golden.Load(t, "testdata/golden/gates.jsonl.gz") {
		in := arguments(t, c)
		event, assessment, previous := record.Map(in, "event"), record.Map(in, "assessment"), record.Map(in, "previous")
		if _, err := cards.AlertGate(contracts.AlertGateInput{
			Event: event, Assessment: assessment, Previous: previous, Decisions: doc.Records(in, "decisions"), Now: testkit.Now(),
		}); err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		if _, err := cards.PreliminaryGate(event, assessment, previous, false); err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		if !reflect.DeepEqual(in, arguments(t, c)) {
			t.Errorf("%s: an input of the gates was changed", c.Name)
		}
	}
}
