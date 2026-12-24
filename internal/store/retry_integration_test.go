//go:build integration

package store_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func raise(code string) string {
	return "DO $$ BEGIN RAISE EXCEPTION 'conflict' USING ERRCODE = '" + code + "'; END $$"
}

func TestAConflictRepeatsTheTransactionAtMostThreeTimes(t *testing.T) {
	for _, c := range []struct {
		code      string
		conflicts int
		runs      int
		kind      fault.Kind
	}{
		{"40001", 1, 2, ""}, {"40P01", 3, 4, ""},
		{"40001", 9, 4, "SerializationFailure"}, {"40P01", 9, 4, "DeadlockDetected"},
		{"55P03", 9, 1, "LockNotAvailable"}, {"40003", 9, 1, "StatementCompletionUnknown"},
	} {
		t.Run(fmt.Sprintf("%s-%d", c.code, c.conflicts), func(t *testing.T) {
			s := testkit.Postgres(t)
			runs, hooks := 0, 0
			err := s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
				runs++
				tx.AfterCommit(func(context.Context) { hooks++ })
				exec(t, tx, addFeed, "a")
				if runs > c.conflicts {
					return nil
				}
				return tx.InTx(ctx, func(ctx context.Context, inner store.Tx) error {
					_, err := inner.Exec(ctx, raise(c.code))
					return fmt.Errorf("step: %w", err)
				})
			})
			if runs != c.runs {
				t.Fatalf("%d runs, want %d", runs, c.runs)
			}
			if c.kind == "" {
				if err != nil || hooks != 1 || feeds(t, s) != "a" {
					t.Fatalf("error %v, %d hooks, feeds %s", err, hooks, feeds(t, s))
				}
				return
			}
			refused(t, err, c.kind, "conflict")
			if hooks != 0 || feeds(t, s) != "" {
				t.Fatalf("%d hooks, feeds %s", hooks, feeds(t, s))
			}
			idle(t, s)
		})
	}
}

func TestAConflictAtTheCommitRepeatsTheTransaction(t *testing.T) {
	s := testkit.Postgres(t)
	exec(t, s, `CREATE SEQUENCE public.tries;
CREATE TABLE public.late (n int);
CREATE FUNCTION public.collide() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
  IF nextval('public.tries') < 3 THEN RAISE EXCEPTION 'late conflict' USING ERRCODE = '40001'; END IF;
  RETURN NULL; END $$;
CREATE CONSTRAINT TRIGGER late_check AFTER INSERT ON public.late DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION public.collide()`)
	runs, hooks := 0, 0
	inTx(t, s, func(_ context.Context, tx store.Tx) error {
		runs++
		tx.AfterCommit(func(context.Context) { hooks++ })
		exec(t, tx, "INSERT INTO public.late VALUES (1)")
		return nil
	})
	if stored := one[int64](t, s, "SELECT count(*) FROM public.late", nil); runs != 3 || hooks != 1 || stored != 1 {
		t.Fatalf("%d runs, %d hooks, %d rows", runs, hooks, stored)
	}
}

func TestACancelledTransactionIsNotRepeated(t *testing.T) {
	s := testkit.Postgres(t)
	ctx, cancel := context.WithCancel(testkit.Context(t))
	defer cancel()
	runs := 0
	err := s.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		runs++
		_, err := tx.Exec(ctx, raise("40001"))
		cancel()
		return err
	})
	refused(t, err, "SerializationFailure", "conflict")
	if runs != 1 {
		t.Fatalf("%d runs", runs)
	}
}

func TestCrossingLocksAreSettledByARepeat(t *testing.T) {
	s := probe(t, 4)
	exec(t, s, addFeed, "two")
	var met sync.WaitGroup
	met.Add(2)
	var runs atomic.Int32
	var group sync.WaitGroup
	for _, order := range [][2]string{{"one", "two"}, {"two", "one"}} {
		group.Go(func() {
			first := true
			err := s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
				runs.Add(1)
				for i, name := range order {
					if _, err := store.Affected(ctx, tx, "UPDATE tank.feeds SET recent_reads = recent_reads || true WHERE source_id = @name", pgx.NamedArgs{"name": name}); err != nil {
						return err
					}
					if i == 0 && first {
						first = false
						met.Done()
						met.Wait()
					}
				}
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	if total := one[int64](t, s, "SELECT sum(cardinality(recent_reads)) FROM tank.feeds", nil); total != 4 || runs.Load() != 3 {
		t.Fatalf("%d changes after %d runs", total, runs.Load())
	}
}

func TestAStaleSnapshotIsReadAgain(t *testing.T) {
	s := probe(t, 4)
	runs := 0
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		runs++
		exec(t, tx, "SET TRANSACTION ISOLATION LEVEL REPEATABLE READ")
		if feeds(t, tx); runs == 1 {
			exec(t, s, "UPDATE tank.feeds SET last_error = 'x'")
		}
		_, err := tx.Exec(ctx, "UPDATE tank.feeds SET last_error = last_error || 'y'")
		return err
	})
	if got := one[string](t, s, "SELECT last_error FROM tank.feeds", nil); got != "xy" || runs != 2 {
		t.Fatalf("%s after %d runs", got, runs)
	}
}

func TestASwallowedFailureCannotCommit(t *testing.T) {
	s := testkit.Postgres(t)
	err := s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		exec(t, tx, addFeed, "a")
		_, _ = tx.Exec(ctx, "SELECT 1/0")
		return nil
	})
	if !errors.Is(err, pgx.ErrTxCommitRollback) || feeds(t, s) != "" {
		t.Fatalf("error %v, feeds %s", err, feeds(t, s))
	}
	idle(t, s)
}
