//go:build integration

package eventsdb_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestMergeMovesArticlesAndDatesButNotDecisions(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1", "EVT-2")
	addItem(t, s, "ITM-1", "EVT-1", at)
	addItem(t, s, "ITM-2", "EVT-2", at.Add(time.Minute))
	exec(t, s, `UPDATE tank.items SET route = '{"decision": "NEW_EVENT"}' WHERE item_id = 'ITM-2'`)
	addSession(t, s, "SES-1", "EVT-1")
	addSession(t, s, "SES-2", "EVT-2")
	addDecisions(t, s, decision("DEC-1", "EVT-1", "SES-1", true, at), decision("DEC-2", "EVT-2", "SES-2", false, at.Add(time.Minute)))
	addMilestones(t, s, milestone("MST-1", "EVT-1", "LAUNCH", at), milestone("MST-2", "EVT-2", "VOTE_END", at))
	mergeInto(t, s, "EVT-1", "EVT-2")

	expect(t, "articles", text(t, s, `SELECT concat_ws(' ', item_id, event_id, route) FROM tank.items ORDER BY item_id COLLATE "C"`),
		`ITM-1 EVT-1, ITM-2 EVT-1 {"decision": "NEW_EVENT", "handed_from": "EVT-2"}`)
	expect(t, "dates", milestoneStates(t, s), "MST-1 EVT-1 ARMED, MST-2 EVT-1 ARMED")
	expect(t, "decisions", text(t, s, `SELECT decision_id || ' ' || event_id FROM tank.decisions ORDER BY decision_id COLLATE "C"`),
		"DEC-1 EVT-1, DEC-2 EVT-2")
	snapshot, err := eventsdb.Load(ctx, s, "EVT-1")
	must(t, err)
	same(t, "survivor", snapshot.Event, event("EVT-1"))
	expect(t, "whole story", len(snapshot.Articles)*100+len(snapshot.Decisions)*10+len(snapshot.Milestones), 222)
	gone, err := eventsdb.Get(ctx, s, "EVT-2")
	must(t, err)
	expect(t, "absorbed event", string(gone.Lifecycle)+" "+*gone.MergedInto, "MERGED EVT-1")
}

func TestMergeJoinsTheTimes(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1")
	early, late := event("EVT-2"), event("EVT-3")
	early.KnownAt, early.LastNewsAt = at.Add(-time.Hour), at.Add(-time.Hour)
	late.KnownAt, late.LastNewsAt = at.Add(time.Hour), at.Add(time.Hour)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		return errors.Join(eventsdb.Create(ctx, tx, early), eventsdb.Create(ctx, tx, late))
	})
	mergeInto(t, s, "EVT-1", "EVT-2")
	mergeInto(t, s, "EVT-1", "EVT-3")
	stored, err := eventsdb.Get(ctx, s, "EVT-1")
	must(t, err)
	if !stored.KnownAt.Equal(early.KnownAt) || !stored.LastNewsAt.Equal(late.LastNewsAt) {
		t.Fatalf("%v %v", stored.KnownAt, stored.LastNewsAt)
	}
}

func TestMergeKeepsTheNewestDateOfAName(t *testing.T) {
	t.Parallel()
	s := testkit.Postgres(t)
	addEvents(t, s, "EVT-1", "EVT-2")
	older, newer := milestone("MST-old", "EVT-1", " VOTE_END ", at), milestone("MST-new", "EVT-2", "Vote_end", at)
	older.CreatedAt = at.Add(-time.Hour)
	fired := milestone("MST-fired", "EVT-2", "LAUNCH", at)
	addMilestones(t, s, older, newer, fired, milestone("MST-launch", "EVT-1", "LAUNCH", at),
		milestone("MST-b", "EVT-1", "UNLOCK", at), milestone("MST-C", "EVT-2", "UNLOCK", at))
	set(t, s, "MST-fired", "FIRED", at)
	mergeInto(t, s, "EVT-1", "EVT-2")
	expect(t, "dates", milestoneStates(t, s),
		"MST-C EVT-1 CANCELLED, MST-b EVT-1 ARMED, MST-fired EVT-1 FIRED, MST-launch EVT-1 ARMED, MST-new EVT-1 ARMED, MST-old EVT-1 CANCELLED")
}

func TestMergeIsRefused(t *testing.T) {
	t.Parallel()
	s := testkit.Postgres(t)
	addEvents(t, s, "EVT-1", "EVT-4", "EVT-5")
	mergeInto(t, s, "EVT-1", "EVT-4")
	merge := func(survivor, absorbed string) error {
		return change(t, s, func(ctx context.Context, tx store.Tx) error { return eventsdb.Merge(ctx, tx, survivor, absorbed) })
	}
	for _, c := range []struct {
		survivor, absorbed string
		want               error
	}{
		{"EVT-1", "EVT-4", eventsdb.ErrMerged}, {"EVT-5", "EVT-4", eventsdb.ErrMerged}, {"EVT-4", "EVT-5", eventsdb.ErrMerged},
		{"EVT-1", "EVT-9", eventsdb.ErrNotFound}, {"EVT-9", "EVT-5", eventsdb.ErrNotFound},
	} {
		if err := merge(c.survivor, c.absorbed); !errors.Is(err, c.want) {
			t.Errorf("%s into %s: %v", c.absorbed, c.survivor, err)
		}
	}
	refusedBy(t, merge("EVT-5", "EVT-5"), "events_merged_check")
}
