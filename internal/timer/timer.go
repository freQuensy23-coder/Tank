package timer

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

const afterMinute = 14 * time.Second

type Deps struct {
	Store    *store.Store
	Gen      *config.Generation
	Clock    clock.Clock
	Log      *slog.Logger
	Sessions contracts.Sessions
	Moves    PriceMoves
	Steps    []workloop.Step
}

type Timer struct {
	clock    clock.Clock
	log      *slog.Logger
	steps    []*step
	launched sync.WaitGroup
}

type step struct {
	workloop.Step
	mu      sync.Mutex
	running bool
	done    time.Time
}

func New(d Deps) (*Timer, error) {
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	log := d.Log.With(redact.LoggerKey, "tank.timer")
	u := &upkeep{
		store: d.Store, sessions: d.Sessions, moves: d.Moves, log: log,
		closeDays:     d.Gen.ThresholdFloat("event_close_days", defaultCloseDays),
		settling:      settleTimeout,
		retentionHour: d.Gen.Settings().RetentionHourUTC,
	}
	t := &Timer{clock: d.Clock, log: log}
	for _, s := range append([]workloop.Step{
		{Name: "milestones", Every: time.Minute, Timeout: stepTimeout, Run: u.milestones},
		{Name: "prices", Every: time.Minute, Timeout: stepTimeout, Run: u.prices},
		{Name: "lifecycle", Every: time.Minute, Timeout: stepTimeout, Run: u.closeEvents},
		{Name: "retention", Every: time.Minute, Timeout: retentionTimeout, Run: u.deleteOld},
	}, d.Steps...) {
		t.steps = append(t.steps, &step{Step: s})
	}
	return t, nil
}

func (t *Timer) Run(ctx context.Context) error {
	defer t.launched.Wait()
	var last time.Time
	for {
		now := t.clock.Now()
		minute := now.Truncate(time.Minute)
		if early := minute.Add(afterMinute).Sub(now); early > 0 {
			if err := t.clock.Sleep(ctx, early); err != nil {
				return err
			}
			continue
		}
		if !minute.Equal(last) {
			last = minute
			for _, s := range t.steps {
				t.launch(ctx, s, now)
			}
		}
		if err := t.clock.Sleep(ctx, minute.Add(time.Minute+afterMinute).Sub(now)); err != nil {
			return err
		}
	}
}

func (t *Timer) Tick(ctx context.Context, now time.Time) error {
	var failures []error
	for _, s := range t.steps {
		if s.claim(now) {
			failures = append(failures, t.perform(ctx, s, now))
		}
	}
	return errors.Join(failures...)
}

func (t *Timer) launch(ctx context.Context, s *step, now time.Time) {
	if s.claim(now) {
		t.launched.Go(func() { _ = t.perform(ctx, s, now) })
	}
}

func (s *step) slot(now time.Time) time.Time { return now.Truncate(max(s.Every, time.Minute)) }

func (s *step) claim(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running || s.slot(now).Equal(s.done) {
		return false
	}
	s.running = true
	return true
}

func (s *step) release(now time.Time, succeeded bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = false
	if succeeded {
		s.done = s.slot(now)
	}
}

func (t *Timer) perform(ctx context.Context, s *step, now time.Time) error {
	limited, cancel := ctx, context.CancelFunc(func() {})
	if s.Timeout > 0 {
		limited, cancel = context.WithTimeout(ctx, s.Timeout)
	}
	defer cancel()
	err := fault.Guard(func() error { return s.Run(limited, now) })
	s.release(now, err == nil)
	if err != nil && ctx.Err() == nil {
		t.log.Error(s.Name+" maintenance failed; next tick will retry", "error", fault.KindOf(err), "site", fault.Site(err))
	}
	return err
}
