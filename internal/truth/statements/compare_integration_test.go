//go:build integration

package statements

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
)

type rowComparison struct {
	comparison
	fields map[string]bool
}

func documents[T any](rows []T, err error) ([]map[string]any, error) {
	found := make([]map[string]any, len(rows))
	for i, row := range rows {
		found[i] = map[string]any{}
		value := reflect.ValueOf(row)
		for n := range value.NumField() {
			name, _, _ := strings.Cut(value.Type().Field(n).Tag.Get("json"), ",")
			found[i][name] = value.Field(n).Interface()
		}
	}
	return found, err
}

func (c *rowComparison) differ(field string) {
	if c.fields == nil {
		c.fields = map[string]bool{}
	}
	c.fields[field] = true
}

func (c *rowComparison) rows(statement string, want []any, got []map[string]any) {
	if statement == "series_health" {
		slices.SortFunc(got, func(a, b map[string]any) int { return strings.Compare(healthKey(a), healthKey(b)) })
		slices.SortFunc(want, func(a, b any) int {
			return strings.Compare(healthKey(a.(map[string]any)), healthKey(b.(map[string]any)))
		})
	}
	if statement == "flow_windows" {
		for _, row := range got {
			for _, side := range []string{"left_pieces", "right_pieces"} {
				row[side] = slices.Sorted(slices.Values(row[side].([]string)))
			}
		}
	}
	if len(want) != len(got) {
		c.add("%s: want %d rows, got %d: %v, not %v", statement, len(want), len(got), got, want)
		c.differ(fmt.Sprintf("rows %d>%d", len(want), len(got)))
		c.shared(statement, want, got)
		return
	}
	for i, row := range want {
		c.row(fmt.Sprintf("%s[%d]", statement, i), row.(map[string]any), got[i])
	}
}

func (c *rowComparison) shared(statement string, want []any, got []map[string]any) {
	for _, item := range want {
		row := item.(map[string]any)
		at := slices.IndexFunc(got, func(found map[string]any) bool { return rowKey(found) == rowKey(row) })
		if at >= 0 {
			c.row(statement+"["+rowKey(row)+"]", row, got[at])
		}
	}
}

func (c *rowComparison) row(at string, want, got map[string]any) {
	delete(want, "levels")
	if len(want) != len(got) {
		c.add("%s: want %d columns, got %d", at, len(want), len(got))
		c.differ("columns")
	}
	for _, name := range slices.Sorted(maps.Keys(want)) {
		before := len(c.problems)
		c.value(at+"."+name, want[name], got[name])
		if len(c.problems) > before {
			c.differ(name)
		}
	}
}

func rowKey(row map[string]any) string { return fmt.Sprint(row["window"], "|", healthKey(row)) }

func healthKey(row map[string]any) string {
	return fmt.Sprint(row["series"], "|", row["instrument_id"], "|", row["metric_key"], "|", row["kind"])
}
