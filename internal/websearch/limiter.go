package websearch

import (
	"context"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const requestSpacing = 12 * time.Second

type Limiter struct {
	clock   clock.Clock
	slot    chan struct{}
	started bool
	last    time.Duration
}

func NewLimiter(c clock.Clock) (*Limiter, error) {
	if c == nil {
		return nil, fault.Config("The search limiter needs a clock")
	}
	return &Limiter{clock: c, slot: make(chan struct{}, 1)}, nil
}

func (l *Limiter) run(ctx context.Context, attempt func()) error {
	select {
	case l.slot <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-l.slot }()
	if err := ctx.Err(); err != nil {
		return err
	}
	for l.started {
		remaining := requestSpacing - (l.clock.Mono() - l.last)
		if remaining <= 0 {
			break
		}
		if err := l.clock.Sleep(ctx, remaining); err != nil {
			return err
		}
	}
	l.started, l.last = true, l.clock.Mono()
	attempt()
	return nil
}
