//go:build integration

package eventsdb_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const patience = 20 * time.Second

func waiting(t *testing.T, s *store.Store, n int) {
	t.Helper()
	admin := testkit.Admin(t, s)
	testkit.Eventually(t, patience, func() bool {
		var blocked int
		must(t, admin.QueryRow(testkit.Context(t),
			"SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&blocked))
		return blocked == n
	})
}

func background(t *testing.T, s *store.Store, fn func(ctx context.Context, tx store.Tx) error) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	ctx := testkit.Context(t)
	go func() { done <- s.InTx(ctx, fn) }()
	return done
}

func TestAWriterWaitsForTheEventAndAPlainInsertDoesNot(t *testing.T) {
	t.Parallel()
	s := testkit.Postgres(t)
	addEvents(t, s, "EVT-1")
	addItem(t, s, "ITM-1")
	var writer <-chan error
	var seen string
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		locked, err := eventsdb.Lock(ctx, tx, "EVT-1")
		must(t, err)
		writer = background(t, s, func(ctx context.Context, tx store.Tx) error {
			mine, err := eventsdb.Lock(ctx, tx, "EVT-1")
			seen = mine["EVT-1"].Statement
			return err
		})
		waiting(t, s, 1)
		insert := background(t, s, func(ctx context.Context, tx store.Tx) error {
			if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '5s'"); err != nil {
				return err
			}
			return errors.Join(eventsdb.AddReading(ctx, tx, reading("OBS-1", "EVT-1", "ITM-1", at)),
				eventsdb.AddWatch(ctx, tx, dated(rows.WatchReview, "CND-1", "EVT-1", "q", at)),
				eventsdb.AddAnalysis(ctx, tx, analysis("MTA-1", "EVT-1", "AAVE", at, at)))
		})
		must(t, <-insert)
		changed := locked["EVT-1"]
		changed.Statement = "written by the first"
		return eventsdb.Save(ctx, tx, changed)
	})
	must(t, <-writer)
	expect(t, "the second writer reads", seen, "written by the first")
}

func TestLocksInOppositeOrderDoNotDeadlock(t *testing.T) {
	t.Parallel()
	s := testkit.Postgres(t)
	addEvents(t, s, "EVT-1", "EVT-2")
	var second <-chan error
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		if _, err := eventsdb.Lock(ctx, tx, "EVT-1"); err != nil {
			return err
		}
		second = background(t, s, func(ctx context.Context, tx store.Tx) error {
			_, err := eventsdb.Lock(ctx, tx, "EVT-2", "EVT-1")
			return err
		})
		waiting(t, s, 1)
		_, err := eventsdb.Lock(ctx, tx, "EVT-2")
		return err
	})
	must(t, <-second)
}

func TestLockSurvivorSeesAMergeItWaitedFor(t *testing.T) {
	t.Parallel()
	s := testkit.Postgres(t)
	addEvents(t, s, "EVT-1", "EVT-2")
	var writer <-chan error
	var survivor rows.Event
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		if _, err := eventsdb.Merge(ctx, tx, "EVT-1", "EVT-2"); err != nil {
			return err
		}
		writer = background(t, s, func(ctx context.Context, tx store.Tx) (err error) {
			survivor, err = eventsdb.LockSurvivor(ctx, tx, "EVT-2")
			return err
		})
		waiting(t, s, 1)
		return nil
	})
	must(t, <-writer)
	expect(t, "survivor", survivor.EventID, "EVT-1")
}

func TestLockSurvivorKeepsTheLockOrderAfterAMerge(t *testing.T) {
	t.Parallel()
	s := testkit.Postgres(t)
	addEvents(t, s, "EVT-1", "EVT-2")
	var both, survivor <-chan error
	attempts := make(chan string, 10)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		if _, err := eventsdb.Merge(ctx, tx, "EVT-1", "EVT-2"); err != nil {
			return err
		}
		both = background(t, s, func(ctx context.Context, tx store.Tx) error {
			attempts <- "both"
			if _, err := eventsdb.Lock(ctx, tx, "EVT-1"); err != nil {
				return err
			}
			_, err := eventsdb.Lock(ctx, tx, "EVT-2")
			return err
		})
		waiting(t, s, 1)
		survivor = background(t, s, func(ctx context.Context, tx store.Tx) error {
			attempts <- "survivor"
			_, err := eventsdb.LockSurvivor(ctx, tx, "EVT-2")
			return err
		})
		waiting(t, s, 2)
		return nil
	})
	must(t, <-both)
	must(t, <-survivor)
	expect(t, "transactions begun, with repeats after a deadlock", len(attempts), 2)
}

