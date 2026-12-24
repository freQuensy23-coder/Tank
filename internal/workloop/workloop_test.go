package workloop_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

type row struct {
	id       string
	due      time.Time
	attempts int
}

type failure struct {
	id, class string
	final     bool
	after     time.Duration
}

type table struct {
	mu        sync.Mutex
	rows      []*row
	work      func(ctx context.Context, id string) workloop.Outcome
	record    func(ctx context.Context) error
	dueErr    func() error
	asked     []int
	askedBusy [][]string
	started   []string
	failures  []failure
	postponed []time.Time
	running   int
	most      int
}

func newTable(ids ...string) *table {
	s := &table{}
	for _, id := range ids {
		s.add(id)
	}
	return s
}

func (s *table) add(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows = append(s.rows, &row{id: id})
}

func (s *table) drop(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows = slices.DeleteFunc(s.rows, func(r *row) bool { return r.id == id })
}

func (s *table) find(id string) *row {
	for _, r := range s.rows {
		if r.id == id {
			return r
		}
	}
	return nil
}

func (s *table) snapshot() (started []string, failures []failure, waiting int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.started), slices.Clone(s.failures), len(s.rows)
}

func (s *table) Due(_ context.Context, now time.Time, busy []string, n int) ([]string, error) {
	if s.dueErr != nil {
		if err := s.dueErr(); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, n)
	s.askedBusy = append(s.askedBusy, busy)
	var out []string
	for _, r := range s.rows {
		if len(out) < n && !r.due.After(now) && !slices.Contains(busy, r.id) {
			out = append(out, r.id)
		}
	}
	return out, nil
}

func (s *table) Key(id string) string { return id }

func (s *table) Do(ctx context.Context, id string) workloop.Outcome {
	s.mu.Lock()
	s.started = append(s.started, id)
	s.running++
	s.most = max(s.most, s.running)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.running--
		s.mu.Unlock()
	}()
	if s.work != nil {
		return s.work(ctx, id)
	}
	s.drop(id)
	return workloop.Done()
}

func (s *table) Later(ctx context.Context, id string, at time.Time) error {
	if s.record != nil {
		if err := s.record(ctx); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.postponed = append(s.postponed, at)
	s.find(id).due = at
	return nil
}

func (s *table) Fail(ctx context.Context, id, class string, final bool, after time.Duration) error {
	if s.record != nil {
		if err := s.record(ctx); err != nil {
			return err
		}
	}
	s.mu.Lock()
	r := s.find(id)
	r.attempts++
	r.due = time.Now().Add(max(after, workloop.Delay(r.attempts, 15*time.Second, 15*time.Minute)))
	s.failures = append(s.failures, failure{id, class, final, after})
	s.mu.Unlock()
	if final {
		s.drop(id)
	}
	return nil
}

func newLoop(slots int) (*workloop.Loop[string, string], *bytes.Buffer) {
	out := &bytes.Buffer{}
	return &workloop.Loop[string, string]{
		Name: "test", Slots: slots, Poll: time.Second, Clock: clock.System{},
		Log: slog.New(redact.NewHandler(out, redact.NewSet(), slog.LevelInfo)),
	}, out
}

func run(ctx context.Context, l *workloop.Loop[string, string], s *table) <-chan error {
	done := make(chan error, 1)
	go func() { done <- l.Run(ctx, s) }()
	return done
}

func bubble(t *testing.T, test func(t *testing.T, ctx context.Context, cancel context.CancelFunc)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		test(t, ctx, cancel)
	})
}

func ended(t *testing.T, done <-chan error, want error) {
	t.Helper()
	synctest.Wait()
	select {
	case err := <-done:
		if !errors.Is(err, want) {
			t.Errorf("Run returned %v, want %v", err, want)
		}
	default:
		t.Error("Run has not returned")
	}
}

