//go:build integration

package eventsdb_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func mergeInto(t *testing.T, s *store.Store, survivor, absorbed string) string {
	t.Helper()
	var moved []string
	inTx(t, s, func(ctx context.Context, tx store.Tx) (err error) {
		moved, err = eventsdb.Merge(ctx, tx, survivor, absorbed)
		return err
	})
	return strings.Join(moved, " ")
}

func TestMergeMovesEverythingThatIsStillNeeded(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	survivor, absorbed := event("EVT-1"), event("EVT-2")
	survivor.KnownAt, absorbed.LastNewsAt, absorbed.Stage = at.Add(-time.Hour), at.Add(time.Hour), "PROPOSED"
	absorbed.TokenIDs = []string{"UNI"}
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		return errors.Join(eventsdb.Insert(ctx, tx, survivor), eventsdb.Insert(ctx, tx, absorbed))
	})
	addItem(t, s, "ITM-1")
	disputed := reading("OBS-3", "EVT-2", "ITM-1", at.Add(time.Minute))
	disputed.Contradictions = []rows.Contradiction{{Severity: "FATAL", Text: "denied"}}
	addReadings(t, s, reading("OBS-1", "EVT-1", "ITM-1", at), disputed, reading("OBS-4", "EVT-2", "ITM-1", at))

	fired := condition("CND-fired", "EVT-2", "AAVE")
	fired.Status, fired.FiredAt = rows.WatchFired, ptr(at)
	older, newer := dated(rows.WatchMilestone, "CND-old", "EVT-1", "VOTE_END", at), dated(rows.WatchMilestone, "CND-new", "EVT-2", "VOTE_END", at)
	older.CreatedAt = at.Add(-time.Hour)
	done := dated(rows.WatchMilestone, "CND-done", "EVT-1", "VOTE_END", at)
	done.Status, done.CreatedAt = rows.WatchConfirmed, at.Add(-2*time.Hour)
	addWatches(t, s, condition("CND-armed", "EVT-2", "AAVE"), condition("CND-kept", "EVT-1", "AAVE"), fired, older, newer, done,
		dated(rows.WatchMilestone, "CND-other", "EVT-1", "LAUNCH", at), dated(rows.WatchReview, "CND-review", "EVT-2", "VOTE_END", at))

	expect(t, "moved readings", mergeInto(t, s, "EVT-1", "EVT-2"), "OBS-4 OBS-3")
	expect(t, "watches", text(t, s, `SELECT concat_ws(' ', watch_id, event_id, status) FROM tank.watches ORDER BY watch_id COLLATE "C"`),
		"CND-armed EVT-2 CANCELLED, CND-done EVT-1 CONFIRMED, CND-fired EVT-2 FIRED, CND-kept EVT-1 ARMED, CND-new EVT-1 ARMED, CND-old EVT-1 CANCELLED, CND-other EVT-1 ARMED, CND-review EVT-1 ARMED")
	snapshot, err := eventsdb.Load(ctx, s, "EVT-1")
	must(t, err)
	want := survivor
	want.LastNewsAt, want.Entities, want.Reviews = absorbed.LastNewsAt, []rows.Entity{}, []rows.Review{}
	same(t, "survivor", snapshot.Event, want)
	facts := ""
	for _, r := range snapshot.Readings {
		facts += r.Facts[0].ID + " "
	}
	expect(t, "facts", facts, "OBS-1.1 OBS-4.1 OBS-3.1 ")
	expect(t, "contradiction", snapshot.Readings[2].Contradictions[0].Severity, "FATAL")
	gone, err := eventsdb.Get(ctx, s, "EVT-2")
	must(t, err)
	expect(t, "absorbed event", string(gone.Lifecycle)+" "+*gone.MergedInto, "MERGED EVT-1")
}

