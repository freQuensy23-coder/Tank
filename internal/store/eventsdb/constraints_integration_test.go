//go:build integration

package eventsdb_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type write = func(ctx context.Context, tx store.Tx) error

func eventWith(change func(e *rows.Event)) write {
	return func(ctx context.Context, tx store.Tx) error {
		e := event("EVT-1")
		change(&e)
		return eventsdb.Save(ctx, tx, e)
	}
}

func readingWith(change func(r *rows.Reading)) write {
	return func(ctx context.Context, tx store.Tx) error {
		r := reading("OBS-2", "EVT-1", "ITM-1", at)
		change(&r)
		return eventsdb.AddReading(ctx, tx, r)
	}
}

func analysisWith(change func(a *rows.Analysis)) write {
	return func(ctx context.Context, tx store.Tx) error {
		a := analysis("MTA-2", "EVT-1", "AAVE", at, at)
		change(&a)
		return eventsdb.AddAnalysis(ctx, tx, a)
	}
}

func cardWith(change func(c *rows.Card)) write {
	return func(ctx context.Context, tx store.Tx) error {
		c := card("EVT-1", 2, rows.CardFull, at)
		change(&c)
		return eventsdb.AddCard(ctx, tx, c)
	}
}

func watchWith(w rows.Watch, change func(w *rows.Watch)) write {
	return func(ctx context.Context, tx store.Tx) error {
		change(&w)
		return eventsdb.AddWatch(ctx, tx, w)
	}
}

