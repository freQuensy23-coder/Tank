package model_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/model"
)

var pythonTypes = map[string]model.ColumnType{
	"text":          model.Text,
	"text[]":        model.TextArray,
	"int":           model.Int,
	"bigint":        model.BigInt,
	"smallint":      model.SmallInt,
	"numeric":       model.Numeric,
	"numeric(10,6)": model.Numeric,
	"real":          model.Real,
	"boolean":       model.Bool,
	"timestamptz":   model.Timestamptz,
	"jsonb":         model.JSONB,
	"char(1)":       model.Char,
	"char(64)":      model.Char,
}

func TestParity_table_registry(t *testing.T) {
	golden.Run(t, "testdata/golden/registry.jsonl.gz", map[string]func(golden.Case) (any, error){
		"table_names": func(golden.Case) (any, error) {
			names := []any{}
			for _, spec := range model.All() {
				names = append(names, string(spec.Name))
			}
			slices.SortFunc(names, func(a, b any) int { return slices.Compare([]byte(a.(string)), []byte(b.(string))) })
			return names, nil
		},
		"table": func(c golden.Case) (any, error) {
			var name string
			if err := json.Unmarshal(c.Args, &[]any{&name}); err != nil {
				return nil, err
			}
			var want struct{ Columns map[string]string }
			if err := json.Unmarshal(c.Out, &want); err != nil {
				return nil, err
			}
			spec, err := model.Spec(model.Collection(name))
			if err != nil {
				return nil, err
			}
			columns := map[string]any{}
			for _, column := range spec.Columns {
				columns[column.Name] = "unexpected"
				if kind, ok := pythonTypes[want.Columns[column.Name]]; ok && kind == column.Type {
					columns[column.Name] = want.Columns[column.Name]
				}
			}
			precision := map[string]any{}
			for field, name := range spec.Precision {
				precision[field] = name
			}
			return map[string]any{
				"columns":     columns,
				"append_only": spec.AppendOnly,
				"serial":      spec.Serial,
				"lean_key":    spec.LeanKey,
				"precision":   precision,
			}, nil
		},
	}, golden.CompareOptions{})
}

func TestUnknownCollection(t *testing.T) {
	_, err := model.Spec("ops.nothing")
	if err == nil || err.Error() != "Unknown collection: ops.nothing" || fault.KindOf(err) != string(fault.ValueError) {
		t.Fatalf("got %v", err)
	}
}

func TestColumnsFollowTheSpecOrder(t *testing.T) {
	spec, err := model.Spec(model.Contradictions)
	if err != nil {
		t.Fatal(err)
	}
	want := []model.Column{
		{Name: "contradiction_id", Type: model.Text, Nullable: true},
		{Name: "event_id", Type: model.Text, Nullable: true},
		{Name: "token_id", Type: model.Text, Nullable: true},
		{Name: "detected_at", Type: model.Timestamptz, Nullable: true},
		{Name: "detected_at_prec", Type: model.Text, Nullable: true},
		{Name: "detected_at_prec_reason", Type: model.Text, Nullable: true},
		{Name: "resolved_at", Type: model.Timestamptz, Nullable: true},
		{Name: "resolved_at_prec", Type: model.Text, Nullable: true},
		{Name: "resolved_at_prec_reason", Type: model.Text, Nullable: true},
	}
	if !slices.Equal(spec.Columns, want) {
		t.Fatalf("got %v", spec.Columns)
	}
}

func TestClickHouseCollections(t *testing.T) {
	var got []model.Collection
	for _, spec := range model.All() {
		if spec.ClickHouse {
			got = append(got, spec.Name)
		}
	}
	want := []model.Collection{model.BookSummaries, model.FlowBars, model.FundingRates, model.Klines, model.Liquidations, model.OpenInterest, model.Tickers}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestSpecReturnsACopy(t *testing.T) {
	first, err := model.Spec(model.Jobs)
	if err != nil {
		t.Fatal(err)
	}
	first.Columns[0].Name = "changed"
	first.Precision["run_after"] = "changed"
	model.All()[0].Columns[0].Name = "changed"
	second, err := model.Spec(model.Jobs)
	if err != nil {
		t.Fatal(err)
	}
	if second.Columns[0].Name != "job_id" || second.Precision["run_after"] != "run_after_prec" || model.All()[0].Columns[0].Name == "changed" {
		t.Fatal("a caller changed the registry")
	}
}
