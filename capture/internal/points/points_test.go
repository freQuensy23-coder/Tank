package points_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/flow"
	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/points"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const second = int64(1000)

var (
	now  = testkit.Now()
	base = now.UnixMilli()
)

type collected struct{ rows []marketdata.Row }

func (c *collected) sink(row marketdata.Row) { c.rows = append(c.rows, row) }

func (c *collected) take() []string {
	var found []string
	for _, row := range c.rows {
		r := row.(marketdata.Reading)
		text := fmt.Sprintf("%s %s %s %+d", r.Metric, r.Source, r.Value, r.TS.UnixMilli()-base)
		if r.ValueUSD != nil {
			text += " $" + r.ValueUSD.String()
		}
		found = append(found, text)
	}
	c.rows = nil
	return found
}

func market(venueName, kind string) *venue.Instrument {
	return &venue.Instrument{
		ID: venueName + ":" + kind + ":ABC", TokenID: "test:ABC", Venue: venueName, MarketType: kind, Symbol: "ABCUSDT", QuoteAsset: "USDT", QuoteUSDRate: "0.5",
	}
}

func fresh() (*points.Points, *collected) {
	found := &collected{}
	return points.New(&pytime.Fixed{T: now}, found.sink), found
}

func expect(t *testing.T, found *collected, want ...string) {
	t.Helper()
	if got := found.take(); !slices.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func save(t *testing.T, p *points.Points, inst *venue.Instrument, in points.MarkInput) {
	t.Helper()
	if err := p.SaveMark(inst, in); err != nil {
		t.Fatal(err)
	}
}

func TestMarkAndIndexOfOneMessageShareTimeAndSource(t *testing.T) {
	p, found := fresh()
	save(t, p, market("bybit", "PERP_LINEAR"), points.MarkInput{Price: "2", TS: base, Index: "3", IndexTS: base, Stream: true, Persist: true})
	expect(t, found, "MARK ws:bybit.linear.mark_context 2 +0", "INDEX ws:bybit.linear.mark_context 3 +0")
}

func TestIndexIsPairedOnlyWithinAMinute(t *testing.T) {
	p, found := fresh()
	inst := market("bybit", "PERP_LINEAR")
	save(t, p, inst, points.MarkInput{Price: "2", TS: base, Index: "3", IndexTS: base + 60*second, Stream: true, Persist: true})
	expect(t, found, "MARK ws:bybit.linear.mark_context 2 +60000", "INDEX ws:bybit.linear.mark_context 3 +60000")
	p, found = fresh()
	save(t, p, inst, points.MarkInput{Price: "2", TS: base, Index: "3", IndexTS: base - 61*second, Stream: true, Persist: true})
	expect(t, found, "MARK ws:bybit.linear.mark_context 2 +0")
}

func TestOlderPriceNeverReplacesANewerOne(t *testing.T) {
	p, found := fresh()
	inst := market("binance", "PERP_LINEAR")
	save(t, p, inst, points.MarkInput{Price: "2", TS: base, Index: "3", IndexTS: base, Stream: true, Persist: true})
	found.take()
	save(t, p, inst, points.MarkInput{Price: "9", TS: base - second, Index: "4", IndexTS: base + second, Stream: true, Persist: true})
	expect(t, found, "MARK ws:binance.usdm.mark_context 2 +1000", "INDEX ws:binance.usdm.mark_context 4 +1000")
	save(t, p, inst, points.MarkInput{Price: "8", TS: base - second, Index: "7", IndexTS: base - second, Stream: true, Persist: true})
	expect(t, found, "MARK ws:binance.usdm.mark_context 2 +1000", "INDEX ws:binance.usdm.mark_context 4 +1000")
}

func TestUnpersistedPriceIsRememberedForTheNextPair(t *testing.T) {
	p, found := fresh()
	inst := market("okx", "PERP_LINEAR")
	if err := p.OKXIndex(inst, "3", base, func() bool { return true }); err != nil {
		t.Fatal(err)
	}
	expect(t, found)
	save(t, p, inst, points.MarkInput{Price: "2", TS: base + second, Stream: true})
	expect(t, found)
	if err := p.OKXIndex(inst, "4", base+2*second, func() bool { return false }); err != nil {
		t.Fatal(err)
	}
	expect(t, found)
	if err := p.OKXIndex(inst, "5", base+3*second, func() bool { return true }); err != nil {
		t.Fatal(err)
	}
	expect(t, found, "MARK ws:okx.swap.mark_context 2 +3000", "INDEX ws:okx.swap.mark_context 5 +3000")
}

func TestRestAndStreamPricesAreSeparateRows(t *testing.T) {
	for name, want := range map[string]string{
		"binance": "rest:binance.usdm.premiumIndex@received", "bybit": "rest:bybit.linear.tickers@received",
		"okx": "rest:okx.swap.mark-price@received", "hyperliquid": "rest:hyperliquid.perp.metaAndAssetCtxs@received",
	} {
		p, found := fresh()
		inst := market(name, "PERP_LINEAR")
		save(t, p, inst, points.MarkInput{Price: "2", TS: base + second, Stream: true, Persist: true})
		found.take()
		save(t, p, inst, points.MarkInput{Price: "1", TS: base, Persist: true})
		expect(t, found, "MARK "+want+" 1 +0")
	}
	p, found := fresh()
	save(t, p, market("okx", "PERP_LINEAR"), points.MarkInput{Price: "2", TS: base, Index: "3", IndexTS: base + second, IndexFromVenueClock: true, Persist: true})
	expect(t, found, "MARK rest:okx.swap.mark-price 2 +1000", "INDEX rest:okx.swap.mark-price 3 +1000")
	save(t, p, market("okx", "PERP_LINEAR"), points.MarkInput{Price: "2", TS: base + second, Index: "3", IndexTS: base + second, IndexFromVenueClock: true, Persist: true})
	expect(t, found, "MARK rest:okx.swap.mark-price@received 2 +1000", "INDEX rest:okx.swap.mark-price@received 3 +1000")
}

func TestBadPriceIsAnErrorAndWritesNothing(t *testing.T) {
	p, found := fresh()
	inst := market("okx", "PERP_LINEAR")
	for _, in := range []points.MarkInput{{Price: "x", TS: base}, {Price: "1", TS: "x"}, {Price: "1", TS: base, Index: "x"}} {
		in.Persist = true
		if err := p.SaveMark(inst, in); err == nil {
			t.Errorf("%+v was accepted", in)
		}
	}
	if err := p.OKXIndex(inst, "x", base, func() bool { return true }); err == nil {
		t.Error("a bad index was accepted")
	}
	expect(t, found)
}

func TestTickerGivesVolumesAndMark(t *testing.T) {
	perp, spot := "PERP_LINEAR", "SPOT"
	for _, c := range []struct {
		inst *venue.Instrument
		raw  map[string]any
		want []string
	}{
		{market("binance", perp), map[string]any{"volume": "10", "quoteVolume": "20", "closeTime": base - second}, []string{"VOLUME_24H rest:binance.usdm.ticker 10 -1000 $10.0"}},
		{market("okx", perp), map[string]any{"vol24h": "1", "volCcy24h": "5", "ts": base}, []string{"VOLUME_24H rest:okx.swap.ticker 5 +0"}},
		{market("okx", spot), map[string]any{"vol24h": "6", "volCcy24h": "8", "ts": base}, []string{"VOLUME_24H rest:okx.spot.ticker 6 +0 $4.0"}},
		{market("bybit", perp), map[string]any{"volume24h": "7", "turnover24h": "9", "markPrice": "3"}, []string{"VOLUME_24H rest:bybit.linear.tickers@received 7 +0 $4.5", "MARK rest:bybit.linear.tickers@received 3 +0"}},
		{market("coinbase", spot), map[string]any{"volume": "4"}, []string{"VOLUME_24H rest:coinbase.spot.ticker@received 4 +0"}},
		{market("kraken", spot), map[string]any{"v": []any{"1", "12"}, "c": []any{"2", "1"}}, []string{"VOLUME_24H rest:kraken.spot.ticker@received 12 +0"}},
		{
			market("hyperliquid", perp), map[string]any{"dayBaseVlm": "11", "dayNtlVlm": "22", "markPx": "2", "_capture_observed_at": pytime.ISO(now.Add(time.Second))},
			[]string{"VOLUME_24H rest:hyperliquid.perp.metaAndAssetCtxs@received 11 +1000 $11.0", "MARK rest:hyperliquid.perp.metaAndAssetCtxs@received 2 +1000"},
		},
		{market("hyperliquid", perp), map[string]any{"dayNtlVlm": "22"}, nil},
	} {
		p, found := fresh()
		if err := p.Ticker(c.inst, c.raw); err != nil {
			t.Errorf("%s: %v", c.inst.ID, err)
			continue
		}
		expect(t, found, c.want...)
	}
	p, found := fresh()
	for name, raw := range map[string]map[string]any{
		"kraken": {"v": []any{}}, "coinbase": {"volume": "x"}, "bybit": {"volume24h": "1", "turnover24h": "x"}, "binance": {"volume": "1", "closeTime": "x"},
		"okx": {"vol24h": "1", "markPx": "x"},
	} {
		if err := p.Ticker(market(name, spot), raw); err == nil {
			t.Errorf("a broken ticker of %s was accepted", name)
		}
	}
	expect(t, found)
}

func TestFundingAndOIUseTheClockOfCapture(t *testing.T) {
	p, found := fresh()
	inst := market("bybit", "PERP_LINEAR")
	if err := p.Funding(inst, map[string]any{"fundingRate": "0.1"}, normalize.KindEstimate, "8", true); err != nil {
		t.Fatal(err)
	}
	if err := p.OI(market("hyperliquid", "PERP_LINEAR"), map[string]any{"openInterest": "5"}, normalize.OIOptions{Mark: "4", MarkTS: base}); err != nil {
		t.Fatal(err)
	}
	expect(t, found, "FUNDING_ESTIMATE ws:bybit.linear.funding@received 0.1 +0", "OI rest:hyperliquid.perp.ctx@received 5 +0 $10.0")
	if p.Funding(inst, map[string]any{}, normalize.KindEstimate, "8", true) == nil || p.OI(inst, map[string]any{}, normalize.OIOptions{}) == nil {
		t.Fatal("broken raw rows were accepted")
	}
	expect(t, found)
}

func bar(minute time.Time, complete bool) marketdata.FlowBar {
	usd := pydec.FromInt(6)
	return marketdata.FlowBar{
		Instrument:  marketdata.Instrument{InstrumentID: "kraken:SPOT:ABC", TokenID: "test:ABC", Venue: "kraken"},
		MinuteStart: minute, BuyQty: pydec.FromInt(2), SellQty: pydec.FromInt(1), BuyUSD: &usd, SellUSD: &usd, Complete: complete,
	}
}

func TestFlowBarIsPassedOnOnlyWhenItChanges(t *testing.T) {
	p, found := fresh()
	p.PutFlow(bar(now, false))
	p.PutFlow(bar(now, false))
	p.PutFlow(bar(now, true))
	p.PutFlow(bar(now, false))
	if len(found.rows) != 2 || !found.rows[1].(marketdata.FlowBar).Complete {
		t.Fatalf("%d rows", len(found.rows))
	}
	key := flow.KeyOf("kraken:SPOT:ABC", now)
	if cached, ok := p.CachedFlow(key); !ok || !cached.Complete {
		t.Fatal("the complete bar is not remembered")
	}
	p.ForgetFlow(key)
	p.ForgetFlow(key)
	if _, ok := p.CachedFlow(key); ok {
		t.Fatal("the bar was not forgotten")
	}
	p.PutFlow(bar(now, false))
	if len(found.rows) != 3 {
		t.Fatal("a forgotten bar is compared by the writer, not here")
	}
}

func TestRememberedBarsAreBounded(t *testing.T) {
	p, _ := fresh()
	for i := range 10001 {
		p.PutFlow(bar(now.Add(time.Duration(i)*time.Minute), true))
	}
	if _, ok := p.CachedFlow(flow.KeyOf("kraken:SPOT:ABC", now)); ok {
		t.Fatal("the oldest bar was kept")
	}
	if _, ok := p.CachedFlow(flow.KeyOf("kraken:SPOT:ABC", now.Add(time.Minute))); !ok {
		t.Fatal("a recent bar was dropped")
	}
}

func TestCandleWithoutQuoteVolumeTakesTheDollarsOfTheTrades(t *testing.T) {
	candle := func(volume string, reported bool) normalize.Candle {
		return normalize.Candle{Kline: marketdata.Kline{Instrument: bar(now, true).Instrument, OpenTime: now, VolumeNative: pydec.MustParse(volume)}, QuoteReported: reported}
	}
	for _, c := range []struct {
		name     string
		complete bool
		candle   normalize.Candle
		known    bool
	}{
		{"same volume", true, candle("3.0", false), true}, {"other volume", true, candle("4", false), false},
		{"unproven minute", false, candle("3", false), false}, {"venue reports quote volume", true, candle("3", true), false},
	} {
		p, found := fresh()
		p.PutFlow(bar(now, c.complete))
		p.StoreKline(c.candle)
		row := found.rows[1].(marketdata.Kline)
		if (row.VolumeUSD != nil) != c.known || c.known && row.VolumeUSD.String() != "12" {
			t.Errorf("%s: %v", c.name, row.VolumeUSD)
		}
	}
}
