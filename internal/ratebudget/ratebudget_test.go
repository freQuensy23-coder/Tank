package ratebudget

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/budget"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/golden"
)

var start = time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)

func memory() (*Budgets, *budget.MemoryLedger, *clock.Fake) {
	c := clock.NewFake(start)
	ledger := budget.NewMemoryLedger(c.Now)
	return newBudgets(ledger, c, "tank-core"), ledger, c
}

func TestParity_bucket_name(t *testing.T) {
	golden.Run(t, "testdata/golden/ratebudget.jsonl.gz", map[string]func(golden.Case) (any, error){
		"bucket_name": func(c golden.Case) (any, error) {
			var args []any
			if err := json.Unmarshal(c.Args, &args); err != nil {
				return nil, err
			}
			return Bucket{Key: args[0].(string), Capacity: args[1].(float64), Window: args[2].(float64)}.Name(), nil
		},
	}, golden.CompareOptions{})
}

func TestEtherscanBucketNamesAreShared(t *testing.T) {
	for want, bucket := range map[string]Bucket{
		"api.etherscan.io|3600.0|2083.3333333333335": {"api.etherscan.io", 50000.0 / 24, 3600},
		"api.etherscan.io|86400.0|50000.0":           {"api.etherscan.io", 50000, 86400},
	} {
		if bucket.Name() != want {
			t.Errorf("%s, want %s", bucket.Name(), want)
		}
	}
}

func TestPort_test_try_acquire_admits_within_the_window_and_never_waits(t *testing.T) {
	budgets, ledger, c := memory()
	bucket := Bucket{Key: "etherscan", Capacity: 3, Window: 3600}
	try := func(weight float64) time.Duration {
		t.Helper()
		wait, err := budgets.TryAcquire(context.Background(), bucket, Options{Weight: weight})
		if err != nil {
			t.Fatal(err)
		}
		return wait
	}
	if try(2) != 0 {
		t.Fatal("the first request was refused")
	}
	if wait := try(2); wait <= 3599*time.Second || wait > time.Hour {
		t.Fatalf("wait %v", wait)
	}
	if try(0) != 0 || ledger.Used(bucket.Name(), bucket.Window) != 3 {
		t.Fatal("an absent weight must count as one")
	}
	if !c.Now().Equal(start) {
		t.Fatal("TryAcquire waited")
	}
	for _, o := range []Options{{Weight: 4}, {Weight: -1}} {
		_, err := budgets.TryAcquire(context.Background(), bucket, o)
		if fault.KindOf(err) != "ValueError" || err.Error() != "Invalid configured request budget" {
			t.Fatalf("%+v: %v", o, err)
		}
	}
	if err := budgets.Acquire(context.Background(), Bucket{Key: "a", Window: 1}, Options{}); err == nil {
		t.Fatal("a bucket without capacity was accepted")
	}
}

func TestAcquireWaitsUntilTheWindowHasRoom(t *testing.T) {
	budgets, _, c := memory()
	bucket := Bucket{Key: "host", Capacity: 1, Window: 12}
	for range 2 {
		if err := budgets.Acquire(context.Background(), bucket, Options{}); err != nil {
			t.Fatal(err)
		}
	}
	if waited := c.Now().Sub(start); waited != 12*time.Second {
		t.Fatalf("waited %v", waited)
	}
}

func TestABlockedHostDelaysEveryBucketOfThatHost(t *testing.T) {
	budgets, _, c := memory()
	if err := budgets.Block(context.Background(), "e.org", start.Add(7*time.Second), "HTTP 429"); err != nil {
		t.Fatal(err)
	}
	bucket := Bucket{Key: "k", Capacity: 5, Window: 1}
	if err := budgets.Acquire(context.Background(), bucket, Options{Host: "other.org"}); err != nil || !c.Now().Equal(start) {
		t.Fatalf("%v at %v", err, c.Now())
	}
	if err := budgets.Acquire(context.Background(), bucket, Options{Host: "e.org"}); err != nil {
		t.Fatal(err)
	}
	if waited := c.Now().Sub(start); waited != 7*time.Second {
		t.Fatalf("waited %v", waited)
	}
}

type bubbleClock struct{ clock.Clock }

func (bubbleClock) Sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func TestPort_test_a_negative_priority_request_takes_a_full_budget_first(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		budgets := newBudgets(budget.NewMemoryLedger(time.Now), bubbleClock{}, "tank-core")
		bucket := Bucket{Key: "host", Capacity: 1, Window: 0.2}
		if err := budgets.Acquire(t.Context(), bucket, Options{}); err != nil {
			t.Fatal(err)
		}
		var (
			mu    sync.Mutex
			order []string
			all   sync.WaitGroup
		)
		request := func(name string, priority int) {
			all.Go(func() {
				if err := budgets.Acquire(t.Context(), bucket, Options{Priority: priority}); err != nil {
					t.Error(err)
				}
				mu.Lock()
				defer mu.Unlock()
				order = append(order, name)
			})
		}
		for range 3 {
			request("repair", 1)
		}
		time.Sleep(50 * time.Millisecond)
		request("ticker", -1)
		all.Wait()
		if len(order) != 4 || order[0] != "ticker" {
			t.Fatalf("%v", order)
		}
		if len(budgets.urgent) != 0 {
			t.Fatalf("%v", budgets.urgent)
		}
	})
}

func TestACancelledWaitEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		budgets := newBudgets(budget.NewMemoryLedger(time.Now), bubbleClock{}, "tank-core")
		bucket := Bucket{Key: "host", Capacity: 1, Window: 3600}
		if err := budgets.Acquire(t.Context(), bucket, Options{}); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := budgets.Acquire(ctx, bucket, Options{Priority: -1}); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		if len(budgets.urgent) != 0 {
			t.Fatal("a cancelled urgent request still holds the bucket")
		}
	})
}
