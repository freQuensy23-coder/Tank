package toolschema_test

import (
	"math"
	"os"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/toolschema"
)

const tools = "../toolargs/testdata/config/skills/tank-event-analyst/tools.json"

func ordered(c golden.Case) ([]any, error) {
	decoded, err := record.DecodeOrdered(c.Args)
	if err != nil {
		return nil, err
	}
	return revive(decoded).([]any), nil
}

func revive(v any) any {
	switch x := v.(type) {
	case []any:
		for i := range x {
			x[i] = revive(x[i])
		}
	case record.Object:
		if len(x) == 1 && x[0].Key == "$float" {
			return math.NaN()
		}
		for i := range x {
			x[i].Value = revive(x[i].Value)
		}
	}
	return v
}

func dumps(v any) (string, error) {
	text, err := record.Dumps(v, record.Style{})
	return string(text), err
}

func parse(v any) (*toolschema.Schema, error) {
	raw, err := record.Dumps(v, record.Style{})
	if err != nil {
		return nil, err
	}
	return toolschema.Parse(raw)
}

func declared(t *testing.T) map[string]*toolschema.Schema {
	t.Helper()
	raw, err := os.ReadFile(tools)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := record.DecodeOrdered(raw)
	if err != nil {
		t.Fatal(err)
	}
	schemas := map[string]*toolschema.Schema{}
	for _, row := range decoded.([]any) {
		tool := row.(record.Object).Record()
		if schemas[record.Str(tool, "name")], err = parse(tool["input_schema"]); err != nil {
			t.Fatal(err)
		}
	}
	return schemas
}

func listed(found []string) []string {
	if found == nil {
		return []string{}
	}
	return found
}

func TestParity_schema_violations(t *testing.T) {
	schemas := declared(t)
	synthetic := func(run func(s *toolschema.Schema, v any) (any, error)) func(golden.Case) (any, error) {
		return func(c golden.Case) (any, error) {
			args, err := ordered(c)
			if err != nil {
				return nil, err
			}
			schema, err := parse(args[0])
			if err != nil {
				return nil, err
			}
			return run(schema, args[1])
		}
	}
	golden.Run(t, "testdata/golden/schemas.jsonl.gz", map[string]func(golden.Case) (any, error){
		"synthetic_violations": synthetic(func(s *toolschema.Schema, v any) (any, error) {
			return listed(s.Violations(v)), nil
		}),
		"synthetic_absent": synthetic(func(s *toolschema.Schema, v any) (any, error) {
			return dumps(s.AbsentOptionals(v))
		}),
		"tool_violations": func(c golden.Case) (any, error) {
			args, err := ordered(c)
			if err != nil {
				return nil, err
			}
			schema := schemas[args[0].(string)]
			kept := schema.AbsentOptionals(args[1])
			text, err := dumps(kept)
			return record.Record{"kept": text, "found": listed(schema.Violations(kept))}, err
		},
	}, golden.CompareOptions{})
}

func TestValidateNamesEveryViolationInOneError(t *testing.T) {
	schema, err := toolschema.Parse([]byte(`{"type":"object","required":["a"],"additionalProperties":false,"properties":{"a":{}}}`))
	if err != nil {
		t.Fatal(err)
	}
	err = schema.Validate(record.Record{"c": 1, "b": 2})
	if err == nil || err.Error() != "$: missing a\n$: unknown fields ['b', 'c']" {
		t.Errorf("got %v", err)
	}
	if err := schema.Validate(record.Record{"a": nil}); err != nil {
		t.Errorf("a valid value was refused: %v", err)
	}
}

func TestParseRefusesWhatItCannotCheck(t *testing.T) {
	for _, raw := range []string{
		`[]`, `{"type":"text"}`, `{"pattern":"\\d+"}`, `{"pattern":"("}`, `{"pattern":"[\\S]"}`,
		`{"properties":{"a":5}}`, `{"anyOf":[1]}`, `{"items":[]}`, `{`,
	} {
		if _, err := toolschema.Parse([]byte(raw)); err == nil {
			t.Errorf("%s was accepted", raw)
		}
	}
}
