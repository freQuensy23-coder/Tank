//go:build integration

package plan_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	milestoneTool = "schedule_milestone"
	merged        = "The current event was merged into another event and can no longer be changed"
)

func (w *world) statuses() []rows.WatchStatus {
	w.t.Helper()
	var found []rows.WatchStatus
	for _, watch := range w.watches(rows.WatchMilestone) {
		found = append(found, watch.Status)
	}
	return found
}

func (w *world) fast(at time.Time) []string {
	w.t.Helper()
	sources, err := eventsdb.FastSources(testkit.Context(w.t), w.store, at)
	must(w.t, err)
	return sources
}

func (w *world) schedule(name string, due time.Time, source string) error {
	return w.store.InTx(testkit.Context(w.t), func(ctx context.Context, tx store.Tx) error {
		return w.set.Schedule(ctx, tx, event, name, due, source)
	})
}

func TestTheSameNameReplacesAndAnotherNameAdds(t *testing.T) {
	w := newWorld(t)
	soon := testkit.Now().Add(6 * time.Hour)
	w.accepted(milestoneTool, milestone("Vote ends", soon, "S14"))
	w.accepted(milestoneTool, milestone("Vote  ENDS", soon.Add(time.Hour), "S24"))
	if got := w.statuses(); !slices.Equal(got, []rows.WatchStatus{rows.WatchCancelled, rows.WatchArmed}) {
		t.Fatal(got)
	}
	w.accepted(milestoneTool, milestone("Launch", soon, "S14"))
	if got := w.statuses(); !slices.Equal(got, []rows.WatchStatus{rows.WatchCancelled, rows.WatchArmed, rows.WatchArmed}) {
		t.Fatal(got)
	}
	if got := w.fast(soon.Add(time.Hour)); !slices.Equal(got, []string{"S14", "S24"}) {
		t.Fatal(got)
	}
}

func TestAnIdenticalMilestoneIsScheduledOnce(t *testing.T) {
	for _, known := range []struct {
		status rows.WatchStatus
		fired  bool
		rows   int
	}{
		{rows.WatchArmed, false, 1}, {rows.WatchFired, true, 1}, {rows.WatchExpired, true, 1},
		{rows.WatchConfirmed, true, 1}, {rows.WatchConfirmed, false, 2}, {rows.WatchCancelled, false, 2},
	} {
		w := newWorld(t)
		asked := milestone("Vote ends", testkit.Now().Add(6*time.Hour), "S14")
		w.accepted(milestoneTool, asked)
		var fired *time.Time
		if known.fired {
			at := testkit.Now()
			fired = &at
		}
		w.execute(`UPDATE tank.watches SET status = $2, fired_at = $3 WHERE event_id = $1`, event, string(known.status), fired)
		w.accepted(milestoneTool, asked)
		if got := w.statuses(); len(got) != known.rows || got[0] != known.status {
			t.Fatalf("%+v: %v", known, got)
		}
	}
}

func TestAFiredMilestoneIsReplacedByItsNewDate(t *testing.T) {
	w := newWorld(t)
	w.accepted(milestoneTool, milestone("Vote ends", testkit.Now().Add(time.Hour), "S14"))
	w.execute(`UPDATE tank.watches SET status = 'FIRED', fired_at = $2 WHERE event_id = $1`, event, testkit.Now())
	w.accepted(milestoneTool, milestone("Vote ends", testkit.Now().Add(48*time.Hour), "S14"))
	if got := w.statuses(); !slices.Equal(got, []rows.WatchStatus{rows.WatchCancelled, rows.WatchArmed}) {
		t.Fatal(got)
	}
}

