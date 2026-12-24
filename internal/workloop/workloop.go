package workloop

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/redact"
)

const (
	defaultPoll   = time.Second
	recordPause   = time.Second
	recordTimeout = 10 * time.Second
)

type Loop[K comparable, R any] struct {
	Name    string
	Slots   int
	Poll    time.Duration
	Timeout time.Duration
	Clock   clock.Clock
	Log     *slog.Logger
	Lost    <-chan struct{}

	mu       sync.Mutex
	busy     []K
	changes  int
	quiet    bool
	draining bool
	signal   chan struct{}
	running  sync.WaitGroup
}

func (l *Loop[K, R]) Run(ctx context.Context, src Source[K, R]) error {
	if l.Slots < 1 || l.Clock == nil {
		return fault.Value("work loop %s needs a clock and at least one slot", l.Name)
	}
	defer l.running.Wait()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	l.running.Go(func() {
		select {
		case <-l.Lost:
			stop()
		case <-ctx.Done():
		}
	})
	for {
		if l.lockLost() {
			stop()
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if l.drained() {
			return nil
		}
		l.start(ctx, src)
		l.pause(ctx)
	}
}

func (l *Loop[K, R]) lockLost() bool {
	select {
	case <-l.Lost:
		return true
	default:
		return false
	}
}

func (l *Loop[K, R]) Wake() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.changed()
}

func (l *Loop[K, R]) Busy() []K {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.busy)
}

func (l *Loop[K, R]) Idle() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.busy) == 0 && (l.quiet || l.draining)
}

func (l *Loop[K, R]) Drain() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.draining = true
	l.changed()
}

func (l *Loop[K, R]) drained() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.draining && len(l.busy) == 0
}

func (l *Loop[K, R]) changed() {
	l.changes++
	l.quiet = false
	select {
	case l.signalled() <- struct{}{}:
	default:
	}
}

func (l *Loop[K, R]) signalled() chan struct{} {
	if l.signal == nil {
		l.signal = make(chan struct{}, 1)
	}
	return l.signal
}

func (l *Loop[K, R]) start(ctx context.Context, src Source[K, R]) {
	l.mu.Lock()
	busy, free, before := slices.Clone(l.busy), l.Slots-len(l.busy), l.changes
	if l.draining {
		free = 0
	}
	l.mu.Unlock()
	if free < 1 {
		return
	}
	var rows []R
	var keys []K
	err := fault.Guard(func() (err error) {
		if rows, err = src.Due(ctx, l.Clock.Now(), busy, free); err != nil {
			return err
		}
		for _, row := range rows {
			keys = append(keys, src.Key(row))
		}
		return nil
	})
	l.mu.Lock()
	l.quiet = err == nil && len(rows) == 0 && l.changes == before
	l.mu.Unlock()
	if err != nil {
		if ctx.Err() == nil {
			l.report("cannot read due rows", err)
		}
		return
	}
	for i, row := range rows {
		if !l.take(keys[i]) {
			continue
		}
		l.running.Go(func() {
			defer l.release(keys[i])
			l.work(ctx, src, row)
		})
	}
}

func (l *Loop[K, R]) take(key K) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.draining || len(l.busy) >= l.Slots || slices.Contains(l.busy, key) {
		return false
	}
	l.busy = append(l.busy, key)
	return true
}

func (l *Loop[K, R]) release(key K) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.busy = slices.DeleteFunc(l.busy, func(held K) bool { return held == key })
	l.changed()
}

func (l *Loop[K, R]) pause(ctx context.Context) {
	l.mu.Lock()
	signal := l.signalled()
	l.mu.Unlock()
	poll := l.Poll
	if poll <= 0 {
		poll = defaultPoll
	}
	waiting, stop := context.WithCancel(ctx)
	elapsed := make(chan struct{})
	go func() {
		defer close(elapsed)
		_ = l.Clock.Sleep(waiting, poll)
	}()
	select {
	case <-signal:
	case <-elapsed:
	}
	stop()
	<-elapsed
}

func (l *Loop[K, R]) work(ctx context.Context, src Source[K, R], row R) {
	outcome := l.do(ctx, src, row)
	if ctx.Err() != nil || l.lockLost() {
		return
	}
	switch outcome.kind {
	case kindLater:
		l.record(ctx, func(ctx context.Context) error { return src.Later(ctx, row, outcome.at) })
	case kindRetry:
		class := fault.KindOf(outcome.err)
		if class == "" {
			class = string(fault.RuntimeError)
		}
		l.report("attempt failed", outcome.err)
		var retryable fault.Retryable
		var after time.Duration
		if errors.As(outcome.err, &retryable) {
			after = retryable.RetryAfter()
		}
		l.record(ctx, func(ctx context.Context) error { return src.Fail(ctx, row, class, false, after) })
	case kindGiveUp:
		l.record(ctx, func(ctx context.Context) error { return src.Fail(ctx, row, outcome.reason, true, 0) })
	}
}

func (l *Loop[K, R]) do(ctx context.Context, src Source[K, R], row R) (outcome Outcome) {
	if l.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, l.Timeout)
		defer cancel()
	}
	if err := fault.Guard(func() error {
		outcome = src.Do(ctx, row)
		return nil
	}); err != nil {
		return Retry(err)
	}
	return outcome
}

func (l *Loop[K, R]) record(parent context.Context, write func(ctx context.Context) error) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	defer cancel()
	var helpers sync.WaitGroup
	defer helpers.Wait()
	defer cancel()
	helpers.Go(func() {
		select {
		case <-l.Lost:
			cancel()
		case <-ctx.Done():
		}
	})
	helpers.Go(func() {
		select {
		case <-parent.Done():
		case <-ctx.Done():
			return
		}
		grace, stop := context.WithTimeout(ctx, recordTimeout)
		defer stop()
		<-grace.Done()
		cancel()
	})
	for {
		err := fault.Guard(func() error {
			attempt, stop := context.WithTimeout(ctx, recordTimeout)
			defer stop()
			return write(attempt)
		})
		if err == nil {
			return
		}
		l.report("cannot record the outcome", err)
		if l.Clock.Sleep(ctx, recordPause) != nil {
			return
		}
	}
}

func (l *Loop[K, R]) report(message string, err error) {
	if l.Log == nil {
		return
	}
	l.Log.Error(message, redact.LoggerKey, "tank."+l.Name, "class", fault.KindOf(err), "at", fault.Site(err))
}
