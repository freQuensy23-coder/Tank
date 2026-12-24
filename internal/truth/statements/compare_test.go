package statements

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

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

func parameters(given map[string]any) values {
	found := values{}
	for name, value := range given {
		found[name] = value
		list, ok := value.([]any)
		if !ok {
			continue
		}
		found[name] = parameterList(list)
	}
	return found
}

func parameterList(list []any) any {
	if len(list) > 0 {
		if _, timed := list[0].(time.Time); timed {
			times := make([]time.Time, len(list))
			for i, item := range list {
				times[i] = item.(time.Time)
			}
			return times
		}
	}
	texts := make([]string, len(list))
	for i, item := range list {
		texts[i] = fmt.Sprint(item)
	}
	return texts
}

func whole(t *testing.T, value any) int64 {
	t.Helper()
	n, err := value.(json.Number).Int64()
	if err != nil {
		t.Fatal(err)
	}
	return n
}

type comparison struct {
	problems []string
	fields   map[string]bool
}

func (c *comparison) differ(field string) {
	if c.fields == nil {
		c.fields = map[string]bool{}
	}
	c.fields[field] = true
}

func (c *comparison) add(format string, args ...any) {
	c.problems = append(c.problems, fmt.Sprintf(format, args...))
}

func (c *comparison) value(at string, want, got any) {
	if v := reflect.ValueOf(got); v.IsValid() && v.Kind() == reflect.Pointer {
		got = nil
		if !v.IsNil() {
			got = v.Elem().Interface()
		}
	}
	if list, ok := want.([]any); ok {
		found := reflect.ValueOf(got)
		if found.Kind() != reflect.Slice || found.Len() != len(list) {
			c.add("%s: want %v, got %v", at, want, got)
			return
		}
		for i, item := range list {
			c.value(at+"["+strconv.Itoa(i)+"]", item, found.Index(i).Interface())
		}
		return
	}
	if !same(want, got) {
		c.add("%s: want %v, got %v", at, want, got)
	}
}

func same(want, got any) bool {
	if want == nil || got == nil {
		return want == nil && got == nil
	}
	if at, ok := want.(time.Time); ok {
		found, timed := got.(time.Time)
		return timed && found.Equal(at)
	}
	if flag, ok := got.(bool); ok {
		return want == flag || want == json.Number("1") && flag || want == json.Number("0") && !flag
	}
	a, numeric := number(want)
	b, also := number(got)
	if numeric && also {
		return a == b || math.Abs(a-b) <= max(1e-9*math.Abs(a), 1e-15)
	}
	return want == got
}

func number(value any) (float64, bool) {
	switch x := value.(type) {
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case golden.Decimal:
		f, err := strconv.ParseFloat(string(x), 64)
		return f, err == nil
	case pydec.Dec:
		return x.Float64(), true
	case float64:
		return x, true
	case int64:
		return float64(x), true
	}
	return 0, false
}

func (c *comparison) rows(statement string, want []any, got []map[string]any) {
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

func (c *comparison) shared(statement string, want []any, got []map[string]any) {
	for _, item := range want {
		row := item.(map[string]any)
		at := slices.IndexFunc(got, func(found map[string]any) bool { return rowKey(found) == rowKey(row) })
		if at >= 0 {
			c.row(statement+"["+rowKey(row)+"]", row, got[at])
		}
	}
}

func (c *comparison) row(at string, want, got map[string]any) {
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

func requestOf(t *testing.T, step map[string]any) Request {
	t.Helper()
	given, row := step["given"].(map[string]any), step["snapshot"].(map[string]any)
	end := given["end"].(time.Time)
	if row["cutoff"] == nil {
		row["cutoff"] = end
	}
	s, err := model.ParseSnapshot(row)
	if err != nil {
		t.Fatal(err)
	}
	if anchor, anchored := given["anchor_at"].(time.Time); anchored {
		s.Anchor = &model.EventAnchor{Type: model.KnownAt, Stamp: timeprec.Timestamp{Value: &anchor, Precision: timeprec.Exact}}
	}
	config, _ := given["config"].(map[string]any)
	p, err := model.NewParams(config)
	if err != nil {
		t.Fatal(err)
	}
	q, _ := NewRequest(s, p)
	q.End = end
	if start, set := given["start"].(time.Time); set {
		q.Start = start
	}
	return q
}

func windowsOf(value any) []model.Window {
	var windows []model.Window
	list, _ := value.([]any)
	for _, item := range list {
		pair := item.([]any)
		length, _ := number(pair[1])
		windows = append(windows, model.Window{Name: pair[0].(string), Length: time.Duration(math.Round(length*1e6)) * time.Microsecond})
	}
	return windows
}
