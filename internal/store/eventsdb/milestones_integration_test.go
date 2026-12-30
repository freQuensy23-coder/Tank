//go:build integration

package eventsdb_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func TestOneNameIsArmedOncePerStory(t *testing.T) {
	t.Parallel()
	s := testkit.Postgres(t)
	addEvents(t, s, "EVT-1", "EVT-2")
	addMilestones(t, s, milestone("MST-1", "EVT-1", "Vote ends", at), milestone("MST-2", "EVT-2", "Vote ends", at),
		milestone("MST-3", "EVT-1", "Unlock", at))
	addMilestones(t, s, milestone("MST-4", "EVT-1", " VOTE  ends ", at))
	expect(t, "the same date again", milestoneStates(t, s), "MST-1 EVT-1 ARMED, MST-2 EVT-2 ARMED, MST-3 EVT-1 ARMED")
	addMilestones(t, s, milestone("MST-5", "EVT-1", " VOTE  ends ", at.Add(time.Hour)))
	expect(t, "a new date", milestoneStates(t, s), "MST-1 EVT-1 CANCELLED, MST-2 EVT-2 ARMED, MST-3 EVT-1 ARMED, MST-5 EVT-1 ARMED")
	set(t, s, "MST-5", rows.MilestoneFired, at)
	addMilestones(t, s, milestone("MST-6", "EVT-1", "vote ends", at.Add(time.Hour)))
	expect(t, "after it fired", milestoneStates(t, s),
		"MST-1 EVT-1 CANCELLED, MST-2 EVT-2 ARMED, MST-3 EVT-1 ARMED, MST-5 EVT-1 FIRED, MST-6 EVT-1 ARMED")
}

func TestADateFiresOnce(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1")
	nameless := milestone("MST-3", "EVT-1", "c", at)
	nameless.SourceID = nil
	addMilestones(t, s, milestone("MST-2", "EVT-1", "b", at), milestone("MST-1", "EVT-1", "a", at), nameless,
		milestone("MST-4", "EVT-1", "d", at.Add(-time.Hour)), milestone("MST-5", "EVT-1", "e", at.Add(time.Microsecond)))
	set(t, s, "MST-2", rows.MilestoneCancelled, at)
	due := func() string {
		found, err := eventsdb.DueMilestones(ctx, s, at)
		must(t, err)
		ids := make([]string, len(found))
		for i, m := range found {
			ids[i] = m.MilestoneID
		}
		return strings.Join(ids, " ")
	}
	expect(t, "due", due(), "MST-4 MST-1 MST-3")
	expect(t, "first", set(t, s, "MST-1", rows.MilestoneFired, at), true)
	expect(t, "second", set(t, s, "MST-1", rows.MilestoneFired, at.Add(time.Hour)), false)
	expect(t, "cancelled after it fired", set(t, s, "MST-1", rows.MilestoneCancelled, at), false)
	expect(t, "unknown", set(t, s, "MST-9", rows.MilestoneFired, at), false)
	expect(t, "due after it", due(), "MST-4 MST-3")
	snapshot, err := eventsdb.Load(ctx, s, "EVT-1")
	must(t, err)
	want := milestone("MST-1", "EVT-1", "a", at)
	want.Status, want.FiredAt = rows.MilestoneFired, ptr(at)
	same(t, "fired", snapshot.Milestones[1], want)
	err = change(t, s, func(ctx context.Context, tx store.Tx) error {
		_, err := eventsdb.SetMilestone(ctx, tx, "MST-3", rows.MilestoneArmed, at)
		return err
	})
	if err == nil {
		t.Fatal("a date was armed again")
	}
}

func TestADateFiresOrIsCancelledButNotBoth(t *testing.T) {
	t.Parallel()
	s := testkit.Postgres(t)
	addEvents(t, s, "EVT-1")
	addMilestones(t, s, milestone("MST-1", "EVT-1", "q", at))
	var disarm <-chan error
	cancelled := true
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		fired, err := eventsdb.SetMilestone(ctx, tx, "MST-1", rows.MilestoneFired, at)
		must(t, err)
		expect(t, "fired", fired, true)
		disarm = background(t, s, func(ctx context.Context, tx store.Tx) (err error) {
			cancelled, err = eventsdb.SetMilestone(ctx, tx, "MST-1", rows.MilestoneCancelled, at)
			return err
		})
		waiting(t, s, 1)
		return nil
	})
	must(t, <-disarm)
	expect(t, "cancelled", cancelled, false)
}

func TestFastSourcesParity(t *testing.T) {
	s := testkit.Postgres(t)
	addEvents(t, s, "EVT-1")
	golden.Run(t, "testdata/golden/fast_sources.jsonl.gz", map[string]func(golden.Case) (any, error){
		"is_escalated": func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			due, err := timeprec.ParseTime(args[0])
			if err != nil {
				return nil, err
			}
			now, err := timeprec.ParseTime(args[1])
			if err != nil {
				return nil, err
			}
			var sources []string
			err = s.InTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
				date := milestone("MST-"+c.Name, "EVT-1", c.Name, due)
				date.Status = rows.MilestoneStatus(args[2].(string))
				if err := eventsdb.AddMilestone(ctx, tx, date); err != nil {
					return err
				}
				if sources, err = eventsdb.FastSources(ctx, tx, now); err != nil {
					return err
				}
				_, err = eventsdb.SetMilestone(ctx, tx, date.MilestoneID, rows.MilestoneCancelled, now)
				return err
			})
			return len(sources) == 1 && sources[0] == "S14", err
		},
	}, golden.CompareOptions{})
}

func TestFastSourcesAreThoseOfLiveDates(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1")
	from := func(id string, source *string) rows.Milestone {
		m := milestone(id, "EVT-1", id, at)
		m.SourceID = source
		return m
	}
	addMilestones(t, s, from("MST-1", ptr("S2")), from("MST-2", ptr("S1")), from("MST-3", ptr("S2")), from("MST-4", ptr("S3")), from("MST-5", nil))
	set(t, s, "MST-2", rows.MilestoneFired, at)
	set(t, s, "MST-4", rows.MilestoneCancelled, at)
	sources, err := eventsdb.FastSources(ctx, s, at)
	must(t, err)
	expect(t, "sources", strings.Join(sources, " "), "S1 S2")
}
