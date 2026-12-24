package truth

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	calculationTime = 1350 * time.Second
	tries           = 2
	retryPause      = 2 * time.Second
)

var errClosed = errors.New("market truth: the service is closed")

type request struct {
	eventID, tokenID string
	cutoff           time.Time
}

func (r request) minute() request {
	r.cutoff = timeprec.MinuteFloor(r.cutoff)
	return r
}

type calculation struct {
	request
	urgent bool
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	result *rows.Analysis
	err    error
}

type runner struct {
	work  func(context.Context, request) (*rows.Analysis, error)
	clock clock.Clock
	log   *slog.Logger
	most  time.Duration
	lost  <-chan struct{}

	mu      sync.Mutex
	queue   []*calculation
	current *calculation
	busy    bool
	closed  bool
	running sync.WaitGroup
}

func newRunner(work func(context.Context, request) (*rows.Analysis, error), c clock.Clock, log *slog.Logger) *runner {
	return &runner{work: work, clock: c, log: log, most: calculationTime}
}

func (r *runner) compute(ctx context.Context, asked request) (*rows.Analysis, error) {
	return r.submit(ctx, asked, true)
}

func (r *runner) refresh(ctx context.Context, asked request) error {
	_, err := r.submit(ctx, asked, false)
	return err
}

func (r *runner) submit(ctx context.Context, asked request, urgent bool) (*rows.Analysis, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c, err := r.join(ctx, asked, urgent)
	if err != nil {
		return nil, err
	}
	return r.await(ctx, c)
}

func (r *runner) await(ctx context.Context, c *calculation) (*rows.Analysis, error) {
	select {
	case <-c.done:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.ctx.Done():
		r.abandon(c)
		select {
		case <-c.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if c.err != nil {
		return nil, c.err
	}
	return copied(c.result), nil
}

func (r *runner) join(ctx context.Context, asked request, urgent bool) (*calculation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, errClosed
	}
	if urgent && r.current != nil && r.current.minute() == asked.minute() {
		return r.current, nil
	}
	for _, c := range r.queue {
		if c.request == asked || urgent && c.minute() == asked.minute() {
			c.urgent = c.urgent || urgent
			return c, nil
		}
	}
	c := &calculation{request: asked, urgent: urgent, done: make(chan struct{})}
	c.ctx, c.cancel = context.WithTimeout(store.Detached(context.WithoutCancel(ctx)), r.most)
	r.running.Go(func() { r.watch(c) })
	r.queue = append(r.queue, c)
	if !r.busy {
		r.busy = true
		r.running.Go(r.drain)
	}
	return c, nil
}

func (r *runner) watch(c *calculation) {
	select {
	case <-r.lost:
		c.cancel()
	case <-c.ctx.Done():
	}
}

func (r *runner) isLost() bool {
	select {
	case <-r.lost:
		return true
	default:
		return false
	}
}

func (r *runner) abandon(c *calculation) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if at := slices.Index(r.queue, c); at >= 0 {
		r.queue = slices.Delete(r.queue, at, at+1)
		c.finish(nil, r.stopped(c))
	}
}

func (r *runner) stopped(c *calculation) error {
	if r.closed || r.isLost() {
		return errClosed
	}
	return fault.Wrap(fault.TimeoutError, c.ctx.Err(), "Market truth of %s was not calculated in %s", c.tokenID, r.most)
}

func (c *calculation) finish(result *rows.Analysis, err error) {
	c.result, c.err = result, err
	c.cancel()
	close(c.done)
}

func (r *runner) next() *calculation {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.current = nil
	if len(r.queue) == 0 {
		r.busy = false
		return nil
	}
	at := max(0, slices.IndexFunc(r.queue, func(c *calculation) bool { return c.urgent }))
	r.current = r.queue[at]
	r.queue = slices.Delete(r.queue, at, at+1)
	return r.current
}

func (r *runner) drain() {
	for c := r.next(); c != nil; c = r.next() {
		result, err := r.calculate(c)
		r.mu.Lock()
		r.current = nil
		if c.ctx.Err() != nil && err != nil {
			err = r.stopped(c)
		}
		c.finish(result, err)
		r.mu.Unlock()
	}
}

func (r *runner) calculate(c *calculation) (result *rows.Analysis, err error) {
	for try := 1; ; try++ {
		if err = c.ctx.Err(); err != nil {
			return nil, err
		}
		err = fault.Guard(func() (err error) {
			result, err = r.work(c.ctx, c.request)
			return err
		})
		if err == nil {
			return result, nil
		}
		r.log.Warn("Market truth was not calculated", "event", c.eventID, "token", c.tokenID, "try", try,
			"error", fault.KindOf(err), "site", fault.Site(err))
		if try == tries || c.ctx.Err() != nil {
			return nil, err
		}
		if err := r.clock.Sleep(c.ctx, retryPause); err != nil {
			return nil, err
		}
	}
}

func (r *runner) close() {
	r.mu.Lock()
	r.closed = true
	for _, c := range r.queue {
		c.finish(nil, errClosed)
	}
	r.queue = nil
	if r.current != nil {
		r.current.cancel()
	}
	r.mu.Unlock()
	r.running.Wait()
}

func copied(a *rows.Analysis) *rows.Analysis {
	if a == nil {
		return nil
	}
	own := *a
	own.Truth = record.CloneRecord(a.Truth)
	return &own
}
