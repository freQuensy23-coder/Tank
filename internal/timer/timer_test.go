package timer

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

var noon = time.Date(2026, time.October, 18, 12, 0, 0, 0, time.UTC)

type steppedClock struct {
	*clock.Fake
	asked chan time.Duration
	next  chan time.Time
}

func newSteppedClock(at time.Time) *steppedClock {
	return &steppedClock{Fake: clock.NewFake(at), asked: make(chan time.Duration), next: make(chan time.Time)}
}

func (c *steppedClock) Sleep(ctx context.Context, d time.Duration) error {
	select {
	case c.asked <- d:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case at := <-c.next:
		c.Set(at)
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type journal struct {
	mu   sync.Mutex
	text bytes.Buffer
	runs map[string][]time.Time
}

func (j *journal) Write(p []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.text.Write(p)
}

func (j *journal) log() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.text.String()
}

func (j *journal) add(name string, at time.Time) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.runs == nil {
		j.runs = map[string][]time.Time{}
	}
	j.runs[name] = append(j.runs[name], at)
}

func (j *journal) seen(name string) []time.Time {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Clone(j.runs[name])
}

func (j *journal) step(name string, every time.Duration, run func(ctx context.Context) error) workloop.Step {
	return workloop.Step{Name: name, Every: every, Run: func(ctx context.Context, now time.Time) error {
		j.add(name, now)
		if run == nil {
			return nil
		}
		return run(ctx)
	}}
}

func only(t *testing.T, c clock.Clock, j *journal, steps ...workloop.Step) *Timer {
	t.Helper()
	timer, err := New(Deps{Gen: testkit.Generation(t), Clock: c, Log: slog.New(slog.NewTextHandler(j, nil)), Steps: steps})
	if err != nil {
		t.Fatal(err)
	}
	timer.steps = timer.steps[len(timer.steps)-len(steps):]
	return timer
}

func start(t *testing.T, timer *Timer) (stop func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- timer.Run(ctx) }()
	return func() error { cancel(); return <-done }
}

func (j *journal) wait(t *testing.T, name string, n int) {
	t.Helper()
	testkit.Eventually(t, time.Minute, func() bool { return len(j.seen(name)) == n })
}

func ended(t *testing.T, timer *Timer, name string) {
	t.Helper()
	testkit.Eventually(t, time.Minute, func() bool {
		for _, s := range timer.steps {
			if s.Name == name {
				s.mu.Lock()
				defer s.mu.Unlock()
				return !s.running && !s.done.IsZero()
			}
		}
		return false
	})
}

