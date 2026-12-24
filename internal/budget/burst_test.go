package budget

import (
	"context"
	"math/rand/v2"
	"net/http"
	"sort"
	"sync"
	"testing"
	"time"
)

func TestNoWindowOfABurstIsOverItsBudget(t *testing.T) {
	var mu sync.Mutex
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	ledger := NewMemoryLedger(clock)
	const capacity, window = 10.0, 2.0
	type grant struct {
		at     time.Time
		weight float64
	}
	var granted []grant
	waiting := make([]float64, 300)
	for i := range waiting {
		waiting[i] = float64(1 + rand.IntN(4))
	}
	for len(waiting) > 0 {
		var again []float64
		next := time.Hour
		for _, weight := range waiting {
			wait, err := ledger.Acquire(context.Background(), "b", capacity, window, weight, "test", "host")
			if err != nil {
				t.Fatal(err)
			}
			if wait <= 0 {
				granted = append(granted, grant{now, weight})
				continue
			}
			again, next = append(again, weight), min(next, wait)
		}
		waiting = again
		mu.Lock()
		now = now.Add(next + time.Duration(rand.IntN(50))*time.Millisecond)
		mu.Unlock()
	}
	if len(granted) != 300 {
		t.Fatalf("%d of 300 admitted", len(granted))
	}
	sort.SliceStable(granted, func(i, j int) bool { return granted[i].at.Before(granted[j].at) })
	for i := range granted {
		used := 0.0
		for _, g := range granted[i:] {
			if g.at.Before(granted[i].at.Add(seconds(window))) {
				used += g.weight
			}
		}
		if used > capacity {
			t.Fatalf("%v spent in the window from %v", used, granted[i].at)
		}
	}
}

func TestAStrangeRetryAfterStillClosesTheHost(t *testing.T) {
	for _, value := range []string{"NaN", "Inf", "-Inf", "1e300", "-5", "0", "soon", "Thu, 24 Dec 2026 12:00:00 GMT"} {
		for _, status := range []int{http.StatusTooManyRequests, http.StatusTeapot} {
			ledger := NewMemoryLedger(nil)
			g := NewGate(ledger, "test")
			_, _ = g.Observe(context.Background(), "host", status, http.Header{"Retry-After": {value}})
			wait, err := ledger.Acquire(context.Background(), "b", 1, 1, 1, "test", "host")
			if err != nil || wait < 900*time.Millisecond || wait > 367*24*time.Hour {
				t.Errorf("%d with Retry-After %s: wait %v, %v", status, value, wait, err)
			}
		}
	}
}
