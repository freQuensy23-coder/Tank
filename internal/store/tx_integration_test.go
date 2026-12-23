//go:build integration

package store_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

var errRollback = errors.New("rollback")

func TestPort_nested_transaction_rollback_and_exact_filters(t *testing.T) {
	s, ctx := testkit.Postgres(t), testkit.Context(t)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		put(t, tx, model.Tokens, "a", record.Record{"token_id": "a", "symbol": "A", "null": nil})
		err := tx.InTx(ctx, func(_ context.Context, inner store.Tx) error {
			put(t, inner, model.Tokens, "b", record.Record{"token_id": "b"})
			return errRollback
		})
		if !errors.Is(err, errRollback) {
			t.Errorf("nested error %v", err)
		}
		get(t, tx, model.Tokens, "a")
		absent(t, tx, model.Tokens, "b")
		return nil
	})
	for _, check := range []struct {
		filter store.Filter
		want   int
	}{{store.Filter{"null": nil}, 1}, {store.Filter{"missing": nil}, 0}, {store.Filter{"symbol": "A"}, 1}, {nil, 1}} {
		found, err := s.List(ctx, model.Tokens, check.filter, 1000)
		must(t, err)
		if len(found) != check.want {
			t.Errorf("%v found %d", check.filter, len(found))
		}
	}
	err := s.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		must(t, tx.Delete(ctx, model.Tokens, "a"))
		return errRollback
	})
	if !errors.Is(err, errRollback) {
		t.Fatal(err)
	}
	get(t, s, model.Tokens, "a")
}

func TestAfterCommitRunsOnceTheOuterTransactionIsCommitted(t *testing.T) {
	s := testkit.Postgres(t)
	var order []string
	note := func(name string) func(context.Context) {
		return func(ctx context.Context) {
			idle(t, s)
			_, found, err := s.Find(ctx, model.Tokens, "a")
			must(t, err)
			if !found {
				t.Errorf("%s ran before the commit was visible", name)
			}
			order = append(order, name)
		}
	}
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		put(t, tx, model.Tokens, "a", record.Record{"token_id": "a"})
		tx.AfterCommit(note("first"))
		must(t, tx.InTx(ctx, func(ctx context.Context, inner store.Tx) error {
			inner.AfterCommit(note("second"))
			return inner.WithLock(ctx, "k", func(_ context.Context, locked store.Tx) error {
				locked.AfterCommit(note("third"))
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
			"find": func(ctx context.Context) error { _, _, err := first.Find(ctx, model.Tokens, "a"); return err },
			"list": func(ctx context.Context) error { _, err := first.List(ctx, model.Tokens, nil, 1); return err },
			"all":  func(ctx context.Context) error { _, err := gather(first.All(ctx, model.Tokens, nil, 1)); return err },
			"exec": func(ctx context.Context) error { _, err := first.Exec(ctx, "SELECT 1"); return err },
			"tx": func(ctx context.Context) error {
				return first.InTx(ctx, func(context.Context, store.Tx) error { return nil })
			},
			"lock": func(ctx context.Context) error {
				return first.WithLock(ctx, "k", func(context.Context, store.Tx) error { return nil })
			},
			"put": func(ctx context.Context) error {
				_, err := first.Put(ctx, model.Tokens, "a", record.Record{})
				return err
			},
			"other": func(ctx context.Context) error {
				return second.InTx(ctx, func(ctx context.Context, _ store.Tx) error { _, err := first.Exec(ctx, "SELECT 1"); return err })
			},
		}
		for name, call := range calls {
			if err := call(ctx); !errors.Is(err, store.ErrStoreInTx) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if err := first.Migrate(ctx); !errors.Is(err, store.ErrStoreInTx) {
			t.Errorf("migrate: %v", err)
		} else {
			refused(t, err, fault.RuntimeError, "Migrations require their own connection outside an application transaction")
		}
		put(t, tx, model.Tokens, "a", record.Record{"token_id": "a"})
		_, found, err := first.Find(store.Detached(ctx), model.Tokens, "a")
		if err != nil || found {
			t.Errorf("detached read found=%v err=%v", found, err)
		}
		_, _, err = second.Find(ctx, model.Tokens, "a")
		return err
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
			put(t, tx, model.Tokens, "a", record.Record{"token_id": "a"})
			panic("boom")
		})
	}()
	absent(t, s, model.Tokens, "a")
	idle(t, s)
}

func TestPort_pg_early_iterator_exit_releases_transaction(t *testing.T) {
	s := probe(t, 1)
	for doc, err := range s.All(testkit.Context(t), model.Tokens, nil, 1) {
		must(t, err)
		if doc["token_id"] != "one" {
			t.Fatal(doc)
		}
		break
	}
	idle(t, s)
	get(t, s, model.Tokens, "two")
}

func TestPort_pg_child_task_uses_own_connection_and_savepoints(t *testing.T) {
	s := probe(t, 4)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		exec(t, tx, "INSERT INTO reg.tokens VALUES ('parent-uncommitted','{}')")
		child := store.Detached(ctx)
		_, found, err := s.Find(child, model.Tokens, "parent-uncommitted")
		if err != nil || found {
			t.Errorf("found=%v err=%v", found, err)
		}
		must(t, s.InTx(child, func(ctx context.Context, own store.Tx) error {
			if own.Pgx().Conn() == tx.Pgx().Conn() {
				t.Error("the child shares the connection of its parent")
			}
			_, err := own.Exec(ctx, "INSERT INTO reg.tokens VALUES ('child-committed','{}')")
			return err
		}))
		_ = tx.InTx(ctx, func(ctx context.Context, inner store.Tx) error {
			_, err := inner.Exec(ctx, "INSERT INTO reg.tokens VALUES ('savepoint-rollback','{}')")
			must(t, err)
			return errRollback
		})
		absent(t, tx, model.Tokens, "savepoint-rollback")
		return nil
	})
	same(t, get(t, s, model.Tokens, "child-committed"), record.Record{})
}

func TestFailedStatementInASavepointLeavesTheParentUsable(t *testing.T) {
	s := testkit.Postgres(t)
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		err := tx.InTx(ctx, func(ctx context.Context, inner store.Tx) error {
			_, err := inner.Exec(ctx, "SELECT 1/0")
			return err
		})
		refused(t, err, "DataError", "division by zero")
		put(t, tx, model.Tokens, "a", record.Record{"token_id": "a"})
		return nil
	})
	get(t, s, model.Tokens, "a")
}

func TestPort_pg_cancel_active_query_keeps_connection_usable(t *testing.T) {
	s := probe(t, 1)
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
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	idle(t, s)
	if after := one[int32](t, s, "SELECT pg_backend_pid()"); uint32(after) != pid {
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
	get(t, s, model.Tokens, "one")
}

func TestPort_pg_repeated_cancel_during_transaction_exit(t *testing.T) {
	s := probe(t, 1)
	ctx, cancel := context.WithCancel(testkit.Context(t))
	defer cancel()
	err := s.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO reg.tokens VALUES ('cancelled','{}')")
		must(t, err)
		cancel()
		return ctx.Err()
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	idle(t, s)
	absent(t, s, model.Tokens, "cancelled")
}

func TestClosedStoreRefusesWork(t *testing.T) {
	s := testkit.Postgres(t)
	s.Close()
	s.Close()
	_, err := s.List(testkit.Context(t), model.Tokens, nil, 1)
	refused(t, err, fault.RuntimeError, "Repository.open() must be called first")
	if _, _, err := s.AcquireSessionLock(testkit.Context(t), "k"); !errors.Is(err, store.ErrNotOpen) {
		t.Fatal(err)
	}
}
