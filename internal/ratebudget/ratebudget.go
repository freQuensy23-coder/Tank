package ratebudget

import (
	"context"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/budget"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	ledgerMaxWait = 5 * time.Second
	yieldWait     = 50 * time.Millisecond
	settleTimeout = 10 * time.Second
)

type Bucket struct {
	Key      string
	Capacity float64
	Window   float64
}

func (b Bucket) Name() string { return budget.BucketName(b.Key, b.Window, b.Capacity) }

type Options struct {
	Weight   float64
	Priority int
	Host     string
}

type Budgets struct {
	ledger budget.Ledger
	clock  clock.Clock
	owner  string

	mu     sync.Mutex
	urgent map[string]int
}

func New(s *store.Store, c clock.Clock, owner string) *Budgets {
	return newBudgets(storeLedger{store: s}, c, owner)
}

func newBudgets(ledger budget.Ledger, c clock.Clock, owner string) *Budgets {
	return &Budgets{ledger: ledger, clock: c, owner: owner, urgent: map[string]int{}}
}

func (b *Budgets) Acquire(ctx context.Context, bucket Bucket, o Options) error {
	weight, err := chargedWeight(bucket, o)
	if err != nil {
		return err
	}
	name := bucket.Name()
	urgent := o.Priority < 0
	if urgent {
		b.addUrgent(name, 1)
		defer b.addUrgent(name, -1)
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !urgent && b.yielding(name) {
			if err := b.clock.Sleep(ctx, min(yieldWait, seconds(bucket.Window))); err != nil {
				return err
			}
			continue
		}
		wait, err := b.ledger.Acquire(ctx, name, bucket.Capacity, bucket.Window, weight, b.owner, o.Host)
		if err != nil || wait <= 0 {
			return err
		}
		if err := b.clock.Sleep(ctx, min(wait, ledgerMaxWait)); err != nil {
			return err
		}
	}
}

func (b *Budgets) TryAcquire(ctx context.Context, bucket Bucket, o Options) (wait time.Duration, err error) {
	weight, err := chargedWeight(bucket, o)
	if err != nil {
		return 0, err
	}
	return b.ledger.Acquire(ctx, bucket.Name(), bucket.Capacity, bucket.Window, weight, b.owner, o.Host)
}

func (b *Budgets) Block(ctx context.Context, host string, until time.Time, reason string) error {
	return b.ledger.Block(ctx, host, until, reason, b.owner)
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
	if bucket.Capacity <= 0 || weight <= 0 || weight > bucket.Capacity {
		return 0, fault.Value("Invalid configured request budget")
	}
	return weight, nil
}

func seconds(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }

type storeLedger struct{ store *store.Store }

func (l storeLedger) Acquire(ctx context.Context, bucket string, capacity, windowS, weight float64, owner, host string) (time.Duration, error) {
	var blockedHost *string
	if host != "" {
		blockedHost = &host
	}
	var wait float64
	err := l.call(ctx, func(ctx context.Context, conn queryer) error {
		return conn.QueryRow(ctx,
			"SELECT ops.request_budget_acquire($1::text,$2::float8::numeric,$3::float8,$4::float8::numeric,$5::text,$6::text)",
			bucket, capacity, windowS, weight, owner, blockedHost).Scan(&wait)
	})
	if err != nil {
		return 0, err
	}
	return seconds(wait), nil
}

func (l storeLedger) Block(ctx context.Context, host string, until time.Time, reason, owner string) error {
	return l.call(ctx, func(ctx context.Context, conn queryer) error {
		_, err := conn.Exec(ctx,
			"SELECT ops.request_budget_block($1::text,$2::timestamptz,$3::text,$4::text)", host, until, reason, owner)
		return err
	})
}

func (l storeLedger) call(ctx context.Context, run func(ctx context.Context, conn queryer) error) error {
	for attempt := 0; ; attempt++ {
		conn, err := l.store.Pool().Acquire(ctx)
		if err != nil {
			return err
		}
		err = settle(ctx, conn, run)
		broken := conn.Conn().IsClosed()
		conn.Release()
		if err == nil || !broken || attempt > 0 {
			return err
		}
	}
}

func settle(parent context.Context, conn queryer, run func(ctx context.Context, conn queryer) error) error {
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	defer cancel()
	stop := context.AfterFunc(parent, func() {
		grace, release := context.WithTimeout(ctx, settleTimeout)
		defer release()
		<-grace.Done()
		cancel()
	})
	defer stop()
	return run(ctx, conn)
}