func TestEveryDueRowRunsOnceWithinTheSlots(t *testing.T) {
	bubble(t, func(t *testing.T, ctx context.Context, cancel context.CancelFunc) {
		s := newTable("a", "b", "c", "d", "e")
		s.work = func(_ context.Context, id string) workloop.Outcome {
			time.Sleep(100 * time.Millisecond)
			s.drop(id)
			return workloop.Done()
		}
		l, _ := newLoop(2)
		start := time.Now()
		done := run(ctx, l, s)
		synctest.Wait()
		if got := l.Busy(); !reflect.DeepEqual(got, []string{"a", "b"}) || l.Idle() {
			t.Fatalf("busy %v, idle %v", got, l.Idle())
		}
		for !l.Idle() {
			time.Sleep(10 * time.Millisecond)
			synctest.Wait()
		}
		started, failures, waiting := s.snapshot()
		if len(started) != 5 || len(failures) != 0 || waiting != 0 || s.most != 2 {
			t.Fatalf("%v %v %d %d", started, failures, waiting, s.most)
		}
		if took := time.Since(start); took != 300*time.Millisecond {
			t.Fatalf("a free slot waited for the poll: %v", took)
		}
		if s.asked[0] != 2 || slices.Max(s.asked) > 2 || len(s.askedBusy[0]) != 0 {
			t.Fatalf("asked for %v rows", s.asked)
		}
		cancel()
		ended(t, done, context.Canceled)
	})
}

func TestWakeStartsWorkBeforeThePoll(t *testing.T) {
	bubble(t, func(t *testing.T, ctx context.Context, _ context.CancelFunc) {
		s := newTable()
		l, _ := newLoop(1)
		l.Poll = time.Hour
		l.Wake()
		l.Wake()
		run(ctx, l, s)
		synctest.Wait()
		start := time.Now()
		if !l.Idle() {
			t.Fatal("a loop without rows is not idle")
		}
		s.add("a")
		l.Wake()
		synctest.Wait()
		if started, _, _ := s.snapshot(); !reflect.DeepEqual(started, []string{"a"}) || !time.Now().Equal(start) {
			t.Fatalf("%v after %v", started, time.Since(start))
		}
		s.add("b")
		time.Sleep(time.Hour)
		synctest.Wait()
		if started, _, _ := s.snapshot(); !reflect.DeepEqual(started, []string{"a", "b"}) {
			t.Fatalf("the poll found %v", started)
		}
	})
}

func TestTheDefaultPollIsOneSecond(t *testing.T) {
	bubble(t, func(t *testing.T, ctx context.Context, _ context.CancelFunc) {
		s := newTable()
		l, _ := newLoop(1)
		l.Poll = 0
		run(ctx, l, s)
		synctest.Wait()
		s.add("a")
		time.Sleep(999 * time.Millisecond)
		synctest.Wait()
		if started, _, _ := s.snapshot(); len(started) != 0 {
			t.Fatal("polled too early")
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if started, _, _ := s.snapshot(); len(started) != 1 {
			t.Fatal("not polled")
		}
	})
}

func TestARowIsNotIdleBetweenWakeAndTheNextQuestion(t *testing.T) {
	l, _ := newLoop(1)
	if l.Idle() {
		t.Fatal("a loop that never asked is idle")
	}
	bubble(t, func(t *testing.T, ctx context.Context, _ context.CancelFunc) {
		s := newTable()
		l, _ := newLoop(1)
		run(ctx, l, s)
		synctest.Wait()
		before := l.Idle()
		l.Wake()
		after := l.Idle()
		synctest.Wait()
		if !before || after || !l.Idle() {
			t.Fatalf("%v %v %v", before, after, l.Idle())
		}
	})
}

func TestRepeatedFailuresFollowTheDelaysOfTheTable(t *testing.T) {
	bubble(t, func(t *testing.T, ctx context.Context, _ context.CancelFunc) {
		s := newTable("a")
		var at []time.Duration
		start := time.Now()
		s.work = func(context.Context, string) workloop.Outcome {
			at = append(at, time.Since(start))
			if len(at) == 5 {
				return workloop.GiveUp("Unusable")
			}
			return workloop.Retry(fault.Value("secret text"))
		}
		l, out := newLoop(1)
		run(ctx, l, s)
		time.Sleep(time.Hour)
		synctest.Wait()
		want := []time.Duration{0, 15 * time.Second, 45 * time.Second, 105 * time.Second, 225 * time.Second}
		if !reflect.DeepEqual(at, want) {
			t.Fatalf("attempts at %v", at)
		}
		_, failures, waiting := s.snapshot()
		if waiting != 0 || len(failures) != 5 || failures[0] != (failure{"a", "ValueError", false, 0}) || failures[4] != (failure{"a", "Unusable", true, 0}) {
			t.Fatalf("%v", failures)
		}
		if strings.Contains(out.String(), "secret") || !strings.Contains(out.String(), "ERROR tank.test attempt failed class=ValueError at=workloop_test.go:") {
			t.Fatalf("%s", out)
		}
	})
}

type rateLimited struct{ after time.Duration }

func (e rateLimited) Error() string             { return "slow down" }
func (e rateLimited) ErrorKind() string         { return "HTTPStatusError" }
func (e rateLimited) RetryAfter() time.Duration { return e.after }

func TestTheClassAndPauseOfAnErrorReachTheTable(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want failure
	}{
		{fmt.Errorf("wrapped: %w", rateLimited{42 * time.Second}), failure{"a", "HTTPStatusError", false, 42 * time.Second}},
		{errors.New("plain"), failure{"a", "RuntimeError", false, 0}},
		{nil, failure{"a", "RuntimeError", false, 0}},
		{context.Canceled, failure{"a", "CancelledError", false, 0}},
	} {
		bubble(t, func(t *testing.T, ctx context.Context, _ context.CancelFunc) {
			s := newTable("a")
			s.work = func(context.Context, string) workloop.Outcome { return workloop.Retry(tc.err) }
			l, _ := newLoop(1)
			run(ctx, l, s)
			synctest.Wait()
			if _, failures, _ := s.snapshot(); len(failures) != 1 || failures[0] != tc.want {
				t.Fatalf("%v, want %v", failures, tc.want)
			}
		})
	}
}

