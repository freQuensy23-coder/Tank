package ratebudget_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/ratebudget"
)

var start = time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)

func running() (*ratebudget.Budgets, *clock.Fake) {
	c := clock.NewFake(start.Add(-time.Minute))
	b := ratebudget.New(c)
	c.Set(start)
	return b, c
}

func TestParity_try_acquire(t *testing.T) {
	golden.Run(t, "testdata/golden/window.jsonl.gz", map[string]func(golden.Case) (any, error){
		"admissions": func(c golden.Case) (any, error) {
			var capacity, window float64
			var requests [][2]float64
			if err := json.Unmarshal(c.Args, &[]any{&capacity, &window, &requests}); err != nil {
				return nil, err
			}
			b, fake := running()
			waits := []any{}
			for _, request := range requests {
				fake.Set(start.Add(time.Duration(request[0] * float64(time.Second))))
				wait, err := b.TryAcquire(t.Context(), ratebudget.Bucket{Key: "k", Capacity: capacity, Window: window},
					ratebudget.Options{Weight: request[1]})
				if err != nil {
					return nil, err
				}
				waits = append(waits, wait.Seconds())
			}
			return waits, nil
		},
	}, golden.CompareOptions{})
}

func TestTryAcquireNeverWaitsAndChargesOnlyWhatItAdmits(t *testing.T) {
	b, c := running()
	bucket := ratebudget.Bucket{Key: "etherscan", Capacity: 3, Window: 3600}
	try := func(weight float64) time.Duration {
		t.Helper()
		wait, err := b.TryAcquire(t.Context(), bucket, ratebudget.Options{Weight: weight})
		if err != nil {
			t.Fatal(err)
		}
		return wait
	}
	if try(2) != 0 || try(2) != time.Hour || try(0) != 0 || try(0) != time.Hour {
		t.Fatal("an absent weight must count as one and a refused request as nothing")
	}
	if !c.Now().Equal(start) {
		t.Fatal("TryAcquire waited")
	}
}

func TestInvalidBudgetsAreRefused(t *testing.T) {
	b, _ := running()
	for _, tc := range []struct {
		capacity, weight float64
	}{{3, 4}, {3, -1}, {0, 1}, {-1, 1}, {math.NaN(), 1}, {3, math.NaN()}} {
		bucket, o := ratebudget.Bucket{Key: "k", Capacity: tc.capacity, Window: 1}, ratebudget.Options{Weight: tc.weight}
		_, tried := b.TryAcquire(t.Context(), bucket, o)
		for _, err := range []error{tried, b.Acquire(t.Context(), bucket, o)} {
			if fault.KindOf(err) != "ValueError" || err.Error() != "Invalid configured request budget" {
				t.Errorf("%+v: %v", tc, err)
			}
		}
	}
}

func TestAcquireWaitsUntilTheWindowHasRoom(t *testing.T) {
	b, c := running()
	bucket := ratebudget.Bucket{Key: "host", Capacity: 1, Window: 12}
	for range 2 {
		if err := b.Acquire(t.Context(), bucket, ratebudget.Options{}); err != nil {
			t.Fatal(err)
		}
	}
	if waited := c.Now().Sub(start); waited != 12*time.Second {
		t.Fatalf("waited %v", waited)
	}
}

func TestOneWindowCountsAsSpentAtTheStart(t *testing.T) {
	for _, tc := range []struct{ window, wait float64 }{{1, 1}, {60, 60}, {61, 0}, {3600, 0}, {86400, 0}} {
		c := clock.NewFake(start)
		b := ratebudget.New(c)
		bucket := ratebudget.Bucket{Key: "k", Capacity: 5, Window: tc.window}
		wait, err := b.TryAcquire(t.Context(), bucket, ratebudget.Options{})
		if err != nil || wait.Seconds() != tc.wait {
			t.Errorf("window %v: %v %v", tc.window, wait, err)
		}
		if err := b.Acquire(t.Context(), bucket, ratebudget.Options{Weight: 4}); err != nil {
			t.Fatal(err)
		}
		if waited := c.Now().Sub(start).Seconds(); waited != tc.wait {
			t.Errorf("window %v: waited %v", tc.window, waited)
		}
	}
}

func TestABlockedHostDelaysEveryBucketOfThatHost(t *testing.T) {
	b, c := running()
	b.Block("e.org", start.Add(7*time.Second), "HTTP 429")
	b.Block("e.org", start.Add(3*time.Second), "HTTP 429")
	bucket := ratebudget.Bucket{Key: "k", Capacity: 5, Window: 1}
	if err := b.Acquire(t.Context(), bucket, ratebudget.Options{Host: "other.org"}); err != nil || !c.Now().Equal(start) {
		t.Fatalf("%v at %v", err, c.Now())
	}
	if err := b.Acquire(t.Context(), bucket, ratebudget.Options{Host: "e.org"}); err != nil {
		t.Fatal(err)
	}
	if waited := c.Now().Sub(start); waited != 7*time.Second {
		t.Fatalf("waited %v", waited)
	}
}

func TestARefusedRequestToABlockedHostIsNotCharged(t *testing.T) {
	b, _ := running()
	b.Block("e.org", start.Add(time.Hour), "HTTP 429")
	bucket := ratebudget.Bucket{Key: "k", Capacity: 1, Window: 1}
	if wait, err := b.TryAcquire(t.Context(), bucket, ratebudget.Options{Host: "e.org"}); err != nil || wait != time.Hour {
		t.Fatalf("%v %v", wait, err)
	}
	if wait, err := b.TryAcquire(t.Context(), bucket, ratebudget.Options{}); err != nil || wait != 0 {
		t.Fatalf("%v %v", wait, err)
	}
}

