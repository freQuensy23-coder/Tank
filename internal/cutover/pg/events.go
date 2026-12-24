package pg

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const eventLadder = "EVENT"

var (
	negativeMarkers = []string{"CANCELLED", "REVERSED", "REJECTED", "PAUSED"}
	certainties     = []string{"HIGH", "MEDIUM", "LOW"}
	freshnesses     = []string{"FRESH", "NORMAL", "MEDIUM", "POOR", "OLD", "STALE"}
	classes         = []string{"LOW", "MATERIAL", "MAJOR", "STRUCTURAL_SHOCK"}
	links           = []string{"ORIGIN", "CORROBORATION", "STATE_UPDATE", "CONTRADICTION", "DENIAL"}
)

func (p *plan) planReadings() error {
	facts := map[string][]rows.Fact{}
	accepted := map[string]bool{}
	for _, claim := range p.old.claims {
		id, reading := record.Str(claim, "claim_id"), record.Str(claim, "obs_id")
		if value, given := record.Bool(claim, "accepted"); given && !value {
			p.leaveMany("evt.claims", "claim was not accepted: it never counted as a fact")
			continue
		}
		accepted[id] = true
		p.claimOf[id] = reading
		facts[reading] = append(facts[reading], fact(claim))
	}
	for _, observation := range p.old.observations {
		id := record.Str(observation, "obs_id")
		row := rows.Reading{
			ReadingID: id, EventID: record.Str(observation, "event_id"), ItemID: record.Str(observation, "item_id"),
			Link: rows.EvidenceLink(record.Str(observation, "link_type")), PublicAt: moment(observation, "public_at"),
			Freshness: text(observation, "freshness"), Facts: facts[id], Contradictions: []rows.Contradiction{},
		}
		delete(facts, id)
		if row.PublicAt != nil {
			row.PublicPrecision = precision(record.Str(observation, "public_at_prec"))
		}
		if !slices.Contains(links, string(row.Link)) {
			p.refuse("evt.event_observations", id, "unknown link type")
			continue
		}
		if row.Freshness != nil && !slices.Contains(freshnesses, *row.Freshness) {
			p.refuse("evt.event_observations", id, "unknown freshness")
			continue
		}
		if row.Facts == nil {
			row.Facts = []rows.Fact{}
		}
		if at := firstMoment(observation, "observed_at", "public_at"); at != nil {
			row.CreatedAt = *at
		} else {
			p.refuse("evt.event_observations", id, "observed_at is missing")
			continue
		}
		if p.item(row.ItemID) == nil {
			p.refuse("evt.event_observations", id, "item "+row.ItemID+" does not exist")
			continue
		}
		p.readingAt[id] = len(p.readings)
		p.readings = append(p.readings, row)
	}
	for _, id := range sortedKeys(facts) {
		p.refuse("evt.claims", facts[id][0].ID, "observation "+id+" does not exist")
	}
	p.placeStages()
	p.placeContradictions()
	return nil
}

func fact(claim record.Record) rows.Fact {
	row := rows.Fact{
		ID: record.Str(claim, "claim_id"), Type: record.Str(claim, "type"), Quote: record.Str(claim, "quote"),
		Subject: record.Str(claim, "subject"), Predicate: record.Str(claim, "predicate"),
		Object: scalar(claim, "object"), State: text(claim, "state_claim"),
		Directionality: textOr(claim, "directionality", "NONE"), EvidenceClass: record.Str(claim, "evidence_class"),
		VerificationMissing: text(claim, "verification_missing"), Evidence: []rows.Citation{},
		Supersedes: list(record.Strings(claim, "supersedes_claim_ids")),
	}
	row.Verified, _ = record.Bool(claim, "verified")
	for _, entry := range record.List(claim, "evidence") {
		if cited, ok := entry.(record.Record); ok {
			row.Evidence = append(row.Evidence, rows.Citation{
				ItemID: record.Str(cited, "item_id"), Quote: record.Str(cited, "quote"),
			})
		}
	}
	if scope := record.Map(claim, "approval_dependency"); len(scope) > 0 {
		var reason []string
		if tokens := record.Strings(scope, "token_ids"); len(tokens) > 0 {
			reason = append(reason, "tokens: "+strings.Join(tokens, ", "))
		}
		if claims := record.Strings(scope, "claim_ids"); len(claims) > 0 {
			reason = append(reason, "facts: "+strings.Join(claims, ", "))
		}
		row.ApprovalDependency = &rows.ApprovalDependency{Status: record.Str(scope, "scope")}
		if len(reason) > 0 {
			row.ApprovalDependency.Reason = ptr(strings.Join(reason, "; "))
		}
	}
	return row
}

func (p *plan) reading(claimID string) *rows.Reading {
	at, ok := p.readingAt[p.claimOf[claimID]]
	if !ok {
		return nil
	}
	return &p.readings[at]
}

func (p *plan) firstReading(claims []string) *rows.Reading {
	for _, id := range claims {
		if found := p.reading(id); found != nil {
			return found
		}
	}
	return nil
}

