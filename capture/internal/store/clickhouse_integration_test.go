//go:build integration

package store

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/flow"
	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/points"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/marketdb"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type market struct {
	ch    *clickhouse.Client
	clock *clock.Fake
	log   *bytes.Buffer
	ctx   context.Context
}

func newMarket(t *testing.T) *market {
	t.Helper()
	return &market{ch: testkit.ClickHouse(t), clock: testkit.Clock(), log: &bytes.Buffer{}, ctx: testkit.Context(t)}
}

func (m *market) restarted() *Writer {
	return NewWriter(m.ch, m.clock, slog.New(slog.NewTextHandler(m.log, nil)))
}

func (m *market) store() *Store { return &Store{ch: m.ch} }

func (m *market) write(t *testing.T, w *Writer, rows ...marketdata.Row) {
	t.Helper()
	for _, row := range rows {
		w.Sink(row)
	}
	if err := w.Flush(m.ctx); err != nil {
		t.Fatal(err)
	}
}

func (m *market) versions(t *testing.T, table string) string {
	t.Helper()
	rows, err := m.ch.Rows(m.ctx, "SELECT toString(count()) AS n FROM mkt."+table, nil)
	if err != nil || len(rows) != 1 {
		t.Fatalf("%v %v", rows, err)
	}
	return record.Str(rows[0], "n")
}

func (m *market) recorded(t *testing.T, table string) string {
	t.Helper()
	rows, err := m.ch.Rows(m.ctx, "SELECT toString(max(recorded_at)) AS at FROM mkt."+table+" FINAL", nil)
	if err != nil || len(rows) != 1 {
		t.Fatalf("%v %v", rows, err)
	}
	return record.Str(rows[0], "at")
}

func (m *market) stored(t *testing.T, like marketdata.Row) marketdata.Row {
	t.Helper()
	rows, err := marketdb.Stored(m.ctx, m.ch, m.ch.Database(), []marketdata.Row{like})
	if err != nil {
		t.Fatal(err)
	}
	return rows[like.Key()]
}

func (m *market) stopMerges(t *testing.T) {
	t.Helper()
	for _, table := range []string{"klines_1m", "flow_bars_1m", "book_summaries", "readings", "liq_obs"} {
		if err := m.ch.Exec(m.ctx, "SYSTEM STOP MERGES mkt."+table, nil); err != nil {
			t.Fatal(err)
		}
	}
}

func oneOfEach() []marketdata.Row {
	valued := kline(0, "2.123456789012345678901")
	valued.VolumeUSD, valued.QuoteUSDRate = ptr(dec("6")), ptr(dec("0.9995"))
	estimate := mark("0.0000117863")
	estimate.Metric, estimate.IntervalH, estimate.FundingTime = marketdata.FundingEstimate, ptr(dec("8")), ptr(minuteAt(60))
	return []marketdata.Row{
		valued, flowBar(0, true), mark("2"), estimate,
		marketdata.Book{
			Instrument: instrument, ExchangeTS: minuteAt(0), Mid: dec("2"), SpreadBps: dec("0.219122851226540159740558"), IntegrityOK: true,
			Depth: ptr(`{"ask":{"p1":null}}`), AskImpact: ptr(`[{"usd":1000,"impact_bps":null}]`),
		},
		normalize.Repeated(marketdata.Liquidation{Instrument: instrument, TS: minuteAt(0), Side: "LONG_LIQ", Price: ptr(dec("2")), QtyNative: dec("3")}, 1),
	}
}

func TestTheSameValuesWrittenAgainAreOneRowAlsoAfterARestart(t *testing.T) {
	m := newMarket(t)
	m.stopMerges(t)
	w := m.restarted()
	m.write(t, w, oneOfEach()...)
	first := m.recorded(t, "klines_1m")
	m.clock.Advance(time.Hour)
	m.write(t, w, oneOfEach()...)
	m.write(t, m.restarted(), oneOfEach()...)
	for table, want := range map[string]string{"klines_1m": "1", "flow_bars_1m": "1", "readings": "2", "book_summaries": "1", "liq_obs": "1"} {
		if got := m.versions(t, table); got != want {
			t.Errorf("%s holds %s versions, want %s", table, got, want)
		}
	}
	if again := m.recorded(t, "klines_1m"); again != first {
		t.Errorf("recorded_at moved from %s to %s", first, again)
	}
	changed := kline(0, "2.5")
	m.write(t, m.restarted(), changed)
	if m.versions(t, "klines_1m") != "2" || m.recorded(t, "klines_1m") == first || !m.stored(t, changed).SameFacts(changed) {
		t.Error("a changed value was not written")
	}
}

