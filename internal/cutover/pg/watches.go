package pg

import (
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	milestoneWindow  = 2 * time.Hour
	milestoneMetrics = "milestone."
	milestoneKind    = "MILESTONE"
)

var (
	watchRoles        = []string{"UPGRADE", "DOWNGRADE", "INVALIDATION"}
	settledMilestones = []string{"CONFIRMED", "VERIFIED", "FAILED", "MISSED"}
)

func (p *plan) planWatches() error {
	for _, old := range p.old.conditions {
		status := record.Str(old, "status")
		used := record.Truthy(old["consumed_by"]) || record.Truthy(old["consumed_at"])
		if status != string(rows.WatchArmed) && (status != string(rows.WatchFired) || used) {
			p.leaveMany("ana.watch_conditions", "the condition is finished: "+status)
			continue
		}
		id := record.Str(old, "cond_id")
		expr := record.Map(old, "expr")
		if namesMilestone(expr) {
			p.leave("ana.watch_conditions", id, "it waits for the outcome of a milestone")
			continue
		}
		row := rows.Watch{
			WatchID: id, EventID: record.Str(old, "event_id"), TokenID: text(old, "token_id"), Kind: rows.WatchMetric,
			Origin: eventdom.OriginDecision, Text: record.Str(old, "human_text"), Expr: expr,
			Status: rows.WatchStatus(status), FiredAt: moment(old, "fired_at"),
			NeedsClear: record.Truthy(old["rearmed_from"]) && !record.Truthy(old["cleared_at"]),
		}
		if role := record.Str(old, "role"); record.Truthy(old["agent_defined"]) || !slices.Contains(watchRoles, role) {
			row.Origin = eventdom.OriginAnalyst
		} else {
			row.Role = &role
		}
		if record.Truthy(expr["review_at"]) {
			row.Kind, row.Expr, row.DueAt = rows.WatchReview, nil, moment(expr, "review_at")
			row.Text = textOr(expr, "review_question", row.Text)
		}
		created, expires := firstMoment(old, "created_at", "fired_at"), moment(old, "expires_at")
		switch {
		case p.event(row.EventID) == nil:
			p.refuse("ana.watch_conditions", id, "event "+row.EventID+" does not exist")
			continue
		case expires == nil:
			p.refuse("ana.watch_conditions", id, "expires_at is missing")
			continue
		case row.Kind == rows.WatchMetric && (len(expr) == 0 || row.TokenID == nil):
			p.refuse("ana.watch_conditions", id, "a market condition needs a token and an expression")
			continue
		case row.Kind == rows.WatchReview && row.DueAt == nil:
			p.refuse("ana.watch_conditions", id, "review_at is not a time")
			continue
		case row.Status == rows.WatchFired && row.FiredAt == nil:
			p.refuse("ana.watch_conditions", id, "fired_at is missing")
			continue
		}
		if created == nil {
			created = &p.event(row.EventID).KnownAt
		}
		row.CreatedAt, row.ExpiresAt = *created, *expires
		p.watches = append(p.watches, row)
	}
	return nil
}

func namesMilestone(expr record.Record) bool {
	if strings.HasPrefix(record.Str(expr, "metric"), milestoneMetrics) {
		return true
	}
	for _, name := range []string{"all", "any"} {
		for _, part := range record.List(expr, name) {
			if inner, ok := part.(record.Record); ok && namesMilestone(inner) {
				return true
			}
		}
	}
	return false
}

func milestoneName(milestone record.Record) string {
	return textOr(milestone, "kind", record.Str(milestone, "milestone"))
}

func milestoneID(eventID, name string, due time.Time) string {
	return derivedID(rows.PrefixWatch, eventID, name, timeprec.ISO(due))
}

func (p *plan) planMilestones() error {
	asked := map[string]time.Time{}
	for _, job := range p.old.jobs {
		payload := record.Map(job, "payload")
		if record.Str(payload, "kind") == milestoneKind {
			if at := moment(job, "created_at"); at != nil {
				asked[record.Str(job, "idem_key")] = *at
			}
		}
	}
	for _, old := range p.old.events {
		event := p.event(record.Str(old, "event_id"))
		if event == nil || event.Lifecycle != rows.LifecycleOpen {
			continue
		}
		next := record.Map(old, "next_milestone")
		if name := milestoneName(next); name != "" && !slices.Contains(settledMilestones, record.Str(next, "status")) {
			due := moment(next, "due_at")
			if due == nil {
				p.leave("evt.events", event.EventID, "its next milestone has no time: "+name)
			} else {
				watch := p.milestone(event, next, *due)
				if at, ok := asked[event.EventID+":"+milestoneKind+":"+name+":"+record.Str(next, "due_at")]; ok {
					watch.Status, watch.FiredAt = rows.WatchFired, &at
				}
				p.watches = append(p.watches, watch)
			}
		}
		if record.Truthy(old["milestone_resolved"]) {
			p.untoldMilestone(event, old)
		}
	}
	return nil
}

func (p *plan) milestone(event *rows.Event, milestone record.Record, due time.Time) rows.Watch {
	expires := due.Add(milestoneWindow)
	if own := moment(milestone, "expires_at"); own != nil {
		expires = *own
	}
	created := event.KnownAt
	if first := p.firstReadingOf(event.EventID); first != nil {
		created = first.CreatedAt
	}
	return rows.Watch{
		WatchID: milestoneID(event.EventID, milestoneName(milestone), due), EventID: event.EventID, Kind: rows.WatchMilestone,
		Origin: eventdom.OriginAnalyst, Text: milestoneName(milestone), SourceID: text(milestone, "source_id"),
		DueAt: &due, ExpiresAt: expires, Status: rows.WatchArmed, CreatedAt: created,
	}
}

func (p *plan) firstReadingOf(eventID string) *rows.Reading {
	var first *rows.Reading
	for i := range p.readings {
		if one := &p.readings[i]; one.EventID == eventID && (first == nil || one.CreatedAt.Before(first.CreatedAt)) {
			first = one
		}
	}
	return first
}

func (p *plan) untoldMilestone(event *rows.Event, old record.Record) {
	id := record.Str(old, "milestone_resolution_id")
	var last record.Record
	for _, entry := range record.List(old, "milestone_resolutions") {
		if resolution, ok := entry.(record.Record); ok && (id == "" || record.Str(resolution, "resolution_id") == id) {
			last = resolution
		}
	}
	due := moment(last, "due_at")
	if last == nil || due == nil {
		p.leave("evt.events", event.EventID, "its confirmed milestone "+id+" has no record with a time")
		return
	}
	watch := p.milestone(event, last, *due)
	watch.Status = rows.WatchConfirmed
	watch.FiredAt = moment(last, "confirmed_at")
	p.watches = append(p.watches, watch)
	claims := record.Strings(last, "evidence")
	reading := p.firstReading(claims)
	if reading == nil {
		p.leave("evt.events", event.EventID, "no reading holds the evidence of milestone "+watch.Text)
		return
	}
	citations := []rows.Citation{}
	for _, quote := range record.Strings(last, "quotes") {
		citations = append(citations, rows.Citation{ItemID: reading.ItemID, Quote: quote})
	}
	outcome := eventdom.NewMilestoneFact(watch, scalar(last, "outcome"), citations)
	outcome.ID = eventdom.FactID(reading.ReadingID, len(reading.Facts)+1)
	reading.Facts = append(reading.Facts, outcome)
}
