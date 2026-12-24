//go:build integration

package statements

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const (
	perp  = "binance:perp_linear:T"
	other = "bybit:perp_linear:T"
	spot  = "binance:spot:T"
)

type line map[string]any

func cutoff() time.Time { return time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC) }

func ago(d time.Duration) string { return clickhouse.Time(cutoff().Add(-d)) }

func put(t *testing.T, ch *clickhouse.Client, table string, rows ...line) {
	t.Helper()
	lines := make([][]byte, len(rows))
	for i, row := range rows {
		row["token_id"] = "T"
		row["venue"], _, _ = strings.Cut(row["instrument_id"].(string), ":")
		if row["_version"] == nil {
			row["_version"] = i + 1
		}
		if row["recorded_at"] == nil {
			row["recorded_at"] = ago(1000 * time.Hour)
		}
		text, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		lines[i] = text
	}
	if err := ch.Insert(testkit.Context(t), table, lines); err != nil {
		t.Fatal(err)
	}
}

func reading(id, metric string, before time.Duration, source, value string) line {
	return line{"instrument_id": id, "metric": metric, "ts": ago(before), "source": source, "value": value}
}

func (l line) with(name string, value any) line {
	l[name] = value
	return l
}

func candle(id string, closed time.Duration, price string) line {
	return line{
		"instrument_id": id, "open_time": ago(closed + time.Minute), "o": price, "h": price, "l": price, "c": price,
		"volume_native": "10", "volume_usd": "1000", "complete": true,
	}
}

func request(t *testing.T, assembled time.Time, ids ...string) Request {
	t.Helper()
	s := model.Snapshot{TokenID: "T", Cutoff: cutoff(), Assembled: assembled}
	for _, id := range ids {
		venue, _, _ := strings.Cut(id, ":")
		market := model.MarketPerp
		if strings.Contains(id, ":spot:") {
			market = model.MarketSpot
		}
		s.Instruments = append(s.Instruments, model.Instrument{InstrumentID: id, TokenID: "T", Venue: venue, Market: market, QuoteAsset: "USD"})
		s.Semantics = append(s.Semantics, model.Semantic{
			MetricFamily: "oi", InstrumentID: id, Venue: venue, Sidedness: "SINGLE_SIDED", AggregationClass: "native",
		})
	}
	p, err := model.NewParams(nil)
	if err != nil {
		t.Fatal(err)
	}
	q, usable := NewRequest(s, p)
	if !usable {
		t.Fatal("the request has no window")
	}
	return q
}

func hour() []model.Window { return []model.Window{{Name: model.W1H, Length: time.Hour}} }

