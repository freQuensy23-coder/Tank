package capture

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/flow"
	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func okxPrint(id int64, ts time.Time) string {
	data, _ := json.Marshal(map[string]any{
		"arg": map[string]any{"channel": "trades", "instId": "TEST-USD"},
		"data": []any{map[string]any{
			"instId": "TEST-USD", "tradeId": strconv.FormatInt(id, 10), "px": "10.5", "sz": "2", "side": "buy",
			"ts": strconv.FormatInt(ts.UnixMilli(), 10),
		}},
	})
	return string(data)
}

func TestPrintsBetweenTheSubscriptionAndTheFirstFrameAreNotLost(t *testing.T) {
	r := newLiveRig(t, "okx", "SPOT")
	base := r.clock.Now()
	r.clock.set(at(base, 10))
	r.hot()
	conn := r.conn()
	r.state("CONNECTED")
	r.venue.trades = []fakeTrade{
		{id: 1, ts: at(base, -30), buy: true},
		{id: 2, ts: at(base, 5), buy: true},
		{id: 3, ts: at(base, 10.4), buy: true},
		{id: 4, ts: at(base, 11), buy: true},
		{id: 5, ts: at(base, 61), buy: true},
	}
	conn.frames <- okxPrint(4, at(base, 11))
	testkit.Eventually(t, time.Minute, func() bool {
		row := r.state("CONNECTED")
		return row.LastTradeID != nil && *row.LastTradeID == "4"
	})
	r.clock.set(at(base, 20))
	r.clock.wake(t, joinLag+repairLag)
	r.clock.set(at(base, 62))
	conn.frames <- okxPrint(5, at(base, 61))
	testkit.Eventually(t, time.Minute, func() bool {
		r.s.seal.Tick(r.clock.Now())
		if err := r.mem.Flush(context.Background()); err != nil {
			t.Fatal(err)
		}
		return r.mem.barsOf(r.inst.ID)[base].Complete
	})
	if bar := r.mem.barsOf(r.inst.ID)[base]; bar.NBuy != 3 {
		t.Fatalf("a complete minute holds %d of its 3 prints", bar.NBuy)
	}
}

func TestAConnectionLostBeforeItIsProvenProvesNothing(t *testing.T) {
	r := newRig(t, "okx", "SPOT")
	base := r.clock.Now()
	r.clock.set(at(base, 57))
	r.s.Connected(r.inst, 1, at(base, 62), nil)
	r.s.Trade(r.inst, r.trade(1, at(base, 58)), 1)
	r.clock.set(at(base, 59))
	r.s.Disconnected(r.inst, 1, "STREAM_DISCONNECTED: reset")
	r.clock.set(at(base, 70))
	bridge := r.s.Connected(r.inst, 2, at(base, 75), nil)
	if bridge == nil || !bridge.start.Equal(base) || !bridge.end.Equal(at(base, 75)) {
		t.Fatalf("the bridge starts at the minute of the first connection: %v", bridge)
	}
	if bar := r.s.Hold(flow.KeyOf(r.inst.ID, base)); len(bar.Trades) != 1 {
		t.Fatalf("a print of the joining connection is not in its open minute: %+v", bar)
	}
}

func TestAHandoffRetryAsksPastTheHole(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	clock := newStepClock(r.base.Add(40 * time.Minute))
	r.s.clock = clock
	r.prints(1000, r.base.Add(-5*time.Minute), r.base.Add(6*time.Minute), time.Second)
	end := r.base.Add(4*time.Minute + 30*time.Second + 500*time.Millisecond)
	before, after := r.v.trades[(5+4)*60+30], r.v.trades[(5+4)*60+32]
	r.s.retryHandoff(r.inst, end, &checkpoint{since: r.base}, []gapPair{{
		&normalize.Trade{TradeID: strconv.FormatInt(before.id, 10), TS: before.ts},
		&normalize.Trade{TradeID: strconv.FormatInt(after.id, 10), TS: after.ts},
	}}, pagingInfo{restLast: before.id, restLastSet: true})
	clock.wake(t, HandoffRetry)
	testkit.Eventually(t, time.Minute, func() bool {
		if err := r.mem.Flush(context.Background()); err != nil {
			t.Fatal(err)
		}
		row := r.bar(minuteOf(r.base, 4))
		return row != nil && row.NBuy+row.NSell == 33
	})
}

func TestAHealedDisconnectIsNotTheReasonOfTheNextMinutes(t *testing.T) {
	r := newRig(t, "okx", "SPOT")
	base := r.clock.Now()
	r.s.Connected(r.inst, 1, base, nil)
	r.s.Trade(r.inst, r.trade(1, at(base, 10)), 1)
	r.clock.set(at(base, 20))
	r.s.Disconnected(r.inst, 1, "STREAM_DISCONNECTED: reset")
	r.clock.set(at(base, 25))
	r.s.Connected(r.inst, 2, at(base, 25), nil)
	r.s.Trade(r.inst, r.trade(2, at(base, 90)), 2)
	r.tick(at(base, 91))
	if row := r.last(minuteOf(base, 1)); row == nil || reasonOf(*row) != Unproven {
		t.Fatalf("the open minute after the disconnect: %+v", row)
	}
	if row := r.last(base); row == nil || reasonOf(*row) != "STREAM_DISCONNECTED: reset" {
		t.Fatalf("the minute of the disconnect: %+v", row)
	}
}

func TestALongLoadOfTheDayBeforeDoesNotHoldBackTheBridge(t *testing.T) {
	r := newRESTRig(t, "coinbase")
	r.prints(1000, r.base.Add(-5*time.Minute), r.base.Add(12*time.Minute), time.Second)
	loading, release := make(chan struct{}), make(chan struct{})
	r.v.onTrades = func() {
		if r.v.calls == 1 {
			close(loading)
			<-release
		}
	}
	loaded := make(chan error, 1)
	go func() { loaded <- r.s.backfill(context.Background(), r.inst, r.base, nil) }()
	<-loading
	bridged := make(chan struct{})
	go func() {
		defer close(bridged)
		r.s.runRepair(context.Background(), r.inst, &repairJob{start: r.base, end: minuteOf(r.base, 10)})
	}()
	select {
	case <-bridged:
	case <-time.After(20 * time.Second):
		t.Error("the minutes around the connection wait for the load of the day before")
	}
	close(release)
	<-bridged
	if err := <-loaded; err != nil {
		t.Fatal(err)
	}
	if err := r.mem.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if row := r.bar(r.base); row == nil || !row.Complete || row.NBuy+row.NSell != 60 {
		t.Fatalf("%+v", row)
	}
}
