package capture

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/flow"
	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

func (r *restRig) order(event string, anchor time.Time) rows.Target {
	target := rows.Target{
		EventID: event, TokenID: r.inst.TokenID, ActiveFrom: anchor, Anchor: anchor, BackfillStatus: rows.BackfillPending,
	}
	r.orders.targets = append(r.orders.targets, target)
	return target
}

func (r *restRig) obligations() []finished {
	r.t.Helper()
	r.orders.finishes = nil
	r.s.obligations(context.Background())
	r.s.wg.Wait()
	if err := r.mem.Flush(context.Background()); err != nil {
		r.t.Fatal(err)
	}
	return r.orders.finishes
}

func (r *restRig) candles(from, to time.Time) {
	for m := pytime.MinuteFloor(from); m.Before(to); m = m.Add(time.Minute) {
		one := pydec.FromInt(1)
		candle := marketdata.Kline{Instrument: normalize.Identity(r.inst), OpenTime: m, O: one, H: one, L: one, C: one, VolumeNative: one, Complete: true}
		r.mem.rows[candle.Key()] = candle
	}
}

func (r *restRig) history(anchor time.Time) {
	r.prints(1, anchor.Add(-25*time.Hour), anchor.Add(5*time.Minute), 20*time.Second)
	r.clock.set(anchor.Add(10 * time.Minute))
}

func TestAnOrderIsLoadedAndRecorded(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	anchor := r.base.Add(30 * time.Minute)
	r.history(anchor)
	r.order("EVT-1", anchor)
	done := r.obligations()
	if len(done) != 1 || done[0].status != rows.BackfillPartial || done[0].reason != "INCOMPLETE_VENUE_WINDOWS_EXCLUDED" {
		t.Fatalf("flow without candles is PARTIAL: %+v", done)
	}
	if !done[0].key.Anchor.Equal(anchor) || len(r.orders.claims) != 1 {
		t.Fatalf("claimed and finished for the loaded anchor: %+v %+v", r.orders.claims, done)
	}
	bars := r.mem.barsOf(r.inst.ID)
	for m := range 24 * 60 {
		if row := bars[anchor.Add(-time.Duration(m+1)*time.Minute)]; !row.Complete {
			t.Fatalf("minute %d before the anchor is complete from REST: %+v", m, row)
		}
	}
	if again := r.obligations(); len(again) != 0 || len(r.orders.claims) != 1 {
		t.Fatalf("a finished order ran again: %+v", again)
	}
}

func TestSubMinuteAnchorBackfillWithCompleteMinutesIsComplete(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	anchor := r.base.Add(30*time.Minute + 3884*time.Millisecond)
	r.history(anchor)
	r.candles(anchor.Add(-25*time.Hour), anchor.Add(time.Hour))
	r.order("EVT-1", anchor)
	if done := r.obligations(); len(done) != 1 || done[0].status != rows.BackfillComplete || done[0].reason != "" {
		t.Fatalf("complete minutes around a sub-minute anchor make a COMPLETE backfill: %+v", done)
	}
}

func TestBackfillPersistsPre24ReferenceIntoLiveSealedBar(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	anchor := r.base.Add(30 * time.Minute)
	boundary := anchor.Add(-24 * time.Hour)
	r.history(anchor)
	r.candles(anchor.Add(-25*time.Hour), anchor.Add(time.Hour))
	r.order("EVT-1", anchor)
	if done := r.obligations(); len(done) != 1 || done[0].status != rows.BackfillComplete {
		t.Fatalf("a fully backfilled exact-minute anchor is COMPLETE: %+v", done)
	}
	evidence := func() (total int) {
		for _, minute := range []time.Time{boundary.Add(-time.Minute), boundary} {
			if bar := r.bar(minute); bar != nil {
				points, err := flow.References(*bar)
				if err != nil {
					t.Fatal(err)
				}
				total += len(points)
			}
		}
		return total
	}
	if evidence() == 0 {
		t.Fatal("the reference before the window is not stored")
	}
	for _, minute := range []time.Time{boundary.Add(-time.Minute), boundary} {
		if bar := r.bar(minute); bar != nil {
			bar.ReferencePoints, bar.BoundarySegments = nil, nil
			r.mem.putBar(*bar)
			r.s.points.ForgetFlow(flow.KeyOf(r.inst.ID, minute))
		}
	}
	r.orders.targets = nil
	r.order("EVT-2", anchor)
	if done := r.obligations(); len(done) != 1 || done[0].status != rows.BackfillComplete || evidence() == 0 {
		t.Fatalf("a bar stored without the boundary still gets the reference: %+v", done)
	}
	put := r.mem.barsPut
	r.orders.targets = nil
	r.order("EVT-3", anchor)
	r.obligations()
	if r.mem.barsPut != put || evidence() == 0 {
		t.Fatalf("a rebuild that adds no evidence rewrites nothing: %d -> %d", put, r.mem.barsPut)
	}
}

