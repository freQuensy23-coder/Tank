package write

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type anchored struct {
	role, stage, claimState, direction, exposure, certainty string
}

func (a anchored) edge(t *testing.T) (record.Record, error) {
	t.Helper()
	if a.certainty == "" {
		a.certainty = "HIGH"
	}
	state := a.claimState
	claims := []rows.Fact{{
		ID: "OBS-A.1", Type: "STATE", State: &state, Directionality: a.direction, Verified: a.certainty == "HIGH",
		Evidence: []rows.Citation{{ItemID: testItem, Quote: "The bank selected the service."}},
	}}
	event := rows.Event{EventID: testEvent, Stage: a.stage, TokenIDs: []string{"world:WLD"}, Assessment: &rows.Assessment{
		CaptureChains: []record.Record{{
			"token_id": "world:WLD", "capture_score": json.Number("8"), "capture_class": "DIRECT",
			"token_mechanism": record.Record{"evidence": []any{"OBS-A.1"}},
		}},
	}}
	reasons := record.Record{}
	for _, layer := range layers() {
		reasons[layer] = "No further evidenced intermediary"
	}
	given := record.Record{
		"entity_id": "world", "token_id": "world:WLD", "role": a.role, "layer": "ISSUER_PRODUCT",
		"direction": "POSITIVE", "causal_chain": "Selected rail", "directionality": a.direction,
		"integration_state": "LIVE", "exposure_score": json.Number(a.exposure), "edge_certainty": a.certainty,
		"evidence": []any{"OBS-A.1"},
	}
	found, err := newSet(t).mapped(event, claims, record.Record{"edges": []any{given}, "layer_reasons": reasons}, testkit.Now())
	if err != nil {
		return nil, err
	}
	return found.Edges[0], nil
}

func (a anchored) refused(t *testing.T, text string) {
	t.Helper()
	if _, err := a.edge(t); err == nil || !strings.Contains(err.Error(), text) {
		t.Fatalf("%+v: %v, want %s", a, err, text)
	}
}

func (a anchored) accepted(t *testing.T) record.Record {
	t.Helper()
	edge, err := a.edge(t)
	if err != nil {
		t.Fatalf("%+v: %v", a, err)
	}
	same(t, edge["exposure_score"], a.exposure)
	return edge
}

const counterparty = "COUNTERPARTY_ADOPTION"

func TestPort_test_primary_rejects_rating_above_proven_event_anchor(t *testing.T) {
	for _, c := range [][2]string{{"PROPOSED", "6"}, {"RUMOR", "7"}, {"APPROVED", "8"}, {"SIGNED", "8"}, {"DEPLOYED", "9"}} {
		anchored{role: "PRIMARY", stage: c[0], claimState: c[0], direction: counterparty, exposure: c[1]}.refused(t, "requires applicable")
	}
}

func TestPort_test_primary_uses_event_ladder_and_preserves_credible_approved(t *testing.T) {
	for _, c := range [][2]string{{"APPROVED", "6"}, {"SIGNED", "7"}, {"LIVE", "8"}, {"MONEY_FLOWING", "9"}} {
		edge := anchored{role: "PRIMARY", stage: c[0], claimState: c[0], direction: counterparty, exposure: c[1]}.accepted(t)
		same(t, []any{edge["integration_state"], edge["credible"]}, []any{nil, true})
	}
}

func TestPort_test_secondary_uses_derived_integration_evidence_not_submitted_live(t *testing.T) {
	for _, c := range []struct {
		state, direction, exposure string
		accepted                   bool
	}{
		{"COMPATIBLE", "BOTH", "6", false},
		{"BUILT", "SOURCE_SIDE_SUPPORT", "6", true},
		{"APPROVED", counterparty, "6", true},
		{"LIVE", "SOURCE_SIDE_SUPPORT", "8", false},
		{"LIVE", counterparty, "8", true},
		{"ECONOMIC_FLOW", counterparty, "9", true},
	} {
		given := anchored{role: "SECONDARY", stage: "APPROVED", claimState: c.state, direction: c.direction, exposure: c.exposure}
		if !c.accepted {
			given.refused(t, "requires applicable")
			continue
		}
		same(t, given.accepted(t)["integration_state"], c.state)
	}
}

func TestPort_test_exact_ten_needs_counterparty_evidence_and_no_stage(t *testing.T) {
	sole := anchored{role: "PRIMARY", stage: "APPROVED", claimState: "APPROVED", direction: "SOURCE_SIDE_SUPPORT", exposure: "10"}
	sole.refused(t, "requires accepted counterparty")
	sole.direction = counterparty
	same(t, sole.accepted(t)["credible"], true)
	sole.stage, sole.claimState = "PROPOSED", "PROPOSED"
	same(t, sole.accepted(t)["credible"], false)
}

func TestPort_test_accepted_medium_evidence_is_not_silently_required_to_be_high(t *testing.T) {
	edge := anchored{
		role: "PRIMARY", stage: "APPROVED", claimState: "APPROVED", direction: counterparty, exposure: "6", certainty: "MEDIUM",
	}.accepted(t)
	same(t, edge["credible"], true)
}

func TestPort_test_primary_own_official_live_does_not_borrow_secondary_source_side_cap(t *testing.T) {
	edge := anchored{
		role: "PRIMARY", stage: "LIVE", claimState: "LIVE", direction: "SOURCE_SIDE_SUPPORT", exposure: "8",
	}.accepted(t)
	same(t, edge["integration_state"], nil)
}

func TestPort_test_integration_cap_uses_actual_stage_claim_not_unrelated_counterparty_fact(t *testing.T) {
	live := "LIVE"
	state, evidence := integration([]rows.Fact{
		{ID: "OBS-A.1", Type: "STATE", State: &live, Directionality: "SOURCE_SIDE_SUPPORT"},
		{ID: "OBS-A.2", Type: "FACT", Directionality: counterparty},
	})
	same(t, state, "BUILT")
	same(t, evidence, []any{"OBS-A.1"})
}

func TestHostIsReadAsPythonReadsIt(t *testing.T) {
	for address, want := range map[string]string{
		"https://BLOG.Uniswap.org:443/x": "blog.uniswap.org", "https://a.org/100%-live": "a.org", "https://a.org:main": "a.org",
		"https://u:p@a.org?x": "a.org", " https://a.\torg#x": "a.org", "//a.org/x": "a.org", "a.org/x": "", "": "",
		"https://[::1]:80/x": "::1",
	} {
		if got := hostOf(address); got != want {
			t.Errorf("%q: got %q, want %q", address, got, want)
		}
	}
	if !slices.Contains(newSet(t).registry.hosts["S15"], "blog.uniswap.org") {
		t.Fatal("the feeds of S15 have no host")
	}
}
