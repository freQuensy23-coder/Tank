package eventdom

import (
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const firstCardTime = 3 * time.Minute

func EventView(s eventsdb.Snapshot, d Derived) record.Record {
	e := s.Event
	view := record.Record{
		"event_id":                  e.EventID,
		"statement":                 e.Statement,
		"entities":                  entityViews(e.Entities),
		"tokens_mentioned":          Mentioned(e),
		"theme_tags":                []any{},
		"event_time":                eventTimeView(e.EventTime),
		"public_at":                 optionalTime(e.PublicAt),
		"public_at_basis":           nil,
		"known_to_us_at":            timeprec.ISO(e.KnownAt),
		"freshness":                 optional(e.Freshness),
		"event_state":               e.Stage,
		"state_verified":            e.StageVerified,
		"certainty":                 e.Certainty,
		"certainty_reason":          optional(e.CertaintyReason),
		"certainty_evidence_claims": []string{},
		"next_milestone":            nil,
		"lifecycle":                 string(e.Lifecycle),
	}
	if origin := originReading(s); origin != nil {
		view["public_at_basis"] = optional(origin.PublicBasis)
		view["certainty_evidence_claims"] = verifiedIDs(origin.Facts)
	}
	if e.NegativeMarker != nil {
		view["negative_marker"] = *e.NegativeMarker
	}
	if e.MergedInto != nil {
		view["merged_into"] = *e.MergedInto
	}
	if e.Class != nil && *e.Class == rows.ClassShock {
		view["first_card_deadline"] = timeprec.ISO(e.KnownAt.Add(firstCardTime))
	}
	if live := LiveMilestones(s); len(live) > 0 {
		view["next_milestone"] = milestoneView(live[0])
	} else if missed := missedMilestone(s); missed != nil {
		next := milestoneView(*missed)
		next["status"], next["missed_at"] = "MISSED", timeprec.ISO(missed.ExpiresAt)
		view["next_milestone"] = next
	}
	if resolutions := resolutionViews(s); len(resolutions) > 0 {
		view["milestone_resolutions"] = resolutions
	}
	if len(d.UntoldMilestones) > 0 {
		view["milestone_resolved"] = true
	}
	if len(d.UntoldCalls) > 0 {
		ids := make([]string, len(d.UntoldCalls))
		for i, call := range d.UntoldCalls {
			ids[i] = call.CallID
		}
		slices.Sort(ids)
		view["call_expired"], view["call_expired_ids"] = true, ids
	}
	return view
}

func milestoneView(w rows.Watch) record.Record {
	return record.Record{"kind": w.Text, "due_at": optionalTime(w.DueAt), "source_id": optional(w.SourceID)}
}

func originReading(s eventsdb.Snapshot) *rows.Reading {
	var first *rows.Reading
	for _, reading := range Readings(s) {
		if reading.Link != rows.LinkOrigin {
			continue
		}
		if sameTime(reading.PublicAt, s.Event.PublicAt) && sameText(reading.Freshness, s.Event.Freshness) {
			return &reading
		}
		if first == nil {
			first = &reading
		}
	}
	return first
}

func sameTime(a, b *time.Time) bool {
	return (a == nil) == (b == nil) && (a == nil || a.Equal(*b))
}

func sameText(a, b *string) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

func resolutionViews(s eventsdb.Snapshot) []any {
	var views []any
	for _, watch := range slices.Backward(milestones(s, rows.WatchConfirmed)) {
		view := record.Record{
			"kind": watch.Text, "due_at": optionalTime(watch.DueAt), "source_id": optional(watch.SourceID),
			"status": string(watch.Status), "outcome": nil, "quotes": []string{}, "evidence": []string{},
		}
		if found := milestoneOutcome(s, watch); found != nil {
			quotes := []string{}
			for _, citation := range found.fact.Evidence {
				quotes = append(quotes, citation.Quote)
			}
			view["confirmed_at"] = timeprec.ISO(found.at)
			view["outcome"], view["quotes"], view["evidence"] = found.fact.Object, quotes, found.evidence
		}
		views = append(views, view)
	}
	return views
}

func entityViews(entities []rows.Entity) []any {
	views := make([]any, len(entities))
	for i, entity := range entities {
		view := record.Record{"entity_id": entity.EntityID, "role": entity.Role}
		if entity.Name != "" {
			view["name"] = entity.Name
		}
		views[i] = view
	}
	return views
}

func FactView(eventID, readingID string, f rows.Fact) record.Record {
	evidence := make([]any, len(f.Evidence))
	for i, citation := range f.Evidence {
		evidence[i] = record.Record{"item_id": citation.ItemID, "quote": citation.Quote}
	}
	view := record.Record{
		"claim_id":       f.ID,
		"obs_id":         readingID,
		"event_id":       eventID,
		"type":           f.Type,
		"subject":        f.Subject,
		"predicate":      f.Predicate,
		"object":         f.Object,
		"quote":          f.Quote,
		"directionality": f.Directionality,
		"evidence_class": f.EvidenceClass,
		"verified":       f.Verified,
		"evidence":       evidence,
		"accepted":       true,
		"state_claim":    nil,
	}
	if f.State != nil {
		view["state_claim"] = *f.State
	}
	if f.VerificationMissing != nil {
		view["verification_missing"] = *f.VerificationMissing
	}
	if len(f.Supersedes) > 0 {
		view["supersedes_claim_ids"] = slices.Clone(f.Supersedes)
	}
	if d := f.ApprovalDependency; d != nil {
		view["approval_dependency"] = record.Record{
			"scope": d.Scope, "token_ids": slices.Clone(d.TokenIDs), "claim_ids": slices.Clone(d.ClaimIDs),
		}
	}
	return view
}

func PublicPrecision(p *rows.Precision) any {
	if p == nil {
		return nil
	}
	switch *p {
	case rows.PrecisionExact:
		return timeprec.Exact
	case rows.PrecisionHour:
		return "BUCKET(1h)"
	case rows.PrecisionDay:
		return "BUCKET(1d)"
	}
	return nil
}

func ReadingView(r rows.Reading) record.Record {
	return record.Record{
		"obs_id":       r.ReadingID,
		"event_id":     r.EventID,
		"item_id":      r.ItemID,
		"link_type":    string(r.Link),
		"public_at":    optionalTime(r.PublicAt),
		"freshness":    optional(r.Freshness),
		"match_method": "AGENT",
	}
}

func ContradictionViews(r rows.Reading, shown []rows.Contradiction) []any {
	views := make([]any, len(shown))
	first := len(r.Contradictions) - len(shown)
	for i, c := range shown {
		view := record.Record{
			"contradiction_id": ContradictionID(r.ReadingID, first+i+1),
			"event_id":         r.EventID,
			"type":             c.Severity,
			"description":      c.Text,
			"evidence":         slices.Clone(c.FactIDs),
			"detected_at":      timeprec.ISO(r.CreatedAt),
		}
		if c.TokenID != nil {
			view["token_id"] = *c.TokenID
		}
		views[i] = view
	}
	return views
}

func ContradictionID(readingID string, n int) string {
	return strings.Replace(FactID(readingID, n), ".", ".c", 1)
}

func StageChangeViews(s eventsdb.Snapshot) []any {
	views, from := []any{}, "RUMOR"
	for _, change := range StageHistory(s) {
		evidence := []string{}
		for _, reading := range s.Readings {
			if reading.ReadingID != change.ReadingID {
				continue
			}
			for _, fact := range reading.Facts {
				if fact.State != nil && *fact.State == change.Stage {
					evidence = append(evidence, fact.ID)
				}
			}
		}
		views = append(views, record.Record{
			"event_id": s.Event.EventID, "ladder": "EVENT", "from_state": from, "to_state": change.Stage,
			"evidence": evidence, "changed_at": timeprec.ISO(change.At),
		})
		from = change.Stage
	}
	return views
}

func WatchView(w rows.Watch) record.Record {
	view := record.Record{
		"cond_id":    w.WatchID,
		"event_id":   w.EventID,
		"status":     string(w.Status),
		"created_at": timeprec.ISO(w.CreatedAt),
		"expires_at": timeprec.ISO(w.ExpiresAt),
	}
	if w.FiredAt != nil {
		view["fired_at"] = timeprec.ISO(*w.FiredAt)
	}
	if w.ConsumedAt != nil {
		view["consumed_at"] = timeprec.ISO(*w.ConsumedAt)
	}
	if w.Kind == rows.WatchMilestone {
		view["milestone"] = w.Text
		view["due_at"], view["source_id"] = optionalTime(w.DueAt), optional(w.SourceID)
		return view
	}
	if w.Kind == rows.WatchSchedule {
		view["question"], view["every_minutes"], view["next_wake_at"] = w.Text, int64(*w.EveryMin), optionalTime(w.DueAt)
		return view
	}
	view["token_id"], view["human_text"] = optional(w.TokenID), w.Text
	view["role"] = optional(w.Role)
	if w.Origin == OriginAnalyst {
		view["role"], view["agent_defined"] = "AGENT", true
	}
	if w.Kind == rows.WatchReview {
		view["expr"] = record.Record{"review_at": optionalTime(w.DueAt), "review_question": w.Text}
		return view
	}
	view["expr"] = record.Clone(w.Expr)
	return view
}

func Provenance(build string, s rows.Session) record.Record {
	return record.Record{
		"build": build, "session_id": s.SessionID, "model": s.Model, "prompt_version": s.PromptVersion,
	}
}

func eventTimeView(at *time.Time) record.Record {
	if at == nil {
		return record.Record{"value": nil, "precision": nil}
	}
	return record.Record{"value": timeprec.ISO(*at), "precision": timeprec.Exact}
}

func optionalTime(at *time.Time) any {
	if at == nil {
		return nil
	}
	return timeprec.ISO(*at)
}

func optional(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}