func TestADeadlineCostsAnAttempt(t *testing.T) {
	bubble(t, func(t *testing.T, ctx context.Context, _ context.CancelFunc) {
		s := newTable("a")
		s.work = func(ctx context.Context, _ string) workloop.Outcome {
			<-ctx.Done()
			return workloop.Retry(ctx.Err())
		}
		l, _ := newLoop(1)
		l.Timeout = 150 * time.Second
		run(ctx, l, s)
		time.Sleep(150*time.Second - 1)
		synctest.Wait()
		if _, failures, _ := s.snapshot(); len(failures) != 0 {
			t.Fatalf("%v", failures)
		}
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		if _, failures, _ := s.snapshot(); len(failures) != 1 || failures[0].class != "TimeoutError" {
			t.Fatalf("%v", failures)
		}
	})
}

func TestLaterCostsNoAttempt(t *testing.T) {
	bubble(t, func(t *testing.T, ctx context.Context, _ context.CancelFunc) {
		s := newTable("a")
		until := time.Now().Add(30 * time.Second)
		s.work = func(context.Context, string) workloop.Outcome {
			if time.Now().Before(until) {
				return workloop.Later(time.Now().Add(15 * time.Second))
			}
			s.drop("a")
			return workloop.Done()
		}
		l, _ := newLoop(1)
		run(ctx, l, s)
		time.Sleep(time.Minute)
		synctest.Wait()
		started, failures, waiting := s.snapshot()
		if len(started) != 3 || len(failures) != 0 || waiting != 0 || len(s.postponed) != 2 {
			t.Fatalf("%v %v %v", started, failures, s.postponed)
		}
	})
}

func TestCancellationLeavesTheRowAsItWas(t *testing.T) {
	for name, outcome := range map[string]workloop.Outcome{
		"retry":   workloop.Retry(context.Canceled),
		"later":   workloop.Later(time.Now()),
		"give up": workloop.GiveUp("CancelledError"),
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(t *testing.T, ctx context.Context, cancel context.CancelFunc) {
				s := newTable("a", "b")
				s.work = func(ctx context.Context, _ string) workloop.Outcome {
					<-ctx.Done()
					time.Sleep(time.Second)
					return outcome
				}
				l, out := newLoop(1)
				done := run(ctx, l, s)
				synctest.Wait()
				cancel()
				synctest.Wait()
				select {
				case <-done:
					t.Fatal("Run did not wait for the running row")
				default:
				}
				time.Sleep(time.Second)
				ended(t, done, context.Canceled)
				started, failures, waiting := s.snapshot()
				if len(started) != 1 || len(failures) != 0 || waiting != 2 || len(s.postponed) != 0 || s.find("a").attempts != 0 || out.Len() != 0 {
					t.Fatalf("%v %v %v %s", started, failures, s.postponed, out)
				}
			})
		})
	}
}

