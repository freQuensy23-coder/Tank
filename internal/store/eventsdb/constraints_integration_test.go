//go:build integration

package eventsdb_test

import (
	"context"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type write = func(ctx context.Context, tx store.Tx) error

func eventWith(change func(e *rows.Event)) write {
	return func(ctx context.Context, tx store.Tx) error {
		e := event("EVT-2")
		change(&e)
		return eventsdb.Create(ctx, tx, e)
	}
}

func decisionWith(send bool, change func(d *rows.Decision)) write {
	return func(ctx context.Context, tx store.Tx) error {
		d := decision("DEC-2", "EVT-1", "SES-1", send, at)
		change(&d)
		return eventsdb.AddDecision(ctx, tx, d)
	}
}

func milestoneWith(change func(m *rows.Milestone)) write {
	return func(ctx context.Context, tx store.Tx) error {
		m := milestone("MST-2", "EVT-1", "y", at)
		change(&m)
		return eventsdb.AddMilestone(ctx, tx, m)
	}
}

func analysisWith(change func(a *rows.Analysis)) write {
	return func(ctx context.Context, tx store.Tx) error {
		a := analysis("MTA-2", "EVT-1")
		change(&a)
		return eventsdb.AddAnalysis(ctx, tx, a)
	}
}

func TestTheDatabaseRefusesWhatTheRulesForbid(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1")
	addSession(t, s, "SES-1", "EVT-1")
	addDecisions(t, s, decision("DEC-1", "EVT-1", "SES-1", true, at))
	addMilestones(t, s, milestone("MST-1", "EVT-1", "x", at))
	inTx(t, s, analysisWith(func(a *rows.Analysis) { a.AnalysisID = "MTA-1" }))
	for _, c := range []struct {
		name, want string
		do         write
	}{
		{"one event id twice", "events_pkey", eventWith(func(e *rows.Event) { e.EventID = "EVT-1" })},
		{"an unknown lifecycle", "events_lifecycle_check", eventWith(func(e *rows.Event) { e.Lifecycle = "ALERTED" })},
		{"MERGED without a target", "events_merged_check", eventWith(func(e *rows.Event) { e.Lifecycle = rows.LifecycleMerged })},
		{"a target without MERGED", "events_merged_check", eventWith(func(e *rows.Event) { e.MergedInto = ptr("EVT-1") })},
		{"a merge into an unknown event", "events_merged_into_fkey", eventWith(func(e *rows.Event) { e.Lifecycle, e.MergedInto = rows.LifecycleMerged, ptr("nope") })},
		{"one decision id twice", "decisions_pkey", decisionWith(true, func(d *rows.Decision) { d.DecisionID = "DEC-1" })},
		{"a second decision on one news", "decisions_session_id_news_key_key", decisionWith(false, func(d *rows.Decision) { d.NewsKey = "item:DEC-1" })},
		{"a message without a text", "decisions_text_check", decisionWith(true, func(d *rows.Decision) { d.Text = nil })},
		{"a text that is not sent", "decisions_text_check", decisionWith(false, func(d *rows.Decision) { d.Text = ptr("x") })},
		{"a source that is not sent", "decisions_source_check", decisionWith(false, func(d *rows.Decision) { d.SourceURL = ptr("https://example.com") })},
		{"a decision about an unknown event", "decisions_event_id_fkey", decisionWith(false, func(d *rows.Decision) { d.EventID = "nope" })},
		{"a decision of an unknown session", "decisions_session_id_fkey", decisionWith(false, func(d *rows.Decision) { d.SessionID = "nope" })},
		{"a decision about an unknown item", "decisions_item_id_fkey", decisionWith(false, func(d *rows.Decision) { d.ItemID = ptr("nope") })},
		{"a decision about an unknown date", "decisions_milestone_id_fkey", decisionWith(false, func(d *rows.Decision) { d.MilestoneID = ptr("nope") })},
		{"one milestone id twice", "milestones_pkey", milestoneWith(func(m *rows.Milestone) { m.MilestoneID = "MST-1" })},
		{"an unknown milestone status", "milestones_status_check", milestoneWith(func(m *rows.Milestone) { m.Status = "MISSED" })},
		{"FIRED without a time", "milestones_fired_check", milestoneWith(func(m *rows.Milestone) { m.Status = rows.MilestoneFired })},
		{"a time without FIRED", "milestones_fired_check", milestoneWith(func(m *rows.Milestone) { m.FiredAt = ptr(at) })},
		{"a milestone of an unknown event", "milestones_event_id_fkey", milestoneWith(func(m *rows.Milestone) { m.EventID = "nope" })},
		{"one analysis id twice", "token_analyses_pkey", analysisWith(func(a *rows.Analysis) { a.AnalysisID = "MTA-1" })},
		{"an analysis of an unknown event", "token_analyses_event_id_fkey", analysisWith(func(a *rows.Analysis) { a.EventID = "nope" })},
		{"an analysis without numbers", "truth", analysisWith(func(a *rows.Analysis) { a.Truth = nil })},
	} {
		t.Run(c.name, func(t *testing.T) { refusedBy(t, s.InTx(ctx, c.do), c.want) })
	}
}
