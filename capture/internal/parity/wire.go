package parity

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/marketdata"
)

var documents = []string{
	"depth", "range_covered_pct", "ask_impact", "independent_rest",
	"size_buckets", "boundary_segments", "reference_points", "last_trade",
}

func Wire(row marketdata.Row) (map[string]any, error) {
	found, err := object(row.JSON(time.Time{}, 0))
	if err != nil {
		return nil, err
	}
	delete(found, "recorded_at")
	delete(found, "_version")
	for _, name := range documents {
		text, ok := found[name].(string)
		if !ok {
			continue
		}
		if err := decode([]byte(text), func(v any) { found[name] = v }); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	return found, nil
}

func object(data []byte) (map[string]any, error) {
	var found map[string]any
	err := decode(data, func(v any) { found, _ = v.(map[string]any) })
	if err == nil && found == nil {
		err = fmt.Errorf("a market row is not an object")
	}
	return found, err
}

func decode(data []byte, keep func(any)) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var v any
	if err := decoder.Decode(&v); err != nil {
		return err
	}
	keep(v)
	return nil
}
