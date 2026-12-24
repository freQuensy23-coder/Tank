package sourceparse

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const PageKey = "_page"

const coinbase = "coinbase"

type instrumentFields struct {
	symbol, base, quote, status string
}

var coinbaseFlags = []string{"trading_disabled", "cancel_only", "post_only", "limit_only", "auction_mode"}

func venueRows(a *access, data any, venue string) (rows any, fields instrumentFields) {
	switch venue {
	case "binance":
		return a.at(data, "symbols"), instrumentFields{"symbol", "baseAsset", "quoteAsset", "status"}
	case coinbase:
		return data, instrumentFields{"id", "base_currency", "quote_currency", "status"}
	case "kraken":
		if problem := a.get(data, "error", nil); record.Truthy(problem) {
			a.fail(fault.Value("%s", record.PyStr(problem)))
		}
		return krakenRows(a, a.at(data, "result")), instrumentFields{"symbol", "base", "quote", "status"}
	case "okx":
		if code := a.get(data, "code", "0"); a.err == nil && !isZeroCode(code) {
			a.fail(fault.Value("%s", record.PyStr(data)))
		}
		return a.at(data, "data"), instrumentFields{"instId", "baseCcy", "quoteCcy", "state"}
	case "bybit":
		if code := a.get(data, "retCode", 0); a.err == nil && !record.Equal(code, 0) {
			a.fail(fault.Value("%s", record.PyStr(data)))
		}
		return a.at(a.at(data, "result"), "list"), instrumentFields{"symbol", "baseCoin", "quoteCoin", "status"}
	case "hyperliquid":
		return a.at(data, "universe"), instrumentFields{"name", "name", "quote", "status"}
	}
	a.fail(fault.Value("Unknown instrument venue %s", venue))
	return nil, instrumentFields{}
}

func krakenRows(a *access, result any) []any {
	pairs, ok := asObject(result)
	if !ok && a.err == nil {
		a.fail(fault.Wrap(attributeError, nil, "'%s' object has no attribute 'items'", typeName(result)))
	}
	rows := make([]any, 0, len(pairs))
	for symbol, value := range pairs.Items() {
		row, ok := asObject(value)
		switch {
		case ok || record.Equal(value, "") || record.Equal(value, []any{}):
		case typeName(value) == "str":
			a.fail(fault.Value("dictionary update sequence element #0 has length 1; 2 is required"))
		default:
			a.fail(fault.Type("'%s' object is not iterable", typeName(value)))
		}
		rows = append(rows, slices.Clone(row).Set("symbol", symbol))
	}
	return rows
}

func (*Parser) Instruments(payload []byte, feed record.Record) (record.Record, error) {
	data, err := record.DecodeOrdered(payload)
	if err != nil {
		return nil, err
	}
	a := &access{}
	venue := ""
	if name, ok := feed["venue"]; ok {
		venue = pytext.Lower(record.PyStr(name))
	}
	kind, ok := feed["market_type"]
	if !ok {
		kind = ""
	}
	rows, fields := venueRows(a, data, venue)
	result := record.Record{}
	for _, row := range a.items(rows) {
		symbol := a.at(row, fields.symbol)
		status := a.get(row, fields.status, nil)
		if venue == "hyperliquid" {
			status = "TRADING"
			if record.Truthy(a.get(row, "isDelisted", nil)) {
				status = "DELISTED"
			}
		}
		if venue == coinbase && record.Truthy(a.get(row, "trading_disabled", nil)) {
			status = "TRADING_DISABLED"
		}
		entry := record.Record{
			"venue": venue, "market_type": kind, "symbol": plain(symbol),
			"base": plain(a.get(row, fields.base, nil)), "quote": plain(a.get(row, fields.quote, nil)),
			"status": plain(status), "contract_type": plain(a.first(row, "contractType", "ctType")),
		}
		if venue == coinbase {
			entry["status_flags"] = statusFlags(row)
		}
		if a.hashable(symbol); a.err != nil {
			return nil, a.err
		}
		result[record.PyStr(symbol)] = entry
	}
	return result, a.err
}

func statusFlags(row any) record.Record {
	flags := record.Record{}
	object, _ := asObject(row)
	for _, name := range coinbaseFlags {
		if value, ok := object.Get(name); ok {
			flags[name] = plain(value)
		}
	}
	return flags
}

type change struct {
	symbol       string
	current, old any
}

func (c change) kind() string {
	switch {
	case c.current == nil:
		return "REMOVED"
	case c.old == nil:
		return "ADDED"
	}
	return "STATE_UPDATE"
}

type changeGroup struct {
	kind         string
	before, next any
	changes      []change
}

