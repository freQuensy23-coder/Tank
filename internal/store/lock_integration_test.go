//go:build integration

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func hold(t *testing.T, s *store.Store, key string) (release func()) {
	t.Helper()
	held, free := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- s.WithLock(testkit.Context(t), key, func(context.Context, store.Tx) error {
			close(held)
			<-free
			return nil
		})
	}()
	select {
	case <-held:
	case err := <-done:
		t.Fatalf("the lock was not taken: %v", err)
	}
	var once sync.Once
	release = func() {
		once.Do(func() {
			close(free)
			if err := <-done; err != nil {
				t.Errorf("the holder failed: %v", err)
			}
		})
	}
	t.Cleanup(release)
	return release
}

func TestPort_event_lock_serializes_increment(t *testing.T) {
	s := testkit.Postgres(t)
	put(t, s, model.Events, "event", record.Record{"event_id": "event", "counter": 0})
	var group sync.WaitGroup
	for range 10 {
		group.Go(func() {
			err := s.WithLock(testkit.Context(t), "event:event", func(ctx context.Context, tx store.Tx) error {
				row, err := tx.Get(ctx, model.Events, "event")
				if err != nil {
					return err
				}
				count, _ := record.Int(row, "counter")
				row["counter"] = count + 1
				_, err = tx.Put(ctx, model.Events, "event", row)
				return err
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	same(t, get(t, s, model.Events, "event")["counter"], json.Number("10"))
}

func TestPort_lock_waiters_do_not_drain_the_pool(t *testing.T) {
	s := testkit.Postgres(t)
	release := hold(t, s, "contended")
	var mu sync.Mutex
	var order []int
	var group sync.WaitGroup
	for n := range 40 {
		group.Go(func() {
			err := s.WithLock(testkit.Context(t), "contended", func(context.Context, store.Tx) error {
				mu.Lock()
				defer mu.Unlock()
				order = append(order, n)
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	before := s.Pool().Stat().AcquireCount()
	testkit.Eventually(t, 10*time.Second, func() bool { return s.Pool().Stat().AcquireCount() >= before+80 })
	absent(t, s, model.Tokens, "absent")
	mu.Lock()
	early := len(order)
	mu.Unlock()
	release()
	group.Wait()
	slices.Sort(order)
	if early != 0 || len(order) != 40 || order[39] != 39 {
		t.Fatalf("early %d, order %v", early, order)
	}
}

func TestLockWaitGivesUpAndTakesAFreeLock(t *testing.T) {
	s := testkit.Postgres(t)
	ctx := testkit.Context(t)
	never := func(context.Context, store.Tx) error {
		t.Error("the body ran without the lock")
		return nil
	}
	release := hold(t, s, "busy")
	for _, wait := range []time.Duration{0, 120 * time.Millisecond} {
		if err := s.WithLockWait(ctx, "busy", wait, never); !errors.Is(err, store.ErrLockTimeout) {
			t.Errorf("store wait %v: %v", wait, err)
		}
		inTx(t, s, func(ctx context.Context, tx store.Tx) error {
			err := tx.WithLockWait(ctx, "busy", wait, never)
			if !errors.Is(err, store.ErrLockTimeout) {
				t.Errorf("tx wait %v: %v", wait, err)
			}
			refused(t, err, fault.TimeoutError, "")
			if limit := one[string](t, tx, "SELECT current_setting('lock_timeout')"); limit != "0" {
				t.Errorf("lock_timeout stayed at %s", limit)
			}
			return nil
		})
	}
	release()
	for _, wait := range []time.Duration{0, time.Second} {
		ran := 0
		body := func(_ context.Context, tx store.Tx) error {
			ran++
			if limit := one[string](t, tx, "SELECT current_setting('lock_timeout')"); limit != "0" {
				t.Errorf("lock_timeout is %s inside the lock", limit)
			}
			return nil
		}
		must(t, s.WithLockWait(ctx, "busy", wait, body))
		inTx(t, s, func(ctx context.Context, tx store.Tx) error { return tx.WithLockWait(ctx, "busy", wait, body) })
		if ran != 2 {
			t.Fatalf("ran %d times", ran)
		}
	}
	idle(t, s)
}

func TestErrorOfALockedBodyIsReturnedOnceAndFreesTheLock(t *testing.T) {
	s := testkit.Postgres(t)
	calls := 0
	err := s.WithLock(testkit.Context(t), "k", func(context.Context, store.Tx) error {
		calls++
		return store.ErrLockTimeout
	})
	if !errors.Is(err, store.ErrLockTimeout) || calls != 1 {
		t.Fatalf("error %v after %d calls", err, calls)
	}
	must(t, s.WithLockWait(testkit.Context(t), "k", 0, func(context.Context, store.Tx) error { return nil }))
}

func TestPort_pg_repeated_cancel_nested_advisory_wait_keeps_parent_lock(t *testing.T) {
	s := probe(t, 4)
	hold(t, s, "parent-owned-lock")
	ctx, cancel := context.WithCancel(testkit.Context(t))
	defer cancel()
	inTx(t, s, func(own context.Context, tx store.Tx) error {
		must(t, tx.WithLock(own, "own-lock", func(context.Context, store.Tx) error { return nil }))
		waiting := one[int32](t, tx, "SELECT pg_backend_pid()")
		done := make(chan error, 1)
		go func() {
			done <- tx.WithLock(ctx, "parent-owned-lock", func(context.Context, store.Tx) error {
				t.Error("the body ran without the lock")
				return nil
			})
		}()
		outside := testkit.Context(t)
		testkit.Eventually(t, 5*time.Second, func() bool {
			var blocked bool
			err := s.Pool().QueryRow(outside, "SELECT EXISTS (SELECT 1 FROM pg_locks WHERE pid=$1 AND NOT granted)", waiting).Scan(&blocked)
			return err == nil && blocked
		})
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("error %v", err)
		}
		get(t, tx, model.Tokens, "one")
		var free bool
		must(t, s.Pool().QueryRow(outside, "SELECT pg_try_advisory_xact_lock($1)", store.LockID("own-lock")).Scan(&free))
		if free {
			t.Error("the parent lost its own lock")
		}
		return nil
	})
}

func TestCancelledStoreWaiterStops(t *testing.T) {
	s := testkit.Postgres(t)
	hold(t, s, "k")
	ctx, cancel := context.WithTimeout(testkit.Context(t), 150*time.Millisecond)
	defer cancel()
	err := s.WithLock(ctx, "k", func(context.Context, store.Tx) error { return nil })
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestSessionLockExcludesOthersUntilReleased(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	lock, ok, err := s.AcquireSessionLock(ctx, "generation")
	must(t, err)
	if !ok {
		t.Fatal("a free lock was refused")
	}
	idle(t, s)
	if _, again, err := s.AcquireSessionLock(ctx, "generation"); err != nil || again {
		t.Fatalf("second owner ok=%v err=%v", again, err)
	}
	if err := s.WithLockWait(ctx, "generation", 0, func(context.Context, store.Tx) error { return nil }); !errors.Is(err, store.ErrLockTimeout) {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	must(t, lock.Release(cancelled))
	must(t, lock.Release(ctx))
	select {
	case <-lock.Lost():
		t.Fatal("a released lock was reported as lost")
	default:
	}
	next, ok, err := s.AcquireSessionLock(ctx, "generation")
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	must(t, next.Release(ctx))
}

func TestSessionLockReportsTheLossOfItsConnection(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	lock, ok, err := s.AcquireSessionLock(ctx, "generation")
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	exec(t, s, `SELECT pg_terminate_backend(l.pid) FROM pg_locks l JOIN pg_database d ON d.oid=l.database
		WHERE l.locktype='advisory' AND d.datname=current_database()`)
	select {
	case <-lock.Lost():
	case <-ctx.Done():
		t.Fatal("the loss was not reported")
	}
	must(t, lock.Release(ctx))
}
