package write

import (
	"fmt"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

type accepted struct {
	facts     []rows.Fact
	shown     []any
	approvals map[string]eventdom.Approval
}

func claimTypes() []string {
	return []string{"FACT", "STATE", "NUMBER", "RELATION", "TIMESTAMP", "MECHANISM", "MILESTONE"}
}

func acceptClaims(given []record.Record, itemID, eventID, readingID string, known []rows.Fact) (accepted, error) {
	found := accepted{facts: []rows.Fact{}, shown: []any{}, approvals: map[string]eventdom.Approval{}}
	for i, claim := range given {
		superseded, err := supersededBy(claim, known)
		if err != nil {
			return accepted{}, err
		}
		if !slices.Contains(claimTypes(), record.Str(claim, "type")) {
			return accepted{}, fault.Value("Invalid claim type")
		}
		verified, isBool := record.Bool(claim, "verified")
		if _, given := claim["verified"]; given && !isBool {
			return accepted{}, fault.Type("Claim verified must be Boolean")
		}
		fact := rows.Fact{
			ID: eventdom.FactID(readingID, i+1), Type: record.Str(claim, "type"), Quote: record.Str(claim, "quote"),
			Subject: record.Str(claim, "subject"), Predicate: record.Str(claim, "predicate"),
			Object: record.Str(claim, "object"), State: record.StrPtr(claim, "state_claim"),
			Directionality: record.Str(claim, "directionality"), EvidenceClass: record.Str(claim, "evidence_class"),
			Verified: verified, VerificationMissing: record.StrPtr(claim, "verification_missing"),
			Evidence: citations(claim, itemID), Supersedes: superseded,
		}
		if dependency := record.Map(claim, "approval_dependency"); dependency != nil {
			approval := eventdom.Approval{
				Scope:    record.Str(dependency, "scope"),
				TokenIDs: record.Strings(dependency, "token_ids"),
				FactIDs:  record.Strings(dependency, "claim_ids"),
			}
			found.approvals[fact.ID], fact.ApprovalDependency = approval, storedApproval(approval)
		}
		found.facts = append(found.facts, fact)
		found.shown = append(found.shown, shownClaim(claim, fact, eventID, readingID))
	}
	return found, nil
}

func supersededBy(claim record.Record, known []rows.Fact) ([]string, error) {
	given, named := claim["supersedes_claim_ids"]
	if !named {
		return []string{}, nil
	}
	list, isList := given.([]any)
	ids := []string{}
	for _, value := range list {
		if id, isText := value.(string); isText {
			ids = append(ids, id)
		}
	}
	if !isList || len(ids) != len(list) {
		return nil, fault.Value("supersedes_claim_ids must be claim ID strings")
	}
	for i, id := range ids {
		if slices.Contains(ids[:i], id) {
			return nil, fault.Value("Duplicate superseded claim ID")
		}
	}
	for _, id := range ids {
		if !slices.ContainsFunc(known, func(f rows.Fact) bool { return f.ID == id }) {
			return nil, fault.Value("Superseded claims must already exist in the same event")
		}
	}
	return ids, nil
}

func citations(claim record.Record, itemID string) []rows.Citation {
	cited := []rows.Citation{}
	for _, entry := range records(claim, "evidence") {
		cited = append(cited, rows.Citation{ItemID: record.Str(entry, "item_id"), Quote: record.Str(entry, "quote")})
	}
	if quote := record.Str(claim, "quote"); len(cited) == 0 && quote != "" {
		cited = append(cited, rows.Citation{ItemID: itemID, Quote: quote})
	}
	return cited
}

func storedApproval(a eventdom.Approval) *rows.ApprovalDependency {
	reason := "claims: " + strings.Join(a.FactIDs, ", ")
	if len(a.TokenIDs) > 0 {
		reason = fmt.Sprintf("tokens: %s; %s", strings.Join(a.TokenIDs, ", "), reason)
	}
	return &rows.ApprovalDependency{Status: a.Scope, Reason: &reason}
}

func shownClaim(claim record.Record, fact rows.Fact, eventID, readingID string) record.Record {
	evidence := make([]any, len(fact.Evidence))
	for i, citation := range fact.Evidence {
		evidence[i] = record.Record{"item_id": citation.ItemID, "quote": citation.Quote}
	}
	shown := record.CloneRecord(claim)
	shown["claim_id"], shown["obs_id"], shown["event_id"] = fact.ID, readingID, eventID
	shown["evidence"], shown["verified"], shown["accepted"] = evidence, fact.Verified, true
	return shown
}

func factsByID(facts []rows.Fact) map[string]rows.Fact {
	byID := make(map[string]rows.Fact, len(facts))
	for _, fact := range facts {
		byID[fact.ID] = fact
	}
	return byID
}
