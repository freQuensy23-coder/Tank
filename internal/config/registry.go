package config

import (
	"maps"
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

var registryClocks = []string{"checked_at", "identity_reviewed_at", "resolved_at", "verified_at"}

type registryKey struct {
	table, id string
	text      bool
}

type registryCheck struct {
	g    *Generation
	seen map[registryKey]bool
}

func ValidateRegistry(g *Generation) error {
	c := &registryCheck{g: g, seen: map[registryKey]bool{}}
	for _, check := range []func() error{c.sources, c.registry, c.references, c.addresses} {
		if err := check(); err != nil {
			return err
		}
	}
	return nil
}

func (c *registryCheck) add(table string, id any, row record.Record) error {
	_, text := id.(string)
	key := registryKey{table, record.PyStr(id), text}
	if c.seen[key] {
		return repeatedKey(table, key.id)
	}
	c.seen[key] = true
	return checkClocks(row)
}

func repeatedKey(where, id string) error {
	return fault.Value("Duplicate configured registry key: %s/%s", where, id)
}

func (c *registryCheck) sources() error {
	document, err := c.g.YAML("sources")
	if err != nil {
		return err
	}
	return eachRow(document, "sources", func(row record.Record) error {
		return c.addNamed("reg.sources", "source_id", row)
	})
}

func (c *registryCheck) addNamed(table, name string, row record.Record) error {
	id, err := required(row, name)
	if err != nil {
		return err
	}
	return c.add(table, id, row)
}

func (c *registryCheck) registry() error {
	document, err := c.g.YAML("registry")
	if err != nil {
		return err
	}
	for _, section := range [][2]string{{"tokens", "token_id"}, {"instruments", "instrument_id"}, {"entities", "entity_id"}} {
		if err := eachRow(document, section[0], func(row record.Record) error {
			return c.addNamed("reg."+section[0], section[1], row)
		}); err != nil {
			return err
		}
	}
	if err := eachRow(document, "entities", c.aliases); err != nil {
		return err
	}
	return eachRow(document, "sector_baskets", func(row record.Record) error {
		id := row["basket_id"]
		if !record.Truthy(id) {
			if id, err = required(row, "sector"); err != nil {
				return err
			}
		}
		return c.add("reg.sector_baskets", id, row)
	})
}

func (c *registryCheck) aliases(entity record.Record) error {
	aliases, err := routingAliases(entity)
	if err != nil {
		return err
	}
	for _, alias := range aliases {
		key, err := compactKey(entity["entity_id"], alias)
		if err != nil {
			return err
		}
		if err := c.add("reg.entity_aliases", key, nil); err != nil {
			return err
		}
	}
	return nil
}

func routingAliases(entity record.Record) ([]any, error) {
	plainAliases, ok := listOr(entity, "aliases")
	if !ok || !nonemptyStrings(plainAliases) {
		return nil, fault.Value("Entity aliases must be a list of nonempty strings")
	}
	qualified, ok := listOr(entity, "qualified_aliases")
	if !ok {
		return nil, fault.Value("Entity qualified_aliases must be a list")
	}
	var out []any
	for _, alias := range plainAliases {
		if !slices.Contains(out, alias) {
			out = append(out, alias)
		}
	}
	for _, item := range qualified {
		rule, _ := item.(record.Record)
		terms, _ := rule["requires_any"].([]any)
		if len(rule) != 2 || !nonemptyString(rule["alias"]) || len(terms) == 0 || !nonemptyStrings(terms) {
			return nil, fault.Value("Qualified aliases require a nonempty alias and nonempty requires_any string list")
		}
		out = append(out, rule["alias"])
	}
	return out, nil
}

func (c *registryCheck) references() error {
	edges, err := c.keys("dependency_map", "edges", func(row record.Record) (any, error) {
		if id := row["edge_id"]; record.Truthy(id) {
			return id, nil
		}
		entity, err := required(row, "entity_id")
		if err != nil {
			return nil, err
		}
		return compactKey(entity, row["token_id"])
	})
	if err != nil {
		return err
	}
	metrics, err := c.keys("semantics", "metrics", func(row record.Record) (any, error) {
		return required(row, "metric_key")
	})
	if err != nil {
		return err
	}
	if len(edges) > 0 {
		return repeatedKey("dependency_map.yaml", slices.Min(edges))
	}
	if len(metrics) > 0 {
		return repeatedKey("semantics.yaml", slices.Min(metrics))
	}
	return nil
}

func (c *registryCheck) keys(name, section string, key func(record.Record) (any, error)) (repeated []string, err error) {
	document, err := c.g.YAML(name)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	err = eachRow(document, section, func(row record.Record) error {
		id, err := key(row)
		if err != nil {
			return err
		}
		text := record.PyStr(id)
		if seen[text] {
			repeated = append(repeated, text)
		}
		seen[text] = true
		return nil
	})
	return repeated, err
}

func (c *registryCheck) addresses() error {
	document, err := c.g.YAML("exchange_addresses")
	if err != nil {
		return err
	}
	return eachRow(document, "wallet_lists", func(wallet record.Record) error {
		addresses, ok := listOr(wallet, "addresses")
		if !ok {
			return notRows("addresses")
		}
		details := maps.Clone(wallet)
		delete(details, "addresses")
		for _, address := range addresses {
			venue, err := required(wallet, "venue")
			if err != nil {
				return err
			}
			key, err := compactKey(venue, wallet["chain"], address)
			if err != nil {
				return err
			}
			if err := c.add("reg.exchange_addresses", key, details); err != nil {
				return err
			}
		}
		return nil
	})
}

func eachRow(document record.Record, section string, visit func(record.Record) error) error {
	rows, ok := listOr(document, section)
	if !ok {
		return notRows(section)
	}
	for _, item := range rows {
		row, ok := item.(record.Record)
		if !ok {
			return notRows(section)
		}
		if err := visit(row); err != nil {
			return err
		}
	}
	return nil
}

func notRows(section string) error {
	return fault.Type("Configured registry section must be a list of entries: %s", section)
}

func listOr(row record.Record, name string) (list []any, ok bool) {
	value, present := row[name]
	if !present {
		return nil, true
	}
	list, ok = value.([]any)
	return list, ok
}

func required(row record.Record, name string) (any, error) {
	value, ok := row[name]
	if !ok {
		return nil, fault.Key(name)
	}
	return value, nil
}

func nonemptyString(value any) bool {
	text, ok := value.(string)
	return ok && pytext.Strip(text) != ""
}

func nonemptyStrings(values []any) bool {
	return !slices.ContainsFunc(values, func(value any) bool { return !nonemptyString(value) })
}

func compactKey(parts ...any) (string, error) {
	text, err := record.Dumps(parts, record.Style{Compact: true, AllowNaN: true})
	return string(text), err
}

func checkClocks(value any) error {
	switch value := value.(type) {
	case []any:
		for _, item := range value {
			if err := checkClocks(item); err != nil {
				return err
			}
		}
	case record.Record:
		for _, name := range slices.Sorted(maps.Keys(value)) {
			if err := checkClocks(value[name]); err != nil {
				return err
			}
		}
		for _, field := range registryClocks {
			if _, ok := value[field]; !ok {
				continue
			}
			if _, err := timeprec.Propagate(value, field, timeprec.PropagateOptions{}); err != nil {
				return err
			}
		}
	}
	return nil
}
