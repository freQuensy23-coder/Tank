package card

import (
	"strconv"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/decision/doc"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/richmsg"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func named(fn func(in record.Record) (any, error)) func(golden.Case) (any, error) {
	return func(c golden.Case) (any, error) {
		args, err := golden.Decode(c.Args)
		if err != nil {
			return nil, err
		}
		return fn(doc.Map(args))
	}
}

func gate(g contracts.Gate, err error) (any, error) { return []any{g.OK, g.Reason}, err }

func at(value any) (time.Time, error) {
	if value == nil {
		return testkit.Now(), nil
	}
	return timeprec.ParseTime(value)
}

func TestParity_gates(t *testing.T) {
	cards := New()
	golden.Run(t, "testdata/golden/gates.jsonl.gz", map[string]func(golden.Case) (any, error){
		"alert_gate": named(func(in record.Record) (any, error) {
			now, err := at(in["now"])
			if err != nil {
				return nil, err
			}
			return gate(cards.AlertGate(contracts.AlertGateInput{
				Event:             record.Map(in, "event"),
				Assessment:        record.Map(in, "assessment"),
				Previous:          record.Map(in, "previous"),
				Decisions:         doc.Records(in, "decisions"),
				Now:               now,
				CompletingPartial: record.Truthy(in["completing_partial"]),
			}))
		}),
		"preliminary_gate": named(func(in record.Record) (any, error) {
			return gate(cards.PreliminaryGate(record.Map(in, "event"), record.Map(in, "assessment"),
				record.Map(in, "previous"), record.Truthy(in["previous_failed"])))
		}),
		"publication_immediate": named(func(in record.Record) (any, error) {
			return cards.PublicationImmediate(record.Map(in, "event"), record.Map(in, "assessment"),
				record.Map(in, "previous"), doc.Records(in, "decisions"))
		}),
	}, golden.CompareOptions{})
}

func input(in record.Record) contracts.CardInput {
	return contracts.CardInput{
		Event:         record.Map(in, "event"),
		Assessment:    record.Map(in, "assessment"),
		Beneficiaries: doc.Records(in, "beneficiaries"),
		Decisions:     doc.Records(in, "decisions"),
		MarketTruths:  doc.Records(in, "market_truths"),
		Kind:          record.Str(in, "kind"),
		What:          record.Str(in, "what"),
		Verdict:       record.Str(in, "verdict"),
		Why:           record.Strings(in, "why"),
		Unconfirmed:   record.Str(in, "unconfirmed"),
	}
}

func flat(value any, path string) []any {
	var out []any
	switch x := value.(type) {
	case record.Object:
		for key, item := range x.Items() {
			out = append(out, flat(item, path+"."+key)...)
		}
	case []any:
		for index, item := range x {
			out = append(out, flat(item, path+"["+strconv.Itoa(index)+"]")...)
		}
	default:
		out = append(out, []any{path, value})
	}
	return out
}

func TestParity_compose_card(t *testing.T) {
	cards := New()
	golden.Run(t, "testdata/golden/cards.jsonl.gz", map[string]func(golden.Case) (any, error){
		"compose": named(func(in record.Record) (any, error) {
			text, err := cards.Compose(input(in))
			if err != nil {
				return nil, err
			}
			message, err := cards.RichMessage(text, record.Map(in, "assessment"))
			return record.Record{
				"text": text,
				"html": cards.LegacyHTML(text),
				"rich": flat(message, ""),
				"flat": richmsg.Flatten(message),
			}, err
		}),
	}, golden.CompareOptions{})
}
