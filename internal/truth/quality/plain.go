package quality

import (
	"encoding/json"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

func plain(v any) any {
	switch x := v.(type) {
	case json.Number:
		if whole, err := x.Int64(); err == nil {
			return whole
		}
		if value, err := x.Float64(); err == nil {
			return value
		}
		return string(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = plain(item)
		}
		return out
	case record.Record:
		if x == nil {
			return nil
		}
	}
	return v
}
