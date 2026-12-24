package workloop

import (
	"context"
	"log/slog"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
)

type Outcome struct {
	kind   int
	at     time.Time
	err    error
	reason string
}

func Done() Outcome                { return Outcome{} }
func Later(at time.Time) Outcome   { return Outcome{kind: 1, at: at} }
func Retry(err error) Outcome      { return Outcome{kind: 2, err: err} }
func GiveUp(reason string) Outcome { return Outcome{kind: 3, reason: reason} }

type Source[K comparable, R any] interface {
	Due(ctx context.Context, now time.Time, busy []K, n int) ([]R, error)
	Key(R) K
	Do(ctx context.Context, row R) Outcome
	Later(ctx context.Context, row R, at time.Time) error
	Fail(ctx context.Context, row R, class string, final bool, retryAfter time.Duration) error
}

type Loop[K comparable, R any] struct {
	Name    string
	Slots   int
	Poll    time.Duration
	Timeout time.Duration
	Clock   clock.Clock
	Log     *slog.Logger
}

func (l *Loop[K, R]) Run(ctx context.Context, src Source[K, R]) error { panic("not implemented") }
func (l *Loop[K, R]) Wake()                                           { panic("not implemented") }
func (l *Loop[K, R]) Busy() []K                                       { panic("not implemented") }
func (l *Loop[K, R]) Idle() bool                                      { panic("not implemented") }

func Delay(attempt int, first, most time.Duration) time.Duration { panic("not implemented") }

type Step struct {
	Name    string
	Every   time.Duration
	Timeout time.Duration
	Run     func(ctx context.Context, now time.Time) error
}
