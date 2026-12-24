package identity

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const unresolved = "UNRESOLVED:"

type Deps struct {
	Gen *config.Generation
}

type token struct {
	id, entity string
	symbol     string
}

type qualified struct {
	alias string
	any   []string
}

type entity struct {
	id    string
	names []string
	rules []qualified
}

type Registry struct {
	tokens   []token
	entities []entity
}

var _ contracts.Identity = (*Registry)(nil)

func New(d Deps) (*Registry, error) {
	source, err := d.Gen.YAML("registry")
	if err != nil {
		return nil, err
	}
	r := &Registry{}
	for _, value := range record.List(source, "tokens") {
		row, _ := value.(record.Record)
		symbol := ""
		if row["symbol"] != nil {
			symbol = record.PyStr(row["symbol"])
		}
		r.tokens = append(r.tokens, token{id: record.Str(row, "token_id"), entity: record.Str(row, "entity_id"), symbol: symbol})
	}
	for _, value := range record.List(source, "entities") {
		row, _ := value.(record.Record)
		r.entities = append(r.entities, readEntity(row))
	}
	return r, nil
}

func readEntity(row record.Record) entity {
	found := entity{id: record.Str(row, "entity_id")}
	listed := append([]any{record.Str(row, "name")}, record.List(row, "names")...)
	for _, value := range append(listed, record.List(row, "aliases")...) {
		found.names = append(found.names, pytext.CaseFold(record.PyStr(value)))
	}
	for _, value := range record.List(row, "qualified_aliases") {
		rule, _ := value.(record.Record)
		alias := record.PyStr(rule["alias"])
		found.rules = append(found.rules, qualified{alias: alias, any: record.Strings(rule, "requires_any")})
		found.names = slices.DeleteFunc(found.names, func(name string) bool { return name == pytext.CaseFold(alias) })
	}
	return found
}

func (r *Registry) ResolveEntity(name, entityID, context string) string {
	if entityID != "" && slices.ContainsFunc(r.entities, func(e entity) bool { return e.id == entityID }) {
		return entityID
	}
	name = pytext.Strip(name)
	folded := pytext.CaseFold(name)
	for _, row := range r.entities {
		if name != "" && slices.Contains(row.names, folded) || row.qualifies(name, context) {
			return row.id
		}
	}
	return unresolved + name
}

func (e entity) qualifies(name, context string) bool {
	return slices.ContainsFunc(e.rules, func(rule qualified) bool {
		return (pytext.CaseFold(name) == pytext.CaseFold(rule.alias) || hasWord(rule.alias, name)) &&
			slices.ContainsFunc(rule.any, func(word string) bool { return hasWord(word, name+" "+context) })
	})
}

func (r *Registry) ResolveToken(value any, context string) any {
	given, ok := value.(string)
	if !ok {
		return value
	}
	return r.resolveToken(given, context)
}

func (r *Registry) resolveToken(value, context string) string {
	text := pytext.Strip(value)
	if strings.Contains(text, ":") || r.isToken(text) {
		return text
	}
	ticker := pytext.CaseFold(strings.TrimPrefix(text, "$"))
	for _, row := range r.tokens {
		if ticker == pytext.CaseFold(row.symbol) {
			return row.id
		}
	}
	if owned := r.tokensOf(r.ResolveEntity(text, "", context)); len(owned) > 0 {
		return owned[0]
	}
	return unresolved + text
}

func (r *Registry) isToken(id string) bool {
	return slices.ContainsFunc(r.tokens, func(row token) bool { return row.id == id })
}

func (r *Registry) tokensOf(entityID string) []string {
	var ids []string
	for _, row := range r.tokens {
		if row.entity != "" && row.entity == entityID {
			ids = append(ids, row.id)
		}
	}
	return ids
}

func (r *Registry) entityOf(tokenID string) string {
	for _, row := range r.tokens {
		if row.id == tokenID {
			return row.entity
		}
	}
	return ""
}

func (r *Registry) ResolveTokens(values []any, context string) []any {
	out := []any{}
	for _, value := range values {
		resolved := r.ResolveToken(value, context)
		if !slices.ContainsFunc(out, func(known any) bool { return record.Equal(known, resolved) }) {
			out = append(out, resolved)
		}
	}
	return out
}