func TestAStoredCompleteMinuteIsNotReplaced(t *testing.T) {
	m := newMarket(t)
	m.write(t, m.restarted(), flowBar(0, true), kline(0, "2"))
	weaker, open := flowBar(0, false), kline(0, "9")
	weaker.BuyQty, weaker.GapReason, open.Complete = dec("9"), ptr("STREAM_DISCONNECTED"), false
	m.write(t, m.restarted(), weaker, open)
	if !m.stored(t, weaker).SameFacts(flowBar(0, true)) || !m.stored(t, open).SameFacts(kline(0, "2")) {
		t.Fatal("an incomplete minute replaced a complete one")
	}
	corrected := flowBar(0, true)
	corrected.BuyQty = dec("10")
	m.write(t, m.restarted(), corrected)
	if !m.stored(t, corrected).SameFacts(corrected) {
		t.Fatal("a complete minute cannot be corrected")
	}
}

func trades(t *testing.T, acc *flow.Accumulator, inst *venue.Instrument, from, to int) {
	t.Helper()
	for id := from; id < to; id++ {
		raw := map[string]any{"a": id, "p": "2", "q": "1", "T": minuteAt(0).Add(time.Duration(id) * time.Second).UnixMilli(), "m": false}
		trade, err := normalize.NormalizeTrade(inst, raw, testkit.Now(), "WS", normalize.NewFX())
		if err != nil {
			t.Fatal(err)
		}
		acc.Add(trade, true)
	}
}

func TestARestartInTheMiddleOfAMinute(t *testing.T) {
	m := newMarket(t)
	inst := &venue.Instrument{ID: instrument.InstrumentID, TokenID: instrument.TokenID, Venue: "binance", MarketType: "SPOT", QuoteAsset: "USD"}
	key := flow.KeyOf(inst.ID, minuteAt(0))
	save := func(acc *flow.Accumulator, complete bool) marketdata.FlowBar {
		w := m.restarted()
		p := points.New(&pytime.Fixed{T: m.clock.Now()}, w.Sink)
		bar := acc.Record(key, &complete, m.clock.Now())
		p.PutFlow(bar)
		m.write(t, w)
		return bar
	}
	before := flow.New()
	trades(t, before, inst, 0, 30)
	save(before, false)

	after := flow.New()
	trades(t, after, inst, 40, 60)
	save(after, false)
	stored := m.stored(t, flowBar(0, false)).(marketdata.FlowBar)
	if stored.Complete || stored.NBuy != 20 {
		t.Fatalf("%+v", stored)
	}

	whole := flow.New()
	whole.ProveRange(inst.ID, minuteAt(0), minuteAt(1), true, "REST_BACKFILL", "", m.clock.Now())
	trades(t, whole, inst, 0, 60)
	proven := save(whole, true)
	if stored = m.stored(t, proven).(marketdata.FlowBar); !stored.Complete || stored.NBuy != 60 || !stored.SameFacts(proven) {
		t.Fatalf("%+v", stored)
	}

	m.clock.Advance(time.Hour)
	late := flow.New()
	trades(t, late, inst, 50, 60)
	save(late, false)
	if stored = m.stored(t, proven).(marketdata.FlowBar); stored.NBuy != 60 || !stored.Complete {
		t.Fatalf("a second restart damaged the minute: %+v", stored)
	}
	m.stopMerges(t)
	count := m.versions(t, "flow_bars_1m")
	rebuilt := flow.New()
	rebuilt.ProveRange(inst.ID, minuteAt(0), minuteAt(1), true, "REST_BACKFILL", "", m.clock.Now())
	trades(t, rebuilt, inst, 0, 60)
	save(rebuilt, true)
	if again := m.versions(t, "flow_bars_1m"); again != count {
		t.Fatalf("the same minute built again is a new version: %s, %s", count, again)
	}
}

