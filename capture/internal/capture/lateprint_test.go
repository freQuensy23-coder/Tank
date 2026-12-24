package capture

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
)

func TestHyperliquidLatePrintLeavesTheStoredBarAlone(t *testing.T) {
	r := newRESTRig(t, "hyperliquid")
	minute := r.base.Add(5 * time.Minute)
	bar := r.stored(minute, true, 5, "")
	last := `{"trade_id":"907","ts":"2026-10-21T10:05:30Z","price":"100","side":"BUY"}`
	bar.LastTrade = &last
	r.mem.putBar(bar)
	late := func(after time.Duration) {
		r.s.reportLate(context.Background(), r.inst, minute, &normalize.Trade{
			InstrumentID: r.inst.ID, Venue: "hyperliquid", TradeID: "911", TS: minute.Add(after), Side: "BUY",
			Qty: pydec.MustParse("0.25"), Price: pydec.MustParse("101"),
		})
	}
	late(20 * time.Second)
	if lines := r.log.lines(map[string]any{"msg": "print after seal"}); len(lines) != 0 {
		t.Fatalf("a replayed print is reported: %v", lines)
	}
	late(45 * time.Second)
	if lines := r.log.lines(map[string]any{"msg": "print after seal"}); len(lines) != 1 {
		t.Fatalf("a print the venue does not list again is not reported: %v", lines)
	}
	if row := r.bar(minute); len(r.mem.queued) != 0 || !row.Complete || row.NBuy != 5 {
		t.Fatalf("a late print changed a complete bar: %+v", row)
	}
}

func TestFlushWaitsForTheWriterLock(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	held := false
	r.s.opt.CanWrite = func() bool { return held }
	r.s.points.PutFlow(r.stored(r.base, true, 1, ""))
	if err := r.s.flush(context.Background()); !errors.Is(err, ErrLockNotHeld) || r.mem.flushes != 0 || !r.s.LastFlush().IsZero() {
		t.Fatalf("a flush wrote without the writer lock: %v", err)
	}
	if status := r.s.Status(); status.LastFlushError != "writer lock not held: rows kept in memory" {
		t.Fatalf("%+v", status)
	}
	held = true
	if err := r.s.flush(context.Background()); err != nil || r.mem.flushes != 1 || len(r.mem.queued) != 0 {
		t.Fatalf("the queued row was not written once the lock was held again: %v", err)
	}
	if status := r.s.Status(); status.LastFlushError != "" || !r.s.LastFlush().Equal(r.clock.Now()) {
		t.Fatalf("%+v", status)
	}
}

func TestAFailedFlushShowsItsClassOnly(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	r.mem.flushErr = errors.New("password=hunter2 refused")
	_ = r.s.flush(context.Background())
	if status := r.s.Status(); status.LastFlushError == "" || status.LastFlushError == r.mem.flushErr.Error() {
		t.Fatalf("%+v", status)
	}
}

type frozenWriter struct {
	*memStore
	entered chan struct{}
}

func (f *frozenWriter) Flush(ctx context.Context) error {
	select {
	case f.entered <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestAFrozenFlushStopsNeitherTheTicksNorACallerWithADeadline(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	frozen := &frozenWriter{memStore: r.mem, entered: make(chan struct{}, 1)}
	r.s.writer = frozen
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = r.s.flush(ctx) }()
	<-frozen.entered
	ended := make(chan error, 1)
	go func() {
		r.s.tick(ctx)
		r.s.tick(ctx)
		limited, stop := context.WithTimeout(ctx, 20*time.Millisecond)
		defer stop()
		ended <- r.s.flush(limited)
	}()
	select {
	case err := <-ended:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a frozen flush holds the seconds of the capture")
	}
}