func TestCrossingMergesGiveOneMergeAndOneRefusal(t *testing.T) {
	t.Parallel()
	s := testkit.Postgres(t)
	for round := range 20 {
		a, b := fmt.Sprintf("EVT-A%d", round), fmt.Sprintf("EVT-B%d", round)
		addEvents(t, s, a, b)
		merge := func(survivor, absorbed string) <-chan error {
			return background(t, s, func(ctx context.Context, tx store.Tx) error {
				_, err := eventsdb.Merge(ctx, tx, survivor, absorbed)
				return err
			})
		}
		one, two := merge(a, b), merge(b, a)
		first, second := <-one, <-two
		if first == nil {
			first, second = second, first
		}
		if second != nil || !errors.Is(first, eventsdb.ErrMerged) {
			t.Fatalf("round %d: %v, %v", round, first, second)
		}
	}
	expect(t, "merged events", text(t, s, "SELECT count(*)::text FROM tank.events WHERE lifecycle = 'MERGED'"), "20")
}

func TestLoadReadsOneMoment(t *testing.T) {
	t.Parallel()
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	const rounds = 25
	addItem(t, s, "ITM-1")
	for i := range rounds {
		absorbed := fmt.Sprintf("EVT-B%d", i)
		addEvents(t, s, fmt.Sprintf("EVT-A%d", i), absorbed)
		addReadings(t, s, reading(fmt.Sprintf("OBS-%d", i), absorbed, "ITM-1", at))
	}
	for i := range rounds {
		absorbed := fmt.Sprintf("EVT-B%d", i)
		var readers sync.WaitGroup
		for range 4 {
			readers.Go(func() {
				for range 5 {
					snapshot, err := eventsdb.Load(ctx, s, absorbed)
					if err != nil || (snapshot.Event.MergedInto == nil) != (len(snapshot.Readings) == 1) {
						t.Errorf("%s %d readings, %v", snapshot.Event.Lifecycle, len(snapshot.Readings), err)
					}
				}
			})
		}
		mergeInto(t, s, fmt.Sprintf("EVT-A%d", i), absorbed)
		readers.Wait()
	}
}

func TestOneOfTwoCallsStartsAtOnce(t *testing.T) {
	t.Parallel()
	s := testkit.Postgres(t)
	addEvents(t, s, "EVT-1")
	addCard(t, s, card("EVT-1", 1, rows.CardFull, at), "SENT")
	var second <-chan error
	opened := true
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		first, err := eventsdb.OpenCall(ctx, tx, call("CAL-1", "EVT-1", "AAVE", 1, at))
		expect(t, "first call", first, true)
		second = background(t, s, func(ctx context.Context, tx store.Tx) (err error) {
			opened, err = eventsdb.OpenCall(ctx, tx, call("CAL-2", "EVT-1", "AAVE", 1, at))
			return err
		})
		waiting(t, s, 1)
		return err
	})
	must(t, <-second)
	expect(t, "second call", opened, false)
}

func TestAWatchFiresOrIsCancelledButNotBoth(t *testing.T) {
	t.Parallel()
	s := testkit.Postgres(t)
	addEvents(t, s, "EVT-1")
	addWatches(t, s, dated(rows.WatchReview, "CND-1", "EVT-1", "q", at))
	var disarm <-chan error
	var cancelled *rows.Watch
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		fired, err := eventsdb.Fire(ctx, tx, "CND-1", at)
		must(t, err)
		expect(t, "fired", fired.Status, rows.WatchFired)
		disarm = background(t, s, func(ctx context.Context, tx store.Tx) (err error) {
			cancelled, err = eventsdb.SetWatch(ctx, tx, "CND-1", []rows.WatchStatus{rows.WatchArmed}, rows.WatchCancelled, at)
			return err
		})
		waiting(t, s, 1)
		return nil
	})
	must(t, <-disarm)
	if cancelled != nil {
		t.Fatalf("%+v", cancelled)
	}
}
