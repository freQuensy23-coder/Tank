package result

import (
	"cmp"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

func Canonical(d *Document) *Document {
	sorted := &Document{}
	from, to := d.sections(), sorted.sections()
	for i := range from {
		*to[i].rows = make([]record.Record, len(*from[i].rows))
		for n, row := range *from[i].rows {
			(*to[i].rows)[n] = record.CloneRecord(row)
		}
	}
	sorted.order()
	names := newRenamer()
	for _, s := range sorted.sections() {
		for i, row := range *s.rows {
			(*s.rows)[i] = names.fields(row, kindOfRowKey)
		}
	}
	return sorted
}

func (d *Document) order() {
	arrange(d.Items, func(row record.Record) []any {
		return []any{row["source_id"], row["external_id"], row["url"]}
	})
	arrange(d.Events, func(row record.Record) []any { return []any{row["known_at"], row["statement"]} })
	events := map[string]int64{}
	for i, row := range d.Events {
		events[record.Str(row, "event_id")] = int64(i)
	}
	event := func(row record.Record) any {
		if at, ok := events[record.Str(row, "event")]; ok {
			return at
		}
		return int64(len(events))
	}
	arrange(d.Analyses, func(row record.Record) []any { return []any{event(row), row["token_id"], row["cutoff"]} })
	arrange(d.Cards, func(row record.Record) []any { return []any{event(row), whole(row, "version")} })
	arrange(d.Watches, func(row record.Record) []any {
		return []any{event(row), row["token_id"], row["due_at"], row["expires_at"], row["kind"], row["text"]}
	})
	arrange(d.Calls, func(row record.Record) []any {
		return []any{event(row), row["token_id"], row["opened_at"], whole(row, "card_version")}
	})
	arrange(d.ToolResults, func(row record.Record) []any { return []any{whole(row, "n")} })
}

func whole(row record.Record, key string) any {
	n, _ := record.Int(row, key)
	return n
}

type arranged struct {
	row  record.Record
	keys []any
	rest string
}

func arrange(rows []record.Record, keys func(record.Record) []any) {
	list := make([]arranged, len(rows))
	for i, row := range rows {
		list[i] = arranged{row: row, keys: keys(row), rest: withoutIDs(row)}
	}
	slices.SortStableFunc(list, func(a, b arranged) int {
		for i := range a.keys {
			if order := compare(a.keys[i], b.keys[i]); order != 0 {
				return order
			}
		}
		return strings.Compare(a.rest, b.rest)
	})
	for i, entry := range list {
		rows[i] = entry.row
	}
}

func compare(a, b any) int {
	if x, ok := a.(int64); ok {
		y, _ := b.(int64)
		return cmp.Compare(x, y)
	}
	x, _ := a.(string)
	y, _ := b.(string)
	return strings.Compare(x, y)
}

func omitted(key string) bool {
	switch key {
	case "session_id", "replay_run_id", "session_config_version", "session_code_version", "card_text", "removed_prose":
		return true
	}
	return false
}

func Semantic(d *Document) *Document {
	same := Canonical(d)
	for _, s := range same.sections() {
		for i, row := range *s.rows {
			(*s.rows)[i], _ = withoutProse(row).(record.Record)
		}
	}
	for _, card := range same.Cards {
		delete(card, "text")
		delete(card, "telegram")
	}
	return same
}

func withoutProse(v any) any {
	switch x := v.(type) {
	case []any:
		out := make([]any, len(x))
		for i, entry := range x {
			out[i] = withoutProse(entry)
		}
		return out
	case record.Record:
		out := make(record.Record, len(x))
		for key, entry := range x {
			if !omitted(key) {
				out[key] = withoutProse(entry)
			}
		}
		return out
	}
	return v
}
