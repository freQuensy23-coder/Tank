package toolargs

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type registry struct {
	tokens, entities, instruments, sources map[string]string
	labels                                 map[string]string
	keys                                   map[byte][]string
}

func readRegistry(gen *config.Generation) (registry, error) {
	source, err := gen.YAML("registry")
	if err != nil {
		return registry{}, err
	}
	feeds, err := gen.YAML("sources")
	if err != nil {
		return registry{}, err
	}
	r := registry{
		tokens:      labels(source, "tokens", "token_id", tokenName),
		entities:    labels(source, "entities", "entity_id", entityName),
		instruments: labels(source, "instruments", "instrument_id", instrumentName),
		sources:     labels(feeds, "sources", "source_id", sourceName),
		labels:      map[string]string{},
		keys:        map[byte][]string{},
	}
	for _, group := range []map[string]string{r.entities, r.sources, r.instruments, r.tokens} {
		for key, label := range group {
			r.labels[key] = label
		}
	}
	for _, key := range sortedKeys(r.labels) {
		r.keys[key[0]] = append(r.keys[key[0]], key)
	}
	for _, keys := range r.keys {
		slices.SortStableFunc(keys, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	}
	return r, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func labels(source record.Record, list, id string, name func(record.Record, string) string) map[string]string {
	found := map[string]string{}
	for _, value := range record.List(source, list) {
		row, _ := value.(record.Record)
		if key := record.Str(row, id); key != "" {
			found[key] = name(row, key) + " · " + key
		}
	}
	return found
}

func firstOf(row record.Record, fields ...string) string {
	for _, field := range fields {
		if record.Truthy(row[field]) {
			return record.PyStr(row[field])
		}
	}
	return ""
}

func tokenName(row record.Record, _ string) string {
	return firstOf(row, "project", "name", "symbol") + " (" + record.PyStr(row["symbol"]) + ")"
}

func entityName(row record.Record, key string) string {
	if name := firstOf(row, "name"); name != "" && name != key {
		return name
	}
	for _, list := range []string{"aliases", "names"} {
		if names := record.Strings(row, list); len(names) > 0 {
			return names[0]
		}
	}
	return key
}

func instrumentName(row record.Record, _ string) string {
	return pytext.Strip(firstOf(row, "venue") + " " + firstOf(row, "market_type") + " " + firstOf(row, "venue_symbol"))
}

func sourceName(row record.Record, _ string) string {
	return cmp.Or(firstOf(row, "name", "url"), "registered source")
}

func (r registry) token(key string) string {
	if label, ok := r.tokens[key]; ok {
		return label
	}
	key = strings.TrimPrefix(key, "UNRESOLVED:")
	return key[strings.LastIndexByte(key, ':')+1:]
}

func (r registry) entity(key string) string {
	if label, ok := r.entities[key]; ok {
		return label
	}
	return strings.TrimPrefix(key, "UNRESOLVED:")
}

func (r registry) instrument(key string) string {
	if label, ok := r.instruments[key]; ok {
		return label
	}
	return strings.ReplaceAll(key, ":", " ")
}

func (r registry) of(kind string) map[string]string {
	switch kind {
	case "token":
		return r.tokens
	case "entity":
		return r.entities
	case "instrument":
		return r.instruments
	case "source":
		return r.sources
	}
	return nil
}

func (r registry) diagnostic(text string) string {
	return outsideAddresses(text, func(part string) string { return cleanText(r.named(part)) })
}

func (r registry) named(text string) string {
	var out strings.Builder
	for at := 0; at < len(text); {
		if key := r.keyAt(text, at); key != "" {
			out.WriteString(r.labels[key])
			at += len(key)
			continue
		}
		_, width := utf8.DecodeRuneInString(text[at:])
		out.WriteString(text[at : at+width])
		at += width
	}
	return out.String()
}

func (r registry) keyAt(text string, at int) string {
	keys := r.keys[text[at]]
	if len(keys) == 0 {
		return ""
	}
	if before, width := utf8.DecodeLastRuneInString(text[:at]); width > 0 && inKey(before) {
		return ""
	}
	for _, key := range keys {
		if strings.HasPrefix(text[at:], key) && endsKey(text[at+len(key):]) {
			return key
		}
	}
	return ""
}

func inKey(r rune) bool { return pytext.IsWord(r) || r == ':' || r == '-' }

func endsKey(rest string) bool {
	if rest == "" {
		return true
	}
	next, width := utf8.DecodeRuneInString(rest)
	if inKey(next) {
		return false
	}
	if next != '.' || len(rest) == width {
		return true
	}
	after, _ := utf8.DecodeRuneInString(rest[width:])
	return !pytext.IsWord(after) && after != '-'
}
