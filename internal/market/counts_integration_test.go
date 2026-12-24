//go:build integration

package market

import (
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestCountsOfWholeDaysAreKeptUntilTheDayIsWritten(t *testing.T) {
	h, ctx, now := liveHarness(t), testkit.Context(t), moment(5)
	h.clock.Set(now)
	const spot, other = "binance:spot:UNI", "binance:spot:BTC"
	add := func(id string, opened, recorded time.Time) {
		t.Helper()
		one := dec(t, "1")
		insert(t, h.series, recorded, marketdata.Kline{
			Instrument: marketdata.Instrument{InstrumentID: id, TokenID: uni, Venue: "binance"},
			OpenTime:   opened, O: one, H: one, L: one, C: one, VolumeNative: one, Complete: true,
		})
	}
	count := func(cutoff, assembled time.Time, want int64) {
		t.Helper()
		counts, err := h.seriesCounts(ctx, []string{spot, other}, contracts.Moment{Cutoff: cutoff, Assembled: assembled})
		if err != nil || counts[spot] != want || counts[other] != int64(0) {
			t.Fatal(counts, err)
		}
	}
	reach := now.Add(-countedReach)
	for _, opened := range []time.Time{
		reach.Add(-time.Minute), reach, midnight(reach).Add(day - time.Minute), midnight(reach).Add(day),
		moment(-24), moment(0).Add(-time.Minute), moment(0), now.Add(-time.Minute), now.Add(-30 * time.Second),
	} {
		add(spot, opened, moment(-1))
	}
	count(now, now, 7)
	count(now, now.Add(time.Minute), 7)
	add(spot, moment(-48), now.Add(time.Minute))
	add(spot, moment(1), now.Add(time.Minute))
	count(now, now.Add(time.Minute-time.Second), 7)
	count(now, now.Add(2*time.Minute), 9)
	count(now, now, 7)
	add(spot, moment(-48).Add(time.Minute), now.Add(2*time.Minute))
	count(now, now.Add(3*time.Minute-time.Second), 9)
	count(now, now.Add(3*time.Minute), 10)
	insert(t, h.series, now.Add(4*time.Minute), rewritten(t, spot, moment(-48)))
	count(now, now.Add(5*time.Minute), 9)
	count(now, now.Add(countsKept+2*time.Minute), 9)
	count(now, now.Add(time.Second), 7)
	later := now.Add(countsKept + 2*time.Minute)
	count(moment(-24), later, 5)
	count(moment(-24).Add(time.Minute), later, 6)
	count(now, later, 9)
	if kept := h.counts.known[spot]; !kept.from.Equal(moment(-24-90*24)) || !kept.to.Equal(moment(0)) {
		t.Fatalf("%+v", kept)
	}
}

func rewritten(t *testing.T, id string, opened time.Time) marketdata.Kline {
	t.Helper()
	one := dec(t, "1")
	return marketdata.Kline{
		Instrument: marketdata.Instrument{InstrumentID: id, TokenID: uni, Venue: "binance"},
		OpenTime:   opened, O: one, H: one, L: one, C: dec(t, "0"), VolumeNative: one, Complete: true,
	}
}
