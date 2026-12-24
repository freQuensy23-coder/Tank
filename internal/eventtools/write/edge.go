package write

import (
	"encoding/json"
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const compatibleExposure = json.Number("4")

func integrationStates() []string {
	return []string{
		"COMPATIBLE", "IN_DEVELOPMENT", "BUILT", "SUBMITTED", "APPROVED", "LIVE", "MATERIAL_USAGE", "ECONOMIC_FLOW",
	}
}

func integrationRank(state string) int { return slices.Index(integrationStates(), state) }

func beneficiaryRoles() []string { return []string{"PRIMARY", "SECONDARY", "COMPETITOR", "LOSER"} }

func (s *Set) edge(
	given record.Record, stage string, known map[string]rows.Fact, chains map[string]record.Record,
) (record.Record, error) {
	edge := record.CloneRecord(given)
	if err := s.nameEdge(edge); err != nil {
		return nil, err
	}
	exposure, isNumber := number(edge["exposure_score"])
	if !isNumber || exposure < 0 || exposure > 10 {
		return nil, fault.Value("Exposure score must be numeric 0..10")
	}
	role := record.Str(edge, "role")
	if !slices.Contains(layers(), record.Str(edge, "layer")) || !slices.Contains(beneficiaryRoles(), role) {
		return nil, fault.Value("Invalid layer or beneficiary role")
	}
	evidence := record.List(edge, "evidence")
	if len(evidence) == 0 || !allKnown(evidence, known) {
		return nil, fault.Value("Beneficiary requires accepted evidence")
	}
	if record.Str(edge, "causal_chain") == "" {
		return nil, fault.Value("Beneficiary requires causal/share-loss mechanism")
	}
	support := make([]rows.Fact, len(evidence))
	for i, id := range evidence {
		support[i] = known[id.(string)]
	}
	state, stateEvidence := integration(support)
	reached := func(eventStage, integrationState string) bool {
		if role == "PRIMARY" {
			return stageRank(stage) >= stageRank(eventStage)
		}
		return integrationRank(state) >= integrationRank(integrationState)
	}
	likely := reached("APPROVED", "BUILT")
	if err := checkExposure(exposure, likely, reached("LIVE", "LIVE"), support); err != nil {
		return nil, err
	}
	tradable := s.registry.tradable(record.Str(edge, "token_id"))
	negative, err := negativeThesis(edge, evidence, known)
	if err != nil {
		return nil, err
	}
	chain := chains[record.Str(edge, "token_id")]
	score, scored := number(chain["capture_score"])
	certain := edge["edge_certainty"] == "MEDIUM" || edge["edge_certainty"] == "HIGH"
	linked := scored && score >= 4 && exposure >= 6 && likely && certain && tradable
	class := unknownCapture
	if given := record.Str(chain, "capture_class"); given != "" {
		class = given
	}
	mechanism := record.List(record.Map(chain, "token_mechanism"), "evidence")
	edge["edge_id"], edge["tradable"] = s.IDs.NewID(rows.PrefixEdge), tradable
	edge["integration_state"], edge["integration_state_evidence"] = any(state), stateEvidence
	if role == "PRIMARY" {
		edge["integration_state"] = nil
	}
	edge["negative_mechanism_evidence"] = negative
	edge["thesis_link_credible"] = role == "LOSER" && edge["direction"] == "NEGATIVE" && len(negative) > 0 && linked
	edge["credible"] = (role == "PRIMARY" || role == "SECONDARY") && linked
	edge["capture_score"], edge["capture_class"], edge["capture"] = chain["capture_score"], class, class
	edge["mechanism_evidence"] = append([]any{}, mechanism...)
	return edge, nil
}

func (s *Set) nameEdge(edge record.Record) error {
	entity, token := record.StrPtr(edge, "entity_name"), record.StrPtr(edge, "token_name")
	about := record.Str(edge, "entity_name") + " " + record.Str(edge, "token_name")
	entityID, err := s.Identity.EntityIdentity(record.StrPtr(edge, "entity_id"), entity, about)
	if err != nil {
		return err
	}
	edge["entity_id"] = entityID
	if token == nil {
		return nil
	}
	if edge["token_id"] != nil {
		return fault.Value("Name an edge token by its registry token_id or, outside the registry, by token_name")
	}
	ids, err := s.Identity.TokenIdentities(nil, []string{*token}, about)
	if err != nil {
		return err
	}
	edge["token_id"] = ids[0]
	return nil
}

func integration(support []rows.Fact) (state string, evidence []any) {
	reached, states := 0, make([]int, len(support))
	for i, claim := range support {
		states[i] = -1
		if claim.State == nil {
			continue
		}
		rank := integrationRank(*claim.State)
		if built := integrationRank("BUILT"); rank > built && !adopted(claim) {
			rank = built
		}
		states[i] = rank
		reached = max(reached, rank)
	}
	evidence = []any{}
	for i, claim := range support {
		if states[i] == reached {
			evidence = append(evidence, claim.ID)
		}
	}
	return integrationStates()[reached], evidence
}

func adopted(claim rows.Fact) bool {
	return claim.Directionality == "COUNTERPARTY_ADOPTION" || claim.Directionality == "BOTH"
}

func checkExposure(exposure float64, likely, live bool, support []rows.Fact) error {
	switch {
	case exposure >= 6 && exposure < 8 && !likely:
		return fault.Value("Exposure at least 6 requires applicable likely-rail state evidence")
	case exposure >= 8 && exposure < 10 && !live:
		return fault.Value("Exposure at least 8 below 10 requires applicable LIVE evidence")
	case exposure == 10 && !slices.ContainsFunc(support, func(claim rows.Fact) bool {
		return adopted(claim) && len(claim.Evidence) > 0
	}):
		return fault.Value("Exposure 10 requires accepted counterparty evidence for the sole-rail basis")
	}
	return nil
}

func negativeThesis(edge record.Record, evidence []any, known map[string]rows.Fact) ([]any, error) {
	proof := []any{}
	if edge["negative_thesis"] == nil {
		return proof, nil
	}
	if edge["role"] != "LOSER" || edge["direction"] != "NEGATIVE" {
		return nil, fault.Value("Negative thesis evidence applies only to a negative LOSER edge")
	}
	thesis := record.Map(edge, "negative_thesis")
	cited := record.List(thesis, "claim_ids")
	if record.Str(thesis, "mechanism") == "" || record.Str(thesis, "quote") == "" || len(cited) == 0 {
		return nil, fault.Value("Negative thesis requires its causal mechanism and quoted claim evidence")
	}
	for _, id := range cited {
		text, _ := id.(string)
		if claim, found := known[text]; !found || claim.Type != "RELATION" || !slices.Contains(evidence, id) {
			return nil, fault.Value("Negative thesis must cite accepted causal relation evidence for this edge")
		}
		proof = append(proof, id)
	}
	return proof, nil
}
