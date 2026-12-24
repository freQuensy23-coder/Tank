package toolargs_test

import (
	"math"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/toolargs"
)

func TestParity_ModelContext_result(t *testing.T) {
	c := contract(t)
	golden.Run(t, "testdata/golden/results.jsonl.gz", map[string]func(golden.Case) (any, error){
		"unknown_result": recorded(c.Result),
	}, golden.CompareOptions{})
}

func TestSchemasKeepTheOrderAndLeaveOutTheRemovedTool(t *testing.T) {
	schemas, err := contract(t).Schemas()
	if err != nil || len(schemas) != 20 {
		t.Fatalf("got %d tools, %v", len(schemas), err)
	}
	source := string(files(t)[toolsFile])
	last := 0
	for _, schema := range schemas {
		at := strings.Index(source, `"name": "`+schema.Name+`"`)
		if at < last || schema.Description == "" || schema.Name == "propose_pattern" {
			t.Errorf("%s is out of place", schema.Name)
		}
		last = at
		decoded, err := record.DecodeOrdered(schema.Parameters)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := decoded.(record.Object).Get("properties"); !ok {
			t.Errorf("%s has no properties", schema.Name)
		}
	}
}

func TestSkeletonTakesFixedValues(t *testing.T) {
	c := contract(t)
	skeleton, err := c.Skeleton("record_event", record.Record{"is_event": true, "zeta": 1, "alpha": 2})
	if err != nil {
		t.Fatal(err)
	}
	out, err := record.Dumps(skeleton, record.Style{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"is_event": true`) || !strings.HasSuffix(string(out), `"alpha": 2, "zeta": 1}`) {
		t.Errorf("got %s", out)
	}
	if _, err := c.Skeleton("propose_pattern", nil); err == nil || err.Error() != "propose_pattern is not a tool of this agent" {
		t.Errorf("got %v", err)
	}
}

func TestNewRefusesABrokenToolList(t *testing.T) {
	for _, raw := range []string{
		`{}`, `[{"name":"a"}]`, `[{"input_schema":{}}]`, `[{"name":"a","input_schema":{}},{"name":"a","input_schema":{}}]`,
		`[{"name":"a","input_schema":{"type":"text"}}]`,
	} {
		broken := files(t)
		broken[toolsFile] = []byte(raw)
		if _, err := build(t, broken); err == nil {
			t.Errorf("%s was accepted", raw)
		}
	}
	for _, name := range []string{toolsFile, "sources.yaml"} {
		missing := files(t)
		delete(missing, name)
		if _, err := build(t, missing); err == nil {
			t.Errorf("a configuration without %s was accepted", name)
		}
	}
}

func TestResultsNeverShowPrecisionFieldsOrDigests(t *testing.T) {
	shown, err := contract(t).Result("get_event", record.Record{
		"detected_at": "x", "detected_at_prec": "EXACT", "detected_at_prec_reason": nil, "content_digest": "x",
		"cutoffPrec": "x", "precision": "EXACT", "nested": []record.Record{{"cutoff_prec_normalized": 1}},
	})
	if err != nil || shown != `{"detected_at":"x","nested":[{}],"precision":"EXACT"}` {
		t.Errorf("got %s, %v", shown, err)
	}
}

func TestResultDoesNotChangeTheValue(t *testing.T) {
	value := record.Record{"token_id": "world:WLD", "list": []any{record.Record{"id": 1}}}
	c := contract(t)
	if _, err := c.Result("get_item", value); err != nil {
		t.Fatal(err)
	}
	if !record.Equal(value, record.Record{"token_id": "world:WLD", "list": []any{record.Record{"id": 1}}}) {
		t.Errorf("the value changed: %v", value)
	}
	if _, err := c.Result("get_item", func() {}); err == nil {
		t.Error("a value that is not a document was accepted")
	}
	if c.Project(func() {}) != nil {
		t.Error("a value that is not a document was shown")
	}
	if _, err := c.Result("get_item", math.NaN()); err == nil {
		t.Error("a value that is not a number was accepted")
	}
}

func TestEveryIDFieldOfTheToolsIsChecked(t *testing.T) {
	raw := files(t)[toolsFile]
	decoded, err := record.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	var visit func(schema record.Record)
	visit = func(schema record.Record) {
		for name, property := range record.Map(schema, "properties") {
			if strings.HasSuffix(name, "_id") || strings.HasSuffix(name, "_ids") {
				if !toolargs.IsReference(name) {
					t.Errorf("%s is not checked", name)
				}
			}
			visit(property.(record.Record))
		}
		options := record.List(schema, "anyOf")
		for _, option := range options {
			visit(option.(record.Record))
		}
		if items := record.Map(schema, "items"); items != nil {
			visit(items)
		}
	}
	for _, tool := range decoded.([]any) {
		visit(field(tool, "input_schema").(record.Record))
	}
}
