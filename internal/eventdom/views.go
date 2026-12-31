package eventdom

import (
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const shownArticles = 20

func View(s eventsdb.Snapshot) record.Record {
	entities := make([]string, len(s.Event.Entities))
	for i, entity := range s.Event.Entities {
		entities[i] = entity.EntityID
	}
	newest := s.Articles[max(0, len(s.Articles)-shownArticles):]
	articles := make([]any, len(newest))
	for i, item := range newest {
		articles[i] = record.Record{
			"source": item.SourceID, "title": optional(item.Title), "url": optional(item.URL),
			"observed_at": timeprec.ISO(item.ObservedAt),
		}
	}
	decisions := make([]any, len(s.Decisions))
	for i, decision := range s.Decisions {
		decisions[i] = decisionView(decision)
	}
	milestones := make([]any, len(s.Milestones))
	for i, milestone := range s.Milestones {
		milestones[i] = MilestoneView(milestone)
	}
	return record.Record{
		"event_key":      s.Event.EventID,
		"statement":      s.Event.Statement,
		"tokens":         append([]string{}, s.Event.TokenIDs...),
		"entities":       entities,
		"known_to_us_at": timeprec.ISO(s.Event.KnownAt),
		"articles":       articles,
		"decisions":      decisions,
		"milestones":     milestones,
	}
}

func MilestoneView(m rows.Milestone) record.Record {
	view := record.Record{"text": m.Text, "due_at": timeprec.ISO(m.DueAt), "status": string(m.Status)}
	if m.TokenID != nil {
		view["token_id"], view["move_percent"] = *m.TokenID, *m.MovePercent
	}
	return view
}

func ShortView(e rows.Event, activity time.Time, last *bool) record.Record {
	view := record.Record{
		"event_key": e.EventID, "statement": e.Statement, "last_activity_at": timeprec.ISO(activity), "last_decision": nil,
	}
	if last != nil {
		view["last_decision"] = decisionName(*last)
	}
	return view
}

func decisionView(d eventsdb.StoryDecision) record.Record {
	view := record.Record{
		"decided_at": timeprec.ISO(d.CreatedAt), "decision": decisionName(d.Send), "reason": d.Reason,
	}
	if !d.Send {
		return view
	}
	view["text"], view["source_url"] = optional(d.Text), optional(d.SourceURL)
	view["delivery"], view["delivered_at"] = nil, nil
	if d.Delivery != nil {
		view["delivery"] = string(*d.Delivery)
	}
	if d.DeliveredAt != nil {
		view["delivered_at"] = timeprec.ISO(*d.DeliveredAt)
	}
	return view
}

func decisionName(send bool) string {
	if send {
		return "SEND"
	}
	return "DO_NOT_SEND"
}

func optional(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}
