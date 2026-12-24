package sourceparse

import (
	"encoding/json"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const attributeError = fault.Kind("AttributeError")

type access struct {
	err error
}

func (a *access) fail(err error) any {
	if a.err == nil {
		a.err = err
	}
	return nil
}

func typeName(v any) string {
	switch x := v.(type) {
	case nil:
		return "NoneType"
	case string:
		return "str"
	case bool:
		return "bool"
	case json.Number:
		if strings.ContainsAny(string(x), ".eE") {
			return "float"
		}
		return "int"
	case float64:
		return "float"
	case []any:
		return "list"
	}
	return "dict"
}

func asObject(v any) (object record.Object, ok bool) {
	switch x := v.(type) {
	case record.Object:
		return x, true
	case record.Record:
		for key, value := range x {
			object = append(object, record.Field{Key: key, Value: value})
		}
		return object, true
	}
	return nil, false
}

func (a *access) at(v any, key string) any {
	if a.err != nil {
		return nil
	}
	switch x := v.(type) {
	case record.Object:
		if value, ok := x.Get(key); ok {
			return value
		}
		return a.fail(fault.Key(key))
	case record.Record:
		if value, ok := x[key]; ok {
			return value
		}
		return a.fail(fault.Key(key))
	case []any:
		return a.fail(fault.Type("list indices must be integers or slices, not str"))
	case string:
		return a.fail(fault.Type("string indices must be integers, not 'str'"))
	}
	return a.fail(fault.Type("'%s' object is not subscriptable", typeName(v)))
}

func (a *access) hashable(v any) {
	if name := typeName(v); a.err == nil && (name == "list" || name == "dict") {
		a.fail(fault.Type("unhashable type: '%s'", name))
	}
}

func (a *access) get(v any, key string, fallback any) any {
	if a.err != nil {
		return nil
	}
	switch x := v.(type) {
	case record.Object:
		if value, ok := x.Get(key); ok {
			return value
		}
		return fallback
	case record.Record:
		if value, ok := x[key]; ok {
			return value
		}
		return fallback
	}
	return a.fail(fault.Wrap(attributeError, nil, "'%s' object has no attribute 'get'", typeName(v)))
}

func (a *access) first(v any, keys ...string) any {
	var value any
	for _, key := range keys {
		if value = a.get(v, key, nil); record.Truthy(value) {
			break
		}
	}
	return value
}

func (a *access) items(v any) []any {
	if a.err != nil {
		return nil
	}
	switch x := v.(type) {
	case []any:
		return x
	case string:
		var list []any
		for _, r := range x {
			list = append(list, string(r))
		}
		return list
	}
	if object, ok := asObject(v); ok {
		var list []any
		for key := range object.Items() {
			list = append(list, key)
		}
		return list
	}
	a.fail(fault.Type("'%s' object is not iterable", typeName(v)))
	return nil
}

func (a *access) join(parts ...any) string {
	var b strings.Builder
	var left any
	for i, part := range parts {
		if a.err != nil {
			return ""
		}
		text, ok := part.(string)
		if i == 0 {
			left = part
		}
		_, leftText := left.(string)
		switch {
		case i == 0 && ok, ok && leftText:
			b.WriteString(text)
		case i == 0:
			continue
		case leftText:
			a.fail(fault.Type(`can only concatenate str (not "%s") to str`, typeName(part)))
		case typeName(left) == "list":
			a.fail(fault.Type(`can only concatenate list (not "%s") to list`, typeName(part)))
		default:
			a.fail(fault.Type("unsupported operand type(s) for +: '%s' and '%s'", typeName(left), typeName(part)))
		}
	}
	return b.String()
}

func textOf(v any) string {
	if !record.Truthy(v) {
		return ""
	}
	return parseText(record.PyStr(v))
}

func plain(v any) any {
	switch x := v.(type) {
	case record.Object:
		out := make(record.Record, len(x))
		for key, value := range x.Items() {
			out[key] = plain(value)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, value := range x {
			out[i] = plain(value)
		}
		return out
	}
	return v
}

func plainRecord(row record.Record) record.Record {
	for key, value := range row {
		row[key] = plain(value)
	}
	return row
}

func merge(target record.Record, parts ...record.Record) record.Record {
	for _, part := range parts {
		for key, value := range part {
			target[key] = value
		}
	}
	return target
}

func blank(s string) bool {
	return pytext.Strip(s) == ""
}