func (r *Registry) NameIdentities(name string) []string {
	text := pytext.Strip(strings.TrimPrefix(pytext.Strip(name), unresolved))
	var found []string
	if id := r.resolveToken(text, ""); r.isToken(id) {
		found = []string{id}
		if owner := r.entityOf(id); owner != "" {
			found = append(found, owner)
		}
	} else if id := r.ResolveEntity(text, "", ""); !strings.HasPrefix(id, unresolved) {
		found = append([]string{id}, r.tokensOf(id)...)
	} else {
		bare := strings.TrimPrefix(text, "$")
		found = []string{unresolved + bare, unresolved + "$" + bare}
	}
	slices.Sort(found)
	return slices.Compact(found)
}

func (r *Registry) RegistryKeyFor(kind, value string) (string, bool) {
	text := pytext.Strip(value)
	if text == "" {
		return "", false
	}
	stem, ticker := "", text
	if at := strings.LastIndex(text, ":"); at >= 0 {
		stem, ticker = text[:at], text[at+1:]
	}
	names := slices.DeleteFunc([]string{ticker, stem, text}, func(part string) bool { return part == "" })
	for _, part := range slices.Clone(names) {
		if strings.Contains(part, "-") {
			names = append(names, strings.ReplaceAll(part, "-", " "))
		}
	}
	for _, name := range names {
		if key := r.keyNamed(kind, name); key != "" {
			return key, true
		}
	}
	return "", false
}

func (r *Registry) keyNamed(kind, name string) string {
	tokenID, entityID := r.resolveToken(name, ""), r.ResolveEntity(name, "", "")
	if kind == "token" {
		if r.isToken(tokenID) {
			return tokenID
		}
		if owned := r.tokensOf(entityID); len(owned) == 1 {
			return owned[0]
		}
		return ""
	}
	if !strings.HasPrefix(entityID, unresolved) {
		return entityID
	}
	return r.entityOf(tokenID)
}

func (r *Registry) EntityIdentity(entityID, name *string, context string) (string, error) {
	if entityID != nil {
		return *entityID, nil
	}
	if name == nil || pytext.Strip(*name) == "" {
		return "", fault.Value("Name each entity by its registry entity_id or, outside the registry, by its name")
	}
	resolved := r.ResolveEntity(*name, "", context)
	if !strings.HasPrefix(resolved, unresolved) {
		return "", fault.Value("%s is the registry entity %s: pass its entity_id", pytext.Repr(*name), resolved)
	}
	return unresolved + pytext.Strip(*name), nil
}

func (r *Registry) TokenIdentities(tokenIDs, names []string, context string) ([]string, error) {
	found := slices.Clone(tokenIDs)
	for _, name := range names {
		if pytext.Strip(name) == "" {
			return nil, fault.Value("A token outside the registry needs its name")
		}
		if resolved := r.resolveToken(name, context); r.isToken(resolved) {
			return nil, fault.Value("%s is the registry token %s: pass its token_id", pytext.Repr(name), resolved)
		}
		found = append(found, unresolved+pytext.Strip(name))
	}
	unique := []string{}
	for _, id := range found {
		if !slices.Contains(unique, id) {
			unique = append(unique, id)
		}
	}
	return unique, nil
}

func hasWord(term, text string) bool {
	if term == "" {
		return false
	}
	wanted := []rune(term)
	for at := range text {
		if at > 0 {
			before, _ := utf8.DecodeLastRuneInString(text[:at])
			if pytext.IsWord(before) {
				continue
			}
		}
		if size, ok := matchPrefix(wanted, text[at:]); ok {
			after, width := utf8.DecodeRuneInString(text[at+size:])
			if width == 0 || !pytext.IsWord(after) {
				return true
			}
		}
	}
	return false
}

func matchPrefix(wanted []rune, text string) (size int, ok bool) {
	for _, want := range wanted {
		got, width := utf8.DecodeRuneInString(text[size:])
		if width == 0 || !equalRune(want, got) {
			return 0, false
		}
		size += width
	}
	return size, true
}

func equalRune(a, b rune) bool {
	if a == b || dotless(a) && dotless(b) {
		return true
	}
	for r := unicode.SimpleFold(a); r != a; r = unicode.SimpleFold(r) {
		if r == b {
			return true
		}
	}
	return false
}

func dotless(r rune) bool { return strings.ContainsRune("iIıİ", r) }