func TestLateRowsAreVisibleOnlyToALaterReader(t *testing.T) {
	t.Parallel()
	ch := testkit.ClickHouse(t)
	late := clickhouse.Time(cutoff().Add(10 * time.Minute))
	put(t, ch, "mkt.klines_1m", candle(spot, 2*time.Minute, "100"), candle(spot, time.Minute, "101"), candle(spot, 0, "102").with("recorded_at", late))
	put(t, ch, "mkt.readings",
		reading(perp, "OI", 2*time.Minute, "rest:oi", "7"), reading(perp, "OI", 0, "rest:oi", "9").with("recorded_at", late))
	reader := New(Deps{ClickHouse: ch})
	for _, c := range []struct {
		assembled time.Time
		closed    string
		oi        int64
	}{{cutoff().Add(time.Minute), "101", 1}, {cutoff().Add(10 * time.Minute), "102", 2}} {
		q := request(t, c.assembled, spot, perp)
		relative, err := reader.Relative(testkit.Context(t), q, RelativeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if got := relative.References[0].LastClose; got == nil || got.String() != c.closed {
			t.Errorf("known by %s: last close %v, want %s", c.assembled, got, c.closed)
		}
		series, err := reader.Series(testkit.Context(t), q, SeriesOptions{Health: true})
		if err != nil {
			t.Fatal(err)
		}
		if got := series.HealthOf(model.SeriesOI, perp); len(got) != 1 || got[0].Rows != c.oi {
			t.Errorf("known by %s: %+v, want %d rows", c.assembled, got, c.oi)
		}
	}
}

func TestTheBenchmarkReadsOnlyWhatWasKnown(t *testing.T) {
	t.Parallel()
	ch := testkit.ClickHouse(t)
	put(t, ch, "mkt.klines_1m", candle(spot, time.Hour, "100"), candle(spot, 0, "110").with("recorded_at", ago(-time.Hour)),
		candle(spot, time.Minute, "105"))
	reader := New(Deps{ClickHouse: ch})
	for known, want := range map[time.Duration]float64{0: 0.05, time.Hour: 0.10} {
		got, err := reader.Benchmark(testkit.Context(t), []string{spot}, cutoff().Add(-time.Hour), cutoff(), cutoff().Add(known))
		if err != nil {
			t.Fatal(err)
		}
		if got.RawReturn == nil || math.Abs(*got.RawReturn-want) > 1e-12 {
			t.Errorf("known by +%s: %v, want %v", known, got.RawReturn, want)
		}
	}
	none, err := reader.Benchmark(testkit.Context(t), nil, cutoff().Add(-time.Hour), cutoff(), cutoff())
	if err != nil || none.Venue != nil || none.Venues != 0 || none.RawReturn != nil {
		t.Errorf("%+v %v", none, err)
	}
}

func TestTheNewestVersionOfARowIsRead(t *testing.T) {
	t.Parallel()
	ch := testkit.ClickHouse(t)
	put(t, ch, "mkt.klines_1m", candle(spot, 0, "100").with("_version", 5))
	put(t, ch, "mkt.klines_1m", candle(spot, 0, "90").with("_version", 4))
	relative, err := New(Deps{ClickHouse: ch}).Relative(testkit.Context(t), request(t, model.AsOfAll(), spot), RelativeOptions{})
	if err != nil || relative.References[0].LastClose.String() != "100" {
		t.Errorf("%+v %v", relative.References, err)
	}
}

func TestTwoPathsOfOneMomentCountOnce(t *testing.T) {
	t.Parallel()
	ch := testkit.ClickHouse(t)
	settled := func(before time.Duration, source, rate string) line {
		return reading(perp, "FUNDING_SETTLED", before, source, rate).with("interval_h", "8")
	}
	estimate := func(source, rate string) line {
		return reading(perp, "FUNDING_ESTIMATE", time.Minute, source, rate).with("interval_h", "4")
	}
	put(t, ch, "mkt.readings",
		settled(4*time.Hour, "rest:f", "0.0001"), settled(4*time.Hour, "ws:f", "0.0002"),
		settled(12*time.Hour, "ws:f", "0.0003"), settled(20*time.Hour, "rest:f", "0.0004"),
		estimate("rest:f", "0.0005"), estimate("ws:f@received", "0.0006"))
	reader := New(Deps{ClickHouse: ch})
	q := request(t, model.AsOfAll(), perp)
	funding, err := reader.Funding(testkit.Context(t), q, FundingOptions{Windows: hour(), State: true})
	if err != nil {
		t.Fatal(err)
	}
	venue := funding.Venues[0]
	if venue.Samples != 3 || venue.SettledRate.String() != "0.0001" || venue.EstimateRate.String() != "0.0006" {
		t.Errorf("%d samples, settled %v, estimate %v", venue.Samples, venue.SettledRate, venue.EstimateRate)
	}
	if venue.SettledStamp().Precision != "EXACT" || venue.EstimateStamp().Precision != "COLLECTION_ONLY" {
		t.Errorf("%v %v", venue.SettledStamp(), venue.EstimateStamp())
	}
	if got := *venue.EstimateEq; math.Abs(got-0.0012) > 1e-15 {
		t.Errorf("the equivalent of 8 hours is %v", got)
	}
	series, err := reader.Series(testkit.Context(t), q, SeriesOptions{Health: true})
	if err != nil {
		t.Fatal(err)
	}
	health := series.HealthOf(model.SeriesFunding, perp)
	if len(health) != 2 || health[0].Kind != model.FundingEstimate || health[0].Rows != 1 || health[1].Rows != 3 {
		t.Errorf("%+v", health)
	}
}

func TestATimeOfReceiptDoesNotSplitASeries(t *testing.T) {
	t.Parallel()
	ch := testkit.ClickHouse(t)
	var rows []line
	for k := range 12 * 24 {
		source := "rest:binance.usdm.openInterest"
		if k%5 == 0 {
			source += "@received"
		}
		rows = append(rows, reading(perp, "OI", time.Duration(k)*time.Hour, source, fmt.Sprint(1000+k%7)).with("value_usd", "1"))
	}
	put(t, ch, "mkt.readings", rows...)
	reader := New(Deps{ClickHouse: ch})
	q := request(t, model.AsOfAll(), perp)
	series, err := reader.Series(testkit.Context(t), q, SeriesOptions{Health: true})
	if err != nil {
		t.Fatal(err)
	}
	health := series.HealthOf(model.SeriesOI, perp)
	if len(health) != 1 || health[0].MetricKey != "binance.usdm.openInterest" || health[0].LastStamp().Precision != "COLLECTION_ONLY" {
		t.Fatalf("%+v", health)
	}
	oi, err := reader.OI(testkit.Context(t), q, OIOptions{Windows: hour(), History: true})
	if err != nil {
		t.Fatal(err)
	}
	history, found := oi.HistoryOf(model.W1H, perp)
	if !found || history.NativeSamples < 200 {
		t.Errorf("%+v", oi.History)
	}
	endpoint, found := oi.Endpoint(model.W1H, perp)
	if !found || model.IsTrue(endpoint.EndExact) || !model.IsTrue(endpoint.StartExact) {
		t.Errorf("%+v", oi.Endpoints)
	}
}

func TestTheBasisUsesTheNewestPairOfOneMessage(t *testing.T) {
	t.Parallel()
	ch := testkit.ClickHouse(t)
	put(t, ch, "mkt.readings",
		reading(perp, "OI", 0, "rest:oi", "10"),
		reading(perp, "MARK", 30*time.Second, "rest:mark", "101"), reading(perp, "INDEX", 30*time.Second, "rest:mark", "100"),
		reading(perp, "MARK", 5*time.Second, "rest:mark", "500"),
		reading(perp, "VOLUME_24H", 10*time.Minute, "ws:ticker", "7"), reading(perp, "VOLUME_24H", 5*time.Minute, "rest:ticker", "8"))
	reader := New(Deps{ClickHouse: ch})
	q := request(t, model.AsOfAll(), perp)
	oi, err := reader.OI(testkit.Context(t), q, OIOptions{Windows: hour()})
	if err != nil {
		t.Fatal(err)
	}
	endpoint, _ := oi.Endpoint(model.W1H, perp)
	if endpoint.BasisBps == nil || math.Abs(*endpoint.BasisBps-100) > 1e-9 {
		t.Errorf("basis %v, want 100 bps", endpoint.BasisBps)
	}
	series, err := reader.Series(testkit.Context(t), q, SeriesOptions{Tickers: true})
	if err != nil || len(series.Tickers) != 1 || series.Tickers[0].VolumeNative.String() != "8" {
		t.Errorf("%+v %v", series.Tickers, err)
	}
}

func TestNullPricesAndOpenCandlesAreNoPrices(t *testing.T) {
	t.Parallel()
	ch := testkit.ClickHouse(t)
	open := candle(spot, 0, "300").with("complete", false)
	put(t, ch, "mkt.klines_1m", candle(spot, time.Minute, "200").with("volume_usd", nil), open)
	put(t, ch, "mkt.flow_bars_1m", line{
		"instrument_id": spot, "minute_start": ago(time.Minute), "buy_qty": "1", "sell_qty": "2", "buy_usd": nil, "sell_usd": nil,
		"n_buy": 1, "n_sell": 1, "sum_sq_qty": "5", "complete": true,
	})
	reader := New(Deps{ClickHouse: ch})
	q := request(t, model.AsOfAll(), spot)
	ctx := testkit.Context(t)
	relative, err := reader.Relative(ctx, q, RelativeOptions{})
	if err != nil || relative.References[0].LastClose.String() != "200" {
		t.Errorf("%+v %v", relative.References, err)
	}
	flow, err := reader.Flow(ctx, q, FlowOptions{Windows: []model.Window{{Name: "W1M", Length: time.Minute}}})
	if err != nil || len(flow.Spot) == 0 {
		t.Fatalf("%+v %v", flow, err)
	}
	for _, row := range flow.Spot {
		if !row.Previous && (row.Buy != 1 || row.Sell != 2 || row.Missing&model.MissingNotionals != model.MissingNotionals) {
			t.Errorf("%+v", row)
		}
	}
}

type level struct{ price, quantity float64 }

func fullBook() []level {
	levels := make([]level, 400)
	for i := range levels {
		levels[i] = level{100 * (1.0002 + 0.0003*float64(i)), 20 + float64(i*i)/20}
	}
	return levels
}

func walk(levels []level, usd, mid float64) *float64 {
	spent, filled := 0.0, 0.0
	for _, l := range levels {
		if spent+l.price*l.quantity >= usd {
			filled += (usd - spent) / l.price
			return model.Ptr((usd/filled/mid - 1) * 1e4)
		}
		spent += l.price * l.quantity
		filled += l.quantity
	}
	return nil
}

func TestPriceImpactFollowsTheFullBook(t *testing.T) {
	t.Parallel()
	ch, levels := testkit.ClickHouse(t), fullBook()
	var steps []marketdata.AskStep
	for _, usd := range marketdata.AskAmounts() {
		step := marketdata.AskStep{USD: usd}
		if bps := walk(levels, float64(usd), 100); bps != nil {
			step.ImpactBps = model.Ptr(fmt.Sprintf("%.9f", *bps))
		}
		steps = append(steps, step)
	}
	impact, err := marketdata.EncodeAskImpact(steps)
	if err != nil {
		t.Fatal(err)
	}
	book := func(before time.Duration, integrity bool) line {
		return line{
			"instrument_id": spot, "exchange_ts": ago(before), "mid": "100", "spread_bps": "4", "ask_impact": impact,
			"depth": `{"ask":{"p1":{"usd":"50000"}}}`, "integrity_ok": integrity, "second_path_confirmed": false,
		}
	}
	put(t, ch, "mkt.book_summaries", book(5*time.Second, true), book(time.Second, false).with("ask_impact", nil))
	ladders, err := market[model.AskLadder](testkit.Context(t), ch, "book_tiers", values{
		"cutoff": cutoff(), "assembled": model.AsOfAll(), "instrument_ids": []string{spot}, "groups": []string{"binance"},
	})
	if err != nil || len(ladders) != 1 {
		t.Fatalf("%+v %v", ladders, err)
	}
	for _, usd := range []float64{1_000, 10_000, 47_000, 100_000, 173_500, 700_000, 1_000_000, 4_000_000, 5_000_000, 6_000_000} {
		rows, err := bookTiers(ladders, []model.Tiers{{Window: model.W1H, USD: [3]*float64{&usd}}})
		if err != nil {
			t.Fatal(err)
		}
		got, exact, worst := rows[0].Slippage[0], walk(levels, usd, 100), walk(levels, nextAmount(usd), 100)
		if (got == nil) != (worst == nil) || got != nil && (*got < *exact-1e-6 || *got > *worst+1e-6) {
			t.Errorf("%v USD: want %v to %v, got %v", usd, show(exact), show(worst), show(got))
		}
		if show(rows[0].Split[0]) != show(got) {
			t.Errorf("one venue takes the whole order: %v, not %v", show(rows[0].Split[0]), show(got))
		}
	}
}

func nextAmount(usd float64) float64 {
	for _, amount := range marketdata.AskAmounts() {
		if float64(amount) >= usd {
			return float64(amount)
		}
	}
	return math.Inf(1)
}

func show(f *float64) string {
	if f == nil {
		return "nothing"
	}
	return fmt.Sprint(*f)
}

func TestGatherReadsEverythingFromEmptyDatabases(t *testing.T) {
	t.Parallel()
	reader := New(Deps{ClickHouse: testkit.ClickHouse(t), Postgres: testkit.Postgres(t)})
	e, err := reader.Gather(testkit.Context(t), request(t, model.AsOfAll(), spot, perp, other))
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Relative.Horizons) != 9 || len(e.Supply.Inventory) != 5 || len(e.OI.Instruments) != 2 || len(e.Series.Health) != 0 {
		t.Errorf("%d horizons, %d inventories, %v, %v", len(e.Relative.Horizons), len(e.Supply.Inventory), e.OI.Instruments, e.Series.Health)
	}
}

func TestAFailedStatementStopsTheOthers(t *testing.T) {
	t.Parallel()
	ch := testkit.ClickHouse(t)
	if err := ch.Exec(testkit.Context(t), "DROP TABLE mkt.liq_obs SYNC", nil); err != nil {
		t.Fatal(err)
	}
	reader := New(Deps{ClickHouse: ch, Postgres: testkit.Postgres(t)})
	e, err := reader.Gather(testkit.Context(t), request(t, model.AsOfAll(), spot, perp))
	if err == nil || !strings.Contains(err.Error(), "liq_obs") || e.Relative.Horizons != nil {
		t.Errorf("%v", err)
	}
}
