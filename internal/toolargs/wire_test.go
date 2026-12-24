package toolargs_test

import (
	"context"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/toolargs"
)

func TestArgumentsAreReadAsTheOldAgentServiceSentThem(t *testing.T) {
	for raw, want := range map[string]string{
		"":                                `{}`,
		" \n":                             `{}`,
		`{"n":5.0}`:                       `{"n": 5}`,
		`{"n":-0.0}`:                      `{"n": 0}`,
		`{"n":-0}`:                        `{"n": 0}`,
		`{"n":1e2}`:                       `{"n": 100}`,
		`{"n":2.50}`:                      `{"n": 2.5}`,
		`{"n":9007199254740993}`:          `{"n": 9007199254740992}`,
		`{"n":12345678901234567890}`:      `{"n": 12345678901234567000}`,
		`{"n":1e20}`:                      `{"n": 100000000000000000000}`,
		`{"n":1e21}`:                      `{"n": 1e+21}`,
		`{"n":1000000000000000000000}`:    `{"n": 1e+21}`,
		`{"n":NaN}`:                       `{"n": null}`,
		`{"n":1e999}`:                     `{"n": null}`,
		`{"n":[1.0,{"m":3.0,"k":"5.0"}]}`: `{"n": [1, {"m": 3, "k": "5.0"}]}`,
		"{\"text\":\"a\tb\nc\"}":          `{"text": "a\tb\nc"}`,
		`{"text":"\d+ \u12 \/ \" \\"}`:    `{"text": "\\d+ \\u12 / \" \\"}`,
	} {
		value, err := toolargs.Read([]byte(raw))
		if err != nil {
			t.Errorf("%s: %v", raw, err)
			continue
		}
		if got, err := record.Dumps(value, record.Style{}); err != nil || string(got) != want {
			t.Errorf("%s: got %s, %v, want %s", raw, got, err, want)
		}
	}
	for _, raw := range []string{`{"n":5`, `{"n":5}}`, `{'n':5}`} {
		if value, err := toolargs.Read([]byte(raw)); err == nil {
			t.Errorf("%s was read as %v", raw, value)
		}
	}
}

func TestAWholeNumberWithAFractionIsAnInteger(t *testing.T) {
	args, err := contract(t).Arguments(context.Background(), nil,
		contracts.ToolCall{Tool: "search_tank_items", Raw: []byte(`{"query":"x","days":7.0}`)})
	if err != nil {
		t.Fatal(err)
	}
	if days, ok := record.Int(args, "days"); !ok || days != 7 {
		t.Fatalf("days %v", args["days"])
	}
}
