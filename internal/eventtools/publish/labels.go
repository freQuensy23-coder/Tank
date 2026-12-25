package publish

import (
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type labels struct {
	tokens  map[string]string
	sources map[string]string
}

func readLabels(gen *config.Generation) (labels, error) {
	known := labels{tokens: map[string]string{}, sources: map[string]string{}}
	registry, err := gen.YAML("registry")
	if err != nil {
		return known, err
	}
	for _, row := range records(registry, "tokens") {
		id := record.Str(row, "token_id")
		symbol := id[strings.LastIndexByte(id, ':')+1:]
		known.tokens[id] = firstText(id, row["project"], row["name"]) + " (" + firstText(symbol, row["symbol"]) + ")"
	}
	listed, err := gen.YAML("sources")
	if err != nil {
		return known, err
	}
	for _, row := range records(listed, "sources") {
		if name := record.Str(row, "name"); name != "" {
			known.sources[record.Str(row, "source_id")] = name
		}
	}
	return known, nil
}

func firstText(fallback string, values ...any) string {
	for _, value := range values {
		if record.Truthy(value) {
			return record.PyStr(value)
		}
	}
	return fallback
}

func records(r record.Record, key string) []record.Record {
	var found []record.Record
	for _, value := range record.List(r, key) {
		if row, ok := value.(record.Record); ok {
			found = append(found, row)
		}
	}
	return found
}
