package publish

import (
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
)

const (
	queued        = "QUEUED"
	updateQueued  = "UPDATE_QUEUED"
	rateLimited   = "QUEUED_RATE_LIMIT"
	alreadyQueued = "ALREADY_QUEUED"
	lowClass      = "LOW_CLASS"
	noLead        = "NO_LEAD"
	staleNews     = "STALE"
	noChange      = "NO_MATERIAL_CHANGE"
	invalidated   = "INVALIDATED"
)

type ruling struct {
	kind      rows.CardKind
	reason    string
	immediate bool
}

func classRank(class rows.EventClass) int {
	return slices.Index([]rows.EventClass{rows.ClassLow, rows.ClassMaterial, rows.ClassMajor, rows.ClassShock}, class)
}

func stageRank(stage string) int { return slices.Index(eventdom.Stages(), stage) }

func rule(past history, now eventsdb.Snapshot, milestones []rows.Watch, news contracts.CardNews) ruling {
	heard := past.heard()
	denied := now.Event.Lifecycle == rows.LifecycleInvalidated
	switch {
	case denied && (news.Link != rows.LinkDenial || len(heard) == 0):
		return ruling{reason: invalidated}
	case len(heard) == 0:
		return first(*now.Event.Class, news)
	}
	known := past.told(heard)
	switch {
	case denied && known.denied:
		return ruling{reason: noChange}
	case denied:
		return ruling{kind: rows.CardUpdate, reason: updateQueued, immediate: true}
	case news.KnownBefore:
		return ruling{reason: staleNews}
	}
	if newFatal(known, now) {
		return ruling{kind: rows.CardUpdate, reason: updateQueued, immediate: true}
	}
	if changed(known, now.Event, milestones) {
		return ruling{kind: rows.CardUpdate, reason: updateQueued}
	}
	if past.sent != nil && len(past.waiting) > 0 {
		told := past.told([]rows.Card{*past.sent})
		if newFatal(told, now) || changed(told, now.Event, milestones) {
			return ruling{reason: alreadyQueued}
		}
	}
	return ruling{reason: noChange}
}

func first(class rows.EventClass, news contracts.CardNews) ruling {
	switch {
	case news.KnownBefore:
		return ruling{reason: staleNews}
	case class == rows.ClassLow:
		return ruling{reason: lowClass}
	case class == rows.ClassMaterial && news.Lead == "":
		return ruling{reason: noLead}
	}
	return ruling{kind: rows.CardFirst, reason: queued, immediate: true}
}

func newFatal(known told, now eventsdb.Snapshot) bool {
	return slices.ContainsFunc(eventdom.Contradictions(now), func(found rows.Contradiction) bool {
		return found.Severity == eventdom.SeverityFatal && !known.fatal[fatalKey(found.Text, found.FactIDs)]
	})
}

func changed(known told, event rows.Event, milestones []rows.Watch) bool {
	if classRank(*event.Class) > classRank(known.class) {
		return true
	}
	if event.NegativeMarker != nil && known.marker != any(*event.NegativeMarker) {
		return true
	}
	if slices.ContainsFunc(milestones, func(watch rows.Watch) bool { return !known.resolved[watch.WatchID] }) {
		return true
	}
	if !event.StageVerified {
		return false
	}
	return stageRank(event.Stage) > stageRank(known.stage) || event.Stage == known.stage && !known.verified
}
