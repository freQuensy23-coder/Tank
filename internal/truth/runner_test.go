package truth

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type bench struct {
	*runner
	t       *testing.T
	clock   *clock.Fake
	started chan request
	release chan error
	log     strings.Builder
}

func newBench(t *testing.T) *bench {
	b := &bench{t: t, clock: testkit.Clock(), started: make(chan request, 16), release: make(chan error)}
	b.runner = newRunner(func(ctx context.Context, r request) (*rows.Analysis, error) {
		b.started <- r
		select {
		case err := <-b.release:
			return &rows.Analysis{TokenID: r.tokenID, Cutoff: r.cutoff, Truth: record.Record{"token": r.tokenID}}, err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}, b.clock, slog.New(slog.NewTextHandler(&b.log, nil)))
	t.Cleanup(b.close)
	return b
}

type answer struct {
	analysis *rows.Analysis
	err      error
}

func (b *bench) ask(ctx context.Context, r request, urgent bool) <-chan answer {
	out := make(chan answer, 1)
	c, err := b.join(ctx, r, urgent)
	if err != nil {
		out <- answer{err: err}
		return out
	}
	go func() {
		analysis, err := b.await(ctx, c)
		out <- answer{analysis, err}
	}()
	return out
}

func (b *bench) queued(n int) {
	b.t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.queue) != n {
		b.t.Fatalf("%d calculations wait, want %d", len(b.queue), n)
	}
}

func of(token string, after time.Duration) request {
	return request{"EVT-1", token, testkit.Now().Truncate(time.Minute).Add(after)}
}

func (b *bench) begun(token string) {
	b.t.Helper()
	if got := <-b.started; got.tokenID != token {
		b.t.Fatalf("%s is calculated, want %s", got.tokenID, token)
	}
}

func (b *bench) answered(from <-chan answer, token string) *rows.Analysis {
	b.t.Helper()
	got := <-from
	if got.err != nil || got.analysis == nil || got.analysis.TokenID != token {
		b.t.Fatalf("answer %+v, want the analysis of %s", got, token)
	}
	return got.analysis
}

func TestAServiceNeedsAllItsParts(t *testing.T) {
	if _, err := New(Deps{Clock: testkit.Clock(), Log: slog.New(slog.DiscardHandler)}); err == nil {
		t.Fatal("a service without a store was built")
	}
}

func TestToolCallsGoBeforeRefreshesAndOneAtATime(t *testing.T) {
	b, ctx := newBench(t), testkit.Context(t)
	first := b.ask(ctx, of("A", 0), true)
	b.begun("A")
	refresh := b.ask(ctx, of("B", 0), false)
	b.queued(1)
	tool := b.ask(ctx, of("C", 0), true)
	b.queued(2)
	if len(b.started) != 0 {
		t.Fatal("two calculations run at once")
	}
	b.release <- nil
	b.answered(first, "A")
	b.begun("C")
	b.release <- nil
	b.answered(tool, "C")
	b.begun("B")
	b.release <- nil
	b.answered(refresh, "B")
}

func TestEqualRequestsShareOneCalculation(t *testing.T) {
	b, ctx := newBench(t), testkit.Context(t)
	first := b.ask(ctx, of("A", 0), true)
	b.begun("A")
	second := b.ask(ctx, of("A", 30*time.Second), true)
	other := b.ask(ctx, of("A", time.Minute), true)
	b.queued(1)
	joined := make(chan struct{})
	go func() { defer close(joined); b.answered(second, "A").Truth["token"] = "changed" }()
	b.release <- nil
	<-joined
	if own := b.answered(first, "A"); own.Truth["token"] != "A" {
		t.Error("two callers hold one document")
	}
	b.begun("A")
	b.release <- nil
	b.answered(other, "A")
	if len(b.started) != 0 {
		t.Error("an equal request was calculated again")
	}
}

func TestARefreshNeverSharesACalculationThatBeganBeforeIt(t *testing.T) {
	b, ctx := newBench(t), testkit.Context(t)
	tool := b.ask(ctx, of("A", 0), true)
	b.begun("A")
	refresh, again := b.ask(ctx, of("A", 0), false), b.ask(ctx, of("A", 0), false)
	b.queued(1)
	b.release <- nil
	b.answered(tool, "A")
	b.begun("A")
	b.release <- nil
	b.answered(refresh, "A")
	b.answered(again, "A")
}

func TestAToolCallRaisesTheRefreshItJoins(t *testing.T) {
	b, ctx := newBench(t), testkit.Context(t)
	first := b.ask(ctx, of("A", 0), true)
	b.begun("A")
	other := b.ask(ctx, of("B", 0), false)
	b.queued(1)
	refresh := b.ask(ctx, of("C", 0), false)
	b.queued(2)
	tool := b.ask(ctx, of("C", 0), true)
	b.release <- nil
	b.answered(first, "A")
	b.begun("C")
	b.release <- nil
	b.answered(refresh, "C")
	b.answered(tool, "C")
	b.begun("B")
	b.release <- nil
	b.answered(other, "B")
}

