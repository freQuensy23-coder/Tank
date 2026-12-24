package publish

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const sourcesOfItems = `SELECT item_id, source_id FROM tank.items WHERE item_id = ANY(@ids::text[])`

type labels struct {
	tokens  record.Record
	sources map[string]string
}

func readLabels(gen *config.Generation) (labels, error) {
	known := labels{tokens: record.Record{}, sources: map[string]string{}}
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

func (l labels) evidence(ctx context.Context, q store.Querier, claims []record.Record) (record.Record, error) {
	ids := []string{}
	for _, claim := range claims {
		for _, citation := range records(claim, "evidence") {
			if id := record.Str(citation, "item_id"); id != "" {
				ids = append(ids, id)
			}
		}
	}
	items, err := store.Collect[struct{ ItemID, SourceID string }](ctx, q, sourcesOfItems, pgx.NamedArgs{"ids": ids})
	shown := record.Record{}
	for _, item := range items {
		name := l.sources[item.SourceID]
		if name == "" {
			name = firstText("source", item.SourceID)
		}
		shown[item.ItemID] = name
	}
	return shown, err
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