func TestAFailedRecordingIsRepeatedAndTheWorkIsNot(t *testing.T) {
	for name, outcome := range map[string]workloop.Outcome{
		"fail":  workloop.Retry(fault.Runtime("x")),
		"later": workloop.Later(time.Now().Add(1000 * time.Hour)),
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(t *testing.T, ctx context.Context, _ context.CancelFunc) {
				s := newTable("a")
				s.work = func(context.Context, string) workloop.Outcome { return outcome }
				var tries []time.Time
				s.record = func(context.Context) error {
					tries = append(tries, time.Now())
					switch len(tries) {
					case 1, 2:
						return errors.New("database away: secret")
					case 3:
						panic("secret")
					}
					return nil
				}
				l, out := newLoop(2)
				run(ctx, l, s)
				for range 3 {
					synctest.Wait()
					if !reflect.DeepEqual(l.Busy(), []string{"a"}) || l.Idle() {
						t.Fatal("the row was released before its outcome was recorded")
					}
					time.Sleep(time.Second)
				}
				synctest.Wait()
				started, failures, _ := s.snapshot()
				if len(started) != 1 || len(failures)+len(s.postponed) != 1 || len(tries) != 4 || len(l.Busy()) != 0 {
					t.Fatalf("%v %v %v %v", started, failures, s.postponed, tries)
				}
				if tries[3].Sub(tries[0]) != 3*time.Second {
					t.Fatalf("recorded at %v", tries)
				}
				if strings.Contains(out.String(), "secret") || strings.Count(out.String(), "cannot record the outcome") != 3 {
					t.Fatalf("%s", out)
				}
			})
		})
	}
}

func TestARecordingSurvivesTheStopForTenSeconds(t *testing.T) {
	bubble(t, func(t *testing.T, ctx context.Context, cancel context.CancelFunc) {
		s := newTable("a")
		s.work = func(context.Context, string) workloop.Outcome { return workloop.GiveUp("X") }
		s.record = func(ctx context.Context) error {
			time.Sleep(5 * time.Second)
			return ctx.Err()
		}
		l, _ := newLoop(1)
		done := run(ctx, l, s)
		synctest.Wait()
		cancel()
		time.Sleep(5 * time.Second)
		ended(t, done, context.Canceled)
		if _, failures, _ := s.snapshot(); len(failures) != 1 {
			t.Fatalf("%v", failures)
		}
	})
	bubble(t, func(t *testing.T, ctx context.Context, cancel context.CancelFunc) {
		s := newTable("a")
		s.work = func(context.Context, string) workloop.Outcome { return workloop.GiveUp("X") }
		s.record = func(context.Context) error { return errors.New("away") }
		l, _ := newLoop(1)
		done := run(ctx, l, s)
		time.Sleep(time.Minute)
		cancel()
		time.Sleep(10*time.Second - 1)
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("the recording was given up too early")
		default:
		}
		time.Sleep(time.Nanosecond)
		ended(t, done, context.Canceled)
	})
}

func TestALostLockEndsARecordingAtOnce(t *testing.T) {
	bubble(t, func(t *testing.T, ctx context.Context, cancel context.CancelFunc) {
		s := newTable("a")
		s.work = func(context.Context, string) workloop.Outcome { return workloop.GiveUp("X") }
		s.record = func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		}
		lost := make(chan struct{})
		l, _ := newLoop(1)
		l.Lost = lost
		done := run(ctx, l, s)
		synctest.Wait()
		start := time.Now()
		close(lost)
		cancel()
		ended(t, done, context.Canceled)
		if _, failures, _ := s.snapshot(); len(failures) != 0 || !time.Now().Equal(start) {
			t.Fatalf("%v after %v", failures, time.Since(start))
		}
	})
}