func TestACallerThatLeavesDoesNotStopTheCalculation(t *testing.T) {
	b := newBench(t)
	leaving, leave := context.WithCancel(testkit.Context(t))
	left := b.ask(leaving, of("A", 0), true)
	b.begun("A")
	leave()
	if got := <-left; !errors.Is(got.err, context.Canceled) {
		t.Fatalf("the caller got %v", got.err)
	}
	stayed := b.ask(testkit.Context(t), of("A", 0), true)
	select {
	case got := <-stayed:
		t.Fatalf("the calculation ended with its first caller: %+v", got)
	case b.release <- nil:
	}
	b.answered(stayed, "A")
}

func TestAFailureIsTriedOnceMoreAfterTwoSeconds(t *testing.T) {
	for _, second := range []error{nil, fault.Value("again")} {
		b := newBench(t)
		began := b.clock.Now()
		asked := b.ask(testkit.Context(t), of("A", 0), true)
		b.begun("A")
		b.release <- fault.Runtime("once")
		b.begun("A")
		b.release <- second
		got := <-asked
		if !errors.Is(got.err, second) {
			t.Errorf("after the second try: %v, want %v", got.err, second)
		}
		if waited := b.clock.Now().Sub(began); waited != retryPause {
			t.Errorf("the pause was %s", waited)
		}
		if len(b.started) != 0 {
			t.Error("a third try was made")
		}
	}
}

func TestAPanicIsAFailureWithItsPlace(t *testing.T) {
	var log strings.Builder
	r := newRunner(func(context.Context, request) (*rows.Analysis, error) { panic("secret") }, testkit.Clock(), slog.New(slog.NewTextHandler(&log, nil)))
	_, err := r.compute(testkit.Context(t), of("A", 0))
	r.close()
	if fault.KindOf(err) != string(fault.Panic) || !strings.Contains(log.String(), "runner_test.go:") || strings.Contains(log.String(), "secret") {
		t.Errorf("error %v, log %s", err, log.String())
	}
}

func TestTheWholeTimeIsLimitedInTheQueueToo(t *testing.T) {
	b, ctx := newBench(t), testkit.Context(t)
	running := b.ask(ctx, of("A", 0), true)
	b.begun("A")
	b.mu.Lock()
	b.most = 20 * time.Millisecond
	b.mu.Unlock()
	got := <-b.ask(ctx, of("B", 0), true)
	if fault.KindOf(got.err) != string(fault.TimeoutError) {
		t.Errorf("a queued request ended with %v", got.err)
	}
	b.release <- nil
	b.answered(running, "A")
	got = <-b.ask(ctx, of("C", 0), true)
	b.begun("C")
	if fault.KindOf(got.err) != string(fault.TimeoutError) || !errors.Is(got.err, context.DeadlineExceeded) {
		t.Errorf("a running calculation ended with %v", got.err)
	}
}

func TestCloseEndsEverythingAndRefusesMore(t *testing.T) {
	b, ctx := newBench(t), testkit.Context(t)
	running := b.ask(ctx, of("A", 0), true)
	b.begun("A")
	waiting := b.ask(ctx, of("B", 0), false)
	b.queued(1)
	b.close()
	for _, asked := range []<-chan answer{running, waiting, b.ask(ctx, of("C", 0), true)} {
		if got := <-asked; !errors.Is(got.err, errClosed) {
			t.Errorf("after close: %v", got.err)
		}
	}
}

func TestALostLockCancelsEveryCalculationAtOnce(t *testing.T) {
	b, ctx := newBench(t), testkit.Context(t)
	lost := make(chan struct{})
	b.lost = lost
	running := b.ask(ctx, of("A", 0), true)
	b.begun("A")
	waiting := b.ask(ctx, of("B", 0), false)
	b.queued(1)
	close(lost)
	for _, asked := range []<-chan answer{running, waiting} {
		select {
		case got := <-asked:
			if !errors.Is(got.err, errClosed) {
				t.Errorf("after the lock was lost: %v", got.err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a calculation outlives the lock")
		}
	}
}

func TestManyCallersAtOnce(t *testing.T) {
	var running, most, calls int
	var mu sync.Mutex
	r := newRunner(func(_ context.Context, asked request) (*rows.Analysis, error) {
		mu.Lock()
		running, calls = running+1, calls+1
		most = max(most, running)
		mu.Unlock()
		defer func() { mu.Lock(); running--; mu.Unlock() }()
		return &rows.Analysis{TokenID: asked.tokenID}, nil
	}, testkit.Clock(), slog.New(slog.DiscardHandler))
	defer r.close()
	var callers sync.WaitGroup
	for i := range 200 {
		callers.Go(func() {
			token := string(rune('A' + i%5))
			got, err := r.submit(testkit.Context(t), of(token, 0), i%3 != 0)
			if err != nil || got.TokenID != token {
				t.Errorf("%s: %+v, %v", token, got, err)
			}
		})
	}
	callers.Wait()
	if most != 1 || calls > 200 {
		t.Errorf("%d at once, %d calls", most, calls)
	}
}
