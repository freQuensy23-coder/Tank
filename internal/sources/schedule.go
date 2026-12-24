package sources

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

const longestWait = 15 * time.Second

type control struct {
	SourceID, Feed                   string
	LastPollAt, NotBefore, FastUntil *time.Time
}

func (s *Service) schedule(ctx context.Context) error {
	var polls sync.WaitGroup
	defer polls.Wait()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	polls.Go(func() {
		select {
		case <-s.Lost:
			stop()
		case <-ctx.Done():
		}
	})
	ensured := false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		wait := longestWait
		err := fault.Guard(func() (err error) {
			if !ensured {
				if err = s.ensure(ctx); err != nil {
					return err
				}
				ensured = true
			}
			wait, err = s.startDue(ctx, &polls)
			return err
		})
		if err != nil {
			wait = longestWait
			if ctx.Err() == nil {
				s.Log.Error("cannot schedule feed reads", "class", fault.KindOf(err), "at", fault.Site(err))
			}
		}
		s.pause(ctx, wait)
	}
}

func (s *Service) ensure(ctx context.Context) error {
	for _, one := range s.sources {
		keys := make([]string, len(one.feeds))
		for i, f := range one.feeds {
			keys[i] = f.key
		}
		if err := newsdb.EnsureFeeds(ctx, s.Store, one.id, keys); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) startDue(ctx context.Context, polls *sync.WaitGroup) (time.Duration, error) {
	controls, err := store.Collect[control](ctx, s.Store,
		`SELECT source_id, feed, last_poll_at, not_before, fast_until FROM tank.feeds`, nil)
	if err != nil {
		return 0, err
	}
	now := s.Clock.Now()
	milestones, err := eventsdb.FastSources(ctx, s.Store, now)
	if err != nil {
		return 0, err
	}
	wait := longestWait
	for _, c := range controls {
		_, f := s.find(c.SourceID, &c.Feed)
		if f == nil || f.key != c.Feed {
			continue
		}
		fast := slices.Contains(milestones, c.SourceID) || c.FastUntil != nil && c.FastUntil.After(now)
		at, busy := s.nextRead(f, c, fast, now)
		if busy {
			continue
		}
		if at.After(now) {
			wait = min(wait, at.Sub(now))
			continue
		}
		s.take(f, now)
		polls.Go(func() {
			defer s.release(f)
			s.poll(ctx, f)
		})
	}
	return wait, nil
}

func (s *Service) nextRead(f *feed, c control, fast bool, now time.Time) (at time.Time, busy bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tried := s.tried[f]
	if tried.After(now) {
		tried = time.Time{}
	}
	if c.LastPollAt != nil && c.LastPollAt.After(now) {
		c.LastPollAt = nil
	}
	return due(c, tried, s.interval(f, fast)), s.running[f]
}

func (s *Service) interval(f *feed, fast bool) time.Duration {
	if fast {
		return s.fast
	}
	return f.interval
}

func due(c control, tried time.Time, interval time.Duration) time.Time {
	last := tried
	if c.LastPollAt != nil && c.LastPollAt.After(last) {
		last = *c.LastPollAt
	}
	var at time.Time
	if !last.IsZero() {
		at = last.Add(interval)
	}
	if c.NotBefore != nil && c.NotBefore.After(at) {
		return *c.NotBefore
	}
	return at
}

func (s *Service) take(f *feed, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running[f], s.tried[f] = true, now
}

func (s *Service) release(f *feed) {
	s.mu.Lock()
	delete(s.running, f)
	s.mu.Unlock()
	select {
	case s.signal <- struct{}{}:
	default:
	}
}

func (s *Service) pause(ctx context.Context, wait time.Duration) {
	waiting, stop := context.WithCancel(ctx)
	elapsed := make(chan struct{})
	go func() {
		defer close(elapsed)
		_ = s.Clock.Sleep(waiting, wait)
	}()
	select {
	case <-s.signal:
	case <-elapsed:
	}
	stop()
	<-elapsed
}