func TestALostLockStopsTheWorkBeforeTheCancellation(t *testing.T) {
	recordings := 0
	for name, work := range map[string]func(ctx context.Context) workloop.Outcome{
		"working": func(ctx context.Context) workloop.Outcome {
			<-ctx.Done()
			return workloop.Retry(ctx.Err())
		},
		"recording": func(context.Context) workloop.Outcome { return workloop.GiveUp("X") },
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(t *testing.T, ctx context.Context, _ context.CancelFunc) {
				s := newTable("a", "b")
				s.work = func(ctx context.Context, _ string) workloop.Outcome { return work(ctx) }
				s.record = func(ctx context.Context) error {
					recordings++
					<-ctx.Done()
					return ctx.Err()
				}
				lost := make(chan struct{})
				l, _ := newLoop(1)
				l.Lost = lost
				done := run(ctx, l, s)
				synctest.Wait()
				close(lost)
				ended(t, done, context.Canceled)
				if started, failures, _ := s.snapshot(); !reflect.DeepEqual(started, []string{"a"}) || len(failures) != 0 {
					t.Fatalf("%v %v", started, failures)
				}
			})
		})
	}
	if recordings != 1 {
		t.Fatalf("%d recordings", recordings)
	}
}

func TestNothingStartsOrIsRecordedAfterTheLockIsLost(t *testing.T) {
	bubble(t, func(t *testing.T, ctx context.Context, _ context.CancelFunc) {
		lost := make(chan struct{})
		s := newTable("a")
		s.work = func(context.Context, string) workloop.Outcome {
			close(lost)
			return workloop.GiveUp("X")
		}
		l, _ := newLoop(1)
		l.Lost = lost
		ended(t, run(ctx, l, s), context.Canceled)
		if _, failures, _ := s.snapshot(); len(failures) != 0 {
			t.Fatalf("%v", failures)
		}
		ended(t, run(ctx, l, s), context.Canceled)
		if started, _, _ := s.snapshot(); len(started) != 1 {
			t.Fatalf("%v", started)
		}
	})
}

func explode() { panic("secret value") }

func TestAPanicIsAFailedAttempt(t *testing.T) {
	for name, raise := range map[string]func(){
		"value":   explode,
		"runtime": func() { _ = []int{}[len(name(nil))] },
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(t *testing.T, ctx context.Context, _ context.CancelFunc) {
				s := newTable("a", "b")
				s.work = func(_ context.Context, id string) workloop.Outcome {
					if id == "a" {
						raise()
					}
					s.drop(id)
					return workloop.Done()
				}
				l, out := newLoop(1)
				run(ctx, l, s)
				synctest.Wait()
				started, failures, _ := s.snapshot()
				if !reflect.DeepEqual(started, []string{"a", "b"}) || len(failures) != 1 || failures[0] != (failure{"a", "Panic", false, 0}) {
					t.Fatalf("%v %v", started, failures)
				}
				if strings.Contains(out.String(), "secret") || !strings.Contains(out.String(), "class=Panic at=workloop_test.go:") {
					t.Fatalf("%s", out)
				}
			})
		})
	}
}

func name(any) string { return "" }

func TestAnErrorOfTheQuestionIsAskedAgain(t *testing.T) {
	bubble(t, func(t *testing.T, ctx context.Context, _ context.CancelFunc) {
		s := newTable("a")
		calls := 0
		s.dueErr = func() error {
			switch calls++; calls {
			case 1:
				return errors.New("secret")
			case 2:
				panic("secret")
			}
			return nil
		}
		l, out := newLoop(1)
		start := time.Now()
		run(ctx, l, s)
		synctest.Wait()
		if l.Idle() {
			t.Fatal("a loop that could not ask is idle")
		}
		for !l.Idle() {
			time.Sleep(time.Second)
			synctest.Wait()
		}
		if started, _, _ := s.snapshot(); len(started) != 1 || time.Since(start) != 2*time.Second {
			t.Fatalf("%v after %v", started, time.Since(start))
		}
		if strings.Contains(out.String(), "secret") || strings.Count(out.String(), "cannot read due rows") != 2 {
			t.Fatalf("%s", out)
		}
	})
}

type careless struct {
	*table
	answer []string
}

func (c careless) Due(context.Context, time.Time, []string, int) ([]string, error) {
	return c.answer, nil
}

func TestARowIsNeverPickedTwice(t *testing.T) {
	bubble(t, func(t *testing.T, ctx context.Context, cancel context.CancelFunc) {
		s := newTable()
		s.work = func(ctx context.Context, _ string) workloop.Outcome {
			<-ctx.Done()
			return workloop.Done()
		}
		l, _ := newLoop(3)
		done := make(chan error, 1)
		go func() { done <- l.Run(ctx, careless{s, []string{"a", "a", "b", "a", "c", "d"}}) }()
		time.Sleep(10 * time.Second)
		synctest.Wait()
		started, _, _ := s.snapshot()
		slices.Sort(started)
		if !reflect.DeepEqual(started, []string{"a", "b", "c"}) {
			t.Fatalf("%v", started)
		}
		cancel()
		ended(t, done, context.Canceled)
	})
}