func (p *plan) placeStages() {
	changes := slices.Clone(p.old.changes)
	slices.SortStableFunc(changes, func(a, b record.Record) int {
		return cmp.Compare(record.Str(a, "changed_at"), record.Str(b, "changed_at"))
	})
	for _, change := range changes {
		id, stage := record.Str(change, "state_change_id"), record.Str(change, "to_state")
		if ladder := record.Str(change, "ladder"); ladder != "" && ladder != eventLadder {
			p.leaveMany("evt.state_changes", "a change of ladder "+ladder+" has no place in the new schema")
			continue
		}
		reading := p.firstReading(record.Strings(change, "evidence"))
		if reading == nil {
			p.leave("evt.state_changes", id, "no reading holds its evidence")
			continue
		}
		if reading.StageAfter == nil || slices.Index(eventdom.Stages(), stage) > slices.Index(eventdom.Stages(), *reading.StageAfter) {
			reading.StageAfter = &stage
		}
	}
}

func (p *plan) placeContradictions() {
	found := slices.Clone(p.old.contradictions)
	slices.SortStableFunc(found, func(a, b record.Record) int {
		return cmp.Compare(boolRank(isLinkEffect(a)), boolRank(isLinkEffect(b)))
	})
	for _, entry := range found {
		id := record.Str(entry, "contradiction_id")
		claims := record.Strings(entry, "evidence")
		reading := p.firstReading(claims)
		severity := record.Str(entry, "type")
		switch {
		case severity != eventdom.SeverityFatal && severity != eventdom.SeverityUnresolved:
			p.refuse("ana.contradictions", id, "unknown type")
		case reading == nil:
			p.leave("ana.contradictions", id, "no reading holds its evidence")
		case reading.EventID != record.Str(entry, "event_id"):
			p.leave("ana.contradictions", id, "a merge moved its reading to event "+reading.EventID+", where it does not count")
		default:
			reading.Contradictions = append(reading.Contradictions, rows.Contradiction{
				Severity: severity, TokenID: text(entry, "token_id"), Text: record.Str(entry, "description"), FactIDs: claims,
			})
		}
	}
}

func isLinkEffect(entry record.Record) bool {
	switch record.Str(entry, "description") {
	case "Official denial", "Contradicting observation":
		return true
	}
	return false
}

func (p *plan) planEvents() error {
	assessments := group(p.old.assessments, "event_id")
	chains := group(p.old.chains, "event_id")
	readings := map[string][]*rows.Reading{}
	for i := range p.readings {
		readings[p.readings[i].EventID] = append(readings[p.readings[i].EventID], &p.readings[i])
	}
	lastItem := map[string]time.Time{}
	for _, session := range p.old.sessions {
		if at := moment(session, "last_item_at"); at != nil && record.Str(session, "status") != "FAILED" {
			if id := record.Str(session, "event_id"); at.After(lastItem[id]) {
				lastItem[id] = *at
			}
		}
	}
	for _, old := range p.old.events {
		id := record.Str(old, "event_id")
		row, reason := eventRow(old)
		if reason != "" {
			p.refuse("evt.events", id, reason)
			continue
		}
		row.LastNewsAt = row.KnownAt
		for _, reading := range readings[id] {
			if reading.CreatedAt.After(row.LastNewsAt) {
				row.LastNewsAt = reading.CreatedAt
			}
		}
		if at := lastItem[id]; at.After(row.LastNewsAt) {
			row.LastNewsAt = at
		}
		if reason := assess(&row, assessments[id], chains[id]); reason != "" {
			p.refuse("evt.ems_assessments", id, reason)
			continue
		}
		p.eventAt[id] = len(p.events)
		p.events = append(p.events, eventdom.WithTokens(row, record.Strings(old, "tokens_mentioned")))
		p.placeBasis(old, readings[id])
	}
	for _, event := range p.events {
		if event.MergedInto != nil && p.event(*event.MergedInto) == nil {
			p.refuse("evt.events", event.EventID, "it is merged into event "+*event.MergedInto+", which does not exist")
		}
	}
	for _, reading := range p.readings {
		if p.event(reading.EventID) == nil {
			p.refuse("evt.event_observations", reading.ReadingID, "event "+reading.EventID+" does not exist")
		}
	}
	return nil
}

