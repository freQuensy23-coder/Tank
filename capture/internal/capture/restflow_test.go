package capture

import (
	"context"
	"log/slog"
	"strconv"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type restRig struct {
	t      *testing.T
	clock  *testClock
	mem    *memStore
	orders *memOrders
	log    *journal
	v      *fakeVenue
	s      *Service
	inst   *venue.Instrument
	base   time.Time
}

func newRESTRig(t *testing.T, venueName string) *restRig {
	base := time.Date(2026, 10, 21, 10, 0, 0, 0, time.UTC)
	inst := &venue.Instrument{ID: venueName + ":spot:TEST", TokenID: "test:TEST", Venue: venueName, MarketType: "SPOT", Symbol: "TEST-USD", QuoteAsset: "USD", Active: true}
	v := &fakeVenue{inst: inst}
	mem := newMemStore()
	clock := newTestClock(base.Add(40 * time.Minute))
	r := &restRig{t: t, clock: clock, mem: mem, v: v, inst: inst, base: base, log: &journal{}, orders: &memOrders{clock: clock}}
	r.serve(inst)
	return r
}

func (r *restRig) serve(inst *venue.Instrument) {
	r.s = New(Options{
		Instruments: map[string]*venue.Instrument{inst.ID: inst}, Order: []string{inst.ID}, Log: slog.New(r.log),
	}, r.mem, r.orders, r.mem, fakeVenues{r.v}, nil, r.clock)
	ctx, cancel := context.WithCancel(context.Background())
	r.s.begin(ctx)
	r.t.Cleanup(func() {
		cancel()
		r.s.stop()
	})
}

func (r *restRig) prints(first int64, from, to time.Time, every time.Duration) {
	id := first
	for at := from; at.Before(to); at = at.Add(every) {
		r.v.trades = append(r.v.trades, fakeTrade{id: id, ts: at, buy: id%3 != 0})
		id++
	}
}

func (r *restRig) repair(lo, hi time.Time) {
	r.s.runRepair(context.Background(), r.inst, &repairJob{start: lo, end: hi, reason: "TEST", spans: []span{{lo, hi}}})
	if err := r.mem.Flush(context.Background()); err != nil {
		r.t.Fatal(err)
	}
}

func (r *restRig) bar(minute time.Time) *marketdata.FlowBar {
	if bar, stored := r.mem.barsOf(r.inst.ID)[minute]; stored {
		return &bar
	}
	return nil
}

func (r *restRig) stored(minute time.Time, complete bool, count uint32, reason string) marketdata.FlowBar {
	bar := marketdata.FlowBar{
		Instrument: normalize.Identity(r.inst), MinuteStart: minute, Complete: complete, NBuy: count,
		BuyQty: pydec.FromInt(2), SumSqQty: pydec.FromInt(4),
	}
	if reason != "" {
		bar.GapReason = &reason
	}
	r.mem.putBar(bar)
	return bar
}

func TestCoinbaseBackwardPagingRebuildsProvenMinutes(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	r.prints(1000, r.base.Add(-5*time.Minute), r.base.Add(32*time.Minute), time.Second)
	r.repair(r.base, r.base.Add(30*time.Minute))
	for m := 0; m < 30; m++ {
		row := r.bar(minuteOf(r.base, m))
		if row == nil || !row.Complete || row.NBuy+row.NSell != 60 {
			t.Fatalf("minute %d rebuilt complete from 60 prints: %v", m, row)
		}
	}
	if gaps := r.log.gaps("RECONNECT"); len(gaps) != 0 {
		t.Fatalf("an exhausted range records no gap: %v", gaps)
	}

	writes := r.mem.barsPut
	r.repair(r.base, r.base.Add(30*time.Minute))
	if r.mem.barsPut != writes {
		t.Fatalf("a rebuild that reproduces stored bars rewrote them: %d -> %d", writes, r.mem.barsPut)
	}
}

func TestOKXPagingRunningOutIsNotSuccess(t *testing.T) {
	r := newRESTRig(t, "okx")
	r.prints(1, r.base.Add(-5*time.Minute), r.base.Add(32*time.Minute), 2*time.Second)
	r.v.retention = r.base.Add(12 * time.Minute)
	r.repair(r.base, r.base.Add(30*time.Minute))
	if bars := r.mem.barsOf(r.inst.ID); len(bars) != 0 {
		t.Fatalf("an unexhausted range proves nothing and writes no bar: %d bars", len(bars))
	}
	if gaps := r.log.gaps("RECONNECT"); len(gaps) != 1 || gaps[0]["reason"] != "CHECKPOINT_RANGE_NOT_EXHAUSTED" {
		t.Fatalf("the unexhausted range is an explicit gap: %v", gaps)
	}
}

func TestBinanceIDHoleInRESTKeepsBothMinutesIncomplete(t *testing.T) {
	r := newRESTRig(t, "binance")
	r.prints(1, r.base.Add(-2*time.Minute), r.base.Add(12*time.Minute), time.Second)

	hole := r.base.Add(4*time.Minute + 59*time.Second)
	kept := r.v.trades[:0]
	for _, tr := range r.v.trades {
		if !tr.ts.Equal(hole) {
			kept = append(kept, tr)
		}
	}
	r.v.trades = kept
	r.repair(r.base, r.base.Add(10*time.Minute))
	for m := 0; m < 10; m++ {
		row := r.bar(minuteOf(r.base, m))
		inHole := m == 4 || m == 5
		if row == nil || row.Complete == inHole {
			t.Fatalf("minute %d (hole minutes 4 and 5 incomplete): %v", m, row)
		}
		if inHole && reasonOf(*row) != "REST_TRADE_ID_GAP" {
			t.Fatalf("hole minute names its gap: %v", reasonOf(*row))
		}
	}
	if gaps := r.log.gaps("TRADE_INTEGRITY"); len(gaps) != 1 {
		t.Fatalf("the hole is recorded: %v", gaps)
	}
}

func TestARepairReplacesStoredBarsOnlyWithBetterOnes(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	r.prints(1000, r.base.Add(-5*time.Minute), r.base.Add(12*time.Minute), time.Second)
	r.stored(minuteOf(r.base, 2), true, 1, "")
	r.stored(minuteOf(r.base, 3), false, 59, "STREAM_DISCONNECTED: x")
	r.stored(minuteOf(r.base, 4), false, 10, Unproven)
	r.repair(r.base, r.base.Add(10*time.Minute))
	for m := range 10 {
		row := r.bar(minuteOf(r.base, m))
		if row == nil || !row.Complete || row.GapReason != nil || row.NBuy+row.NSell != 60 {
			t.Fatalf("minute %d: %+v", m, row)
		}
	}
}

func TestCompleteStoredBarNeverDowngraded(t *testing.T) {
	r := newRESTRig(t, "binance")
	r.prints(1, r.base.Add(-2*time.Minute), r.base.Add(12*time.Minute), time.Second)
	minute := minuteOf(r.base, 3)
	r.stored(minute, true, 40, "")

	kept := r.v.trades[:0]
	for _, tr := range r.v.trades {
		if !tr.ts.Equal(minute.Add(30 * time.Second)) {
			kept = append(kept, tr)
		}
	}
	r.v.trades = kept
	r.repair(r.base, r.base.Add(10*time.Minute))
	if row := r.bar(minute); !row.Complete || row.NBuy != 40 {
		t.Fatalf("a complete stored bar was replaced by an incomplete rebuild: %v", row)
	}
}

func TestKrakenQuietWindowProvenByConsecutiveIDs(t *testing.T) {
	r := newRESTRig(t, "kraken")
	r.v.trades = []fakeTrade{
		{id: 10, ts: r.base.Add(-90 * time.Second), buy: true},
		{id: 11, ts: r.base.Add(12 * time.Minute), buy: false},
	}
	r.repair(r.base, r.base.Add(10*time.Minute))
	for m := 0; m < 10; m++ {
		row := r.bar(minuteOf(r.base, m))
		if row == nil || !row.Complete || !empty(*row) {
			t.Fatalf("quiet Kraken minute %d proven empty: %v", m, row)
		}
	}

	r = newRESTRig(t, "kraken")
	r.v.trades = []fakeTrade{
		{id: 10, ts: r.base.Add(-90 * time.Second), buy: true},
		{id: 12, ts: r.base.Add(12 * time.Minute), buy: false},
	}
	r.repair(r.base, r.base.Add(10*time.Minute))
	if bars := r.mem.barsOf(r.inst.ID); len(bars) != 0 {
		t.Fatalf("a window behind an ID hole proves nothing: %d bars", len(bars))
	}
}

func TestSweepRepairsOKXSwapWithDiscoveredContractMultiplier(t *testing.T) {
	r := newRESTRig(t, "okx")
	swap := &venue.Instrument{ID: "okx:perp_linear:TEST-USD-SWAP", TokenID: r.inst.TokenID, Venue: "okx", MarketType: "PERP_LINEAR", Symbol: "TEST-USD-SWAP", QuoteAsset: "USD", Active: true}
	r.inst, r.v.inst, r.v.multiplier = swap, swap, "0.01"
	r.serve(swap)
	r.prints(1, r.base.Add(-2*time.Minute), r.base.Add(12*time.Minute), time.Second)
	r.s.repairUnrepaired(context.Background(), swap.TokenID, r.base, r.base.Add(10*time.Minute), true)
	if err := r.mem.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if gaps := r.log.gaps("PRE_EVENT_FLOW"); len(gaps) != 0 {
		t.Fatalf("the sweep normalizes swap prints with the discovered ctVal: %v", gaps)
	}
	for m := 0; m < 10; m++ {
		row := r.bar(minuteOf(r.base, m))
		if row == nil || !row.Complete || row.NBuy+row.NSell != 60 {
			t.Fatalf("swap minute %d rebuilt complete from 60 prints: %v", m, row)
		}
		if qty := row.BuyQty.String(); qty != "0.80" {
			t.Fatalf("swap minute %d sizes are contracts times ctVal: buy_qty %s", m, qty)
		}
	}
}

func TestAHandoffRetryRebuildsWholeMinutes(t *testing.T) {
	for _, name := range []string{"binance", "coinbase", "kraken"} {
		r := newRESTRig(t, name)
		r.prints(1000, r.base.Add(-5*time.Minute+500*time.Millisecond), r.base.Add(12*time.Minute), time.Second)
		if err := r.s.handoff(context.Background(), r.inst, r.base.Add(2*time.Minute+30*time.Second), minuteOf(r.base, 5), 1); err != nil {
			t.Fatal(err)
		}
		if err := r.mem.Flush(context.Background()); err != nil {
			t.Fatal(err)
		}
		if gaps := r.log.gaps("TRADE_INTEGRITY"); len(gaps) != 0 {
			t.Errorf("%s: a listing without holes: %v", name, gaps)
		}
		for m := 2; m < 5; m++ {
			if row := r.bar(minuteOf(r.base, m)); row == nil || !row.Complete || row.NBuy+row.NSell != 60 {
				t.Errorf("%s minute %d: %+v", name, m, row)
			}
		}
	}
}

func TestAHandoffHoleIsAskedAgainAndHeals(t *testing.T) {
	r := newRESTRig(t, "binance")
	clock := newStepClock(r.base.Add(40 * time.Minute))
	r.s.clock = clock
	r.prints(1000, r.base.Add(-5*time.Minute), r.base.Add(5*time.Minute), time.Second)
	whole := r.v.trades
	r.v.trades = whole[:(5+4)*60+20]
	before, after := whole[(5+4)*60+19], whole[(5+4)*60+40]
	r.s.retryHandoff(r.inst, minuteOf(r.base, 5), &checkpoint{since: r.base}, []gapPair{{
		&normalize.Trade{TradeID: strconv.FormatInt(before.id, 10), TS: before.ts},
		&normalize.Trade{TradeID: strconv.FormatInt(after.id, 10), TS: after.ts},
	}}, pagingInfo{restLast: before.id, restLastSet: true})
	r.v.trades = whole
	clock.wake(t, HandoffRetry)
	testkit.Eventually(t, 5*time.Second, func() bool {
		if err := r.mem.Flush(context.Background()); err != nil {
			t.Fatal(err)
		}
		row := r.bar(minuteOf(r.base, 4))
		return row != nil && row.Complete && row.NBuy+row.NSell == 60
	})
}
