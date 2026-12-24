//go:build integration

package store_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestPort_event_lock_serializes_increment(t *testing.T) {
	s := probe(t, 16)
	var group sync.WaitGroup
	for range 10 {
		group.Go(func() {
			err := s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
				if err := store.AdvisoryLock(ctx, tx, "counter"); err != nil {
					return err
				}
				n, _, err := store.One[int64](ctx, tx, "SELECT coalesce((cursor->>'n')::bigint, 0) FROM tank.feeds", nil)
				if err != nil {
					return err
				}
				_, err = tx.Exec(ctx, "UPDATE tank.feeds SET cursor = jsonb_build_object('n', $1::bigint)", n+1)
				return err
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	feed := one[rows.Feed](t, s, "SELECT * FROM tank.feeds", nil)
	var cursor map[string]int
	must(t, json.Unmarshal(feed.Cursor, &cursor))
	if cursor["n"] != 10 {
		t.Fatalf("cursor %s", feed.Cursor)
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
	_, err = testkit.Admin(t, s).Exec(ctx, `SELECT pg_terminate_backend(l.pid) FROM pg_locks l JOIN pg_database d ON d.oid=l.database
		WHERE l.locktype='advisory' AND d.datname=current_database()`)
	must(t, err)
	select {
	case <-lock.Lost():
	case <-ctx.Done():
		t.Fatal("the loss was not reported")
	}
	must(t, lock.Release(ctx))
}