func eventRow(old record.Record) (row rows.Event, reason string) {
	row = rows.Event{
		EventID: record.Str(old, "event_id"), Statement: record.Str(old, "statement"), Entities: []rows.Entity{},
		Lifecycle: rows.LifecycleOpen, Stage: textOr(old, "event_state", "RUMOR"),
		NegativeMarker: text(old, "negative_marker"), Certainty: textOr(old, "certainty", "LOW"),
		CertaintyReason: text(old, "certainty_reason"), Freshness: text(old, "freshness"),
		PublicAt: moment(old, "public_at"), Reviews: []rows.Review{},
	}
	row.StageVerified, _ = record.Bool(old, "state_verified")
	switch lifecycle := record.Str(old, "lifecycle"); lifecycle {
	case "MERGED":
		row.Lifecycle = rows.LifecycleMerged
		if row.MergedInto = text(old, "merged_into"); row.MergedInto == nil {
			return row, "it is merged, but merged_into is missing"
		}
	case "CLOSED", "INVALIDATED":
		row.Lifecycle = rows.Lifecycle(lifecycle)
	case "", "DETECTED", "SCORED", "TRACKED", "ANALYZING", "ALERTED", "MONITORING", "COOLDOWN":
	default:
		return row, "unknown lifecycle " + lifecycle
	}
	known := firstMoment(old, "known_to_us_at", "public_at")
	switch {
	case !slices.Contains(eventdom.Stages(), row.Stage):
		return row, "unknown event_state " + row.Stage
	case row.NegativeMarker != nil && !slices.Contains(negativeMarkers, *row.NegativeMarker):
		return row, "unknown negative_marker " + *row.NegativeMarker
	case !slices.Contains(certainties, row.Certainty):
		return row, "unknown certainty " + row.Certainty
	case row.Freshness != nil && !slices.Contains(freshnesses, *row.Freshness):
		return row, "unknown freshness " + *row.Freshness
	case known == nil:
		return row, "known_to_us_at is missing"
	}
	row.KnownAt = *known
	if row.PublicAt != nil {
		row.PublicPrecision = precision(record.Str(old, "public_at_prec"))
	}
	if own := record.Map(old, "event_time"); record.Str(own, "precision") == string(rows.PrecisionExact) {
		row.EventTime = moment(own, "value")
	}
	for _, entry := range record.List(old, "entities") {
		switch entity := entry.(type) {
		case string:
			row.Entities = append(row.Entities, rows.Entity{EntityID: entity})
		case record.Record:
			row.Entities = append(row.Entities, rows.Entity{
				EntityID: record.Str(entity, "entity_id"), Name: record.Str(entity, "name"), Role: record.Str(entity, "role"),
			})
		}
	}
	return row, ""
}

func assess(row *rows.Event, assessments, chains []record.Record) (reason string) {
	assessments = slices.Clone(assessments)
	slices.SortStableFunc(assessments, func(a, b record.Record) int {
		return cmp.Compare(number(a, "version"), number(b, "version"))
	})
	for i, old := range assessments {
		class := record.Str(old, "class")
		if !slices.Contains(classes, class) {
			return "version " + scalar(old, "version") + " has the unknown class " + class
		}
		at := moment(old, "cutoff")
		if at == nil {
			return "version " + scalar(old, "version") + " has no cutoff"
		}
		if row.MajorAt == nil && (class == string(rows.ClassMajor) || class == string(rows.ClassShock)) {
			row.MajorAt = at
		}
		if i < len(assessments)-1 {
			continue
		}
		row.Class = ptr(rows.EventClass(class))
		row.Assessment = &rows.Assessment{
			Dims: record.Map(old, "dims"), ClassReasons: list(record.Strings(old, "class_reasons")),
			Horizon: record.Map(old, "impact_horizon"), CaptureChains: newestChains(chains),
			AssessedAt: record.Str(old, "cutoff"), AddedTokenIDs: []string{},
		}
	}
	return ""
}

func newestChains(chains []record.Record) []record.Record {
	newest := map[string]record.Record{}
	for _, chain := range chains {
		token := record.Str(chain, "token_id")
		if known, ok := newest[token]; !ok || number(chain, "version") > number(known, "version") {
			newest[token] = chain
		}
	}
	kept := []record.Record{}
	for _, token := range sortedKeys(newest) {
		kept = append(kept, without(newest[token], "event_id", "version"))
	}
	return kept
}

func (p *plan) placeBasis(old record.Record, readings []*rows.Reading) {
	var lines []string
	if basis := record.Str(old, "public_at_basis"); basis != "" {
		lines = append(lines, basis)
	}
	for _, name := range []string{"checked_sources", "failed_checks"} {
		for _, entry := range record.List(old, name) {
			line, isText := entry.(string)
			if !isText {
				written, err := record.Dumps(entry, record.Style{SortKeys: true})
				if err != nil {
					continue
				}
				line = string(written)
			}
			lines = append(lines, strings.ReplaceAll(name, "_", " ")+": "+line)
		}
	}
	if confidence := record.Str(old, "timing_confidence"); confidence != "" {
		lines = append(lines, "timing confidence: "+confidence)
	}
	if len(lines) == 0 || len(readings) == 0 {
		return
	}
	first := slices.MinFunc(readings, func(a, b *rows.Reading) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), strings.Compare(a.ReadingID, b.ReadingID))
	})
	public := moment(old, "public_at")
	for _, reading := range readings {
		if reading.Link == rows.LinkOrigin && public != nil && reading.PublicAt != nil && reading.PublicAt.Equal(*public) {
			first = reading
			break
		}
	}
	first.PublicBasis = ptr(strings.Join(lines, "\n"))
}
