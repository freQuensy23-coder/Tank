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
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/watch"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

const (
	afterMinute = 14 * time.Second
	cancelPause = 5 * time.Second
)

type Deps struct {
	Store    *store.Store
	Gen      *config.Generation
	Clock    clock.Clock
	Log      *slog.Logger
	Truth    contracts.Truth
	Sessions contracts.Sessions
	Steps    []workloop.Step
}

type Timer struct {
	clock    clock.Clock
	log      *slog.Logger
	watches  *watch.Checker
	upkeep   *upkeep
	steps    []*step
	launched sync.WaitGroup
	opening  func(ctx context.Context) error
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
	watches, err := watch.New(watch.Deps{
		Store: d.Store, Truth: d.Truth, Sessions: d.Sessions, Clock: d.Clock, Log: d.Log,
	})
	if err != nil {
		return nil, err
	}
	log := d.Log.With(redact.LoggerKey, "tank.timer")
	u := &upkeep{
		store: d.Store, clock: d.Clock, truth: d.Truth, sessions: d.Sessions, log: log,
		closeDays:     d.Gen.ThresholdFloat("event_close_days", defaultCloseDays),
		settling:      watch.SettleBudget,
		retentionHour: d.Gen.Settings().RetentionHourUTC,
		refused:       map[eventRefresh]bool{},
	}
	t := &Timer{clock: d.Clock, log: log, watches: watches, upkeep: u}
	for _, s := range append([]workloop.Step{
		watches.Step(),
		{Name: "reviews", Every: time.Minute, Timeout: stepTimeout, Run: u.reviews},
		{Name: "milestones", Every: time.Minute, Timeout: stepTimeout, Run: u.milestones},
		{Name: "schedules", Every: time.Minute, Timeout: stepTimeout, Run: u.schedules},
		{Name: "refreshes", Every: time.Minute, Run: u.refreshAnalyses},
		{Name: "lifecycle", Every: time.Minute, Timeout: stepTimeout, Run: u.closeEvents},
		{Name: "retention", Every: time.Minute, Timeout: retentionTimeout, Run: u.deleteOld},
	}, d.Steps...) {
		t.steps = append(t.steps, &step{Step: s})
	}
	t.opening = t.cancelOldConditions
	return t, nil
}

func (t *Timer) Run(ctx context.Context) error {
	defer t.Close()
	defer t.launched.Wait()
	if t.opening != nil {
		if err := t.opening(ctx); err != nil {
			return err
		}
	}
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

func (t *Timer) cancelOldConditions(ctx context.Context) error {
	for {
		cancelled, err := eventsdb.CancelObsoleteWatches(ctx, t.upkeep.store)
		if err == nil {
			if cancelled > 0 {
				t.log.Info("Conditions that can never be met again were cancelled", "count", cancelled)
			}
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		t.log.Error("The conditions that can never be met again could not be cancelled", "error", fault.KindOf(err))
		if err := t.clock.Sleep(ctx, cancelPause); err != nil {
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

func (t *Timer) Close() { t.watches.Close() }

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
