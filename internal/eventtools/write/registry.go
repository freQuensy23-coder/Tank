package write

import (
	"regexp"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

var authority = regexp.MustCompile(`^(?:[A-Za-z][A-Za-z0-9+.\-]*:)?//([^/?#]*)`)

type registry struct {
	owners       map[string]string
	traded       map[string]bool
	official     map[string][]string
	hosts        map[string][]string
	dependencies []dependency
}

type dependency struct {
	entityID    string
	tokenID     *string
	layers      []string
	description string
}

func readRegistry(gen *config.Generation) (registry, error) {
	known := registry{
		owners: map[string]string{}, traded: map[string]bool{}, official: map[string][]string{}, hosts: map[string][]string{},
	}
	listed, err := gen.YAML("registry")
	if err != nil {
		return registry{}, err
	}
	for _, row := range records(listed, "tokens") {
		known.owners[record.Str(row, "token_id")] = record.Str(row, "entity_id")
	}
	for _, row := range records(listed, "instruments") {
		if id := record.Str(row, "token_id"); id != "" {
			known.traded[id] = true
		}
	}
	for _, row := range records(listed, "entities") {
		known.official[record.Str(row, "entity_id")] = record.Strings(row, "official_sources")
	}
	sources, err := gen.YAML("sources")
	if err != nil {
		return registry{}, err
	}
	for _, row := range records(sources, "sources") {
		hosts := []string{}
		for _, feed := range records(row, "feeds") {
			address, given := feed["official_index_url"].(string)
			if !given {
				address = record.Str(feed, "url")
			}
			hosts = append(hosts, hostOf(address))
		}
		known.hosts[record.Str(row, "source_id")] = hosts
	}
	compatible, err := gen.YAML("dependency_map")
	if err != nil {
		return registry{}, err
	}
	for _, row := range records(compatible, "edges") {
		known.dependencies = append(known.dependencies, readDependency(row))
	}
	return known, nil
}

func readDependency(row record.Record) dependency {
	found := dependency{
		entityID: record.Str(row, "entity_id"), tokenID: record.StrPtr(row, "token_id"),
		layers: record.Strings(row, "layers_served"), description: "Registry compatibility candidate",
	}
	if text, given := row["description"].(string); given {
		found.description = text
	}
	return found
}

func (r registry) registered(tokenID string) bool {
	_, known := r.owners[tokenID]
	return known
}

func (r registry) tokens() map[string]bool {
	ids := make(map[string]bool, len(r.owners))
	for id := range r.owners {
		ids[id] = true
	}
	return ids
}

func (r registry) source(id string) bool {
	_, known := r.hosts[id]
	return known
}

func (r registry) tradable(tokenID string) bool {
	return r.registered(tokenID) && r.traded[tokenID]
}

func (r registry) officialSources(entityIDs, tokenIDs []string) []string {
	owners := slices.Clone(entityIDs)
	for _, token := range tokenIDs {
		if owner := r.owners[token]; owner != "" {
			owners = append(owners, owner)
		}
	}
	sources := []string{}
	for _, owner := range owners {
		sources = append(sources, r.official[owner]...)
	}
	slices.Sort(sources)
	return slices.Compact(sources)
}

func hostOf(address string) string {
	address = strings.TrimLeftFunc(address, func(r rune) bool { return r <= ' ' })
	found := authority.FindStringSubmatch(strings.NewReplacer("\t", "", "\r", "", "\n", "").Replace(address))
	if found == nil {
		return ""
	}
	host := found[1][strings.LastIndexByte(found[1], '@')+1:]
	if _, inside, bracketed := strings.Cut(host, "["); bracketed {
		host, _, _ = strings.Cut(inside, "]")
	} else {
		host, _, _ = strings.Cut(host, ":")
	}
	return strings.ToLower(host)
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

func pointer[T any](v T) *T { return &v }
