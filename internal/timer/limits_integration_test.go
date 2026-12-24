//go:build integration

package timer

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/watch/watchtest"
)

func (f *fixture) backfilled(eventID, tokenID string, at time.Time) {
	f.Helper()
	watchtest.Exec(f, f.env.Store, `INSERT INTO tank.capture_targets (event_id, token_id, anchor, active_from, priority,
	expires_at, backfill_status, backfill_finished_at) VALUES ($1, $2, $3, $3, 1, $4, 'COMPLETE', $5)`,
		eventID, tokenID, noon.Add(-time.Hour), noon.Add(day), at)
}

func TestALateBackfillRepeatsTheAnalysisForThirtyMinutes(t *testing.T) {
	f := newFixture(t)
	watchtest.AddEvent(t, f.env.Store, "e", noon.Add(-day))
	for token, finished := range map[string]time.Duration{
		"EDGE": -30 * time.Minute, "LATE": -30*time.Minute - time.Microsecond, "NONE": -time.Minute, "SAME": -40 * time.Minute,
	} {
		if token != "NONE" {
			f.analysis("an-"+token, "e", token, noon.Add(-40*time.Minute))
		}
		f.backfilled("e", token, noon.Add(finished))
	}
	f.analysis("first", "e", "TWICE", noon.Add(-50*time.Minute))
	f.analysis("second", "e", "TWICE", noon.Add(-20*time.Minute))
	f.backfilled("e", "TWICE", noon.Add(-10*time.Minute))
	f.ok(noon)
	repeats := f.truth.Repeats()
	if len(repeats) != 2 || repeats[0].TokenID != "EDGE" || repeats[1].TokenID != "TWICE" ||
		!repeats[1].Cutoff.Equal(noon.Add(-80*time.Minute)) {
		t.Fatalf("%+v", repeats)
	}
}

func TestACallAndItsMessageAreSettledTogether(t *testing.T) {
	f := newFixture(t)
	watchtest.AddEvent(t, f.env.Store, "e", noon.Add(-7*day))
	f.card("e", 1, noon.Add(-7*day), "SENT")
	f.call("c", "e", "T", noon.Add(-7*day+time.Microsecond))
	f.ok(noon)
	f.messages()
	lost := errors.New("lost after the message was added")
	f.sessions.After = func(context.Context, store.Tx) error { return lost }
	if err := f.tick(noon.Add(time.Minute)); !errors.Is(err, lost) {
		t.Fatal(err)
	}
	f.messages()
	f.read("open", "SELECT coalesce(closed_by, 'open') FROM tank.calls")
	f.sessions.After = nil
	f.ok(noon.Add(2 * time.Minute))
	f.ok(noon.Add(3 * time.Minute))
	f.messages("call-expired:c")
	f.read("EXPIRED", "SELECT closed_by FROM tank.calls")
	f.events("e OPEN")
	f.ok(noon.Add(2*time.Minute + 7*day - time.Microsecond))
	f.events("e OPEN")
	f.ok(noon.Add(3*time.Minute + 7*day))
	f.events("e CLOSED")
}

func TestAMilestoneConfirmedBeforeItIsDueSendsNothing(t *testing.T) {
	f := newFixture(t)
	watchtest.AddEvent(t, f.env.Store, "e", noon)
	source := "S14"
	m := dated(rows.WatchMilestone, "m", "e", noon.Add(time.Minute))
	m.Status, m.SourceID = rows.WatchConfirmed, &source
	cancelled := dated(rows.WatchMilestone, "x", "e", noon.Add(time.Minute))
	cancelled.Status = rows.WatchCancelled
	watchtest.AddWatches(t, f.env.Store, m, cancelled)
	for _, at := range []time.Duration{0, time.Minute, 2 * time.Hour, 3 * time.Hour} {
		f.ok(noon.Add(at))
	}
	f.watches("m CONFIRMED, x CANCELLED")
	f.messages()
}

