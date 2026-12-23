package config

import (
	"encoding/json"
	"strconv"

	"github.com/freQuensy23-coder/Tank/internal/configtree"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func plain(value any) any {
	switch value := value.(type) {
	case configtree.Mapping:
		out := make(record.Record, len(value))
		for _, pair := range value {
			out[pair.Key] = plain(pair.Value)
		}
		return out
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = plain(item)
		}
		return out
	case int:
		return json.Number(strconv.Itoa(value))
	}
	return value
}

func ordered(value any) any {
	switch value := value.(type) {
	case configtree.Mapping:
		out := make(record.Object, len(value))
		for i, pair := range value {
			out[i] = record.Field{Key: pair.Key, Value: ordered(pair.Value)}
		}
		return out
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = ordered(item)
		}
		return out
	}
	return plain(value)
}
