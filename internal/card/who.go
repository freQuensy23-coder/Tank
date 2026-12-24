package card

import (
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/decision/doc"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const noSecondary = "No SECONDARY edge satisfies the credibility requirements in §4.7."

func strip(text string) string { return pytext.Strip(text) }

func identity(edge record.Record) string {
	return either(doc.FirstTruthy(edge, "token_id", "entity_id", "entity_name"), "")
}

func isRole(edge record.Record, role string) bool { return edge["role"] == role }

func (c *composer) outsideUniverse(edge record.Record) bool {
	if len(c.labels) == 0 || !record.Truthy(edge["token_id"]) {
		return false
	}
	_, known := c.labels[record.PyStr(edge["token_id"])]
	return !known && record.Truthy(edge["evidence"]) && !record.Truthy(edge["dependency_ref"])
}

func (c *composer) edges() []record.Record {
	named := slices.Clone(c.Beneficiaries)
	for _, edge := range doc.Records(c.Event, "beneficiary_edges") {
		if edge["token_id"] == nil || doc.Is(edge["tradable"], false) {
			named = append(named, edge)
		}
	}
	identities, entities := map[string]bool{}, map[string]bool{}
	for _, edge := range named {
		if isRole(edge, "PRIMARY") {
			identities[identity(edge)] = true
			entities[either(edge["entity_id"], "")] = true
		}
	}
	return slices.DeleteFunc(named, func(edge record.Record) bool {
		key := identity(edge)
		entity := either(edge["entity_id"], "")
		wanted := isRole(edge, "PRIMARY") || isRole(edge, "LOSER") ||
			isRole(edge, "SECONDARY") && (record.Truthy(edge["credible"]) || c.outsideUniverse(edge)) &&
				!identities[key] && (entity == "" || !entities[entity])
		return !wanted
	})
}

func (c *composer) who() []string {
	edges := c.edges()
	mapping := record.Map(c.Event, "beneficiary_map")
	var parts []string
	shown := map[string]bool{}
	for _, edge := range edges {
		if key := identity(edge); !shown[key] {
			shown[key] = true
			parts = append(parts, c.edgeText(edge))
		}
	}
	secondary := func(edge record.Record) bool { return isRole(edge, "SECONDARY") }
	if !slices.ContainsFunc(edges, func(e record.Record) bool { return secondary(e) && record.Truthy(e["credible"]) }) {
		reason := either(mapping["no_credible_secondary_reason"], "")
		if rest, generic := strings.CutPrefix(reason, noSecondary); generic {
			reason = strip(rest)
		}
		if reason != "" {
			reason = " — " + reason
		}
		parts = append(parts, "secondary none"+reason)
	}
	lines := []string{"", "WHO: " + strings.Join(parts, " · ")}
	if !slices.ContainsFunc(edges, secondary) {
		lines = append(lines, layerLines(record.Map(mapping, "layers"))...)
	}
	return lines
}

func (c *composer) edgeText(edge record.Record) string {
	text := pytext.Lower(available(edge["role"], "role unavailable")) + " "
	if token := edge["token_id"]; record.Truthy(token) {
		text += c.name(token)
	} else {
		text += either(doc.FirstTruthy(edge, "entity_name", "entity_id"), "n/a (entity unnamed)")
	}
	if isRole(edge, "SECONDARY") {
		text += " (" + available(edge["layer"], "layer unavailable") + ", " + c.integrationStage(edge) + ")"
	}
	if c.outsideUniverse(edge) {
		text += " — outside the token universe, no market block"
	}
	return text
}

func (c *composer) integrationStage(edge record.Record) string {
	state := either(edge["integration_state"], "UNKNOWN")
	refs, ok := edge["integration_state_evidence"]
	if !ok {
		refs = edge["evidence"]
	}
	evidence := record.List(record.Record{"": refs}, "")
	for _, claim := range c.claims {
		if doc.Is(claim["verified"], true) &&
			slices.ContainsFunc(evidence, func(ref any) bool { return record.Equal(ref, claim["claim_id"]) }) {
			return state
		}
	}
	return "unverified " + state
}

func layerLines(layers record.Record) []string {
	var lines []string
	for _, layer := range [...]struct{ key, alias, label string }{
		{"ISSUER_PRODUCT", "", "Issuer / product"},
		{"VENUE_DEX", "", "Exchanges / DEX"},
		{"SETTLEMENT_L1_L2", "SETTLEMENT", "Settlement L1 / L2"},
		{"LIQUIDITY_EXECUTION", "", "Liquidity / execution"},
		{"LENDING_COLLATERAL", "", "Lending / collateral"},
		{"ORACLE_DATA", "ORACLE", "Oracles / data"},
		{"INTEROPERABILITY", "", "Interoperability"},
		{"CUSTODY_COMPLIANCE", "", "Custody / compliance"},
	} {
		result := record.Map(layers, layer.key)
		if len(result) == 0 {
			result = record.Map(layers, layer.alias)
		}
		explanation := either(doc.FirstTruthy(result, "note", "reason"), "n/a (layer assessment not supplied)")
		lines = append(lines, "• "+layer.label+": "+explanation)
	}
	return lines
}