func TestAHungStepIsSkippedAndDelaysNoOther(t *testing.T) {
	c, j := newSteppedClock(noon.Add(24*time.Second)), &journal{}
	release := make(chan struct{})
	timer := only(t, c, j,
		j.step("slow", time.Minute, func(context.Context) error { <-release; return nil }),
		j.step("quick", time.Minute, nil))
	stop := start(t, timer)
	if d := <-c.asked; d != 50*time.Second {
		t.Fatalf("slept %s", d)
	}
	for minute := 1; minute <= 3; minute++ {
		j.wait(t, "quick", minute)
		ended(t, timer, "quick")
		c.next <- noon.Add(time.Duration(minute)*time.Minute + afterMinute)
		<-c.asked
	}
	j.wait(t, "quick", 4)
	j.wait(t, "slow", 1)
	if len(j.seen("slow")) != 1 {
		t.Fatalf("the hung step was started %d times", len(j.seen("slow")))
	}
	close(release)
	ended(t, timer, "slow")
	c.next <- noon.Add(4*time.Minute + afterMinute)
	<-c.asked
	j.wait(t, "slow", 2)
	if err := stop(); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestMissedMinutesAreNotReplayedAndAnEarlyWakeUpRunsNothing(t *testing.T) {
	first := noon.Add(afterMinute)
	c, j := newSteppedClock(first), &journal{}
	timer := only(t, c, j, j.step("s", time.Minute, nil))
	stop := start(t, timer)
	<-c.asked
	j.wait(t, "s", 1)
	ended(t, timer, "s")
	c.next <- first.Add(59 * time.Second)
	if d := <-c.asked; d != time.Second {
		t.Fatalf("slept %s", d)
	}
	c.next <- first.Add(37 * time.Minute)
	<-c.asked
	j.wait(t, "s", 2)
	_ = stop()
	if want := []time.Time{first, first.Add(37 * time.Minute)}; !slices.Equal(j.seen("s"), want) {
		t.Fatalf("runs %v", j.seen("s"))
	}
}

func TestTheMinuteIsCheckedFourteenSecondsAfterItBegins(t *testing.T) {
	c, j := newSteppedClock(noon.Add(5*time.Millisecond)), &journal{}
	timer := only(t, c, j, j.step("s", time.Minute, nil))
	stop := start(t, timer)
	if d := <-c.asked; d != 14*time.Second-5*time.Millisecond {
		t.Fatalf("slept %s", d)
	}
	c.next <- noon.Add(14 * time.Second)
	if d := <-c.asked; d != time.Minute {
		t.Fatalf("slept %s", d)
	}
	j.wait(t, "s", 1)
	ended(t, timer, "s")
	c.next <- noon.Add(74 * time.Second)
	<-c.asked
	j.wait(t, "s", 2)
	_ = stop()
	if want := []time.Time{noon.Add(14 * time.Second), noon.Add(74 * time.Second)}; !slices.Equal(j.seen("s"), want) {
		t.Fatalf("runs %v", j.seen("s"))
	}
}

func TestStoppingCancelsTheStepsAndWaitsForThem(t *testing.T) {
	c, j := newSteppedClock(noon.Add(afterMinute)), &journal{}
	ended := false
	stop := start(t, only(t, c, j, j.step("s", time.Minute, func(ctx context.Context) error {
		<-ctx.Done()
		ended = true
		return ctx.Err()
	})))
	<-c.asked
	j.wait(t, "s", 1)
	_ = stop()
	if !ended || j.log() != "" {
		t.Fatalf("ended %v, log %s", ended, j.log())
	}
}

func TestAFailedStepIsLoggedAndRepeatedNextMinute(t *testing.T) {
	j, failing := &journal{}, true
	run := func(context.Context) error {
		if failing {
			return fault.Value("secret text")
		}
		return nil
	}
	timer := only(t, clock.NewFake(noon), j, j.step("rare", 5*time.Minute, run),
		j.step("broken", time.Minute, func(context.Context) error { panic("secret text") }), j.step("last", time.Minute, nil))
	err := timer.Tick(t.Context(), noon)
	if fault.KindOf(err) != "ValueError" || len(j.seen("last")) != 1 {
		t.Fatalf("%v, runs %v", err, j.seen("last"))
	}
	failing = false
	for minute := 1; minute <= 6; minute++ {
		_ = timer.Tick(t.Context(), noon.Add(time.Duration(minute)*time.Minute))
	}
	if want := []time.Time{noon, noon.Add(time.Minute), noon.Add(5 * time.Minute)}; !slices.Equal(j.seen("rare"), want) {
		t.Fatalf("runs %v", j.seen("rare"))
	}
	text := j.log()
	if strings.Count(text, "rare maintenance failed; next tick will retry") != 1 ||
		strings.Count(text, "broken maintenance failed; next tick will retry") != 7 ||
		!strings.Contains(text, "error=Panic site=timer_test.go") || strings.Contains(text, "secret") {
		t.Fatal(text)
	}
}

func TestAStepOverItsTimeLimitFails(t *testing.T) {
	j := &journal{}
	s := j.step("s", time.Minute, func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() })
	s.Timeout = 10 * time.Millisecond
	if err := only(t, clock.NewFake(noon), j, s).Tick(t.Context(), noon); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if !strings.Contains(j.log(), "s maintenance failed; next tick will retry") {
		t.Fatal(j.log())
	}
}

func TestTheStepsOfTheContractArePresent(t *testing.T) {
	timer, err := New(Deps{Gen: testkit.Generation(t), Clock: clock.NewFake(noon), Steps: []workloop.Step{{Name: "extra"}}})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range timer.steps {
		names = append(names, s.Name)
	}
	want := []string{"milestones", "prices", "lifecycle", "retention", "extra"}
	if !slices.Equal(names, want) {
		t.Fatalf("steps %v", names)
	}
}

func TestTheClockMayStepOverAMinuteInBothDirections(t *testing.T) {
	first := noon.Add(afterMinute)
	c, j := newSteppedClock(first), &journal{}
	timer := only(t, c, j, j.step("s", time.Minute, nil))
	stop := start(t, timer)
	<-c.asked
	var want []time.Time
	for _, at := range []time.Duration{0, time.Hour, time.Hour - 5*time.Second, time.Hour - 2*time.Minute, time.Hour - time.Minute} {
		if at > 0 {
			c.next <- first.Add(at)
			<-c.asked
		}
		if at != time.Hour-5*time.Second {
			want = append(want, first.Add(at))
		}
		j.wait(t, "s", len(want))
		ended(t, timer, "s")
	}
	if got := j.seen("s"); !slices.EqualFunc(got, want, time.Time.Equal) {
		t.Fatalf("%v, want %v", got, want)
	}
	_ = stop()
}
