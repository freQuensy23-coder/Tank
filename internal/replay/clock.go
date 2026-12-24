package replay

import (
	"context"
	"encoding/binary"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
)

type Clock struct {
	real   clock.Clock
	cutoff time.Time

	mu      sync.Mutex
	current time.Time
}

var _ clock.Clock = (*Clock)(nil)

func NewClock(start, cutoff time.Time, real clock.Clock) (*Clock, error) {
	if start.After(cutoff) {
		return nil, refuse("clock starts after cutoff")
	}
	return &Clock{real: real, cutoff: cutoff, current: start}, nil
}

func (c *Clock) Advance(to time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if to.Before(c.current) || to.After(c.cutoff) {
		return refuse("clock must advance monotonically within cutoff")
	}
	c.current = to
	return nil
}

func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.current.UTC().Truncate(time.Microsecond)
}

func (c *Clock) Mono() time.Duration { return c.real.Mono() }

func (c *Clock) Sleep(ctx context.Context, d time.Duration) error { return c.real.Sleep(ctx, d) }

func (c *Clock) Jitter(low, high time.Duration) time.Duration { return c.real.Jitter(low, high) }

type ids struct {
	clock clock.Clock

	mu sync.Mutex
	n  uint64
}

func (g *ids) NewID(prefix string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.n++
	var entropy [10]byte
	binary.BigEndian.PutUint64(entropy[2:], g.n)
	id, err := clock.NewIDAt(prefix, g.clock.Now(), entropy)
	if err != nil {
		panic(err)
	}
	return id
}
