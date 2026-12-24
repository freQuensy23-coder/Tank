//go:build integration

package eventsdb_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func decide(t *testing.T, s *store.Store, id string, decision any, now time.Time) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		return eventsdb.SaveDecision(ctx, tx, id, "START", decision, now)
	})
}

func TestWhichAnalysisIsTheNewest(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1", "EVT-2")
	none, err := eventsdb.NewestAnalysis(ctx, s, "EVT-1", "AAVE")
	if none != nil || err != nil {
		t.Fatalf("%v %v", none, err)
	}
	hour := at.Add(time.Hour)
	addAnalyses(t, s,
		analysis("MTA-1", "EVT-1", "AAVE", hour, at), analysis("MTA-2", "EVT-1", "AAVE", hour, at.Add(time.Second)),
		analysis("MTA-3", "EVT-1", "AAVE", at, at.Add(time.Minute)), analysis("MTA-4", "EVT-1", "UNI", hour.Add(1), hour),
		analysis("MTA-5", "EVT-2", "AAVE", hour.Add(time.Hour), hour))
	newest, err := eventsdb.NewestAnalysis(ctx, s, "EVT-1", "AAVE")
	must(t, err)
	expect(t, "a look back is not the newest", newest.AnalysisID, "MTA-2")
	undecided, err := eventsdb.NewestDecision(ctx, s, "EVT-1", "AAVE")
	if undecided != nil || err != nil {
		t.Fatalf("%v %v", undecided, err)
	}
	decide(t, s, "MTA-2", record.Record{"n": 1}, at)
	decide(t, s, "MTA-1", record.Record{"n": 2.0}, at.Add(time.Second))
	decided, err := eventsdb.NewestDecision(ctx, s, "EVT-1", "AAVE")
	must(t, err)
	expect(t, "latest decision", decided.AnalysisID+" "+*decided.Action+" "+record.PyStr(decided.Decision["n"]), "MTA-1 START 2.0")
	if !decided.DecidedAt.Equal(at.Add(time.Second)) {
		t.Fatal(decided.DecidedAt)
	}
	decide(t, s, "MTA-1", json.RawMessage(`{"n":3,"text":"a\u0000b"}`), at.Add(time.Minute))
	again, err := eventsdb.Analysis(ctx, s, "MTA-1")
	must(t, err)
	same(t, "a second decision replaces the first", again.Decision, record.Record{"n": 3, "text": "ab"})
	missing := s.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return eventsdb.SaveDecision(ctx, tx, "MTA-9", "WAIT", record.Record{}, at)
	})
	if !errors.Is(missing, eventsdb.ErrNotFound) {
		t.Fatal(missing)
	}
	absent, err := eventsdb.Analysis(ctx, s, "MTA-9")
	if absent != nil || err != nil {
		t.Fatalf("%v %v", absent, err)
	}
}

func TestAnAnalysisIsStoredAndReadBack(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1")
	want := analysis("MTA-1", "EVT-1", "AAVE", at, at.Add(time.Second))
	want.MoveClass, want.DataConfidence = ptr("SPOT_LED"), ptr("HIGH")
	want.Truth = record.Record{"price": 14400.0, "whole": json.Number("14400"), "none": nil}
	want.Action, want.Decision, want.DecidedAt = ptr("WAIT"), record.Record{"reasons": []any{}}, ptr(at)
	addAnalyses(t, s, want)
	stored, err := eventsdb.Analysis(ctx, s, "MTA-1")
	must(t, err)
	same(t, "analysis", stored, want)
	expect(t, "numbers", text(t, s, "SELECT concat_ws(' ', truth ->> 'price', truth ->> 'whole') FROM tank.token_analyses"), "14400.0 14400")
}

func TestABackfillThatEndsDuringACalculationIsRepeated(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1", "EVT-2", "EVT-3", "EVT-4")
	target := func(eventID, token, status string, finished *time.Time) {
		exec(t, s, `INSERT INTO tank.capture_targets (event_id, token_id, priority, active_from, anchor, backfill_status, backfill_finished_at)
VALUES ($1, $2, 1, $3::timestamptz, $3::timestamptz, $4, $5::timestamptz)`, eventID, token, at, status, finished)
	}
	now := at.Add(time.Hour)
	addAnalyses(t, s,
		analysis("MTA-1", "EVT-1", "AAVE", at, now.Add(-20*time.Minute)),
		analysis("MTA-2", "EVT-1", "AAVE", at.Add(-time.Hour), now.Add(-15*time.Minute)),
		analysis("MTA-3", "EVT-1", "UNI", at, now.Add(-10*time.Minute)),
		analysis("MTA-4", "EVT-2", "AAVE", at, now.Add(-2*time.Hour)),
		analysis("MTA-5", "EVT-2", "UNI", at, now.Add(-2*time.Hour)),
		analysis("MTA-6", "EVT-3", "AAVE", at, now.Add(-2*time.Hour)))
	target("EVT-1", "AAVE", "PARTIAL", ptr(now.Add(-10*time.Minute)))
	target("EVT-1", "UNI", "COMPLETE", ptr(now.Add(-10*time.Minute)))
	target("EVT-2", "AAVE", "FAILED", ptr(now.Add(-30*time.Minute)))
	target("EVT-2", "UNI", "COMPLETE", ptr(now.Add(-30*time.Minute-time.Microsecond)))
	target("EVT-3", "AAVE", "RUNNING", nil)
	target("EVT-4", "AAVE", "COMPLETE", ptr(now))
	due, err := eventsdb.DueRefreshes(ctx, s, now)
	must(t, err)
	same(t, "due", due, []eventsdb.Refresh{{EventID: "EVT-2", TokenID: "AAVE", Cutoff: at}, {EventID: "EVT-1", TokenID: "AAVE", Cutoff: at.Add(-time.Hour)}})
	addAnalyses(t, s, analysis("MTA-7", "EVT-1", "AAVE", at.Add(-time.Hour), now), analysis("MTA-8", "EVT-2", "AAVE", at, now))
	due, err = eventsdb.DueRefreshes(ctx, s, now)
	must(t, err)
	expect(t, "repeated analyses end the condition", len(due), 0)
}
