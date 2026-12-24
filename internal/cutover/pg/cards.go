package pg

import (
	"encoding/json"
	"slices"
	"strconv"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

var cardKinds = []string{"PRELIMINARY", "PARTIAL", "FULL", "UPDATE"}

func cardKey(alertID string, version int64) string {
	return alertID + ":" + strconv.FormatInt(version, 10)
}

func (p *plan) planCards() error {
	decisions := byKey(p.old.decisions, "dec_id")
	sessions := byKey(p.old.sessions, "session_id")
	taken := map[string]string{}
	for _, old := range p.old.alerts {
		version := number(old, "version")
		key := cardKey(record.Str(old, "alert_id"), version)
		row := rows.Card{
			EventID: record.Str(old, "event_id"), Version: int32(version), Kind: rows.CardKind(record.Str(old, "kind")),
			TokenIDs: list(record.Strings(old, "shown_tokens")), AnalysisIDs: []string{},
			SessionID: text(old, "session_id"), Model: text(old, "model_id"), PromptVersion: text(old, "prompt_version"),
			Build: textOr(old, "code_version", unknown), Reviews: []rows.Review{},
		}
		row.Immediate, _ = record.Bool(old, "delivery_immediate")
		generated := moment(old, "generated_at")
		event := p.event(row.EventID)
		switch {
		case event == nil:
			p.refuse("out.alerts", key, "event "+row.EventID+" does not exist")
			continue
		case !slices.Contains(cardKinds, string(row.Kind)):
			p.refuse("out.alerts", key, "unknown kind "+string(row.Kind))
			continue
		case generated == nil:
			p.refuse("out.alerts", key, "generated_at is missing")
			continue
		case version < 1:
			p.refuse("out.alerts", key, "version is missing")
			continue
		}
		number := cardKey(row.EventID, version)
		if other, ok := taken[number]; ok {
			p.refuse("out.alerts", key, "card "+other+" has the same event and version")
			continue
		}
		taken[number] = key
		row.CreatedAt = *generated
		row.Class = rows.EventClass(record.Str(old, "class"))
		if !slices.Contains(classes, string(row.Class)) {
			row.Class = rows.ClassLow
			if event.Class != nil {
				row.Class = *event.Class
			}
		}
		if row.SessionID != nil && sessions[*row.SessionID] == nil {
			p.leave("out.alerts", key, "its session "+*row.SessionID+" does not exist; the card is kept without it")
			row.SessionID = nil
		}
		for _, id := range record.Strings(old, "decisions") {
			decision := decisions[id]
			if decision == nil {
				p.leave("out.alerts", key, "its decision "+id+" does not exist")
				continue
			}
			if analysis := analysisOf(decision); analysis != "" && !slices.Contains(row.AnalysisIDs, analysis) {
				row.AnalysisIDs = append(row.AnalysisIDs, analysis)
			}
		}
		p.cardAt[key] = len(p.cards)
		p.cards = append(p.cards, plannedCard{
			row: row, key: key, alertID: record.Str(old, "alert_id"), resolved: record.Str(old, "milestone_resolution_id"),
		})
	}
	return nil
}

func fillCard(row rows.Card, old record.Record, chains []any, watches []string) (rows.Card, error) {
	row.Body.Text = record.Str(old, "card_text")
	if layout := old["rich_message"]; record.Truthy(layout) {
		written, err := record.Dumps(layout, record.CanonicalStyle)
		if err != nil {
			return row, err
		}
		row.Body.RichMessage = json.RawMessage(written)
	}
	shown := record.Map(old, "card_struct")
	event := record.Map(shown, "event")
	facts := []rows.Fact{}
	for _, claim := range records(event, "claims") {
		facts = append(facts, fact(claim))
	}
	contradictions := []rows.Contradiction{}
	for _, entry := range records(event, "contradictions") {
		contradictions = append(contradictions, rows.Contradiction{
			Severity: record.Str(entry, "type"), TokenID: text(entry, "token_id"),
			Text: record.Str(entry, "description"), FactIDs: list(record.Strings(entry, "evidence")),
		})
	}
	frozen := without(event, "claims", "contradictions", "beneficiary_map", "beneficiary_edges", "evidence_labels",
		"token_labels", "thresholds")
	if name := record.Str(event, "public_at_prec"); name != "" {
		frozen["public_precision"] = string(*precision(name))
	}
	evidence := record.Record{
		"event": frozen,
		"facts": facts, "contradictions": contradictions, "assessment": frozenAssessment(shown, chains),
		"beneficiaries": frozenBeneficiaries(event), "shown": stripped(records(shown, "beneficiaries")),
		"decisions": frozenDecisions(shown), "inputs": record.Map(shown, "preliminary_text"),
		"labels":              record.Record{"evidence_labels": orEmpty(event, "evidence_labels"), "token_labels": orEmpty(event, "token_labels")},
		"milestone_watch_ids": list(watches), "expired_call_ids": list(record.Strings(old, "expired_call_ids")),
		"terminal_correction": record.Truthy(old["terminal_correction"]), "gate": orEmpty(shown, "gate"),
	}
	if what := record.Str(shown, "what"); evidence["inputs"].(record.Record) == nil && what != "" {
		evidence["inputs"] = record.Record{"what": what}
	}
	row.Evidence = evidence
	return row, nil
}

func records(r record.Record, key string) []record.Record {
	var found []record.Record
	for _, entry := range record.List(r, key) {
		if one, ok := entry.(record.Record); ok {
			found = append(found, one)
		}
	}
	return found
}

func stripped(entries []record.Record) []record.Record {
	kept := []record.Record{}
	for _, entry := range entries {
		kept = append(kept, without(entry))
	}
	return kept
}

func orEmpty(r record.Record, key string) record.Record {
	if found := record.Map(r, key); found != nil {
		return found
	}
	return record.Record{}
}

func frozenAssessment(shown record.Record, chains []any) *rows.Assessment {
	old := record.Map(shown, "assessment")
	if len(old) == 0 {
		return nil
	}
	of := make([]record.Record, 0, len(chains))
	for _, entry := range chains {
		if chain, ok := entry.(record.Record); ok {
			of = append(of, chain)
		}
	}
	return &rows.Assessment{
		Dims: record.Map(old, "dims"), ClassReasons: list(record.Strings(old, "class_reasons")),
		Magnitude: record.Map(old, "magnitude_basis"),
		Horizon:   record.Map(old, "impact_horizon"), CaptureChains: newestChains(of), AssessedAt: record.Str(old, "cutoff"),
		AddedTokenIDs: []string{},
	}
}

func frozenBeneficiaries(event record.Record) *rows.Beneficiaries {
	mapped := record.Map(event, "beneficiary_map")
	if len(mapped) == 0 {
		return nil
	}
	row := beneficiaries(record.Record{
		"cutoff": mapped["cutoff"], "layers": mapped["layers"], "analysis_set": mapped["analysis_set"],
		"no_credible_secondary_reason": mapped["no_credible_secondary_reason"],
		"least_repriced_edge":          mapped["least_repriced_edge"], "least_repriced_reason": mapped["least_repriced_reason"],
		"map_version": mapped["map_version"],
	}, records(event, "beneficiary_edges"), eventdom.References{})
	return &row
}

func frozenDecisions(shown record.Record) map[string]rows.CardDecision {
	frozen := map[string]rows.CardDecision{}
	for _, old := range records(shown, "decisions") {
		ended, actionable := record.Truthy(old["tracking_ended"]), true
		if value, given := record.Bool(old, "actionable"); given {
			actionable = value
		}
		frozen[record.Str(old, "token_id")] = rows.CardDecision{
			AnalysisID: analysisOf(old), Action: record.Str(old, "action"), EntryPrice: price(old, "entry_ref_price"),
			InvalidationPrice: price(old, "invalidation_price"), TrackingEnded: ended, Actionable: actionable,
			Decision: without(old),
		}
	}
	return frozen
}

func (p *plan) milestoneWatches(card plannedCard) []string {
	if card.resolved == "" {
		return nil
	}
	for _, event := range p.old.events {
		if record.Str(event, "event_id") != card.row.EventID {
			continue
		}
		for _, resolution := range records(event, "milestone_resolutions") {
			due := moment(resolution, "due_at")
			if record.Str(resolution, "resolution_id") != card.resolved || due == nil {
				continue
			}
			id := milestoneID(card.row.EventID, milestoneName(resolution), *due)
			if slices.ContainsFunc(p.watches, func(w rows.Watch) bool { return w.WatchID == id }) {
				return []string{id}
			}
		}
	}
	return nil
}

func (p *plan) planReviews() error {
	cards := map[string]bool{}
	for _, card := range p.cards {
		cards[card.alertID] = true
	}
	for _, old := range p.old.reviews {
		subject, id := record.Str(old, "subject"), record.Str(old, "review_id")
		at := moment(old, "at")
		if at == nil {
			p.refuse("qa.reviews", id, "its time is missing")
			continue
		}
		label := rows.Review{
			Label: record.Str(old, "label"), Reason: text(old, "reason"), At: record.Str(old, "at"),
			MissReason: text(old, "miss_reason"), Notes: record.Str(old, "notes"), Reviewer: record.Str(old, "reviewer"),
		}
		if event := p.event(subject); event != nil {
			event.Reviews = append(event.Reviews, label)
			continue
		}
		version := max(number(old, "version"), 1)
		if at, ok := p.cardAt[cardKey(subject, version)]; ok {
			p.cards[at].row.Reviews = append(p.cards[at].row.Reviews, label)
			continue
		}
		reason := "its subject " + subject + " is neither an event nor a card"
		if cards[subject] {
			reason = "card " + subject + " has no version " + strconv.FormatInt(version, 10)
		}
		p.leave("qa.reviews", id, reason)
	}
	return nil
}