func TestDeletionOfManyRowsLeavesTheAnalysesOfCards(t *testing.T) {
	f := newFixture(t)
	watchtest.AddEvent(t, f.env.Store, "e", noon.Add(-100*day))
	old := noon.Add(-91 * day)
	watchtest.Exec(t, f.env.Store, `INSERT INTO tank.token_analyses (analysis_id, event_id, token_id, cutoff, created_at, move_class,
	data_confidence, truth, build) SELECT 'an-' || n, 'e', 'T', $1, $1, 'UNKNOWN', 'LOW', '{}', 'b' FROM generate_series(1, 12000) n`, old)
	watchtest.Exec(t, f.env.Store, `INSERT INTO tank.cards (event_id, version, kind, class, token_ids, body, analysis_ids, evidence,
	immediate, build, created_at) SELECT 'e', n, 'UPDATE', 'MAJOR', '{T}', '{}', ARRAY['an-' || n * 3, 'an-' || n * 3 + 1], '{}', false, 'b', $1
	FROM generate_series(1, 1500) n`, old)
	ctx, results := testkit.Context(t), make(chan error, 2)
	first := f.timer
	f.restart()
	for _, timer := range []*Timer{first, f.timer} {
		go func() { results <- timer.Tick(ctx, noon) }()
	}
	watchtest.Must(t, errors.Join(<-results, <-results))
	f.read("3000 3000 1500", `SELECT concat_ws(' ', (SELECT count(*) FROM tank.token_analyses),
	(SELECT count(*) FROM tank.token_analyses a JOIN tank.cards c ON a.analysis_id = ANY(c.analysis_ids)), (SELECT count(*) FROM tank.cards))`)
}

func TestTheClockMayStepOverAMinuteInBothDirections(t *testing.T) {
	first := noon.Add(afterMinute)
	c, j := newSteppedClock(first), &journal{}
	timer := only(t, c, j, j.step("s", time.Minute, nil))
	stop := start(t, timer)
	<-c.asked
	var want []time.Time
	for _, at := range []time.Duration{0, time.Hour, time.Hour - 5*time.Second, time.Hour - 2*time.Minute, time.Hour - time.Minute} {
		if at > 0 {
			c.next <- first.Add(at)
			<-c.asked
		}
		if at != time.Hour-5*time.Second {
			want = append(want, first.Add(at))
		}
		j.wait(t, "s", len(want))
		ended(t, timer, "s")
	}
	if got := j.seen("s"); !slices.EqualFunc(got, want, time.Time.Equal) {
		t.Fatalf("%v, want %v", got, want)
	}
	_ = stop()
}

func TestALockedEventDoesNotKeepTheWatchesAndCallsOfOthersFromTheirMinute(t *testing.T) {
	f := newFixture(t)
	f.timer.upkeep.settling = time.Second
	for _, id := range []string{"held", "z-free"} {
		watchtest.AddEvent(t, f.env.Store, id, noon.Add(-8*day))
		f.card(id, 1, noon.Add(-8*day), "SENT")
		f.call("call-"+id, id, "T", noon.Add(-8*day))
		watchtest.AddWatches(t, f.env.Store, dated(rows.WatchReview, "review-"+id, id, noon), dated(rows.WatchMilestone, "stone-"+id, id, noon))
	}
	watchtest.Must(t, f.env.Store.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		if _, err := eventsdb.Lock(ctx, tx, "held"); err != nil {
			return err
		}
		limited, cancel := context.WithTimeout(testkit.Context(t), 30*time.Second)
		defer cancel()
		if err := f.timer.Tick(limited, noon); err == nil {
			t.Error("rows that could not be settled are not reported")
		}
		return nil
	}))
	f.watches("review-held ARMED, review-z-free FIRED, stone-held ARMED, stone-z-free FIRED")
	f.messages("watch:review-z-free", "watch:stone-z-free", "call-expired:call-z-free")
	f.ok(noon.Add(time.Minute))
	f.watches("review-held FIRED, review-z-free FIRED, stone-held FIRED, stone-z-free FIRED")
}
