//go:build integration

package store_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

var errRollback = errors.New("rollback")

func TestAFailedTransactionLeavesNothing(t *testing.T) {
	s := testkit.Postgres(t)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		exec(t, tx, addFeed, "a")
		err := tx.InTx(ctx, func(_ context.Context, inner store.Tx) error {
			exec(t, inner, addFeed, "b")
			return errRollback
		})
		if !errors.Is(err, errRollback) || feeds(t, tx) != "a" {
			t.Errorf("nested error %v, feeds %s", err, feeds(t, tx))
		}
		return nil
	})
	err := s.InTx(testkit.Context(t), func(_ context.Context, tx store.Tx) error {
		exec(t, tx, addFeed, "c")
		return errRollback
	})
	if !errors.Is(err, errRollback) || feeds(t, s) != "a" {
		t.Fatalf("error %v, feeds %s", err, feeds(t, s))
	}
}

func TestAfterCommitRunsOnceTheOuterTransactionIsCommitted(t *testing.T) {
	s := testkit.Postgres(t)
	var order []string
	note := func(name string) func(context.Context) {
		return func(ctx context.Context) {
			idle(t, s)
			names, err := store.Collect[string](ctx, s, "SELECT source_id FROM tank.feeds", nil)
			if err != nil || len(names) != 1 {
				t.Errorf("%s ran before the commit was visible: %v %v", name, names, err)
			}
			order = append(order, name)
		}
	}
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		exec(t, tx, addFeed, "a")
		tx.AfterCommit(note("first"))
		must(t, tx.InTx(ctx, func(ctx context.Context, inner store.Tx) error {
			inner.AfterCommit(note("second"))
			return inner.InTx(ctx, func(_ context.Context, deeper store.Tx) error {
				deeper.AfterCommit(note("third"))
				return nil
			})
		}))
		_ = tx.InTx(ctx, func(_ context.Context, inner store.Tx) error {
			inner.AfterCommit(note("rolled back"))
			return errRollback
		})
		tx.AfterCommit(note("fourth"))
		if len(order) != 0 {
			t.Error("a hook ran inside the transaction")
		}
		return nil
	})
	if !slices.Equal(order, []string{"first", "second", "third", "fourth"}) {
		t.Fatalf("order %v", order)
	}
	err := s.InTx(testkit.Context(t), func(_ context.Context, tx store.Tx) error {
		tx.AfterCommit(note("never"))
		return errRollback
	})
	if !errors.Is(err, errRollback) || len(order) != 4 {
		t.Fatalf("error %v, order %v", err, order)
	}
}

func TestAfterCommitDoesNotRunWhenTheCommitFails(t *testing.T) {
	s := testkit.Postgres(t)
	exec(t, s, "CREATE TABLE public.late (n int UNIQUE DEFERRABLE INITIALLY DEFERRED)")
	err := s.InTx(testkit.Context(t), func(_ context.Context, tx store.Tx) error {
		exec(t, tx, "INSERT INTO public.late VALUES (1),(1)")
		tx.AfterCommit(func(context.Context) { t.Error("the hook of a failed commit ran") })
		return nil
	})
	refused(t, err, "UniqueViolation", "late_n_key")
	idle(t, s)
}

func TestStoreRefusesItsOwnTransactionContext(t *testing.T) {
	first, second := testkit.Postgres(t), testkit.Postgres(t)
	inTx(t, first, func(ctx context.Context, tx store.Tx) error {
		calls := map[string]func(ctx context.Context) error{
			"query": func(ctx context.Context) error { _, err := first.Query(ctx, "SELECT 1"); return err },
			"exec":  func(ctx context.Context) error { _, err := first.Exec(ctx, "SELECT 1"); return err },
			"tx": func(ctx context.Context) error {
				return first.InTx(ctx, func(context.Context, store.Tx) error { return nil })
			},
			"session lock": func(ctx context.Context) error { _, _, err := first.AcquireSessionLock(ctx, "k"); return err },
			"version":      first.CheckVersion,
			"other": func(ctx context.Context) error {
				return second.InTx(ctx, func(ctx context.Context, _ store.Tx) error { _, err := first.Exec(ctx, "SELECT 1"); return err })
			},
		}
		for name, call := range calls {
			if err := call(ctx); !errors.Is(err, store.ErrStoreInTx) {
				t.Errorf("%s: %v", name, err)
			}
		}
		exec(t, tx, addFeed, "a")
		seen, err := store.Collect[string](store.Detached(ctx), first, "SELECT source_id FROM tank.feeds", nil)
		if err != nil || len(seen) != 0 {
			t.Errorf("detached read %v %v", seen, err)
		}
		return second.CheckVersion(ctx)
	})
}