func TestAChunkClickHouseRefusesLosesOnlyTheBadRow(t *testing.T) {
	m := newMarket(t)
	w := m.restarted()
	for i := range 20 {
		row := kline(i, "2")
		if i == 13 {
			row.VolumeNative = dec("1E70")
		}
		w.Sink(row)
	}
	unknown := mark("3")
	unknown.Metric = "SURPRISE"
	nameless := mark("4")
	nameless.Source = "carrier pigeon"
	m.write(t, w, mark("2"), unknown, nameless)
	if m.versions(t, "klines_1m") != "19" || m.versions(t, "readings") != "1" || w.Pending() != 0 {
		t.Fatalf("%s candles, %s readings", m.versions(t, "klines_1m"), m.versions(t, "readings"))
	}
	if log := m.log.String(); strings.Count(log, "refused and dropped") != 3 || !strings.Contains(log, "VIOLATED_CONSTRAINT") {
		t.Fatalf("log %q", log)
	}
}

func TestTwoWritersOfOneRowEndWithTheCompleteOne(t *testing.T) {
	m := newMarket(t)
	var work sync.WaitGroup
	for i := range 4 {
		w := m.restarted()
		work.Go(func() {
			for n := range 20 {
				w.Sink(flowBar(n, i%2 == 0))
			}
			if err := w.Flush(m.ctx); err != nil {
				t.Error(err)
			}
		})
	}
	work.Wait()
	w := m.restarted()
	for n := range 20 {
		w.Sink(flowBar(n, true))
	}
	m.write(t, w)
	for n := range 20 {
		if !m.stored(t, flowBar(n, true)).(marketdata.FlowBar).Complete {
			t.Errorf("minute %d is incomplete", n)
		}
	}
}

func TestReadsOfTheCapture(t *testing.T) {
	m := newMarket(t)
	s := m.store()
	other := marketdata.Instrument{InstrumentID: `it's:"b"`, TokenID: "test:B", Venue: "okx"}
	w := m.restarted()
	for i := range 4 {
		bar := flowBar(i, true)
		if i < 3 {
			bar.LastTradeID, bar.LastTrade = ptr(fmt.Sprint("t", i)), ptr(fmt.Sprintf(`{"trade_id":"t%d","price":"2","ts":"2026-12-24T00:00:00Z"}`, i))
		}
		w.Sink(bar)
		candle := kline(i, "2")
		if i%2 == 0 {
			candle.QuoteUSDRate = ptr(dec(fmt.Sprint("0.99", i)))
		}
		w.Sink(candle)
		foreign := bar
		foreign.Instrument = other
		w.Sink(foreign)
	}
	early, late := mark("1"), mark("2")
	early.TS, late.TS = minuteAt(-5), minuteAt(5)
	m.write(t, w, early, late)

	prints, err := s.LatestPrints(m.ctx, []string{instrument.InstrumentID, other.InstrumentID, "missing"}, minuteAt(0))
	if err != nil || len(prints) != 2 || *prints[instrument.InstrumentID].LastTradeID != "t2" || *prints[other.InstrumentID].LastTradeID != "t2" {
		t.Fatalf("%v %v", prints, err)
	}
	if last, err := flow.LastTrade(prints[other.InstrumentID]); err != nil || last.TradeID != "t2" {
		t.Fatalf("%v %v", last, err)
	}
	if prints, err = s.LatestPrints(m.ctx, []string{instrument.InstrumentID}, minuteAt(3)); err != nil || len(prints) != 0 {
		t.Fatalf("%v %v", prints, err)
	}

	rates, err := s.QuoteRates(m.ctx, []string{instrument.InstrumentID}, minuteAt(4))
	if err != nil || len(rates) != 2 || rates[minuteAt(1)] != "0.99" || rates[minuteAt(3)] != "0.992" {
		t.Fatalf("%v %v", rates, err)
	}
	if rates, err = s.QuoteRates(m.ctx, []string{instrument.InstrumentID}, minuteAt(4).Add(normalize.QuoteUSDReach)); err != nil || len(rates) != 0 {
		t.Fatalf("%v %v", rates, err)
	}

	bars, err := s.FlowBars(m.ctx, instrument.InstrumentID, minuteAt(1), minuteAt(3))
	if err != nil || len(bars) != 2 || !bars[0].MinuteStart.Equal(minuteAt(1)) || !bars[1].MinuteStart.Equal(minuteAt(2)) {
		t.Fatalf("%v %v", bars, err)
	}
	bar, stored, err := s.FlowBar(m.ctx, other.InstrumentID, minuteAt(2))
	if err != nil || !stored || bar.Instrument != other {
		t.Fatalf("%v %v %v", bar, stored, err)
	}
	if _, stored, err = s.FlowBar(m.ctx, instrument.InstrumentID, minuteAt(9)); err != nil || stored {
		t.Fatalf("%v %v", stored, err)
	}
	candles, err := s.Klines(m.ctx, instrument.InstrumentID, minuteAt(2), minuteAt(9))
	if err != nil || len(candles) != 2 || candles[0].QuoteUSDRate == nil || candles[1].QuoteUSDRate != nil {
		t.Fatalf("%v %v", candles, err)
	}

	at, stored, err := s.EarliestReading(m.ctx, instrument.InstrumentID, marketdata.Mark, early.Source, minuteAt(-9), minuteAt(9))
	if err != nil || !stored || !at.Equal(early.TS) {
		t.Fatalf("%v %v %v", at, stored, err)
	}
	if at, stored, err = s.EarliestReading(m.ctx, instrument.InstrumentID, marketdata.Mark, early.Source, minuteAt(0), minuteAt(9)); err != nil || !stored || !at.Equal(late.TS) {
		t.Fatalf("%v %v %v", at, stored, err)
	}
	if _, stored, err = s.EarliestReading(m.ctx, instrument.InstrumentID, marketdata.OI, early.Source, minuteAt(-9), minuteAt(9)); err != nil || stored {
		t.Fatalf("%v %v", stored, err)
	}
	if none, err := s.LatestPrints(m.ctx, nil, minuteAt(0)); err != nil || len(none) != 0 {
		t.Fatalf("%v %v", none, err)
	}
	if none, err := s.QuoteRates(m.ctx, nil, minuteAt(0)); err != nil || len(none) != 0 {
		t.Fatalf("%v %v", none, err)
	}
}

