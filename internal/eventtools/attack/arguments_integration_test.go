//go:build integration

package attack_test

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const sheetText = `# World

## Executive summary

The token pays for access to the network.

## Economics

Fees of the network buy the token.
`

func extraction(statement string) string {
	return `{"is_event": true, "statement": "` + statement + `", "certainty": "HIGH", "certainty_reason": "Official post",
"entities": [], "token_ids": ["` + token + `"], "freshness": "FRESH", "next_milestone": null,
"event_time": {"value": null, "precision": "UNKNOWN", "quote": null},
"public_at": {"value": "2026-12-23T10:00:00Z", "precision": "EXACT", "quote": null, "basis": "Company post"},
"checked_sources": ["https://example.org/a"], "claims": [` + claim("Protocol launches") + `]}`
}

func claim(quote string) string {
	return `{"type": "STATE", "subject": "Protocol", "predicate": "launches", "object": "product", "quote": "` + quote + `",
"directionality": "BOTH", "evidence_class": "PRIMARY_FACT", "verified": true, "state_claim": "LIVE"}`
}

func observation(link string) string {
	return `{"link": "` + link + `", "claims": [` + claim("Protocol confirms") + `], "freshness": "FRESH",
"public_at": {"value": "2026-12-23T12:00:00Z", "precision": "EXACT", "quote": null, "basis": "Post"}}`
}

func assessment(class string) string {
	var dims []string
	for _, name := range []string{
		"economic_directness", "magnitude", "permanence", "distribution_expansion", "mechanical_flows", "surprise",
		"implementation",
	} {
		dims = append(dims, `"`+name+`": {"value": null, "reason": "NOT_SUPPORTED", "rationale": "Why", "evidence": []}`)
	}
	return `{"assessment": {"class": "` + class + `", "dims": {` + strings.Join(dims, ", ") + `}, "class_reasons": ["New flow"],
"impact_horizon": {"impact_start": "WEEKS", "ramp_shape": "GRADUAL", "dependencies": [],
"time_to_materiality": "Unknown", "timing_confidence": "LOW"}}}`
}

func beneficiaries() string {
	var reasons []string
	for _, layer := range []string{
		"ISSUER_PRODUCT", "VENUE_DEX", "SETTLEMENT_L1_L2", "LIQUIDITY_EXECUTION", "LENDING_COLLATERAL", "ORACLE_DATA",
		"INTEROPERABILITY", "CUSTODY_COMPLIANCE",
	} {
		reasons = append(reasons, `"`+layer+`": "None found"`)
	}
	return `{"edges": [], "layer_reasons": {` + strings.Join(reasons, ", ") + `}}`
}

func merge(eventID string) string { return `{"event_id": "` + eventID + `"}` }

func metric(value int) string {
	return fmt.Sprintf(`{"action": "ARM", "token_id": %q,
"conditions": [{"metric": "deriv.native_oi_chg_pct", "op": ">", "value": %d}]}`, token, value)
}

func review(question string) string {
	return fmt.Sprintf(`{"action": "ARM", "review_at": %q, "review_question": %q}`,
		testkit.Now().Add(6*time.Hour).Format(time.RFC3339), question)
}

func disarm(id string) string { return `{"action": "DISARM", "cond_id": "` + id + `"}` }

func milestone(name string, due time.Time) string {
	return fmt.Sprintf(`{"milestone": %q, "due_at": %q, "source_id": "S14"}`, name, due.Format(time.RFC3339))
}

func publication(kind string) string {
	return `{"kind": "` + kind + `", "what": "World opens access.", "verdict": "Access is approved",
"why": ["Fees rise", "Users can join"]}`
}

func proposal() string {
	text := strings.ReplaceAll(strings.Replace(sheetText, "pays for access", "pays for the access", 1), "\n", `\n`)
	return `{"token_id": "` + token + `", "updated_markdown": "` + text + `", "reason": "The release changes the access.",
"claim_ids": ["OBS-00000000000000000000000001.1"]}`
}

func every() map[string]string {
	return map[string]string{
		"get_item":                   `{"item_id": "ITM-00000000000000000000000001"}`,
		"search_tank_items":          `{"query": "World"}`,
		"list_open_events":           `{}`,
		"get_event":                  `{}`,
		"get_registry":               `{"token_id": "` + token + `"}`,
		"get_token_facts":            `{"token_id": "` + token + `"}`,
		"web_search":                 `{"query": "World"}`,
		"fetch_page":                 `{"url": "https://example.org/page"}`,
		"record_event":               extraction("Protocol launches"),
		"add_observation":            observation("CORROBORATION"),
		"merge_into":                 merge(foreign),
		"set_assessment":             assessment("MAJOR"),
		"set_beneficiaries":          beneficiaries(),
		"get_market_truth":           `{"token_ids": ["` + token + `"]}`,
		"get_decision":               `{"token_id": "` + token + `"}`,
		"publish_card":               publication("FULL"),
		"schedule_milestone":         milestone("Vote", testkit.Now().Add(6*time.Hour)),
		"send_telegram_file":         `{"filename": "report.pdf"}`,
		"set_watch_condition":        metric(1),
		"propose_token_context_edit": proposal(),
		"set_wake_schedule":          `{"action": "SET", "every_minutes": 30, "question": "Did the counterparty confirm?"}`,
		"post_finding":               `{"text": "The counterparty **confirmed** the deal."}`,
		"publish_research":           research(),
	}
}

func research() string {
	return `{"what_happened": "World opened access; the partner is silent.", "size": "USD 5M of 500M revenue = 1%.",
"mechanism": "Fees to stakers.", "market": "Price +3% one hour before.", "unknown": "The start date.",
"verdict": "Not important.", "not_verified": "The contract text.", "watch_plan": "Every 30 minutes for 48 h."}`
}

func afterTheCard(tool string) bool {
	return slices.Contains([]string{"set_watch_condition", "set_wake_schedule", "post_finding", "publish_research"}, tool)
}
