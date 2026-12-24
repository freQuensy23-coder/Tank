package card

import (
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/decision/doc"
	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const defaultUpdateInterval = 900 * time.Second

func priorEvent(previous record.Record) record.Record {
	if event := doc.MapAt(previous, "card_struct", "event"); len(event) > 0 {
		return event
	}
	return previous
}

func openFatals(event, assessment record.Record) []record.Record {
	found := append(doc.Records(event, "contradictions"), doc.Records(assessment, "contradictions")...)
	return slices.DeleteFunc(found, func(c record.Record) bool {
		return c["type"] != "FATAL" || record.Truthy(c["resolved_at"])
	})
}

func sameContradiction(left, right record.Record) bool {
	identity := doc.FirstTruthy(left, "contradiction_id", "contra_id")
	if identity == nil {
		return record.Equal(left, right)
	}
	return record.Equal(identity, doc.FirstTruthy(right, "contradiction_id", "contra_id"))
}

func newFatal(event, assessment, previous record.Record) bool {
	prior := openFatals(priorEvent(previous), doc.MapAt(previous, "card_struct", "assessment"))
	return slices.ContainsFunc(openFatals(event, assessment), func(fatal record.Record) bool {
		return !slices.ContainsFunc(prior, func(old record.Record) bool { return sameContradiction(fatal, old) })
	})
}

func changedActions(previous record.Record, decisions []record.Record) []any {
	old := doc.Records(previous, "decisions")
	var changed []any
	for _, decision := range decisions {
		if ended(decision) {
			continue
		}
		if !record.Equal(byToken(old, decision["token_id"])["action"], decision["action"]) {
			changed = append(changed, decision["action"])
		}
	}
	return changed
}

func ended(decision record.Record) bool {
	return record.Truthy(decision["tracking_ended"]) || doc.Is(decision["actionable"], false)
}

func byToken(rows []record.Record, token any) record.Record {
	for _, row := range slices.Backward(rows) {
		if record.Equal(row["token_id"], token) {
			return row
		}
	}
	return nil
}

func (*Cards) PublicationImmediate(event, assessment, previous record.Record, decisions []record.Record) (bool, error) {
	return immediate(event, assessment, previous, decisions), nil
}

func immediate(event, assessment, previous record.Record, decisions []record.Record) bool {
	return newFatal(event, assessment, previous) ||
		slices.ContainsFunc(changedActions(previous, decisions), func(action any) bool {
			return action == "START" || action == "EXIT"
		})
}

func class(assessment record.Record) any { return doc.First(assessment, "class", "ems_class") }

func stale(event record.Record) bool {
	return event["freshness"] == "STALE" || event["publication_trigger_freshness"] == "STALE"
}

func (*Cards) AlertGate(in contracts.AlertGateInput) (contracts.Gate, error) {
	level := class(in.Assessment)
	isUpdate := len(in.Previous) > 0
	switch {
	case level != "MAJOR" && level != "STRUCTURAL_SHOCK":
		return contracts.Gate{Reason: "BELOW_MAJOR"}, nil
	case stale(in.Event) && isUpdate:
		return contracts.Gate{Reason: "STALE_STATE_CHANGE"}, nil
	case stale(in.Event):
		return contracts.Gate{Reason: "STALE"}, nil
	case isUpdate:
		return updateGate(in)
	}
	certainty, ok := in.Assessment["certainty"]
	if !ok {
		certainty = in.Event["certainty"]
	}
	if certainty != "MEDIUM" && certainty != "HIGH" {
		return contracts.Gate{Reason: "LOW_CERTAINTY"}, nil
	}
	if in.Event["lifecycle"] == "INVALIDATED" {
		return contracts.Gate{Reason: "INVALIDATED"}, nil
	}
	return contracts.Gate{OK: true, Reason: "INITIAL"}, nil
}

func updateGate(in contracts.AlertGateInput) (contracts.Gate, error) {
	if !materialChange(in) {
		return contracts.Gate{Reason: "NO_MATERIAL_CHANGE"}, nil
	}
	accepted := contracts.Gate{OK: true, Reason: "UPDATE"}
	stamp := doc.First(in.Previous, "published_at", "created_at")
	if in.CompletingPartial || !record.Truthy(stamp) || immediate(in.Event, in.Assessment, in.Previous, in.Decisions) {
		return accepted, nil
	}
	published, err := timeprec.ParseTime(stamp)
	if err != nil {
		return contracts.Gate{}, err
	}
	interval, err := updateInterval(in.Event)
	if err != nil {
		return contracts.Gate{}, err
	}
	if in.Now.Sub(published) < interval {
		return contracts.Gate{Reason: "UPDATE_RATE_LIMIT"}, nil
	}
	return accepted, nil
}

func updateInterval(event record.Record) (time.Duration, error) {
	seconds := record.Path(event, "thresholds", "update_rate_limit_s")
	if seconds == nil {
		return defaultUpdateInterval, nil
	}
	value, err := num.FromAny(seconds)
	return time.Duration(num.Float(value)) * time.Second, err
}

func materialChange(in contracts.AlertGateInput) bool {
	event, prior := in.Event, priorEvent(in.Previous)
	if slices.ContainsFunc(changedActions(in.Previous, in.Decisions), func(action any) bool { return action != "HOLD" }) ||
		newFatal(event, in.Assessment, in.Previous) ||
		record.Truthy(event["milestone_resolved"]) || record.Truthy(event["call_expired"]) {
		return true
	}
	if previousClass := doc.First(in.Previous, "ems_class", "class"); hasAny(in.Previous, "ems_class", "class") &&
		!record.Equal(previousClass, class(in.Assessment)) {
		return true
	}
	if marker := event["negative_marker"]; marker != nil && !record.Equal(marker, prior["negative_marker"]) {
		return true
	}
	if event["publication_stage_freshness"] == "STALE" || !doc.Is(event["state_verified"], true) {
		return false
	}
	state := doc.First(event, "event_state", "state")
	priorState, ok := prior["event_state"]
	if !ok || record.Equal(state, priorState) {
		return doc.Is(prior["state_verified"], false)
	}
	return stageOf(priorState) >= 0 && stageOf(state) > stageOf(priorState)
}

func hasAny(r record.Record, keys ...string) bool {
	return slices.ContainsFunc(keys, func(key string) bool { _, ok := r[key]; return ok })
}

func stageOf(state any) int {
	return slices.Index(
		[]any{"RUMOR", "ANNOUNCED", "PROPOSED", "APPROVED", "SIGNED", "DEPLOYED", "LIVE", "MONEY_FLOWING"}, state)
}

func (*Cards) PreliminaryGate(event, assessment, previous record.Record, previousFailed bool) (contracts.Gate, error) {
	invalidated := event["lifecycle"] == "INVALIDATED"
	switch {
	case invalidated && len(previous) > 0 &&
		(newFatal(event, assessment, previous) || previousFailed && record.Truthy(previous["terminal_correction"])):
		return contracts.Gate{OK: true, Reason: "PRELIMINARY_CORRECTION"}, nil
	case class(assessment) != "MATERIAL":
		return contracts.Gate{Reason: "PRELIMINARY_REQUIRES_MATERIAL"}, nil
	case invalidated || event["lifecycle"] == "CLOSED" || event["lifecycle"] == "MERGED":
		return contracts.Gate{Reason: "TERMINAL_EVENT"}, nil
	case stale(event):
		return contracts.Gate{Reason: "STALE"}, nil
	}
	for _, claim := range currentClaims(doc.Records(event, "claims")) {
		quote, _ := claim["quote"].(string)
		if pytext.Strip(quote) != "" && record.Truthy(claim["evidence"]) {
			return contracts.Gate{OK: true, Reason: "PRELIMINARY"}, nil
		}
	}
	return contracts.Gate{Reason: "PRELIMINARY_REQUIRES_EVIDENCE"}, nil
}

func currentClaims(claims []record.Record) []record.Record {
	accepted := slices.DeleteFunc(slices.Clone(claims), func(claim record.Record) bool {
		return doc.Is(claim["accepted"], false)
	})
	superseded := map[string]bool{}
	for _, claim := range accepted {
		for _, ref := range record.Strings(claim, "supersedes_claim_ids") {
			superseded[ref] = true
		}
	}
	return slices.DeleteFunc(accepted, func(claim record.Record) bool {
		id, ok := claim["claim_id"].(string)
		return ok && superseded[id]
	})
}
