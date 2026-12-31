package dryrun

import (
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
)

type Clock struct {
	clock.Clock

	mu    sync.Mutex
	start time.Time
	from  time.Duration
}

func NewClock(real clock.Clock, start time.Time) *Clock {
	return &Clock{Clock: real, start: start, from: real.Mono()}
}

func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now()
}

func (c *Clock) now() time.Time {
	return c.start.Add(c.Mono() - c.from).UTC().Truncate(time.Microsecond)
}

func (c *Clock) Jump(to time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if to.After(c.now()) {
		c.start, c.from = to, c.Mono()
	}
}
