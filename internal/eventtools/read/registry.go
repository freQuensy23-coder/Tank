package read

import (
	"context"
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type registry struct {
	names        IdentityPort
	lists        map[string][]record.Record
	dependencies record.Record
}

func readRegistry(gen *config.Generation, names IdentityPort) (registry, error) {
	source, err := gen.YAML("registry")
	if err != nil {
		return registry{}, err
	}
	dependencies, err := gen.YAML("dependency_map")
	if err != nil {
		return registry{}, err
	}
	known := registry{names: names, lists: map[string][]record.Record{}, dependencies: dependencies}
	for _, name := range []string{"entities", "tokens", "instruments", "x_accounts"} {
		known.lists[name] = records(source, name)
	}
	return known, nil
}

func (r registry) sides(args record.Record) [][]string {
	var sides [][]string
	if token := record.Str(args, "token_id"); token != "" {
		sides = append(sides, r.pair("token_id", token, "entity_id"))
	}
	if entity := record.Str(args, "entity_id"); entity != "" {
		sides = append(sides, r.pair("entity_id", entity, "token_id"))
	}
	if found := r.named(args); found != nil {
		sides = append(sides, found)
	}
	return sides
}

func (r registry) pair(key, id, other string) []string {
	side := []string{id}
	for _, row := range r.lists["tokens"] {
		if paired := record.Str(row, other); paired != "" && record.Str(row, key) == id {
			side = append(side, paired)
		}
	}
	return side
}

func (r registry) named(args record.Record) []string {
	name := record.Str(args, "name")
	if pytext.Strip(name) == "" {
		return nil
	}
	return slices.Sorted(slices.Values(r.names.NameIdentities(name)))
}

func (r registry) resolution(args, result record.Record) record.Record {
	if found := r.named(args); found != nil {
		result["name_identities"] = found
	}
	return result
}

func (r registry) view(args record.Record) record.Record {
	wanted := slices.Concat(r.sides(args)...)
	view := record.Record{"dependency_map": r.dependencies}
	for name, list := range r.lists {
		kept := []any{}
		for _, row := range list {
			if len(wanted) == 0 || belongs(row, wanted) {
				kept = append(kept, row)
			}
		}
		view[name] = kept
	}
	return r.resolution(args, view)
}

func belongs(row record.Record, wanted []string) bool {
	return slices.ContainsFunc([]string{"entity_id", "token_id"}, func(key string) bool {
		id, given := row[key].(string)
		return given && slices.Contains(wanted, id)
	})
}

func (s *Set) getRegistry(
	_ context.Context, _ store.Tx, _ contracts.ToolCall, args record.Record, _ any,
) (any, error) {
	return s.registry.view(args), nil
}