func TestTheDatabaseRefusesWhatTheRulesForbid(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1")
	addItem(t, s, "ITM-1")
	addReadings(t, s, reading("OBS-1", "EVT-1", "ITM-1", at))
	addAnalyses(t, s, analysis("MTA-1", "EVT-1", "AAVE", at, at))
	addCard(t, s, card("EVT-1", 1, rows.CardFull, at), "SENT")
	startCall(t, s, call("CAL-1", "EVT-1", "AAVE", 1, at))
	metric, review := condition("CND-2", "EVT-1", "AAVE"), dated(rows.WatchReview, "CND-3", "EVT-1", "q", at)
	addWatches(t, s, condition("CND-1", "EVT-1", "AAVE"))
	for _, c := range []struct {
		name, want string
		do         write
	}{
		{"one event id twice", "events_pkey", func(ctx context.Context, tx store.Tx) error { return eventsdb.Insert(ctx, tx, event("EVT-1")) }},
		{"an unknown lifecycle", "events_lifecycle_check", eventWith(func(e *rows.Event) { e.Lifecycle = "ALERTED" })},
		{"MERGED without a target", "events_merged_check", eventWith(func(e *rows.Event) { e.Lifecycle = rows.LifecycleMerged })},
		{"an event merged into itself", "events_merged_check", eventWith(func(e *rows.Event) { e.Lifecycle, e.MergedInto = rows.LifecycleMerged, ptr("EVT-1") })},
		{"a merge into an unknown event", "events_merged_into_fkey", eventWith(func(e *rows.Event) { e.Lifecycle, e.MergedInto = rows.LifecycleMerged, ptr("nope") })},
		{"an unknown negative marker", "events_negative_marker_check", eventWith(func(e *rows.Event) { e.NegativeMarker = ptr("BAD") })},
		{"an unknown certainty", "events_certainty_check", eventWith(func(e *rows.Event) { e.Certainty = "SURE" })},
		{"an unknown freshness", "events_freshness_check", eventWith(func(e *rows.Event) { e.Freshness = ptr("NEW") })},
		{"an unknown precision", "events_public_precision_check", eventWith(func(e *rows.Event) { e.PublicPrecision = ptr(rows.Precision("WEEK")) })},
		{"an unknown class", "events_class_check", eventWith(func(e *rows.Event) { e.Class = ptr(rows.EventClass("HUGE")) })},
		{"MAJOR without major_at", "events_major_check", eventWith(func(e *rows.Event) { e.Class = ptr(rows.ClassMajor) })},
		{"one reading id twice", "event_items_pkey", readingWith(func(r *rows.Reading) { r.ReadingID = "OBS-1" })},
		{"an unknown link", "event_items_link_check", readingWith(func(r *rows.Reading) { r.Link = "MENTION" })},
		{"a reading of an unknown item", "event_items_item_id_fkey", readingWith(func(r *rows.Reading) { r.ItemID = "nope" })},
		{"a reading for an unknown event", "event_items_event_id_fkey", readingWith(func(r *rows.Reading) { r.EventID = "nope" })},
		{"an unknown reading precision", "event_items_public_precision_check", readingWith(func(r *rows.Reading) { r.PublicPrecision = ptr(rows.Precision("WEEK")) })},
		{"an unknown reading freshness", "event_items_freshness_check", readingWith(func(r *rows.Reading) { r.Freshness = ptr("NEW") })},
		{"one analysis id twice", "token_analyses_pkey", analysisWith(func(a *rows.Analysis) { a.AnalysisID = "MTA-1" })},
		{"an analysis of an unknown event", "token_analyses_event_id_fkey", analysisWith(func(a *rows.Analysis) { a.EventID = "nope" })},
		{"an analysis without numbers", "truth", analysisWith(func(a *rows.Analysis) { a.Truth = nil })},
		{"an action without its decision", "token_analyses_decision_check", analysisWith(func(a *rows.Analysis) { a.Action = ptr("START") })},
		{"a decision of nothing", "token_analyses_decision_check", func(ctx context.Context, tx store.Tx) error {
			return eventsdb.SaveDecision(ctx, tx, "MTA-1", "START", record.Record(nil), at)
		}},
		{"an unknown card kind", "cards_kind_check", cardWith(func(c *rows.Card) { c.Kind = "DRAFT" })},
		{"an unknown card class", "cards_class_check", cardWith(func(c *rows.Card) { c.Class = "HUGE" })},
		{"a card of an unknown event", "cards_event_id_fkey", cardWith(func(c *rows.Card) { c.EventID = "nope" })},
		{"a card from an unknown session", "cards_session_id_fkey", cardWith(func(c *rows.Card) { c.SessionID = ptr("nope") })},
		{"a card without its evidence", "evidence", cardWith(func(c *rows.Card) { c.Evidence = nil })},
		{"a decision of JSON null", "token_analyses_decision_check", func(ctx context.Context, tx store.Tx) error {
			return eventsdb.SaveDecision(ctx, tx, "MTA-1", "START", json.RawMessage(nil), at)
		}},
		{"a call without a card", "calls_event_id_card_version_fkey", func(ctx context.Context, tx store.Tx) error {
			_, err := eventsdb.OpenCall(ctx, tx, call("CAL-2", "EVT-1", "CRV", 9, at))
			return err
		}},
		{"a second open call written without the rule", "calls_one_open_idx", func(ctx context.Context, tx store.Tx) error {
			_, err := tx.Exec(ctx, "INSERT INTO tank.calls (call_id, event_id, token_id, card_version, opened_at) VALUES ('CAL-2', 'EVT-1', 'AAVE', 1, now())")
			return err
		}},
		{"an unknown reason for closing", "calls_closed_by_check", func(ctx context.Context, tx store.Tx) error {
			_, err := eventsdb.CloseCall(ctx, tx, "EVT-1", "AAVE", "STOP", at)
			return err
		}},
		{"one watch id twice", "watches_pkey", watchWith(metric, func(w *rows.Watch) { w.WatchID = "CND-1" })},
		{"a market condition without its expression", "watches_condition_check", watchWith(metric, func(w *rows.Watch) { w.Expr = nil })},
		{"a market condition without a token", "watches_condition_check", watchWith(metric, func(w *rows.Watch) { w.TokenID = nil })},
		{"a review without a time", "watches_condition_check", watchWith(review, func(w *rows.Watch) { w.DueAt = nil })},
		{"FIRED without a time", "watches_fired_check", watchWith(review, func(w *rows.Watch) { w.Status = rows.WatchFired })},
		{"an unknown watch kind", "watches_kind_check", watchWith(review, func(w *rows.Watch) { w.Kind = "TIMER" })},
		{"an unknown watch origin", "watches_origin_check", watchWith(review, func(w *rows.Watch) { w.Origin = "USER" })},
		{"an unknown watch role", "watches_role_check", watchWith(metric, func(w *rows.Watch) { w.Role = ptr("EXIT") })},
		{"an unknown watch status", "watches_status_check", watchWith(review, func(w *rows.Watch) { w.Status = "DONE" })},
		{"a watch on an unknown event", "watches_event_id_fkey", watchWith(review, func(w *rows.Watch) { w.EventID = "nope" })},
	} {
		t.Run(c.name, func(t *testing.T) { refusedBy(t, s.InTx(ctx, c.do), c.want) })
	}
}
