//go:build integration

package plan_test

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/scenario"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	milestoneTool = "schedule_milestone"
	editTool      = "propose_token_context_edit"
	merged        = "The current event was merged into another event and can no longer be changed"
)

func milestone(name string, due time.Time, source string) record.Record {
	args := record.Record{"milestone": name, "due_at": due.Format(time.RFC3339)}
	if source != "" {
		args["source_id"] = source
	}
	return args
}

func edit() record.Record {
	return record.Record{
		"token_id": scenario.Token, "updated_markdown": "x", "reason": "Fees changed.",
		"evidence_urls": []any{"https://example.org/fees"},
	}
}

func statuses(w *scenario.World) []rows.MilestoneStatus {
	w.T.Helper()
	var found []rows.MilestoneStatus
	for _, m := range w.Milestones(scenario.Event) {
		found = append(found, m.Status)
	}
	return found
}

func fast(w *scenario.World, at time.Time) []string {
	w.T.Helper()
	sources, err := eventsdb.FastSources(testkit.Context(w.T), w.Store, at)
	scenario.Must(w.T, err)
	return sources
}

func TestTheSameNameReplacesAndAnotherNameAdds(t *testing.T) {
	w := scenario.New(t)
	soon := testkit.Now().Add(6 * time.Hour)
	w.Accepted(milestoneTool, milestone("Vote ends", soon, "S14"))
	w.Accepted(milestoneTool, milestone("Vote  ENDS", soon.Add(time.Hour), "S24"))
	if got := statuses(w); !slices.Equal(got, []rows.MilestoneStatus{rows.MilestoneCancelled, rows.MilestoneArmed}) {
		t.Fatal(got)
	}
	w.Accepted(milestoneTool, milestone("Launch", soon.Add(2*time.Hour), "S14"))
	want := []rows.MilestoneStatus{rows.MilestoneCancelled, rows.MilestoneArmed, rows.MilestoneArmed}
	if got := statuses(w); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	if got := fast(w, soon.Add(2*time.Hour)); !slices.Equal(got, []string{"S14", "S24"}) {
		t.Fatal(got)
	}
}

func TestAnIdenticalMilestoneIsScheduledOnce(t *testing.T) {
	w := scenario.New(t)
	asked := milestone("Vote ends", testkit.Now().Add(6*time.Hour), "S14")
	w.Accepted(milestoneTool, asked)
	w.Accepted(milestoneTool, asked)
	if got := statuses(w); !slices.Equal(got, []rows.MilestoneStatus{rows.MilestoneArmed}) {
		t.Fatal(got)
	}
}

func TestADateWithoutASourceIsKept(t *testing.T) {
	w := scenario.New(t)
	due := testkit.Now().Add(6 * time.Hour)
	w.Accepted(milestoneTool, milestone("Vote ends", due, ""))
	found := w.Milestones(scenario.Event)
	if len(found) != 1 || found[0].SourceID != nil || !found[0].DueAt.Equal(due) || !found[0].CreatedAt.Equal(testkit.Now()) {
		t.Fatalf("%+v", found)
	}
	if got := fast(w, due); len(got) != 0 {
		t.Fatal(got)
	}
	result := w.Dispatch(milestoneTool, milestone(" \x00 ", due, ""))
	if result.Status != rows.ToolRefused || result.Reason != "milestone is empty" {
		t.Fatal(result)
	}
}

func TestPort_test_milestone_exact_escalation_window(t *testing.T) {
	w := scenario.New(t)
	due := testkit.Now().Add(24 * time.Hour)
	w.Accepted(milestoneTool, milestone("Decision", due, "S01"))
	for _, moment := range []struct {
		at   time.Time
		fast bool
	}{
		{due.Add(-5*time.Minute - time.Microsecond), false}, {due.Add(-5 * time.Minute), true}, {due, true},
		{due.Add(2*time.Hour - time.Microsecond), true}, {due.Add(2 * time.Hour), false},
	} {
		if got := fast(w, moment.at); (len(got) == 1) != moment.fast {
			t.Fatalf("%s: %v", moment.at, got)
		}
	}
}