func TestARunningOrderOfADeadProcessRunsAgain(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	anchor := r.base.Add(30 * time.Minute)
	r.history(anchor)
	r.order("EVT-1", anchor)
	r.orders.targets[0].BackfillStatus = rows.BackfillRunning
	if done := r.obligations(); len(done) != 1 || done[0].status != rows.BackfillPartial {
		t.Fatalf("%+v", done)
	}
}

func TestAnAnchorMovedDuringTheLoadLeavesTheNewOrderDue(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	anchor := r.base.Add(30 * time.Minute)
	moved := anchor.Add(-10 * time.Minute)
	r.history(anchor)
	r.order("EVT-1", anchor)
	once := false
	r.orders.onFinish = func() {
		if !once {
			once = true
			r.orders.mu.Lock()
			defer r.orders.mu.Unlock()
			r.orders.targets[0].Anchor, r.orders.targets[0].BackfillStatus = moved, rows.BackfillPending
		}
	}
	r.obligations()
	if r.orders.targets[0].BackfillStatus != rows.BackfillPending {
		t.Fatalf("the result of the old anchor was recorded for the new one: %+v", r.orders.targets[0])
	}
	select {
	case <-r.s.wake:
	default:
		t.Fatal("a moved order does not wake the reader of targets")
	}
	done := r.obligations()
	if len(done) != 1 || !done[0].key.Anchor.Equal(moved) || r.orders.targets[0].BackfillStatus != rows.BackfillPartial {
		t.Fatalf("the moved order: %+v", done)
	}
}

func TestAnOrderOfAMovedAnchorIsNotLoaded(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	target := r.order("EVT-1", r.base)
	r.orders.targets[0].Anchor = r.base.Add(time.Minute)
	r.s.runObligation(context.Background(), target)
	if r.v.calls != 0 || len(r.orders.finishes) != 0 {
		t.Fatalf("an order that moved before its claim was loaded: %d calls", r.v.calls)
	}
}

func TestAPanicWhileLoadingEndsTheOrderAsFailed(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	anchor := r.base.Add(30 * time.Minute)
	r.order("EVT-1", anchor)
	r.clock.set(anchor.Add(10 * time.Minute))
	r.v.onTrades = func() { panic("frame of the wrong shape") }
	done := r.obligations()
	if len(done) != 1 || done[0].status != rows.BackfillFailed || done[0].reason != "frame of the wrong shape" {
		t.Fatalf("%+v", done)
	}
	lines := r.log.lines(map[string]any{"class": "Panic"})
	if len(lines) == 0 || lines[0]["at"] == "" {
		t.Fatalf("the panic is not logged with its class and position: %v", r.log.records)
	}
	for _, line := range r.log.records {
		for name, value := range line {
			if value == "frame of the wrong shape" {
				t.Fatalf("the log holds the message of the failure in %s: %v", name, line)
			}
		}
	}
	r.v.onTrades = nil
	r.history(anchor)
	r.orders.targets[0].BackfillStatus = rows.BackfillPending
	if again := r.obligations(); len(again) != 1 || again[0].status != rows.BackfillPartial {
		t.Fatalf("a failed order asked again with the same anchor does not run: %+v", again)
	}
}

func TestUnreadableVenueStillEndsTheOrder(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	r.order("EVT-1", r.base)
	r.v.tradesErr = errors.New("api.exchange.coinbase.com: HTTP 503 ")
	if done := r.obligations(); len(done) != 1 || done[0].status != rows.BackfillPartial {
		t.Fatalf("%+v", done)
	}
}

type unreadableCandles struct {
	Series
	instrument string
}

func (u unreadableCandles) Klines(ctx context.Context, instrument string, start, end time.Time) ([]marketdata.Kline, error) {
	if instrument == u.instrument {
		return nil, errors.New("connection reset by peer")
	}
	return u.Series.Klines(ctx, instrument, start, end)
}

