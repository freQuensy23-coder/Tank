package condexpr

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const defaultWindow = "W1H"

type Requirement struct {
	Metric string
	Window string
}

type Leaf struct {
	Metric  string
	Window  string
	Op      string
	Value   any
	Persist int
}

func (l Leaf) ReadsEvent() bool {
	return strings.HasPrefix(l.Metric, "event.") || strings.HasPrefix(l.Metric, "milestone.")
}

type Expr struct {
	Raw    any
	All    []Leaf
	Timed  bool
	DueAt  string
	Reason string

	paths     []string
	milestone bool
}

func (e Expr) Paths() []string { return slices.Clone(e.paths) }

func (e Expr) Milestone() bool { return e.milestone }

func (e Expr) Requirements() []Requirement {
	var out []Requirement
	for _, leaf := range e.All {
		if !leaf.ReadsEvent() {
			out = append(out, Requirement{Metric: leaf.Metric, Window: leaf.Window})
		}
	}
	return out
}

func Parse(raw any) (Expr, error) {
	expr := Expr{Raw: raw}
	fields, err := object(raw)
	if err != nil {
		return Expr{}, err
	}
	if due, ok := fields["review_at"]; ok {
		expr.Timed = true
		expr.DueAt = text(due)
		expr.Reason = text(fields["review_question"])
		return expr, nil
	}
	_, expr.milestone = fields["milestone"]
	if expr.milestone {
		_, metric := fields["metric"]
		_, all := fields["all"]
		if !metric && !all {
			return expr, nil
		}
	}
	if err := expr.collect(fields, "root"); err != nil {
		return Expr{}, err
	}
	return expr, nil
}

func (e *Expr) collect(fields record.Record, path string) error {
	if children, ok := fields["all"]; ok {
		list, ok := children.([]any)
		if !ok {
			return fault.Type("'%s' object is not iterable", typeName(children))
		}
		for i, child := range list {
			next, err := object(child)
			if err != nil {
				return err
			}
			if err := e.collect(next, path+strconv.Itoa(i)); err != nil {
				return err
			}
		}
		return nil
	}
	leaf, err := parseLeaf(fields)
	if err != nil {
		return err
	}
	e.All = append(e.All, leaf)
	e.paths = append(e.paths, path)
	return nil
}

func parseLeaf(fields record.Record) (Leaf, error) {
	for _, key := range []string{"metric", "op", "value"} {
		if _, ok := fields[key]; !ok {
			return Leaf{}, fault.Key(key)
		}
	}
	leaf := Leaf{Window: defaultWindow, Value: fields["value"], Persist: 1}
	for _, part := range []struct {
		key    string
		target *string
	}{{"metric", &leaf.Metric}, {"op", &leaf.Op}, {"window", &leaf.Window}} {
		value, ok := fields[part.key]
		if !ok {
			continue
		}
		s, ok := value.(string)
		if !ok {
			return Leaf{}, fault.Type("Watch condition %s must be a string, not '%s'", part.key, typeName(value))
		}
		*part.target = s
	}
	if persist, ok := fields["persist"]; ok && !leaf.ReadsEvent() {
		options, err := object(persist)
		if err != nil {
			return Leaf{}, err
		}
		if count, ok := options["count"]; ok {
			n, ok := record.Int(options, "count")
			if !ok {
				return Leaf{}, fault.Type("Watch condition persist.count must be an integer, not '%s'", typeName(count))
			}
			leaf.Persist = int(n)
		}
	}
	return leaf, nil
}

func object(v any) (record.Record, error) {
	switch x := v.(type) {
	case record.Record:
		return x, nil
	case record.Object:
		return x.Record(), nil
	}
	return nil, fault.Type("Watch expression must be an object, not '%s'", typeName(v))
}

func text(v any) string {
	if v == nil {
		return ""
	}
	return record.PyStr(v)
}

func typeName(v any) string {
	switch v.(type) {
	case nil:
		return "NoneType"
	case bool:
		return "bool"
	case string:
		return "str"
	case json.Number, int, int32, int64, uint64:
		return "int"
	case float64:
		return "float"
	case []any, []string:
		return "list"
	case record.Record, record.Object:
		return "dict"
	}
	return "decimal.Decimal"
}