func TestReadsReportAFailure(t *testing.T) {
	m := newMarket(t)
	ctx, cancel := context.WithCancel(m.ctx)
	cancel()
	if _, err := m.store().FlowBars(ctx, "x", minuteAt(0), minuteAt(1)); err == nil {
		t.Fatal("a cancelled read succeeded")
	}
	if _, _, err := m.store().EarliestReading(ctx, "x", marketdata.OI, "rest:x", minuteAt(0), minuteAt(1)); err == nil {
		t.Fatal("a cancelled read succeeded")
	}
}

func TestOnlyRowsWithAnImpossibleTimeAreLost(t *testing.T) {
	m := newMarket(t)
	w := m.restarted()
	good := []marketdata.Row{kline(0, "2"), mark("3")}
	impossible := []int{1, 1890, 2500, 9999, 12000}
	w.Sink(good[0])
	for _, year := range impossible {
		row := mark("2")
		row.TS = time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC)
		w.Sink(row)
	}
	w.Sink(good[1])
	if err := w.Flush(m.ctx); err != nil {
		t.Fatal(err)
	}
	for _, row := range good {
		if stored := m.stored(t, row); stored == nil || !stored.SameFacts(row) {
			t.Errorf("%s was lost", row.Key())
		}
	}
	if m.versions(t, "readings") != "1" || strings.Count(m.log.String(), "refused and dropped") != len(impossible) {
		t.Errorf("log %q", m.log)
	}
}

func TestAnotherRateAfterARestartWritesNothing(t *testing.T) {
	m := newMarket(t)
	m.stopMerges(t)
	build := func(rate any) marketdata.FlowBar {
		inst := &venue.Instrument{ID: instrument.InstrumentID, TokenID: instrument.TokenID, Venue: "binance", MarketType: "SPOT", QuoteAsset: "USDT", QuoteUSDRate: rate}
		acc, complete := flow.New(), true
		acc.ProveRange(inst.ID, minuteAt(0), minuteAt(1), true, "REST_BACKFILL", "", m.clock.Now())
		acc.RegisterBoundaries(inst.ID, []time.Time{minuteAt(0).Add(30 * time.Second)})
		trades(t, acc, inst, 0, 60)
		return acc.Record(flow.KeyOf(inst.ID, minuteAt(0)), &complete, m.clock.Now())
	}
	first := build("0.9995")
	m.write(t, m.restarted(), first)
	m.clock.Advance(time.Hour)
	for _, rate := range []any{"0.9996", nil} {
		m.write(t, m.restarted(), build(rate))
	}
	if stored := m.stored(t, first); m.versions(t, "flow_bars_1m") != "1" || !stored.SameFacts(first) {
		t.Fatalf("%s versions, %+v", m.versions(t, "flow_bars_1m"), stored)
	}
}
