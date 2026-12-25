//go:build integration

package eventsdb_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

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
	absent, err := eventsdb.Analysis(ctx, s, "MTA-9")
	if absent != nil || err != nil {
		t.Fatalf("%v %v", absent, err)
	}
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
