package market

import (
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const benchmark = "BENCHMARK"

var (
	defiSectors   = []string{"DEX_EXECUTION", "LENDING_CREDIT", "PERP_DEX", "RWA", "INTEROPERABILITY", "SYNTHETIC_DOLLAR"}
	runtimeFields = []string{"confidence", "semantic_confidence", "verification_status", "verified_at", "verified_by", "source_basis_confidence"}
)

type instrument struct {
	id, tokenID, key string
	row              record.Record
}

func (i instrument) spot() bool { return strings.HasSuffix(i.key, ".spot") }

type sector struct {
	name    string
	members map[string]bool
}

type registry struct {
	tokens          []record.Record
	byToken         map[string]record.Record
	instruments     []instrument
	byID            map[string]instrument
	baskets         []any
	semantics       []record.Record
	sectors         []sector
	benchmarkSymbol string
}

func loadRegistry(gen *config.Generation) (*registry, error) {
	document, err := gen.YAML("registry")
	if err != nil {
		return nil, err
	}
	semantics, err := gen.YAML("semantics")
	if err != nil {
		return nil, err
	}
	r := &registry{
		tokens: records(document, "tokens"), byToken: map[string]record.Record{}, byID: map[string]instrument{},
		baskets: record.List(document, "sector_baskets"), semantics: records(semantics, "metrics"),
		benchmarkSymbol: strings.TrimSpace(record.Str(document, "benchmark_symbol")),
	}
	if r.baskets == nil {
		r.baskets = []any{}
	}
	for _, token := range r.tokens {
		r.byToken[record.Str(token, "token_id")] = token
	}
	for _, row := range records(document, "instruments") {
		if active, given := row["active"]; given && !record.Truthy(active) {
			continue
		}
		found := instrument{record.Str(row, "instrument_id"), record.Str(row, "token_id"), venueKey(row), row}
		r.instruments = append(r.instruments, found)
		r.byID[found.id] = found
	}
	r.groupSectors(records(document, "sector_baskets"))
	return r, nil
}

func records(r record.Record, key string) []record.Record {
	var found []record.Record
	for _, item := range record.List(r, key) {
		if row, ok := item.(record.Record); ok {
			found = append(found, row)
		}
	}
	return found
}

func (r *registry) groupSectors(baskets []record.Record) {
	for _, token := range r.tokens {
		r.addMembers(record.Str(token, "sector"), record.Str(token, "token_id"))
	}
	for _, basket := range baskets {
		r.addMembers(record.Str(basket, "sector"), record.Strings(basket, "constituents")...)
	}
}

func (r *registry) addMembers(name string, tokens ...string) {
	if name == "" {
		return
	}
	at := slices.IndexFunc(r.sectors, func(s sector) bool { return s.name == name })
	if at < 0 {
		at = len(r.sectors)
		r.sectors = append(r.sectors, sector{name, map[string]bool{}})
	}
	for _, token := range tokens {
		r.sectors[at].members[token] = true
	}
}

func venueKey(row record.Record) string {
	venue := strings.ToLower(record.Str(row, "venue"))
	market, given := row["market_type"].(string)
	perp := given && strings.ToLower(market) != "spot"
	switch {
	case strings.HasPrefix(venue, "binance"):
		if perp || strings.HasSuffix(venue, "usdm") {
			return "binance.usdm"
		}
		return "binance.spot"
	case strings.HasPrefix(venue, "bybit"):
		if perp {
			return "bybit.linear"
		}
		return "bybit.spot"
	case strings.HasPrefix(venue, "okx"):
		if perp {
			return "okx.swap"
		}
		return "okx.spot"
	case strings.HasPrefix(venue, "hyperliquid"):
		return "hyperliquid.perp"
	}
	venue, _, _ = strings.Cut(venue, ".")
	return venue + ".spot"
}

func (r *registry) own(tokenID string) []instrument {
	return r.where(func(i instrument) bool { return i.tokenID == tokenID })
}

func (r *registry) where(wanted func(instrument) bool) []instrument {
	var found []instrument
	for _, i := range r.instruments {
		if wanted(i) {
			found = append(found, i)
		}
	}
	return found
}

func (r *registry) sectorOf(tokenID string) string {
	for _, s := range r.sectors {
		if s.name != benchmark && s.members[tokenID] {
			return s.name
		}
	}
	return record.Str(r.byToken[tokenID], "sector")
}

func (r *registry) peers(tokenID string) []instrument {
	own, same := r.sectorOf(tokenID), map[string]bool{}
	include := func(name string) {
		for _, s := range r.sectors {
			if s.name != name {
				continue
			}
			for member := range s.members {
				if member != tokenID {
					same[member] = true
				}
			}
		}
	}
	if own != benchmark {
		include(own)
	}
	if len(same) < 2 && own != "IDENTITY_PAYMENTS" {
		for _, name := range defiSectors {
			include(name)
		}
	}
	return r.where(func(i instrument) bool {
		token, known := r.byToken[i.tokenID]
		if !known || i.tokenID == tokenID || !i.spot() {
			return false
		}
		symbol := record.Str(token, "symbol")
		return symbol == "BTC" || symbol == "ETH" || same[i.tokenID]
	})
}

func (r *registry) semanticsOf(instruments []instrument) []any {
	found := []any{}
	for _, i := range instruments {
		for _, definition := range r.semantics {
			if !strings.HasPrefix(record.Str(definition, "metric_key"), i.key+".") {
				continue
			}
			row := record.CloneRecord(definition)
			for _, field := range runtimeFields {
				delete(row, field)
			}
			row["instrument_id"], row["scope"] = i.id, "PER_INSTRUMENT"
			found = append(found, row)
		}
	}
	return found
}

func (r *registry) inputs(tokenID string) (inputs record.Record, spot []string) {
	own, peers := r.own(tokenID), r.peers(tokenID)
	for _, i := range own {
		if i.spot() {
			spot = append(spot, i.id)
		}
	}
	for _, i := range peers {
		spot = append(spot, i.id)
	}
	all, listed := slices.Concat(own, peers), []any{}
	for _, i := range all {
		listed = append(listed, record.CloneRecord(i.row))
	}
	tokens := []any{}
	for _, token := range r.tokens {
		tokens = append(tokens, record.CloneRecord(token))
	}
	out := record.Record{
		"instruments": listed, "semantics": r.semanticsOf(all), "tokens": tokens, "sector_baskets": record.Clone(r.baskets),
	}
	if r.benchmarkSymbol != "" {
		out["benchmark_symbol"] = r.benchmarkSymbol
	}
	return out, spot
}