func entryField(entry any, name string) any {
	fields, _ := entry.(record.Record)
	return fields[name]
}

func present(entries record.Record, symbol string) any {
	if value, ok := entries[symbol]; ok {
		return value
	}
	return nil
}

func withFlags(snapshot, previous record.Record) record.Record {
	filled := maps.Clone(previous)
	for symbol, entry := range previous {
		old, ok := entry.(record.Record)
		if _, known := old["status_flags"]; !ok || known || snapshot[symbol] == nil {
			continue
		}
		old = maps.Clone(old)
		old["status_flags"] = record.Record{}
		if flags := entryField(snapshot[symbol], "status_flags"); flags != nil {
			old["status_flags"] = flags
		}
		filled[symbol] = old
	}
	return filled
}

func changedSymbols(snapshot, previous record.Record) []change {
	symbols := maps.Clone(snapshot)
	maps.Copy(symbols, previous)
	var changes []change
	for _, symbol := range slices.Sorted(maps.Keys(symbols)) {
		current, old := present(snapshot, symbol), present(previous, symbol)
		if !record.Equal(current, old) {
			changes = append(changes, change{symbol, current, old})
		}
	}
	return changes
}

func groupChanges(changes []change) ([]*changeGroup, error) {
	var groups []*changeGroup
	known := map[string]*changeGroup{}
	for _, c := range changes {
		group := &changeGroup{kind: c.kind()}
		if group.kind == "ADDED" {
			group.next = entryField(c.current, "base")
		} else {
			group.before, group.next = entryField(c.old, "status"), entryField(c.current, "status")
		}
		key, err := record.Canonical([]any{group.kind, group.before, group.next})
		if err != nil {
			return nil, err
		}
		if known[key] == nil {
			known[key] = group
			groups = append(groups, group)
		}
		known[key].changes = append(known[key].changes, c)
	}
	return groups, nil
}

func (*Parser) InstrumentChanges(
	snapshot, previous record.Record, feed record.Record, _ []contracts.InstrumentPage,
	foundOn map[string]int, completedAt string,
) (rows []record.Record, digest string, err error) {
	if previous != nil && pytext.Lower(record.Str(feed, "venue")) == coinbase {
		previous = withFlags(snapshot, previous)
	}
	digest, err = record.SHA256(snapshot)
	if err != nil || previous == nil {
		return nil, digest, err
	}
	groups, err := groupChanges(changedSymbols(snapshot, previous))
	if err != nil {
		return nil, digest, err
	}
	for _, group := range groups {
		row, err := group.row(feed)
		if err != nil {
			return nil, digest, err
		}
		row["url"] = feed["url"]
		row[publishedField] = nil
		row["observed_at"] = completedAt
		if page, ok := group.page(foundOn); ok {
			row[PageKey] = page
		}
		rows = append(rows, row)
	}
	return rows, digest, nil
}

func (g *changeGroup) page(foundOn map[string]int) (page int, ok bool) {
	for i, c := range g.changes {
		found, listed := foundOn[c.symbol]
		if !listed || i > 0 && found != page {
			return 0, false
		}
		page = found
	}
	return page, true
}

func (g *changeGroup) row(feed record.Record) (record.Record, error) {
	venue, market := record.PyStr(feed["venue"]), record.PyStr(feed["market_type"])
	row := record.Record{"change": g.kind}
	var identity, body any
	if len(g.changes) == 1 {
		only := g.changes[0]
		identity = only.current
		body = record.Record{"before": only.old, "after": only.current}
		row["title"] = only.symbol + " instrument change"
	} else {
		moves, listed := make([]any, len(g.changes)), make([]any, len(g.changes))
		for i, c := range g.changes {
			moves[i] = []any{c.symbol, c.current, c.old}
			listed[i] = record.Record{"symbol": c.symbol, "change": g.kind, "before": c.old, "after": c.current}
		}
		identity = moves
		body = record.Record{"changes": listed}
		row["title"] = fmt.Sprintf("%s %s: %d %s", venue, market, len(g.changes), g.description())
	}
	digest, err := record.SHA256(identity)
	if err != nil {
		return nil, err
	}
	text, err := record.Dumps(body, record.SortedStyle)
	if err != nil {
		return nil, err
	}
	subject := "changes"
	if len(g.changes) == 1 {
		subject = g.changes[0].symbol
	}
	row["external_id"] = strings.Join([]string{venue, market, subject, digest}, "|")
	row["text"] = string(text)
	return row, nil
}

func (g *changeGroup) description() string {
	if g.kind == "ADDED" {
		return record.PyStr(g.next) + " instruments ADDED"
	}
	return "instruments " + g.kind + " " + record.PyStr(g.before) + " → " + record.PyStr(g.next)
}