type steppedClock struct {
	*clock.Fake
	step time.Duration
}

func (c steppedClock) Now() time.Time { return c.Fake.Now().Add(c.step) }

func TestAStepOfTheWallClockDoesNotMoveTheWindow(t *testing.T) {
	c := &steppedClock{Fake: clock.NewFake(start)}
	b := ratebudget.New(c)
	c.Advance(time.Hour)
	bucket := ratebudget.Bucket{Key: "k", Capacity: 1, Window: 60}
	if wait, err := b.TryAcquire(t.Context(), bucket, ratebudget.Options{}); wait != 0 || err != nil {
		t.Fatal(wait, err)
	}
	c.step = -time.Hour
	c.Advance(20 * time.Second)
	if wait, err := b.TryAcquire(t.Context(), bucket, ratebudget.Options{}); wait != 40*time.Second || err != nil {
		t.Fatal(wait, err)
	}
	b.Block("e.org", c.Now().Add(5*time.Second), "HTTP 429")
	other := ratebudget.Bucket{Key: "other", Capacity: 1, Window: 60}
	if wait, err := b.TryAcquire(t.Context(), other, ratebudget.Options{Host: "e.org"}); wait != 5*time.Second || err != nil {
		t.Fatal(wait, err)
	}
}

func bubble(t *testing.T, test func(t *testing.T, b *ratebudget.Budgets)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		b := ratebudget.New(clock.System{})
		time.Sleep(time.Minute)
		test(t, b)
	})
}

func TestPort_test_a_negative_priority_request_takes_a_full_budget_first(t *testing.T) {
	bubble(t, func(t *testing.T, b *ratebudget.Budgets) {
		bucket := ratebudget.Bucket{Key: "host", Capacity: 1, Window: 0.2}
		if err := b.Acquire(t.Context(), bucket, ratebudget.Options{}); err != nil {
			t.Fatal(err)
		}
		var (
			mu    sync.Mutex
			order []string
			all   sync.WaitGroup
		)
		request := func(name string, priority int) {
			all.Go(func() {
				if err := b.Acquire(t.Context(), bucket, ratebudget.Options{Priority: priority}); err != nil {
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
	})
}

func TestPort_test_shared_weight_budget_large_waiter_does_not_block_fitting_baseline(t *testing.T) {
	bubble(t, func(t *testing.T, b *ratebudget.Budgets) {
		bucket := ratebudget.Bucket{Key: "binance.spot", Capacity: 100, Window: 60}
		begin := time.Now()
		if err := b.Acquire(t.Context(), bucket, ratebudget.Options{Weight: 98}); err != nil {
			t.Fatal(err)
		}
		large := make(chan error, 1)
		go func() { large <- b.Acquire(t.Context(), bucket, ratebudget.Options{Weight: 50}) }()
		synctest.Wait()
		if err := b.Acquire(t.Context(), bucket, ratebudget.Options{Weight: 2}); err != nil || !time.Now().Equal(begin) {
			t.Fatalf("%v after %v", err, time.Since(begin))
		}
		if err := <-large; err != nil || time.Since(begin) != time.Minute {
			t.Fatalf("%v after %v", err, time.Since(begin))
		}
	})
}

func TestACancelledWaitEndsAndFreesTheBucket(t *testing.T) {
	bubble(t, func(t *testing.T, b *ratebudget.Budgets) {
		bucket := ratebudget.Bucket{Key: "host", Capacity: 1, Window: 10}
		if err := b.Acquire(t.Context(), bucket, ratebudget.Options{}); err != nil {
			t.Fatal(err)
		}
		begin := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := b.Acquire(ctx, bucket, ratebudget.Options{Priority: -1}); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		if err := b.Acquire(t.Context(), bucket, ratebudget.Options{}); err != nil || time.Since(begin) != 10*time.Second {
			t.Fatalf("%v after %v", err, time.Since(begin))
		}
	})
}

func TestConcurrentCallersNeverExceedOneBudget(t *testing.T) {
	b, _ := running()
	bucket := ratebudget.Bucket{Key: "host", Capacity: 7, Window: 3600}
	var admitted atomic.Int64
	var all sync.WaitGroup
	for range 40 {
		all.Go(func() {
			wait, err := b.TryAcquire(t.Context(), bucket, ratebudget.Options{})
			switch {
			case err != nil:
				t.Error(err)
			case wait == 0:
				admitted.Add(1)
			}
		})
	}
	all.Wait()
	if admitted.Load() != 7 {
		t.Fatalf("%d requests were admitted", admitted.Load())
	}
}

type recordingClock struct {
	*clock.Fake
	slept []time.Duration
}

func (c *recordingClock) Sleep(ctx context.Context, d time.Duration) error {
	c.slept = append(c.slept, d)
	return c.Fake.Sleep(ctx, d)
}

func TestALongWaitAsksAgainEveryFiveSeconds(t *testing.T) {
	c := &recordingClock{Fake: clock.NewFake(start)}
	b := ratebudget.New(c)
	if err := b.Acquire(t.Context(), ratebudget.Bucket{Key: "k", Capacity: 1, Window: 12}, ratebudget.Options{}); err != nil {
		t.Fatal(err)
	}
	if want := []time.Duration{5 * time.Second, 5 * time.Second, 2 * time.Second}; !slices.Equal(c.slept, want) {
		t.Fatalf("%v", c.slept)
	}
}
