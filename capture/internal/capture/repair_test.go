package capture

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

func TestARepairIsStoredBeforeItAnswers(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	r.prints(1, r.base.Add(-2*time.Hour), r.base.Add(40*time.Minute), 30*time.Second)
	found, err := r.s.Repair(context.Background(), r.inst.TokenID, r.base.Add(20*time.Second), r.base.Add(30*time.Minute), 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if got := found[r.inst.ID]; len(found) != 1 || got.IncompleteBefore != 30 || got.IncompleteAfter != 0 {
		t.Fatalf("30 missing minutes repaired: %+v", found)
	}
	if len(r.mem.queued) != 0 || len(r.mem.barsOf(r.inst.ID)) != 30 {
		t.Fatalf("%d rows still in memory, %d bars stored", len(r.mem.queued), len(r.mem.barsOf(r.inst.ID)))
	}
}

func TestARepairThatCannotBeStoredIsAFailure(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	r.prints(1, r.base.Add(-2*time.Hour), r.base.Add(40*time.Minute), 30*time.Second)
	r.mem.flushErr = errors.New("clickhouse is away")
	if _, err := r.s.Repair(context.Background(), r.inst.TokenID, r.base, r.base.Add(30*time.Minute), time.Second); !errors.Is(err, r.mem.flushErr) {
		t.Fatalf("got %v", err)
	}
}

func TestAnExhaustedRepairReportsWhatIsLeftAndStoresWhatItRead(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	r.prints(1, r.base.Add(-26*time.Hour), r.base.Add(40*time.Minute), 30*time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	r.v.onTrades = func() {
		if r.v.calls == 2 {
			cancel()
		}
	}
	found, err := r.s.Repair(ctx, r.inst.TokenID, r.base.Add(-5*time.Hour), r.base.Add(30*time.Minute), 0)
	got := found[r.inst.ID]
	if err != nil || got.IncompleteBefore != 330 || got.IncompleteAfter == 0 || got.IncompleteAfter >= 330 {
		t.Fatalf("%+v %v", found, err)
	}
	if len(r.mem.queued) != 0 {
		t.Fatalf("%d rows of a cut repair were not stored", len(r.mem.queued))
	}
}

func TestAStoppedServiceRepairsNothing(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	r.s.stop()
	if _, err := r.s.Repair(context.Background(), r.inst.TokenID, r.base, r.base.Add(time.Minute), time.Second); !errors.Is(err, ErrStopped) {
		t.Fatalf("got %v", err)
	}
}

func TestRepairOrderIsReferenceThenSpotThenPerpetuals(t *testing.T) {
	inst := func(name, kind string) *venue.Instrument {
		return &venue.Instrument{ID: name + ":" + kind, Venue: name, MarketType: kind}
	}
	list := []*venue.Instrument{
		inst("bybit", "PERP_LINEAR"), inst("kraken", "SPOT"), inst("binance", "SPOT"), inst("unknown", "SPOT"), inst("okx", "SPOT"),
	}
	hi := time.Date(2026, 10, 21, 10, 0, 0, 0, time.UTC)
	found := phases(list, hi.Add(-30*time.Hour), hi)
	ids := func(p phase) (names []string) {
		for _, inst := range p.group {
			names = append(names, inst.ID)
		}
		return names
	}
	if len(found) != 4 || len(ids(found[0])) != 1 || ids(found[0])[0] != "binance:SPOT" || !found[0].reserved ||
		len(ids(found[1])) != 3 || ids(found[2])[0] != "bybit:PERP_LINEAR" || len(ids(found[3])) != 5 {
		t.Fatalf("%+v", found)
	}
	if !found[0].lo.Equal(hi.Add(-24*time.Hour)) || !found[3].hi.Equal(found[0].lo) || !found[3].lo.Equal(hi.Add(-30*time.Hour)) {
		t.Fatalf("the last day comes before the older part: %+v", found)
	}
}

func TestUnrepairedSkipsOnlyTriedMinutes(t *testing.T) {
	r := newRESTRig(t, "binance")
	lo := r.base
	hi := lo.Add(60 * time.Minute)
	for m := range 60 {
		switch {
		case m >= 20 && m < 25, m >= 57:
		case m == 40:
			r.stored(minuteOf(lo, m), false, 1, BybitLimit)
		case m == 41:
			r.stored(minuteOf(lo, m), false, 1, RepairIncomplete)
		case m == 42:
			r.stored(minuteOf(lo, m), false, 1, "NO_LISTED_TRADE_BACKFILL")
		default:
			r.stored(minuteOf(lo, m), true, 1, "")
		}
	}
	got := r.s.unrepaired(context.Background(), r.inst.ID, lo, hi)
	want := []span{{minuteOf(lo, 20), minuteOf(lo, 25)}, {minuteOf(lo, 41), minuteOf(lo, 42)}, {minuteOf(lo, 57), hi}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if !got[i].start.Equal(want[i].start) || !got[i].end.Equal(want[i].end) {
			t.Fatalf("run %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestRepairRecordsReasonOnFullStoredBar(t *testing.T) {
	r := newRESTRig(t, "hyperliquid")
	minute := r.base.Add(5 * time.Minute)
	r.stored(minute, false, 7, "")
	r.s.repairInstrument(context.Background(), r.inst, minute, minute.Add(time.Minute), true)
	bar := r.bar(minute)
	if bar == nil || reasonOf(*bar) != "NO_LISTED_TRADE_BACKFILL" || bar.NBuy != 7 || bar.BuyQty.String() != "2" {
		t.Fatalf("bar = %+v", bar)
	}
}

func TestStartupRepairsCoverTheWindowsOfEveryTarget(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	r.prints(1, r.base.Add(-26*time.Hour), r.base.Add(40*time.Minute), time.Minute)
	first, second := r.base.Add(-time.Hour), r.base.Add(10*time.Minute)
	targets := []rows.Target{{EventID: "E2", TokenID: r.inst.TokenID, Anchor: second}, {EventID: "E1", TokenID: r.inst.TokenID, Anchor: first}}
	r.s.startupRepairs(context.Background(), targets, r.base.Add(30*time.Minute))
	bars := r.mem.barsOf(r.inst.ID)
	for m := first.Add(-24 * time.Hour); m.Before(r.base.Add(30 * time.Minute)); m = m.Add(time.Minute) {
		if !bars[m].Complete {
			t.Fatalf("minute %v is not repaired", m)
		}
	}
	if len(bars) != 25*60+30 {
		t.Fatalf("%d bars stored", len(bars))
	}
}

type countingRaw struct{ adds, flushes int }

func (c *countingRaw) Add(*normalize.Trade)                   { c.adds++ }
func (c *countingRaw) Flush(context.Context, time.Time) error { c.flushes++; return nil }

func TestStandbyWritesNothingUntilLeading(t *testing.T) {
	r := newRESTRig(t, "binance")
	leading := make(chan struct{})
	holding := false
	raw := &countingRaw{}
	r.s.opt.Leading, r.s.opt.CanWrite, r.s.opt.Raw = leading, func() bool { return holding }, raw
	r.order("EVT-1", r.base)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r.s.leading() || r.s.waitLeading(ctx) {
		t.Fatal("leading before the lock")
	}
	r.s.flushRaw(context.Background())
	r.s.readTargets(context.Background())
	r.s.wg.Wait()
	if raw.flushes != 0 || len(r.orders.claims) != 0 || r.mem.flushes != 0 {
		t.Fatal("a standby process wrote")
	}
	if _, hot := r.s.hot(r.inst.TokenID); !hot {
		t.Fatal("a standby process does not follow the targets")
	}
	holding = true
	close(leading)
	r.s.flushRaw(context.Background())
	r.s.readTargets(context.Background())
	r.s.obligations(context.Background())
	r.s.mu.Lock()
	for _, g := range r.s.groups {
		g.cancel()
	}
	r.s.mu.Unlock()
	r.s.wg.Wait()
	if !r.s.leading() || raw.flushes != 1 || len(r.orders.claims) != 1 {
		t.Fatalf("the leader: %d flushes, %d claims", raw.flushes, len(r.orders.claims))
	}
}

func TestARepairOutOfBudgetCountsWhatItNeverRead(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	found, err := r.s.Repair(ctx, r.inst.TokenID, r.base, r.base.Add(30*time.Minute), 0)
	if got := found[r.inst.ID]; err != nil || got.IncompleteBefore != 30 || got.IncompleteAfter != 30 {
		t.Fatalf("%+v %v", found, err)
	}
	if r.v.calls != 0 {
		t.Fatalf("%d calls to the venue without a budget", r.v.calls)
	}
}