func TestDrainFinishesRunningRowsAndTakesNoOther(t *testing.T) {
	bubble(t, func(t *testing.T, ctx context.Context, _ context.CancelFunc) {
		s := newTable("a", "b")
		s.work = func(context.Context, string) workloop.Outcome {
			time.Sleep(3 * time.Second)
			return workloop.Retry(fault.Value("x"))
		}
		l, _ := newLoop(1)
		done := run(ctx, l, s)
		synctest.Wait()
		l.Drain()
		synctest.Wait()
		if l.Idle() {
			t.Fatal("idle while a row is running")
		}
		time.Sleep(3 * time.Second)
		ended(t, done, nil)
		started, failures, _ := s.snapshot()
		if !l.Idle() || !reflect.DeepEqual(started, []string{"a"}) || len(failures) != 1 {
			t.Fatalf("%v %v", started, failures)
		}
	})
}

func TestALoopNeedsASlotAndAClock(t *testing.T) {
	for _, l := range []*workloop.Loop[string, string]{{Name: "x", Clock: clock.System{}}, {Name: "x", Slots: 1}} {
		if err := l.Run(t.Context(), newTable()); fault.KindOf(err) != "ValueError" {
			t.Errorf("%v", err)
		}
	}
}

func TestALoopWithoutALogWorks(t *testing.T) {
	bubble(t, func(t *testing.T, ctx context.Context, _ context.CancelFunc) {
		s := newTable("a")
		s.work = func(context.Context, string) workloop.Outcome { return workloop.Retry(errors.New("x")) }
		l, _ := newLoop(1)
		l.Log = nil
		run(ctx, l, s)
		synctest.Wait()
		if _, failures, _ := s.snapshot(); len(failures) != 1 {
			t.Fatalf("%v", failures)
		}
	})
}

func TestAFakeClockDrivesTheRetries(t *testing.T) {
	fake := clock.NewFake(time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC))
	start := fake.Now()
	s := &fakeSource{clock: fake, due: start}
	l := &workloop.Loop[int, int]{Name: "fake", Slots: 1, Clock: fake}
	s.finished = l.Drain
	if err := l.Run(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	if s.attempts != 3 || fake.Now().Sub(start) < 45*time.Second {
		t.Fatalf("%d attempts in %v", s.attempts, fake.Now().Sub(start))
	}
}

type fakeSource struct {
	mu       sync.Mutex
	clock    clock.Clock
	due      time.Time
	attempts int
	finished func()
}

func (s *fakeSource) Due(_ context.Context, now time.Time, busy []int, _ int) ([]int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(busy) > 0 || s.due.After(now) {
		return nil, nil
	}
	return []int{1}, nil
}

func (s *fakeSource) Key(id int) int { return id }

func (s *fakeSource) Do(context.Context, int) workloop.Outcome {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.attempts++; s.attempts == 3 {
		s.finished()
		return workloop.Done()
	}
	return workloop.Retry(errors.New("x"))
}

func (s *fakeSource) Later(context.Context, int, time.Time) error { return nil }

func (s *fakeSource) Fail(context.Context, int, string, bool, time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.due = s.clock.Now().Add(workloop.Delay(s.attempts, 15*time.Second, 15*time.Minute))
	return nil
}

func TestAWakeDuringTheQuestionIsNotLost(t *testing.T) {
	bubble(t, func(t *testing.T, ctx context.Context, _ context.CancelFunc) {
		s := newTable()
		l, _ := newLoop(1)
		l.Poll = time.Hour
		var idle []bool
		s.dueErr = func() error {
			idle = append(idle, l.Idle())
			if len(idle) == 1 {
				l.Wake()
			}
			return nil
		}
		run(ctx, l, s)
		synctest.Wait()
		if !reflect.DeepEqual(idle, []bool{false, false}) || !l.Idle() {
			t.Fatalf("%v", idle)
		}
	})
}
