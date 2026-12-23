package ratebudget

import (
	"context"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type Bucket struct {
	Key      string
	Capacity float64
	Window   float64
}

func (b Bucket) Name() string

type Options struct {
	Weight   float64
	Priority int
	Host     string
}

type Budgets struct{ owner string }

func New(s *store.Store, c clock.Clock, owner string) *Budgets
func (b *Budgets) Acquire(ctx context.Context, bucket Bucket, o Options) error
func (b *Budgets) TryAcquire(ctx context.Context, bucket Bucket, o Options) (wait time.Duration, err error)
func (b *Budgets) Block(ctx context.Context, host string, until time.Time, reason string) error
