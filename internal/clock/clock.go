package clock

import (
	"context"
	"math/rand/v2"
	"time"
)

type Clock interface {
	Now() time.Time
	Mono() time.Duration
	Sleep(ctx context.Context, d time.Duration) error
	Jitter(low, high time.Duration) time.Duration
}

type IDGen interface {
	NewID(prefix string) string
}

type System struct{}

var processStart = time.Now()

func (System) Now() time.Time {
	return micros(time.Now())
}

func (System) Mono() time.Duration {
	return time.Since(processStart)
}

func (System) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil || d <= 0 {
		return err
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (System) Jitter(low, high time.Duration) time.Duration {
	if high <= low {
		return low
	}
	return low + rand.N(high-low+1)
}

func micros(t time.Time) time.Time {
	return t.UTC().Truncate(time.Microsecond)
}
