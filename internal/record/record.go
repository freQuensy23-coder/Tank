package record

import (
	"encoding/json"
	"iter"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pyrepr"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
)

type Record = map[string]any

type Field struct {
	Key   string
	Value any
}

type Object []Field

func (o Object) Get(key string) (value any, ok bool) {
	for _, field := range o {
		if field.Key == key {
			return field.Value, true
		}
	}
	return nil, false
}

func (o Object) Set(key string, value any) Object {
	for i := range o {
		if o[i].Key == key {
			o[i].Value = value
			return o
		}
	}
	return append(o, Field{Key: key, Value: value})
}

func (o Object) Record() Record {
	out := make(Record, len(o))
	for _, field := range o {
		out[field.Key] = field.Value
	}
	return out
}

func (o Object) Items() iter.Seq2[string, any] {
	return func(yield func(string, any) bool) {
		for _, field := range o {
			if !yield(field.Key, field.Value) {
				return
			}
		}
	}
}

func normalize(v any) (any, error) {
	switch x := v.(type) {
	case nil, bool, string, float64, []any, Record, Object, pydec.Dec, time.Time:
		return v, nil
	case json.Number:
		return normalizeNumber(x)
	case int:
		return json.Number(strconv.Itoa(x)), nil
	case int64:
		return json.Number(strconv.FormatInt(x, 10)), nil
	case []string:
		return anySlice(x), nil
	case []Record:
		return anySlice(x), nil
	case pyrepr.Items:
		out := Object{}
		for key, value := range x.Items() {
			out = append(out, Field{Key: key, Value: value})
		}
		return out, nil
	}
	return normalizeReflected(reflect.ValueOf(v))
}

func anySlice[T any](values []T) []any {
	out := make([]any, len(values))
	for i, value := range values {
		out[i] = value
	}
	return out
}

func normalizeNumber(n json.Number) (any, error) {
	text := string(n)
	digits := strings.TrimPrefix(text, "-")
	if digits == "" {
		return nil, fault.Value("invalid number literal: %s", pyrepr.String(text))
	}
	if strings.Trim(digits, "0123456789") != "" {
		f, err := strconv.ParseFloat(text, 64)
		if err != nil && f == 0 || strings.Trim(text, "+-.0123456789eE") != "" {
			return nil, fault.Value("invalid number literal: %s", pyrepr.String(text))
		}
		return f, nil
	}
	if digits[0] == '0' {
		digits = strings.TrimLeft(digits, "0")
		if digits == "" {
			return json.Number("0"), nil
		}
		if text[0] == '-' {
			digits = "-" + digits
		}
		return json.Number(digits), nil
	}
	return n, nil
}

func normalizeReflected(v reflect.Value) (any, error) {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return nil, nil
		}
		return normalize(v.Elem().Interface())
	case reflect.Bool:
		return v.Bool(), nil
	case reflect.String:
		return v.String(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return json.Number(strconv.FormatInt(v.Int(), 10)), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return json.Number(strconv.FormatUint(v.Uint(), 10)), nil
	case reflect.Float32, reflect.Float64:
		return v.Float(), nil
	case reflect.Slice, reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return nil, notSerializable("bytes")
		}
		out := make([]any, v.Len())
		for i := range out {
			out[i] = v.Index(i).Interface()
		}
		return out, nil
	case reflect.Map:
		if v.Type().Key().Kind() == reflect.String {
			out := make(Record, v.Len())
			for _, key := range v.MapKeys() {
				out[key.String()] = v.MapIndex(key).Interface()
			}
			return out, nil
		}
	}
	return nil, notSerializable(v.Type().Name())
}

func notSerializable(name string) error {
	return fault.Type("Object of type %s is not JSON serializable", name)
}

func Jsonable(v any) (any, error) {
	v, err := normalize(v)
	if err != nil {
		return nil, err
	}
	switch x := v.(type) {
	case pydec.Dec:
		return x.String(), nil
	case time.Time:
		return pytime.ISO(x), nil
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			if out[i], err = Jsonable(item); err != nil {
				return nil, err
			}
		}
		return out, nil
	case Record:
		out := make(Record, len(x))
		for key, item := range x {
			if out[key], err = Jsonable(item); err != nil {
				return nil, err
			}
		}
		return out, nil
	case Object:
		out := make(Object, len(x))
		for i, field := range x {
			out[i].Key = field.Key
			if out[i].Value, err = Jsonable(field.Value); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	return v, nil
}

func Clone(v any) any {
	switch x := v.(type) {
	case Record:
		return CloneRecord(x)
	case Object:
		if x == nil {
			return x
		}
		out := make(Object, len(x))
		for i, field := range x {
			out[i] = Field{Key: field.Key, Value: Clone(field.Value)}
		}
		return out
	case []any:
		return cloneSlice(x, Clone)
	case []string:
		return cloneSlice(x, func(s string) string { return s })
	case []Record:
		return cloneSlice(x, CloneRecord)
	}
	return v
}

func cloneSlice[T any](values []T, clone func(T) T) []T {
	if values == nil {
		return nil
	}
	out := make([]T, len(values))
	for i, value := range values {
		out[i] = clone(value)
	}
	return out
}

func CloneRecord(r Record) Record {
	if r == nil {
		return nil
	}
	out := make(Record, len(r))
	for key, value := range r {
		out[key] = Clone(value)
	}
	return out
}
