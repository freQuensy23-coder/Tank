package workloop

import (
	"context"
	"time"
)

type kind int

const (
	kindDone kind = iota
	kindLater
	kindRetry
	kindGiveUp
)

type Outcome struct {
	kind   kind
	at     time.Time
	err    error
	reason string
}

func Done() Outcome                { return Outcome{} }
func Later(at time.Time) Outcome   { return Outcome{kind: kindLater, at: at} }
func Retry(err error) Outcome      { return Outcome{kind: kindRetry, err: err} }
func GiveUp(reason string) Outcome { return Outcome{kind: kindGiveUp, reason: reason} }

type Source[K comparable, R any] interface {
	Due(ctx context.Context, now time.Time, busy []K, n int) ([]R, error)
	Key(R) K
	Do(ctx context.Context, row R) Outcome
	Later(ctx context.Context, row R, at time.Time) error
	Fail(ctx context.Context, row R, class string, final bool, retryAfter time.Duration) error
}

func Delay(attempt int, first, most time.Duration) time.Duration {
	delay := min(first, most)
	for ; attempt > 1 && delay > 0 && delay < most; attempt-- {
		if delay > most-delay {
			return most
		}
		delay *= 2
	}
	return delay
}

type Step struct {
	Name    string
	Every   time.Duration
	Timeout time.Duration
	Run     func(ctx context.Context, now time.Time) error
}
