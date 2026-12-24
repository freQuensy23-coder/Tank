package ratebudget

import (
	"context"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
)

type Bucket struct {
	Key              string
	Capacity, Window float64
}
type Options struct {
	Weight   float64
	Priority int
	Host     string
}
type Budgets struct{}

func New(c clock.Clock) *Budgets { panic("not implemented") }
func (b *Budgets) Acquire(ctx context.Context, bucket Bucket, o Options) error {
	panic("not implemented")
}
func (b *Budgets) TryAcquire(ctx context.Context, bucket Bucket, o Options) (time.Duration, error) {
	panic("not implemented")
}
func (b *Budgets) Block(host string, until time.Time, reason string) { panic("not implemented") }
