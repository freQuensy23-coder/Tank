package replay

import (
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/result"
)

const conflictingIdentities = "captured identity maps to conflicting replay identities"

type identities map[string]string

func (ids identities) apply(value any) any {
	switch x := value.(type) {
	case string:
		if fresh, ok := ids[x]; ok {
			return fresh
		}
	case []any:
		out := make([]any, len(x))
		for i, entry := range x {
			out[i] = ids.apply(entry)
		}
		return out
	case record.Record:
		out := make(record.Record, len(x))
		for key, entry := range x {
			if fresh, ok := ids[key]; ok {
				key = fresh
			}
			out[key] = ids.apply(entry)
		}
		return out
	}
	return value
}

func (ids identities) learn(captured, fresh any) error { return ids.pair("", captured, fresh) }

func (ids identities) pair(key string, captured, fresh any) error {
	switch old := captured.(type) {
	case string:
		current, ok := fresh.(string)
		if !ok || !result.IsGeneratedID(key, old) || !result.IsGeneratedID(key, current) {
			return nil
		}
		if known, seen := ids[old]; seen && known != current {
			return refuse(conflictingIdentities)
		}
		ids[old] = current
	case []any:
		current, ok := fresh.([]any)
		if !ok || len(current) != len(old) {
			return nil
		}
		for i := range old {
			if err := ids.pair(key, old[i], current[i]); err != nil {
				return err
			}
		}
	case record.Record:
		current, ok := fresh.(record.Record)
		if !ok {
			return nil
		}
		for name, entry := range old {
			if shown, both := current[name]; both {
				if err := ids.pair(name, entry, shown); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