func TestMergeEndsTheWakeScheduleOfTheAbsorbedEvent(t *testing.T) {
	t.Parallel()
	s := testkit.Postgres(t)
	addEvents(t, s, "EVT-1", "EVT-2")
	recurring := func(id, eventID string, status rows.WatchStatus) rows.Watch {
		minutes := int32(30)
		watch := dated(rows.WatchSchedule, id, eventID, "Did they confirm?", at)
		watch.SourceID, watch.Status, watch.EveryMin = nil, status, &minutes
		return watch
	}
	addWatches(t, s, recurring("CND-kept", "EVT-1", rows.WatchArmed), recurring("CND-ended", "EVT-2", rows.WatchArmed),
		recurring("CND-old", "EVT-2", rows.WatchExpired))
	mergeInto(t, s, "EVT-1", "EVT-2")
	expect(t, "schedules", text(t, s, `SELECT concat_ws(' ', watch_id, event_id, status) FROM tank.watches ORDER BY watch_id COLLATE "C"`),
		"CND-ended EVT-2 CANCELLED, CND-kept EVT-1 ARMED, CND-old EVT-2 EXPIRED")
	kept, err := eventsdb.Schedule(testkit.Context(t), s, "EVT-1")
	must(t, err)
	gone, err := eventsdb.Schedule(testkit.Context(t), s, "EVT-2")
	must(t, err)
	if kept == nil || kept.WatchID != "CND-kept" || *kept.EveryMin != 30 || gone != nil {
		t.Fatalf("%+v %+v", kept, gone)
	}
}

func TestMergeKnownAtTakesTheEarlierTime(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1")
	early := event("EVT-2")
	early.KnownAt, early.LastNewsAt = at.Add(-time.Hour), at.Add(-time.Hour)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error { return eventsdb.Insert(ctx, tx, early) })
	mergeInto(t, s, "EVT-1", "EVT-2")
	stored, err := eventsdb.Get(ctx, s, "EVT-1")
	must(t, err)
	if !stored.KnownAt.Equal(early.KnownAt) || !stored.LastNewsAt.Equal(at) {
		t.Fatalf("%v %v", stored.KnownAt, stored.LastNewsAt)
	}
}

func TestMergeOfTwoMilestonesOfOneMomentKeepsOne(t *testing.T) {
	t.Parallel()
	s := testkit.Postgres(t)
	addEvents(t, s, "EVT-1", "EVT-2")
	fired := dated(rows.WatchMilestone, "CND-b", "EVT-1", " VOTE_END ", at)
	fired.Status, fired.FiredAt = rows.WatchFired, ptr(at)
	addWatches(t, s, fired, dated(rows.WatchMilestone, "CND-C", "EVT-2", "Vote_end", at))
	mergeInto(t, s, "EVT-1", "EVT-2")
	expect(t, "milestones", text(t, s, `SELECT watch_id || ' ' || status FROM tank.watches ORDER BY watch_id COLLATE "C"`), "CND-C CANCELLED, CND-b FIRED")
}

func TestMergeIsRefused(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	addEvents(t, s, "EVT-1", "EVT-2", "EVT-3", "EVT-4", "EVT-5")
	addCard(t, s, card("EVT-2", 1, rows.CardFull, at), "PENDING")
	addCard(t, s, card("EVT-3", 2, rows.CardFull, at), "SENT")
	expect(t, "call opened", startCall(t, s, call("CAL-1", "EVT-3", "AAVE", 2, at)), true)
	mergeInto(t, s, "EVT-1", "EVT-4")
	for _, c := range []struct {
		survivor, absorbed string
		want               error
	}{
		{"EVT-1", "EVT-2", eventsdb.ErrMergeBlocked}, {"EVT-1", "EVT-3", eventsdb.ErrMergeBlocked},
		{"EVT-1", "EVT-4", eventsdb.ErrMerged}, {"EVT-5", "EVT-4", eventsdb.ErrMerged}, {"EVT-4", "EVT-5", eventsdb.ErrMerged},
		{"EVT-1", "EVT-9", eventsdb.ErrNotFound}, {"EVT-9", "EVT-5", eventsdb.ErrNotFound},
	} {
		err := s.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			_, err := eventsdb.Merge(ctx, tx, c.survivor, c.absorbed)
			return err
		})
		if !errors.Is(err, c.want) {
			t.Errorf("%s into %s: %v", c.absorbed, c.survivor, err)
		}
	}
	itself := s.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		_, err := eventsdb.Merge(ctx, tx, "EVT-5", "EVT-5")
		return err
	})
	refusedBy(t, itself, "events_merged_check")

	endCall(t, s, "EVT-3", "AAVE", "EXIT", at)
	mergeInto(t, s, "EVT-1", "EVT-3")
	exec(t, s, "UPDATE tank.telegram_messages SET status = 'SENT' WHERE event_id = 'EVT-2'")
	mergeInto(t, s, "EVT-1", "EVT-2")
}
