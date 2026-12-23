package model

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

var columnTypes = map[string]ColumnType{
	"text":        Text,
	"text[]":      TextArray,
	"integer":     Int,
	"bigint":      BigInt,
	"smallint":    SmallInt,
	"numeric":     Numeric,
	"real":        Real,
	"boolean":     Bool,
	"timestamptz": Timestamptz,
	"jsonb":       JSONB,
	"char(1)":     Char,
	"char(64)":    Char,
}

var (
	tables    = registry()
	positions = index(tables)
)

func columns(text string) []Column {
	var out []Column
	for _, part := range strings.Split(text, ",") {
		name, kind, _ := strings.Cut(strings.TrimSpace(part), " ")
		kind, required := strings.CutSuffix(kind, "!")
		columnType, known := columnTypes[kind]
		if !known {
			panic(fmt.Sprintf("unknown type %q of column %s", kind, name))
		}
		name, timed := strings.CutSuffix(name, "*")
		out = append(out, Column{Name: name, Type: columnType, Nullable: !required})
		if timed {
			out = append(out,
				Column{Name: name + "_prec", Type: Text, Nullable: true},
				Column{Name: name + "_prec_reason", Type: Text, Nullable: true})
		}
	}
	return out
}

func registry() []TableSpec {
	specs := append(documentTables(), marketTables()...)
	for i := range specs {
		specs[i].Precision = precision(specs[i])
	}
	return specs
}

func index(specs []TableSpec) map[Collection]int {
	out := make(map[Collection]int, len(specs))
	for i := range specs {
		out[specs[i].Name] = i
	}
	return out
}

func precision(spec TableSpec) map[string]string {
	out := map[string]string{}
	for _, column := range spec.Columns {
		if column.Type != Timestamptz {
			continue
		}
		name := column.Name + "_prec"
		if spec.Name == SourceItems && column.Name == "published_at" {
			name = "published_prec"
		}
		if slices.ContainsFunc(spec.Columns, func(c Column) bool { return c.Name == name }) {
			out[column.Name] = name
		}
	}
	return out
}

func (t TableSpec) clone() TableSpec {
	t.Columns = slices.Clone(t.Columns)
	t.Precision = maps.Clone(t.Precision)
	return t
}

func Spec(c Collection) (TableSpec, error) {
	i, ok := positions[c]
	if !ok {
		return TableSpec{}, fault.Value("Unknown collection: %s", string(c))
	}
	return tables[i].clone(), nil
}

func All() []TableSpec {
	out := make([]TableSpec, len(tables))
	for i, table := range tables {
		out[i] = table.clone()
	}
	return out
}
