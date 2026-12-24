package eventdom

import (
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
)

func Stages() []string {
	return []string{"RUMOR", "PROPOSED", "APPROVED", "SIGNED", "DEPLOYED", "LIVE", "MONEY_FLOWING"}
}

func stageRank(stage string) int { return slices.Index(Stages(), stage) }

func StageHistory(s eventsdb.Snapshot) []StageChange {
	var history []StageChange
	reached, current := stageRank("RUMOR"), stageRank(s.Event.Stage)
	for _, reading := range Readings(s) {
		if reading.StageAfter == nil {
			continue
		}
		rank := stageRank(*reading.StageAfter)
		if rank <= reached || rank > current {
			continue
		}
		reached = rank
		history = append(history, StageChange{
			Stage: *reading.StageAfter, ReadingID: reading.ReadingID, At: reading.CreatedAt,
		})
	}
	return history
}

func OwnTime(e rows.Event) (at time.Time, kind string) {
	switch {
	case e.EventTime != nil && e.StageVerified:
		return *e.EventTime, "T0"
	case e.PublicAt != nil:
		return *e.PublicAt, "T1"
	}
	return e.KnownAt, "KNOWN_TO_US_AT"
}

type Approval struct {
	Scope    string
	TokenIDs []string
	FactIDs  []string
}

type Thesis struct {
	Approvals  map[string]Approval
	Known      []rows.Fact
	Registered map[string]bool
}

func ApplyReading(e rows.Event, r *rows.Reading) (rows.Event, error) {
	return ApplyReadingWith(e, r, Thesis{})
}

func ApplyReadingWith(e rows.Event, r *rows.Reading, thesis Thesis) (rows.Event, error) {
	for i := range r.Facts {
		if r.Facts[i].ID == "" {
			r.Facts[i].ID = FactID(r.ReadingID, i+1)
		}
	}
	claims := slices.DeleteFunc(slices.Clone(r.Facts), IsOutcome)
	before := e.Stage
	e.Stage, e.StageVerified = climb(e, claims)
	marker, contradictions, err := negative(claims, thesis)
	if err != nil {
		return rows.Event{}, err
	}
	if marker != nil {
		e.NegativeMarker = marker
	}
	linked, err := linkEffect(r.Link, claims)
	if err != nil {
		return rows.Event{}, err
	}
	if r.Link == rows.LinkDenial {
		e.Lifecycle = rows.LifecycleInvalidated
	}
	if len(claims) > 0 && e.Lifecycle == rows.LifecycleClosed && r.Link != rows.LinkCorroboration {
		e.Lifecycle = rows.LifecycleOpen
		if r.CreatedAt.After(e.LastNewsAt) {
			e.LastNewsAt = r.CreatedAt
		}
	}
	r.StageAfter = nil
	if e.Stage != before {
		stage := e.Stage
		r.StageAfter = &stage
	}
	r.Contradictions = append(contradictions, linked...)
	return e, nil
}

func LinkContradictions(r rows.Reading) []rows.Contradiction {
	count := 0
	switch {
	case r.Link == rows.LinkDenial, r.Link == rows.LinkContradiction && slices.ContainsFunc(r.Facts, func(f rows.Fact) bool { return !IsOutcome(f) }):
		count = 1
	}
	return slices.Clone(r.Contradictions[max(0, len(r.Contradictions)-count):])
}

func climb(e rows.Event, claims []rows.Fact) (stage string, verified bool) {
	stage = e.Stage
	for _, claim := range claims {
		if claim.State != nil && stageRank(*claim.State) > stageRank(stage) {
			stage = *claim.State
		}
	}
	confirmed := slices.ContainsFunc(claims, func(f rows.Fact) bool {
		return f.Verified && f.State != nil && *f.State == stage
	})
	return stage, confirmed || stage == e.Stage && e.StageVerified
}

func negative(claims []rows.Fact, thesis Thesis) (marker *string, found []rows.Contradiction, err error) {
	found = []rows.Contradiction{}
	for _, claim := range claims {
		if claim.State == nil {
			continue
		}
		severity := SeverityFatal
		switch *claim.State {
		case "CANCELLED", "REVERSED":
		case "PAUSED":
			severity = SeverityUnresolved
		case "REJECTED":
			rejected, err := rejection(claim, thesis)
			if err != nil {
				return nil, nil, err
			}
			found = append(found, rejected...)
			marker = claim.State
			continue
		default:
			continue
		}
		marker = claim.State
		found = append(found, rows.Contradiction{Severity: severity, Text: *claim.State, FactIDs: []string{claim.ID}})
	}
	return marker, found, nil
}

func rejection(claim rows.Fact, thesis Thesis) ([]rows.Contradiction, error) {
	approval, given := thesis.Approvals[claim.ID]
	if !given && claim.ApprovalDependency == nil {
		return nil, nil
	}
	if approval.Scope != "EVENT" && approval.Scope != "TOKEN" || len(approval.FactIDs) == 0 {
		return nil, fault.Value("Approval rejection requires an explicit evidenced thesis dependency")
	}
	if approval.Scope == "EVENT" && len(approval.TokenIDs) > 0 {
		return nil, fault.Value("Event-wide dependency must not name token-only targets")
	}
	if approval.Scope == "TOKEN" && len(approval.TokenIDs) == 0 {
		return nil, fault.Value("Token dependency requires token targets")
	}
	for _, token := range approval.TokenIDs {
		if !thesis.Registered[token] {
			return nil, fault.Value("Approval dependency token is not registered")
		}
	}
	for _, id := range approval.FactIDs {
		if !slices.ContainsFunc(thesis.Known, func(f rows.Fact) bool {
			return f.ID == id && f.Type == FactRelation && len(f.Evidence) > 0
		}) {
			return nil, fault.Value("Thesis dependency must cite accepted causal relation claims from this event")
		}
	}
	base := rows.Contradiction{
		Severity: SeverityFatal,
		Text:     "Approval rejected: " + claim.Object,
		FactIDs:  append([]string{claim.ID}, approval.FactIDs...),
	}
	if approval.Scope == "EVENT" {
		return []rows.Contradiction{base}, nil
	}
	var found []rows.Contradiction
	for _, token := range approval.TokenIDs {
		one := base
		one.TokenID = &token
		one.FactIDs = slices.Clone(base.FactIDs)
		found = append(found, one)
	}
	return found, nil
}

func linkEffect(link rows.EvidenceLink, claims []rows.Fact) ([]rows.Contradiction, error) {
	ids := make([]string, len(claims))
	for i, claim := range claims {
		ids[i] = claim.ID
	}
	switch {
	case link == rows.LinkDenial:
		if !slices.ContainsFunc(claims, func(f rows.Fact) bool { return f.Verified }) {
			return nil, fault.Value("DENIAL requires accepted primary evidence")
		}
		return []rows.Contradiction{{Severity: SeverityFatal, Text: "Official denial", FactIDs: ids}}, nil
	case link == rows.LinkContradiction && len(claims) > 0:
		return []rows.Contradiction{{Severity: SeverityUnresolved, Text: "Contradicting observation", FactIDs: ids}}, nil
	}
	return nil, nil
}
