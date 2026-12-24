//go:build integration

package truth

import (
	"context"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timer"
	"github.com/freQuensy23-coder/Tank/internal/watch/watchtest"
)

type oneMinute struct {
	*clock.Fake
	until time.Time
}

func (c oneMinute) Sleep(ctx context.Context, d time.Duration) error {
	if c.Now().Add(d).Before(c.until) {
		return c.Fake.Sleep(ctx, d)
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestTheRunningTimerSeesTheBarsOfTheMinuteItChecks(t *testing.T) {
	w := newWorld(t, config.Settings{}, nil)
	minute := testkit.Now().Add(7 * time.Minute)
	w.event(anchorOf(minute))
	var candles, bars []marketdata.Row
	for opened := minute.Add(-25 * time.Hour); opened.Before(minute); opened = opened.Add(time.Minute) {
		price := 12.0
		if !opened.Before(testkit.Now().Add(-time.Minute)) {
			price = 9
		}
		if opened.Equal(minute.Add(-time.Minute)) {
			w.put(opened, candles...)
			w.put(opened, bars...)
			candles, bars = nil, nil
		}
		for _, id := range venues {
			candles, bars = append(candles, candle(id, opened, price, 150)), append(bars, bar(id, opened, 100, 50, price))
		}
	}
	w.put(minute.Add(2*time.Second), candles...)
	w.put(minute.Add(2*time.Second), bars...)
	tokenID := uni
	watchtest.AddWatches(t, w.store, rows.Watch{
		WatchID: "w", EventID: eventID, TokenID: &tokenID, Kind: rows.WatchMetric, Origin: eventdom.OriginDecision, Text: "below 10",
		Expr:      record.Record{"metric": "price.close_vs_level", "window": "W1H", "op": "<", "value": 10.0},
		ExpiresAt: minute.Add(time.Hour), Status: rows.WatchArmed, CreatedAt: minute.Add(-time.Hour),
	})
	w.clock.Set(minute.Add(3 * time.Millisecond))
	timers, err := timer.New(timer.Deps{
		Store: w.store, Gen: testkit.Generation(t), Clock: oneMinute{w.clock, minute.Add(time.Minute)}, Truth: w.Service,
		Sessions: &watchtest.Sessions{Clock: w.clock, IDs: clock.NewSeqIDs()},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(testkit.Context(t))
	done := make(chan error, 1)
	go func() { done <- timers.Run(ctx) }()
	defer func() { cancel(); <-done }()
	testkit.Eventually(t, 20*time.Second, func() bool {
		return watchtest.Text(t, w.store, "SELECT status FROM tank.watches WHERE watch_id = 'w'") == "FIRED"
	})
}
