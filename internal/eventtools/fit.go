package eventtools

import (
	"fmt"
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	resultLimit = 40_000
	seriesKeep  = 7
	longestText = 4000
	leastText   = 250

	shortened = "Result shortened to fit the context: long series show their count and newest items, " +
		"long texts their start. The full records stay stored (get_item / get_event for one record)."
)

func fit(value any, limit int) (any, error) {
	whole, size, err := measured(value)
	if err != nil || size <= limit {
		return whole, err
	}
	fitted, now, err := measured(compactSeries(whole))
	for length := longestText; err == nil && now > limit && length >= leastText; length /= 2 {
		fitted, now, err = measured(clip(fitted, length))
	}
	if err != nil {
		return nil, err
	}
	note := record.Record{"original_bytes": size, "note": shortened}
	fields, isObject := fitted.(record.Record)
	switch {
	case now > limit && isObject:
		return record.Record{"_truncated": note, "keys": names(fields)}, nil
	case now > limit:
		return record.Record{"_truncated": note, "keys": nil}, nil
	case isObject:
		fields["_truncated"] = note
		return fields, nil
	}
	return record.Record{"items": fitted, "_truncated": note}, nil
}

func measured(value any) (plain any, size int, err error) {
	if plain, err = record.Jsonable(value); err != nil {
		return nil, 0, err
	}
	plain = each(plain, func(item any) any { return item })
	text, err := record.Canonical(plain)
	return plain, len(text), err
}

func each(value any, change func(any) any) any {
	switch x := value.(type) {
	case record.Object:
		return each(x.Record(), change)
	case record.Record:
		out := make(record.Record, len(x))
		for key, item := range x {
			out[key] = each(item, change)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = each(item, change)
		}
		return change(out)
	}
	return change(value)
}

func compactSeries(value any) any {
	return each(value, func(item any) any {
		list, ok := item.([]any)
		if !ok || len(list) <= 2*seriesKeep {
			return item
		}
		return record.Record{"count": len(list), "last": list[len(list)-seriesKeep:]}
	})
}

func clip(value any, limit int) any {
	return each(value, func(item any) any {
		text, ok := item.(string)
		if !ok {
			return item
		}
		length := pytext.Len(text)
		if length <= limit {
			return item
		}
		return pytext.Slice(text, 0, limit) + fmt.Sprintf(" [... %d more characters stored]", length-limit)
	})
}

func names(fields record.Record) []any {
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	out := make([]any, len(keys))
	for i, key := range keys {
		out[i] = key
	}
	return out
}
