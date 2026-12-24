package doc

import (
	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func First(r record.Record, keys ...string) any {
	for _, key := range keys {
		if value, ok := r[key]; ok {
			return value
		}
	}
	return nil
}

func FirstTruthy(r record.Record, keys ...string) any {
	for _, key := range keys {
		if value := r[key]; record.Truthy(value) {
			return value
		}
	}
	return nil
}

func Map(v any) record.Record {
	return record.Map(record.Record{"": v}, "")
}

func MapAt(r record.Record, path ...string) record.Record {
	return Map(record.Path(r, path...))
}

func Records(r record.Record, keys ...string) []record.Record {
	var out []record.Record
	for _, key := range keys {
		for _, item := range record.List(r, key) {
			if found := Map(item); found != nil {
				out = append(out, found)
			}
		}
	}
	return out
}

func List(r record.Record, keys ...string) []any {
	var out []any
	for _, key := range keys {
		out = append(out, record.List(r, key)...)
	}
	return out
}

func Is(v any, truth bool) bool {
	actual, ok := v.(bool)
	return ok && actual == truth
}

func Positive(v any) (bool, error) {
	if !record.Truthy(v) {
		return false, nil
	}
	value, err := num.FromAny(v)
	return value.Sign() > 0, err
}
