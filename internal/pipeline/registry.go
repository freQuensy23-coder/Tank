package pipeline

import (
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const roleSubject = "SUBJECT"

type entity struct {
	id           string
	aliases      []string
	rules        []rule
	tokens       []string
	repositories []string
}

type rule struct {
	alias string
	any   []string
}

type token struct{ id, entity, symbol string }

type account struct{ handle, entity string }

type registry struct {
	entities []entity
	tokens   []token
	accounts []account
	names    map[string]string
	symbols  map[string]string
	tickers  map[string]string
}

func newRegistry(source record.Record) registry {
	r := registry{names: map[string]string{}, symbols: map[string]string{}, tickers: map[string]string{}}
	for _, row := range records(source, "entities") {
		found := entity{
			id: plain(row["entity_id"]), aliases: texts(row, "aliases"), tokens: texts(row, "tokens"),
			repositories: texts(row, "github_repos"),
		}
		for i, name := range found.repositories {
			found.repositories[i] = pytext.CaseFold(name)
		}
		for _, qualified := range records(row, "qualified_aliases") {
			found.rules = append(found.rules, rule{alias: plain(qualified["alias"]), any: texts(qualified, "requires_any")})
		}
		r.entities = append(r.entities, found)
		r.names[found.id] = found.id
		if listed := append(slices.Clone(found.aliases), texts(row, "names")...); len(listed) > 0 {
			r.names[found.id] = listed[0]
		}
	}
	for _, row := range records(source, "tokens") {
		found := token{id: plain(row["token_id"]), entity: plain(row["entity_id"]), symbol: plain(row["symbol"])}
		r.tokens = append(r.tokens, found)
		r.symbols[found.id] = found.symbol
		r.tickers[pytext.CaseFold(found.symbol)] = found.id
	}
	for _, row := range records(source, "x_accounts") {
		r.accounts = append(r.accounts, account{handle: handle(row["handle"]), entity: plain(row["entity_id"])})
	}
	return r
}

func texts(row record.Record, name string) []string {
	var found []string
	for _, value := range record.List(row, name) {
		found = append(found, record.PyStr(value))
	}
	return found
}

func handle(value any) string { return pytext.Lower(strings.TrimLeft(plain(value), "@")) }

func (v *Views) Identities(item rows.Item) (tokenIDs []string, entities []rows.Entity) {
	found := v.registry.identities(v.Item(item))
	tokenIDs, entities = []string{}, []rows.Entity{}
	for _, row := range v.registry.tokens {
		if found[row.id] {
			tokenIDs = append(tokenIDs, row.id)
		}
	}
	for _, row := range v.registry.entities {
		if found[row.id] {
			entities = append(entities, rows.Entity{EntityID: row.id, Name: v.registry.names[row.id], Role: roleSubject})
		}
	}
	return tokenIDs, entities
}

func (r registry) identities(item record.Record) map[string]bool {
	found := map[string]bool{}
	add := func(ids ...string) {
		for _, id := range ids {
			found[id] = true
		}
	}
	for _, value := range record.List(item, "entities") {
		add(identity(value))
	}
	for _, value := range mentioned(item) {
		add(identity(value))
		if ticker, ok := value.(string); ok {
			if id, known := r.tickers[pytext.CaseFold(strings.TrimPrefix(ticker, "$"))]; known {
				add(id)
			}
		}
	}
	fields := make([]string, 0, 5)
	for _, name := range []string{"title", "text", "body", "quoted", "author_organization"} {
		fields = append(fields, plain(item[name]))
	}
	text := strings.Join(fields, " ")
	repository := record.Str(item, items.MetaRepository)
	if repository == "" {
		repository = Repository(plain(item["feed"]))
	}
	for _, row := range r.entities {
		if row.named(text) || repository != "" && slices.Contains(row.repositories, repository) {
			add(row.id)
			add(row.tokens...)
		}
	}
	for _, row := range r.tokens {
		if row.symbol != "" && hasWord(text, "$"+row.symbol) {
			add(row.entity, row.id)
		}
	}
	for _, name := range []string{"author", "monitored_author", "reposted_by"} {
		author := handle(item[name])
		for _, row := range r.accounts {
			if row.handle == author {
				add(row.entity)
			}
		}
	}
	delete(found, "")
	for _, row := range r.tokens {
		if found[row.id] || row.entity != "" && found[row.entity] {
			add(row.id, row.entity)
		}
	}
	delete(found, "")
	return found
}

func (e entity) named(text string) bool {
	return slices.ContainsFunc(e.aliases, func(alias string) bool { return hasWord(text, alias) }) ||
		slices.ContainsFunc(e.rules, func(r rule) bool {
			return hasWord(text, r.alias) && slices.ContainsFunc(r.any, func(word string) bool { return hasWord(text, word) })
		})
}
