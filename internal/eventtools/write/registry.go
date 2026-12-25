package write

import (
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

var authority = regexp.MustCompile(`^(?:[A-Za-z][A-Za-z0-9+.\-]*:)?//([^/?#]*)`)

type registry struct {
	owners   map[string]string
	official map[string][]string
	hosts    map[string][]string
	classes  map[string]string
}

func readRegistry(gen *config.Generation) (registry, error) {
	known := registry{
		owners: map[string]string{}, official: map[string][]string{}, hosts: map[string][]string{}, classes: map[string]string{},
	}
	listed, err := gen.YAML("registry")
	if err != nil {
		return registry{}, err
	}
	for _, row := range records(listed, "tokens") {
		known.owners[record.Str(row, "token_id")] = record.Str(row, "entity_id")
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
		known.classes[record.Str(row, "source_id")] = items.SourceClass(row)
	}
	return known, nil
}

func (r registry) classAt(address string) string {
	host := hostOf(address)
	for _, id := range slices.Sorted(maps.Keys(r.hosts)) {
		if host != "" && r.classes[id] == primaryClass && slices.Contains(r.hosts[id], host) {
			return primaryClass
		}
	}
	return secondaryClass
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
