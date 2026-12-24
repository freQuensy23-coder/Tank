package ratebudget

import (
	"context"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/budget"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const (
	longestStep   = 5 * time.Second
	yieldStep     = 50 * time.Millisecond
	longestCharge = time.Minute
)

type Bucket struct {
	Key              string
	Capacity, Window float64
}

func (b Bucket) name() string { return budget.BucketName(b.Key, b.Window, b.Capacity) }

type Options struct {
	Weight   float64
	Priority int
	Host     string
}

type Budgets struct {
	clock  clock.Clock
	ledger *budget.MemoryLedger
	start  time.Time
	mono   time.Duration

	mu     sync.Mutex
	urgent map[string]int
}

func New(c clock.Clock) *Budgets {
	b := &Budgets{clock: c, start: c.Now(), mono: c.Mono(), urgent: map[string]int{}}
	b.ledger = budget.NewMemoryLedger(b.now)
	return b
}

func (b *Budgets) Acquire(ctx context.Context, bucket Bucket, o Options) error {
	if _, err := chargedWeight(bucket, o); err != nil {
		return err
	}
	name := bucket.name()
	urgent := o.Priority < 0
	if urgent {
		b.addUrgent(name, 1)
		defer b.addUrgent(name, -1)
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		wait := min(yieldStep, seconds(bucket.Window))
		if urgent || !b.yielding(name) {
			var err error
			if wait, err = b.TryAcquire(ctx, bucket, o); err != nil || wait <= 0 {
				return err
			}
		}
		if err := b.clock.Sleep(ctx, min(wait, longestStep)); err != nil {
			return err
		}
	}
}

func (b *Budgets) TryAcquire(ctx context.Context, bucket Bucket, o Options) (time.Duration, error) {
	weight, err := chargedWeight(bucket, o)
	if err != nil {
		return 0, err
	}
	if wait := b.spentBeforeStart(seconds(bucket.Window)); wait > 0 {
		return wait, nil
	}
	return b.ledger.Acquire(ctx, bucket.name(), bucket.Capacity, bucket.Window, weight, "", o.Host)
}

func (b *Budgets) Block(host string, until time.Time, _ string) {
	b.ledger.CloseHost(host, b.now().Add(until.Sub(b.clock.Now())))
}

func (b *Budgets) now() time.Time { return b.start.Add(b.clock.Mono() - b.mono) }

func (b *Budgets) spentBeforeStart(window time.Duration) time.Duration {
	if window > longestCharge {
		return 0
	}
	return window - (b.clock.Mono() - b.mono)
}

func (b *Budgets) addUrgent(name string, delta int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.urgent[name] += delta; b.urgent[name] <= 0 {
		delete(b.urgent, name)
	}
}

func (b *Budgets) yielding(name string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.urgent[name] > 0
}

func chargedWeight(bucket Bucket, o Options) (float64, error) {
	weight := o.Weight
	if weight == 0 {
		weight = 1
	}
	if fits := bucket.Capacity > 0 && weight > 0 && weight <= bucket.Capacity; !fits {
		return 0, fault.Value("Invalid configured request budget")
	}
	return weight, nil
}

func seconds(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }
