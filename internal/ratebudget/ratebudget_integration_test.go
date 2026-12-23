//go:build integration

package ratebudget_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/ratebudget"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestConcurrentOwnersNeverExceedOneBudget(t *testing.T) {
	s := testkit.Postgres(t)
	owners := []*ratebudget.Budgets{
		ratebudget.New(s, clock.System{}, "tank-core"),
		ratebudget.New(s, clock.System{}, "tank-capture"),
	}
	bucket := ratebudget.Bucket{Key: "host", Capacity: 7, Window: 3600}
	var admitted atomic.Int64
	var all sync.WaitGroup
	for i := range 40 {
		all.Go(func() {
			wait, err := owners[i%2].TryAcquire(t.Context(), bucket, ratebudget.Options{})
			switch {
			case err != nil:
				t.Error(err)
			case wait == 0:
				admitted.Add(1)
			case wait > time.Hour:
				t.Errorf("wait %v", wait)
			}
		})
	}
	all.Wait()
	if admitted.Load() != 7 {
		t.Fatalf("%d requests were admitted", admitted.Load())
	}
	var rows int
	var weight float64
	err := s.Pool().QueryRow(t.Context(), "SELECT count(*), sum(weight)::float8 FROM ops.request_budget_ledger WHERE bucket = $1",
		"host|3600.0|7.0").Scan(&rows, &weight)
	if err != nil || rows != 7 || weight != 7 {
		t.Fatalf("%d rows of weight %v: %v", rows, weight, err)
	}
}

func TestBlocksOnlyMoveForward(t *testing.T) {
	s := testkit.Postgres(t)
	budgets := ratebudget.New(s, clock.System{}, "tank-core")
	now := clock.System{}.Now()
	for _, until := range []time.Time{now.Add(time.Hour), now.Add(time.Minute)} {
		if err := budgets.Block(t.Context(), "e.org", until, "HTTP 429"); err != nil {
			t.Fatal(err)
		}
	}
	bucket := ratebudget.Bucket{Key: "k", Capacity: 1, Window: 1}
	wait, err := budgets.TryAcquire(t.Context(), bucket, ratebudget.Options{Host: "e.org"})
	if err != nil || wait < 59*time.Minute {
		t.Fatalf("%v %v", wait, err)
	}
	if wait, err := budgets.TryAcquire(t.Context(), bucket, ratebudget.Options{}); err != nil || wait != 0 {
		t.Fatalf("a refused request was charged: %v %v", wait, err)
	}
}

func TestAChargeInsideATransactionIsIndependentOfIt(t *testing.T) {
	s := testkit.Postgres(t)
	budgets := ratebudget.New(s, clock.System{}, "tank-core")
	bucket := ratebudget.Bucket{Key: "k", Capacity: 1, Window: 3600}
	undo := errors.New("undo")
	err := s.InTx(t.Context(), func(ctx context.Context, _ store.Tx) error {
		if err := budgets.Acquire(ctx, bucket, ratebudget.Options{}); err != nil {
			return err
		}
		return undo
	})
	if !errors.Is(err, undo) {
		t.Fatal(err)
	}
	if wait, err := budgets.TryAcquire(t.Context(), bucket, ratebudget.Options{}); err != nil || wait == 0 {
		t.Fatalf("the charge was rolled back: %v %v", wait, err)
	}
}
