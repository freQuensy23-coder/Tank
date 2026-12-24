package config_test

import (
	"maps"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

func registryError(t *testing.T, documents map[string]string) error {
	t.Helper()
	g, err := registryGeneration(documents)
	if err != nil {
		t.Fatal(err)
	}
	return config.ValidateRegistry(g)
}

func TestPort_test_duplicate_source_ids_fail(t *testing.T) {
	err := registryError(t, map[string]string{"sources": "sources: [{source_id: S01}, {source_id: S01}]"})
	expect(t, err, fault.ValueError, "Duplicate configured registry key: reg.sources/S01")
}

func TestPort_test_conflicting_static_clock_precision_refused(t *testing.T) {
	err := registryError(t, map[string]string{"sources": "sources:\n- source_id: S01\n  checked_at: '2026-10-17T12:00:00Z'\n" +
		"  checked_at_prec: EXACT\n  checked_at_precision: BUCKET(1d)\n"})
	expect(t, err, fault.ValueError, "Conflicting timestamp precision declarations for checked_at")
}

func TestPort_test_invalid_routing_alias_policy_refused(t *testing.T) {
	const (
		plain     = "Entity aliases must be a list of nonempty strings"
		list      = "Entity qualified_aliases must be a list"
		qualified = "Qualified aliases require a nonempty alias and nonempty requires_any string list"
	)
	for policy, text := range map[string]string{
		"aliases: display":      plain,
		"aliases: ['']":         plain,
		"aliases: [1]":          plain,
		"qualified_aliases: {}": list,
		"qualified_aliases: [{alias: Lighter, requires_any: []}]":  qualified,
		"qualified_aliases: [{alias: '', requires_any: [LIT]}]":    qualified,
		"qualified_aliases: [{alias: Lighter, requires_any: [1]}]": qualified,
		"qualified_aliases: [{alias: Lighter}]":                    qualified,
	} {
		err := registryError(t, map[string]string{"registry": "entities: [{entity_id: example, " + policy + "}]"})
		expect(t, err, fault.ValueError, text)
	}
}

func TestRegistrySectionsMustBeLists(t *testing.T) {
	for name, documents := range map[string]map[string]string{
		"sources":        {"sources": "sources: null"},
		"tokens":         {"registry": "tokens: [text]"},
		"sector_baskets": {"registry": "sector_baskets: 1"},
		"edges":          {"dependency_map": "edges: {a: 1}"},
		"metrics":        {"semantics": "metrics: [null]"},
		"wallet_lists":   {"exchange_addresses": "wallet_lists: text"},
		"addresses":      {"exchange_addresses": "wallet_lists: [{venue: a, addresses: null}]"},
	} {
		expect(t, registryError(t, documents), fault.TypeError, "Configured registry section must be a list of entries: "+name)
	}
}

func TestEmptyRegistrySectionsAreAccepted(t *testing.T) {
	for _, empty := range []string{"{}", "''", "[]"} {
		if err := registryError(t, map[string]string{
			"sources":            "sources: " + empty,
			"registry":           "tokens: " + empty,
			"exchange_addresses": "wallet_lists: [{venue: a, addresses: " + empty + "}]",
		}); err != nil {
			t.Errorf("%s: %v", empty, err)
		}
	}
}

func TestEveryRegistryFileIsRequired(t *testing.T) {
	all := map[string]string{}
	for _, name := range []string{"sources.yaml", "registry.yaml", "dependency_map.yaml", "semantics.yaml", "exchange_addresses.yaml"} {
		all[name] = "{}"
	}
	for name := range all {
		files := maps.Clone(all)
		delete(files, name)
		expect(t, config.ValidateRegistry(generation(t, files)), fault.FileNotFoundError, "Configuration snapshot has no "+name)
	}
}
