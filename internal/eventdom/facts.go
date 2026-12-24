package eventdom

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
)

const predicateOutcome = "milestone_outcome"

func FactID(readingID string, n int) string {
	return readingID + "." + strconv.Itoa(n)
}

func ParseFactID(factID string) (readingID string, n int, ok bool) {
	readingID, number, found := strings.Cut(factID, ".")
	n, err := strconv.Atoi(number)
	if !found || err != nil || n < 1 || strconv.Itoa(n) != number || !strings.HasPrefix(readingID, rows.PrefixReading) {
		return "", 0, false
	}
	return readingID, n, true
}

func Readings(s eventsdb.Snapshot) []rows.Reading {
	ordered := slices.Clone(s.Readings)
	slices.SortStableFunc(ordered, func(a, b rows.Reading) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), strings.Compare(a.ReadingID, b.ReadingID))
	})
	return ordered
}

func Facts(s eventsdb.Snapshot) []rows.Fact {
	var facts []rows.Fact
	for _, reading := range Readings(s) {
		facts = append(facts, reading.Facts...)
	}
	return facts
}

func Claims(s eventsdb.Snapshot) []rows.Fact {
	return slices.DeleteFunc(Facts(s), IsOutcome)
}

func Contradictions(s eventsdb.Snapshot) []rows.Contradiction {
	var found []rows.Contradiction
	for _, reading := range Readings(s) {
		found = append(found, reading.Contradictions...)
	}
	return found
}

func Fatal(s eventsdb.Snapshot, tokenID string) bool {
	return slices.ContainsFunc(Contradictions(s), func(c rows.Contradiction) bool {
		return c.Severity == SeverityFatal && (c.TokenID == nil || *c.TokenID == tokenID)
	})
}

func LiveMilestones(s eventsdb.Snapshot) []rows.Watch {
	return milestones(s, rows.WatchArmed, rows.WatchFired)
}

func missedMilestone(s eventsdb.Snapshot) *rows.Watch {
	settled := milestones(s, rows.WatchExpired, rows.WatchConfirmed)
	if len(settled) == 0 || settled[0].Status != rows.WatchExpired {
		return nil
	}
	return &settled[0]
}

func milestones(s eventsdb.Snapshot, statuses ...rows.WatchStatus) []rows.Watch {
	var found []rows.Watch
	for _, watch := range s.Watches {
		if watch.Kind == rows.WatchMilestone && slices.Contains(statuses, watch.Status) {
			found = append(found, watch)
		}
	}
	slices.SortStableFunc(found, func(a, b rows.Watch) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), strings.Compare(b.WatchID, a.WatchID))
	})
	return found
}

func IsOutcome(f rows.Fact) bool {
	return f.MilestoneID != nil
}

func NewMilestoneFact(w rows.Watch, outcome string, evidence []rows.Citation) rows.Fact {
	fact := rows.Fact{
		Type:           FactMilestone,
		Subject:        w.Text,
		Predicate:      predicateOutcome,
		Object:         outcome,
		Directionality: "NONE",
		EvidenceClass:  "PRIMARY_FACT",
		Verified:       true,
		Evidence:       slices.Clone(evidence),
		Supersedes:     []string{},
		MilestoneID:    &w.WatchID,
	}
	if len(evidence) > 0 {
		fact.Quote = evidence[0].Quote
	}
	return fact
}

func MilestoneFact(s eventsdb.Snapshot, w rows.Watch) *rows.Fact {
	if found := milestoneOutcome(s, w); found != nil {
		return &found.fact
	}
	return nil
}

type outcome struct {
	fact     rows.Fact
	at       time.Time
	evidence []string
}

func milestoneOutcome(s eventsdb.Snapshot, w rows.Watch) *outcome {
	if w.Kind != rows.WatchMilestone {
		return nil
	}
	var named *outcome
	for _, reading := range Readings(s) {
		for _, fact := range reading.Facts {
			if fact.Type != FactMilestone || !SameMilestone(fact.Subject, w.Text) {
				continue
			}
			found := &outcome{fact: fact, at: reading.CreatedAt, evidence: verifiedIDs(reading.Facts)}
			if IsOutcome(fact) && !reading.CreatedAt.Before(w.CreatedAt) {
				return found
			}
			named = found
		}
	}
	return named
}

func SameMilestone(a, b string) bool {
	return pytext.CaseFold(pytext.CollapseSpace(a)) == pytext.CaseFold(pytext.CollapseSpace(b))
}

func verifiedIDs(facts []rows.Fact) []string {
	ids := []string{}
	for _, fact := range facts {
		if fact.Verified && !IsOutcome(fact) {
			ids = append(ids, fact.ID)
		}
	}
	return ids
}
