package testkit

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/queue"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	cleanupTime  = 30 * time.Second
	deadlineRoom = 10 * time.Second
	pollInterval = 5 * time.Millisecond
)

type Env struct {
	Store *store.Store
	Queue *queue.Queue
	Clock *clock.Fake
	IDs   *clock.SeqIDs
	Gen   *config.Generation
	Data  string
}

func Now() time.Time {
	return time.Date(2026, time.December, 24, 0, 0, 0, 0, time.UTC)
}

func Clock() *clock.Fake {
	return clock.NewFake(Now())
}

func Context(t testing.TB) context.Context {
	t.Helper()
	timed, ok := t.(interface{ Deadline() (time.Time, bool) })
	if !ok {
		return t.Context()
	}
	deadline, ok := timed.Deadline()
	if !ok {
		return t.Context()
	}
	if early := deadline.Add(-deadlineRoom); early.After(clock.System{}.Now()) {
		deadline = early
	}
	ctx, cancel := context.WithDeadline(t.Context(), deadline)
	t.Cleanup(cancel)
	return ctx
}

func NewEnv(t testing.TB) *Env {
	t.Helper()
	url := PostgresURL(t)
	data := t.TempDir()
	env := &Env{
		Store: openStore(t, url),
		Clock: Clock(),
		IDs:   clock.NewSeqIDs(),
		Gen:   generation(t, data, url),
		Data:  data,
	}
	env.Queue = queue.New(env.Store, env.Clock, env.IDs, quiet())
	return env
}

func Eventually(t testing.TB, within time.Duration, ok func() bool) {
	t.Helper()
	real := clock.System{}
	start := real.Mono()
	for !ok() {
		if real.Mono()-start >= within {
			t.Fatalf("condition was not met within %s", within)
		}
		if err := real.Sleep(t.Context(), pollInterval); err != nil {
			t.Fatalf("condition was not met before the test ended: %v", err)
		}
	}
}

func quiet() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

func cleanupContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), cleanupTime)
}
