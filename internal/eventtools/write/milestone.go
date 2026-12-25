package write

import (
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	earlyProof      = 5 * time.Minute
	milestoneWindow = 2 * time.Hour
	voteSource      = "S24"
	voteEnds        = "Snapshot vote ends"
	undeclared      = "CALLER_DID_NOT_DECLARE_DUE_PRECISION"
)

type milestone struct {
	watchID string
	fact    rows.Fact
}

func (r registry) reached(live []rows.Watch, g reported, o outcome) (*milestone, error) {
	explicit := record.Str(g.args, "relation") == resolved
	quotes := []rows.Citation{}
	for _, fact := range o.reading.Facts {
		if fact.Verified {
			quotes = append(quotes, fact.Evidence...)
		}
	}
	if explicit && len(quotes) == 0 {
		return nil, fault.Value("MILESTONE_RESOLVED needs a source with verified true that states the outcome")
	}
	if len(quotes) == 0 || !explicit && o.reading.StageAfter == nil && g.link != rows.LinkDenial {
		return nil, nil
	}
	result := o.event.Stage
	switch {
	case explicit:
		result = g.text("what_happened")
	case g.link == rows.LinkDenial:
		result = "Official denial"
	}
	due := slices.DeleteFunc(slices.Clone(live), func(watch rows.Watch) bool {
		return watch.DueAt == nil || g.now.Before(watch.DueAt.Add(-earlyProof))
	})
	at := slices.IndexFunc(due, func(watch rows.Watch) bool {
		return r.speaksFor(g.item, watch) && !g.item.ObservedAt.Before(watch.DueAt.Add(-earlyProof))
	})
	if at < 0 && explicit && len(due) == 1 {
		at = 0
	}
	switch {
	case at >= 0:
		return &milestone{watchID: due[at].WatchID, fact: eventdom.NewMilestoneFact(due[at], result, quotes)}, nil
	case explicit:
		return nil, fault.Value("No milestone of this event that is due can be resolved by this source; " +
			"report the fact with relation NEW_FACT")
	}
	return nil, nil
}

func (r registry) speaksFor(item rows.Item, watch rows.Watch) bool {
	if watch.SourceID == nil {
		return false
	}
	if item.SourceID != webSource || record.Str(item.Meta, "evidence_kind") == searchHit {
		return item.SourceID == *watch.SourceID
	}
	address := ""
	if item.URL != nil {
		address = *item.URL
	}
	return slices.Contains(r.hosts[*watch.SourceID], hostOf(address))
}

func (s *Set) voteEnds(eventID string, g reported) (*rows.Watch, error) {
	if g.item.SourceID != voteSource || !record.Truthy(g.item.Meta["end"]) {
		return nil, nil
	}
	due, err := timeprec.Propagate(g.item.Meta, "end", timeprec.PropagateOptions{MissingReason: undeclared})
	if err != nil {
		return nil, err
	}
	expires := due.Time()
	if g.now.After(expires) {
		expires = g.now
	}
	return &rows.Watch{
		WatchID: s.IDs.NewID(rows.PrefixWatch), EventID: eventID, Kind: rows.WatchMilestone,
		Origin: eventdom.OriginAnalyst, Text: voteEnds, SourceID: pointer(voteSource), DueAt: due.Value,
		ExpiresAt: expires.Add(milestoneWindow), Status: rows.WatchArmed, CreatedAt: g.now,
	}, nil
}