func priced(due time.Time, percent float64) record.Record {
	args := milestone("Holders sell", due, "")
	args["token_id"], args["move_percent"] = scenario.Token, percent
	return args
}

func TestAPriceIsKeptWithItsDate(t *testing.T) {
	w := scenario.New(t)
	due := testkit.Now().Add(48 * time.Hour)
	w.Accepted(milestoneTool, priced(due, -5))
	w.Accepted(milestoneTool, priced(due, -5))
	found := w.Milestones(scenario.Event)
	if len(found) != 1 || *found[0].TokenID != scenario.Token || *found[0].MovePercent != -5 {
		t.Fatalf("%+v", found)
	}
	w.Accepted(milestoneTool, priced(due, -10))
	if got := statuses(w); !slices.Contains(got, rows.MilestoneCancelled) || len(got) != 2 {
		t.Fatal(got)
	}
}

func TestAPriceConditionThatMakesNoSenseIsRefused(t *testing.T) {
	w := scenario.New(t)
	soon := testkit.Now().Add(48 * time.Hour)
	alone := priced(soon, -5)
	delete(alone, "token_id")
	const outOfRange = "move_percent must be from 3 to 90, or from -90 to -3"
	for reason, args := range map[string][]record.Record{
		"token_id and move_percent go together": {alone},
		outOfRange:                              {priced(soon, 2.9), priced(soon, -91), priced(soon, 0)},
		"A price is watched for at most 7 days: give an earlier due_at": {priced(testkit.Now().Add(7*24*time.Hour+time.Second), -5)},
	} {
		for _, one := range args {
			if result := w.Dispatch(milestoneTool, one); result.Status != rows.ToolRefused || result.Reason != reason {
				t.Errorf("%v: %+v", one, result)
			}
		}
	}
	if w.Count("milestones") != 0 {
		t.Fatal(w.Milestones(scenario.Event))
	}
}

func TestTwoDatesOfOneMilestoneAtOnceLeaveOne(t *testing.T) {
	w := scenario.New(t)
	soon := testkit.Now().Add(6 * time.Hour)
	ctx := testkit.Context(t)
	var group sync.WaitGroup
	for _, call := range []contracts.ToolCall{
		w.Call(milestoneTool, milestone("Vote ends", soon, "S14")),
		w.Call(milestoneTool, milestone("Vote ends", soon.Add(time.Hour), "S14")),
	} {
		group.Go(func() {
			if result, err := w.Tools.Dispatch(ctx, call, scenario.Write(call)); err != nil || result.Status != rows.ToolOK {
				t.Error(result, err)
			}
		})
	}
	group.Wait()
	got := statuses(w)
	slices.Sort(got)
	if !slices.Equal(got, []rows.MilestoneStatus{rows.MilestoneArmed, rows.MilestoneCancelled}) {
		t.Fatal(got)
	}
}

func TestAMergedEventIsNotPlanned(t *testing.T) {
	w := scenario.New(t)
	w.SQL(`UPDATE tank.events SET lifecycle = 'MERGED', merged_into = $2 WHERE event_id = $1`, scenario.Event, scenario.Other)
	for tool, args := range map[string]record.Record{
		milestoneTool: milestone("Vote ends", testkit.Now().Add(time.Hour), "S14"), editTool: edit(),
	} {
		answer := w.Accepted(tool, args)
		if answer["accepted"] != false || answer["reason"] != "EVENT_SCOPE" || answer["error"] != merged {
			t.Fatal(answer)
		}
	}
	if w.Count("milestones") != 0 || len(w.Sheets.Asked) != 0 {
		t.Fatal(w.Sheets.Asked)
	}
}

func TestTheEditGoesToTheTokenSheets(t *testing.T) {
	w := scenario.New(t)
	answer := w.Accepted(editTool, edit())
	if answer["status"] != "PENDING_HUMAN_APPROVAL" || answer["applied"] != false {
		t.Fatal(answer)
	}
	asked := w.Sheets.Asked
	if len(asked) != 1 || asked[0].EventID != scenario.Event || asked[0].SessionID != scenario.Session {
		t.Fatalf("%+v", asked)
	}
}