func TestPanicRollsBackAndReleasesTheConnection(t *testing.T) {
	s := testkit.Postgres(t)
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic was swallowed")
			}
		}()
		_ = s.InTx(testkit.Context(t), func(_ context.Context, tx store.Tx) error {
			exec(t, tx, addFeed, "a")
			panic("boom")
		})
	}()
	if got := feeds(t, s); got != "" {
		t.Fatal(got)
	}
	idle(t, s)
}

func TestPort_pg_child_task_uses_own_connection_and_savepoints(t *testing.T) {
	s := probe(t, 4)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		exec(t, tx, addFeed, "parent")
		child := store.Detached(ctx)
		return s.InTx(child, func(ctx context.Context, own store.Tx) error {
			if own.Pgx().Conn() == tx.Pgx().Conn() {
				t.Error("the child shares the connection of its parent")
			}
			if got := feeds(t, own); got != "one" {
				t.Errorf("the child sees %s", got)
			}
			_, err := own.Exec(ctx, addFeed, "child")
			return err
		})
	})
	if got := feeds(t, s); got != "child,one,parent" {
		t.Fatal(got)
	}
}

func TestFailedStatementInASavepointLeavesTheParentUsable(t *testing.T) {
	s := testkit.Postgres(t)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		err := tx.InTx(ctx, func(ctx context.Context, inner store.Tx) error {
			_, err := inner.Exec(ctx, "SELECT 1/0")
			return err
		})
		refused(t, err, "DivisionByZero", "division by zero")
		exec(t, tx, addFeed, "a")
		return nil
	})
	if got := feeds(t, s); got != "a" {
		t.Fatal(got)
	}
}

func TestPort_pg_cancel_active_query_keeps_connection_usable(t *testing.T) {
	s, other := probe(t, 1), testkit.Postgres(t)
	ctx, cancel := context.WithCancel(testkit.Context(t))
	defer cancel()
	var pid uint32
	entered := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- s.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			pid = tx.Pgx().Conn().PgConn().PID()
			close(entered)
			_, err := tx.Exec(ctx, "SELECT pg_sleep(10)")
			return err
		})
	}()
	<-entered
	testkit.Eventually(t, 5*time.Second, func() bool {
		return one[int64](t, other, "SELECT count(*) FROM pg_stat_activity WHERE pid = @pid AND wait_event = 'PgSleep'",
			pgx.NamedArgs{"pid": int64(pid)}) == 1
	})
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	idle(t, s)
	if after := one[int32](t, s, "SELECT pg_backend_pid()", nil); uint32(after) != pid {
		t.Fatal("the cancelled query cost the connection")
	}
}

func TestPort_pg_cancel_during_enter_rolls_back_without_running_body(t *testing.T) {
	s := probe(t, 1)
	ctx, cancel := context.WithCancel(testkit.Context(t))
	cancel()
	err := s.InTx(ctx, func(context.Context, store.Tx) error {
		t.Error("the body ran")
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	idle(t, s)
	if got := feeds(t, s); got != "one" {
		t.Fatal(got)
	}
}

func TestPort_pg_repeated_cancel_during_transaction_exit(t *testing.T) {
	s := probe(t, 1)
	ctx, cancel := context.WithCancel(testkit.Context(t))
	defer cancel()
	err := s.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		_, err := tx.Exec(ctx, addFeed, "cancelled")
		must(t, err)
		cancel()
		return ctx.Err()
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	idle(t, s)
	if got := feeds(t, s); got != "one" {
		t.Fatal(got)
	}
}

func TestClosedStoreRefusesWork(t *testing.T) {
	s := testkit.Postgres(t)
	s.Close()
	s.Close()
	_, err := s.Exec(testkit.Context(t), "SELECT 1")
	refused(t, err, fault.RuntimeError, "Repository.open() must be called first")
	if _, _, err := s.AcquireSessionLock(testkit.Context(t), "k"); !errors.Is(err, store.ErrNotOpen) {
		t.Fatal(err)
	}
}
