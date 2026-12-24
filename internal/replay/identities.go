package replay

import (
	"maps"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/result"
)

const conflictingIdentities = "captured identity maps to conflicting replay identities"

type identities struct{ named, guessed map[string]string }

func newIdentities(seeds map[string]string) identities {
	named := maps.Clone(seeds)
	if named == nil {
		named = map[string]string{}
	}
	return identities{named: named, guessed: map[string]string{}}
}

func (ids identities) fresh(captured string) string {
	if known, ok := ids.named[captured]; ok {
		return known
	}
	if known, ok := ids.guessed[captured]; ok {
		return known
	}
	return captured
}

func (ids identities) apply(value any) any {
	switch x := value.(type) {
	case string:
		return ids.fresh(x)
	case []any:
		out := make([]any, len(x))
		for i, entry := range x {
			out[i] = ids.apply(entry)
		}
		return out
	case record.Record:
		out := make(record.Record, len(x))
		for key, entry := range x {
			out[ids.fresh(key)] = ids.apply(entry)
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
		if !strings.HasSuffix(key, "_id") {
			if _, seen := ids.guessed[old]; !seen {
				ids.guessed[old] = current
			}
			return nil
		}
		if known, seen := ids.named[old]; seen && known != current {
			return refuse(conflictingIdentities)
		}
		ids.named[old] = current
	case []any:
		current, ok := fresh.([]any)
		if !ok {
			return nil
		}
		for i := range min(len(old), len(current)) {
			if err := ids.pair(key, old[i], current[i]); err != nil {
				return err
			}
		}
	case record.Record:
		current, ok := fresh.(record.Record)
		if !ok {
			return nil
		}
		for _, name := range slices.Sorted(maps.Keys(old)) {
			if shown, both := current[name]; both {
				if err := ids.pair(name, old[name], shown); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