func TestAnOrderWithoutTheCandlesOfABenchmarkIsNotComplete(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	bitcoin := &venue.Instrument{ID: "coinbase:spot:BTC-USD", TokenID: "bitcoin:BTC", Venue: "coinbase", MarketType: "SPOT", Symbol: "BTC-USD", QuoteAsset: "USD", Active: true}
	r.s.opt.Instruments[bitcoin.ID], r.s.opt.Order = bitcoin, append(r.s.opt.Order, bitcoin.ID)
	r.s.opt.Tokens = map[string]map[string]any{bitcoin.TokenID: {"symbol": "BTC"}}
	r.s.series = unreadableCandles{r.s.series, bitcoin.ID}
	anchor := r.base.Add(30 * time.Minute)
	r.history(anchor)
	r.candles(anchor.Add(-25*time.Hour), anchor.Add(time.Hour))
	r.order("EVT-1", anchor)
	if done := r.obligations(); len(done) != 1 || done[0].status != rows.BackfillPartial || done[0].reason != windowsExcluded {
		t.Fatalf("the candles of BTC were not read, but the order is recorded as %+v", done)
	}
}

func TestExpiredOrdersAreLoadedAfterEveryActiveOne(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	anchor := r.base.Add(30 * time.Minute)
	r.history(anchor)
	r.order("EVT-expired", anchor)
	expired := anchor.Add(time.Minute)
	r.orders.targets[0].ExpiresAt = &expired
	r.order("EVT-active", anchor)
	if done := r.obligations(); len(done) != 1 || done[0].key.EventID != "EVT-active" {
		t.Fatalf("an expired order ran beside an active one: %+v", done)
	}
	if done := r.obligations(); len(done) != 1 || done[0].key.EventID != "EVT-expired" || done[0].status != rows.BackfillPartial {
		t.Fatalf("an expired order is finished too: %+v", done)
	}
}

func TestTheResultIsRecordedOnceTheDatabaseAnswersAgain(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	target := r.order("EVT-1", r.base)
	r.s.clock = clock.NewFake(r.clock.Now())
	calls := 0
	failing := func(context.Context) (bool, error) {
		calls++
		if calls < 4 {
			return false, errors.New("connection refused")
		}
		return true, nil
	}
	if !r.s.persistently(context.Background(), "backfill result not recorded", target, failing) || calls != 4 {
		t.Fatalf("recorded after %d calls", calls)
	}
	if lines := r.log.lines(map[string]any{"msg": "backfill result not recorded"}); len(lines) != 3 {
		t.Fatalf("failures logged: %v", lines)
	}
	if waited := r.s.clock.Mono(); waited < 7*time.Second || waited > 30*time.Second {
		t.Fatalf("pauses between the attempts: %v", waited)
	}
}

func TestTwoOrdersOfOneAnchorRunOnceEach(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	target := r.order("EVT-1", r.base)
	if !r.s.oblige(keyOf(target)) || r.s.oblige(keyOf(target)) {
		t.Fatal("one order runs twice at once")
	}
	target.Anchor = target.Anchor.Add(time.Second)
	if !r.s.oblige(keyOf(target)) {
		t.Fatal("the order of a new anchor waits for the old one")
	}
}

func TestKlineAuditsSpreadAcrossTheHour(t *testing.T) {
	order := make([]string, 51)
	for i := range order {
		order[i] = "venue:spot:I" + strconv.Itoa(i)
	}
	s := &Service{opt: Options{Order: order}}
	seen := map[time.Duration]bool{}
	var last time.Duration
	for _, iid := range order {
		d := s.auditOffset(iid)
		if d < time.Minute || d >= time.Minute+time.Hour || seen[d] {
			t.Fatalf("every instrument audits at its own point inside the first hour: %s at %v", iid, d)
		}
		if last > 0 && d-last < time.Minute {
			t.Fatalf("neighbouring audits start at least a minute apart: %v after %v", d, last)
		}
		seen[d], last = true, d
	}
}

func TestKlineAuditWaitsForNoRepairSlot(t *testing.T) {
	s := &Service{slots: make(chan struct{}, 1)}
	s.slots <- struct{}{}
	if s.auditKlines(context.Background(), &venue.Instrument{ID: "bybit:spot:BTCUSDT"}) {
		t.Fatal("no audit runs without a free repair slot")
	}
}