func TestPort_test_milestone_exact_escalation_window(t *testing.T) {
	w := newWorld(t)
	due := testkit.Now().Add(24 * time.Hour)
	w.accepted(milestoneTool, milestone("Decision", due, "S01"))
	for _, moment := range []struct {
		at   time.Time
		fast bool
	}{
		{due.Add(-5*time.Minute - time.Microsecond), false}, {due.Add(-5 * time.Minute), true}, {due, true},
		{due.Add(2*time.Hour - time.Microsecond), true}, {due.Add(2 * time.Hour), false},
	} {
		if got := w.fast(moment.at); (len(got) == 1) != moment.fast {
			t.Fatalf("%s: %v", moment.at, got)
		}
	}
	w.execute(`UPDATE tank.watches SET status = 'CONFIRMED' WHERE event_id = $1`, event)
	if got := w.fast(due); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestAMilestoneInThePastIsWatchedForTwoHoursFromNow(t *testing.T) {
	w := newWorld(t)
	w.accepted(milestoneTool, milestone("Vote ends", testkit.Now().Add(-72*time.Hour), "S14"))
	if got := w.watches(rows.WatchMilestone)[0].ExpiresAt; !got.Equal(testkit.Now().Add(2 * time.Hour)) {
		t.Fatal(got)
	}
}

func TestPort_test_snapshot_vote_end_creates_single_canonical_milestone_after_extraction(t *testing.T) {
	w := newWorld(t)
	due := testkit.Now().Add(48 * time.Hour)
	must(t, w.schedule("Snapshot vote ends", due, "S24"))
	w.accepted(milestoneTool, milestone("Snapshot vote ends", due, "S24"))
	if got := w.statuses(); len(got) != 1 {
		t.Fatal(got)
	}
	next, _ := w.next().(record.Record)
	if next["kind"] != "Snapshot vote ends" || next["source_id"] != "S24" || next["due_at"] != "2026-12-26T00:00:00Z" {
		t.Fatal(next)
	}
	if err := w.schedule("Launch", due, "S999"); err == nil || err.Error() != "Milestone source_id must be a registered source" {
		t.Fatal(err)
	}
}

func TestTwoDatesOfOneMilestoneAtOnceLeaveOne(t *testing.T) {
	w := newWorld(t)
	soon := testkit.Now().Add(6 * time.Hour)
	together(t, []func() (contracts.ToolResult, error){
		w.prepare(milestoneTool, milestone("Vote ends", soon, "S14")),
		w.prepare(milestoneTool, milestone("Vote ends", soon.Add(time.Hour), "S14")),
	})
	got := w.statuses()
	slices.Sort(got)
	if !slices.Equal(got, []rows.WatchStatus{rows.WatchArmed, rows.WatchCancelled}) {
		t.Fatal(got)
	}
}

func TestAMergedEventIsNotPlanned(t *testing.T) {
	w := newWorld(t)
	w.execute(`UPDATE tank.events SET lifecycle = 'MERGED', merged_into = $2 WHERE event_id = $1`, event, other)
	for tool, args := range map[string]record.Record{
		milestoneTool: milestone("Vote ends", testkit.Now().Add(time.Hour), "S14"),
		conditionTool: arm(leaf(1)),
		"propose_token_context_edit": {
			"token_id": token, "updated_markdown": "x", "reason": "Fees changed.", "claim_ids": []any{},
		},
	} {
		answer := w.accepted(tool, args)
		if answer["accepted"] != false || answer["reason"] != "EVENT_SCOPE" || answer["error"] != merged {
			t.Fatal(answer)
		}
	}
	if got := w.snapshot().Watches; len(got) != 0 {
		t.Fatal(got)
	}
}

func TestTheEditGoesToTheTokenSheets(t *testing.T) {
	w := newWorld(t)
	answer := w.accepted("propose_token_context_edit", record.Record{
		"token_id": token, "updated_markdown": "x", "reason": "Fees changed.", "claim_ids": []any{},
	})
	if answer["status"] != "PENDING_HUMAN_APPROVAL" || answer["applied"] != false {
		t.Fatal(answer)
	}
	asked := w.set.TokenSheets.(*sheets).asked
	if len(asked) != 1 || asked[0].EventID != event || asked[0].SessionID != session {
		t.Fatalf("%+v", asked)
	}
}
