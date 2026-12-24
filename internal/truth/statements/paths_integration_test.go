//go:build integration

package statements

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

func interestOf(t *testing.T, rows []line) (model.OIEvidence, []model.SeriesHealth) {
	t.Helper()
	ch := testkit.ClickHouse(t)
	put(t, ch, "mkt.readings", rows...)
	reader, q := New(Deps{ClickHouse: ch}), request(t, model.AsOfAll(), perp)
	oi, err := reader.OI(testkit.Context(t), q, OIOptions{Windows: hour(), History: true})
	if err != nil {
		t.Fatal(err)
	}
	series, err := reader.Series(testkit.Context(t), q, SeriesOptions{Health: true})
	if err != nil {
		t.Fatal(err)
	}
	return oi, series.HealthOf(model.SeriesOI, perp)
}

func TestOpenInterestOfOneMetricOnTwoPathsIsOneSeries(t *testing.T) {
	t.Parallel()
	const path = "okx.swap.open-interest"
	var one, two []line
	for k := range 12 * 24 * 9 {
		value := fmt.Sprint(1000 + k%7)
		newest := time.Duration(k) * 5 * time.Minute
		older := newest + 2*time.Minute
		one = append(one, reading(perp, "OI", newest, "rest:"+path, value).with("value_usd", "5"))
		two = append(two, reading(perp, "OI", newest, "rest:"+path, value).with("value_usd", "5"),
			reading(perp, "OI", newest, "ws:"+path, value).with("value_usd", nil))
		if newest > 50*time.Hour && k%2 == 0 {
			two = append(two, reading(perp, "OI", older, "ws:"+path, "5000").with("value_usd", "7"))
			one = append(one, reading(perp, "OI", older, "rest:"+path, "5000").with("value_usd", "7"))
		}
	}
	wanted, wantedHealth := interestOf(t, one)
	got, health := interestOf(t, two)
	if history, _ := wanted.HistoryOf(model.W1H, perp); history.NativeSamples < 1000 {
		t.Fatalf("a thin history: %+v", history)
	}
	if !reflect.DeepEqual(got, wanted) {
		t.Errorf("two paths of one metric change the result:\n%s\n%s", show2(got), show2(wanted))
	}
	if !reflect.DeepEqual(health, wantedHealth) {
		t.Errorf("health %+v, want %+v", health, wantedHealth)
	}
}

func show2(e model.OIEvidence) string {
	text, err := documents(e.History, nil)
	ends, _ := documents(e.Endpoints, nil)
	return fmt.Sprint(deref(text), deref(ends), err)
}

func deref(rows []map[string]any) []map[string]any {
	for _, row := range rows {
		for name, value := range row {
			if v := reflect.ValueOf(value); v.Kind() == reflect.Pointer && !v.IsNil() {
				row[name] = v.Elem().Interface()
			}
		}
	}
	return rows
}

func TestHealthNamesThePathOfFundingAndKeepsAnUnknownVolumeUnknown(t *testing.T) {
	t.Parallel()
	ch := testkit.ClickHouse(t)
	put(t, ch, "mkt.readings",
		reading(perp, "FUNDING_SETTLED", 4*time.Hour, "rest:binance.usdm.funding", "0.0001").with("interval_h", "8"),
		reading(perp, "FUNDING_ESTIMATE", 2*time.Minute, "rest:binance.usdm.funding@received", "0.0001").with("interval_h", "8"),
		reading(perp, "FUNDING_ESTIMATE", time.Minute, "ws:binance.usdm.funding", "0.0001").with("interval_h", "8"))
	put(t, ch, "mkt.klines_1m", candle(perp, time.Minute, "100").with("volume_usd", nil), candle(spot, time.Minute, "100"))
	series, err := New(Deps{ClickHouse: ch}).Series(testkit.Context(t), request(t, model.AsOfAll(), spot, perp), SeriesOptions{Health: true})
	if err != nil {
		t.Fatal(err)
	}
	funding := series.HealthOf(model.SeriesFunding, perp)
	if len(funding) != 2 || funding[0].MetricKey != "binance.usdm.funding" || funding[1].MetricKey != "binance.usdm.funding" || funding[0].Rows != 2 {
		t.Errorf("%+v", funding)
	}
	if got := series.HealthOf(model.SeriesKlines, perp); len(got) != 1 || got[0].USDVolume != nil {
		t.Errorf("the volume without a rate is %v", *got[0].USDVolume)
	}
	if got := series.HealthOf(model.SeriesKlines, spot); len(got) != 1 || got[0].USDVolume == nil || *got[0].USDVolume != 1000 {
		t.Errorf("%+v", got)
	}
}

func TestRestWinsWhenTwoPathsHaveOneTime(t *testing.T) {
	t.Parallel()
	for _, order := range [][]string{{"rest", "ws"}, {"ws", "rest"}} {
		ch := testkit.ClickHouse(t)
		values := map[string]string{"rest": "20", "ws": "90"}
		for _, prefix := range order {
			put(t, ch, "mkt.readings",
				reading(perp, "OI", time.Hour, prefix+":okx.swap.open-interest", values[prefix]).with("value_usd", values[prefix]),
				reading(perp, "OI", 0, prefix+":okx.swap.open-interest", values[prefix]).with("value_usd", values[prefix]),
				reading(perp, "VOLUME_24H", 0, prefix+":binance.ticker", values[prefix]))
		}
		reader, q := New(Deps{ClickHouse: ch}), request(t, model.AsOfAll(), perp)
		oi, err := reader.OI(testkit.Context(t), q, OIOptions{Windows: hour()})
		if err != nil {
			t.Fatal(err)
		}
		for _, end := range oi.Endpoints {
			if end.NativeStart == nil || end.NativeEnd == nil || *end.NativeStart != 20 || *end.NativeEnd != 20 {
				t.Errorf("%v: %+v", order, end)
			}
		}
		series, err := reader.Series(testkit.Context(t), q, SeriesOptions{Tickers: true})
		if err != nil {
			t.Fatal(err)
		}
		if rows := series.Tickers; len(rows) != 1 || rows[0].VolumeNative == nil || rows[0].VolumeNative.Float64() != 20 {
			t.Errorf("%v: %+v", order, rows)
		}
	}
}

func namesOf(calls []sent) []string {
	names := make([]string, len(calls))
	for i, call := range calls {
		names[i] = call.statement
	}
	slices.Sort(names)
	return names
}

func TestDispersionIsAskedOnlyOfTwoVenuesWithARate(t *testing.T) {
	t.Parallel()
	for priced, want := range map[int][]string{
		1: {"funding", "liquidations"},
		2: {"funding", "funding_confirmations", "funding_dispersion", "liquidations"},
	} {
		fake := &fakeMarket{answer: func(call sent) []any {
			if call.statement != "funding" {
				return nil
			}
			var rows []any
			for i, id := range []string{perp, other} {
				row := line{}
				for name := range newDecoder[model.FundingVenue]("funding").fields {
					row[name] = nil
				}
				row["window"], row["instrument_id"], row["samples"] = model.W1H, id, 0
				if i < priced {
					row["estimate_rate"], row["estimate_interval_h"], row["estimate_eq"], row["estimate_at"] = "0.0001", "8", 0.0001, ago(0)
				}
				rows = append(rows, row)
			}
			return rows
		}}
		q := request(t, model.AsOfAll(), perp, other)
		if _, err := reader(t, fake).Funding(testkit.Context(t), q, FundingOptions{Windows: hour(), State: true}); err != nil {
			t.Fatal(err)
		}
		if got := namesOf(fake.calls); !slices.Equal(got, want) {
			t.Errorf("%d venues with a rate: sent %v, want %v", priced, got, want)
		}
	}
}

func TestATokenWithOnlyTheOtherMarketAsksNothing(t *testing.T) {
	t.Parallel()
	fake := &fakeMarket{answer: func(sent) []any { return nil }}
	r, ctx := reader(t, fake), testkit.Context(t)
	onlySpot, onlyPerp := request(t, model.AsOfAll(), spot), request(t, model.AsOfAll(), perp)
	_, funding := r.Funding(ctx, onlySpot, FundingOptions{Windows: hour(), State: true})
	_, oi := r.OI(ctx, onlySpot, OIOptions{Windows: hour(), History: true})
	_, liquidity := r.Liquidity(ctx, onlyPerp, LiquidityOptions{Windows: hour(), State: true})
	if funding != nil || oi != nil || liquidity != nil || len(fake.calls) != 0 {
		t.Errorf("%v %v %v, sent %v", funding, oi, liquidity, namesOf(fake.calls))
	}
}

func TestAPriceInAnotherReadingIsNoSeriesOfItsOwn(t *testing.T) {
	t.Parallel()
	ch := testkit.ClickHouse(t)
	put(t, ch, "mkt.readings",
		reading(perp, "OI", 3*time.Minute, "rest:binance.usdm.openInterest", "7"),
		reading(perp, "MARK", 3*time.Minute, "rest:binance.usdm.openInterest", "2"),
		reading(other, "VOLUME_24H", 4*time.Minute, "rest:bybit.linear.tickers@received", "7"),
		reading(other, "MARK", 4*time.Minute, "rest:bybit.linear.tickers@received", "2"),
		reading(other, "MARK", 5*time.Minute, "ws:bybit.linear.mark_context", "2"))
	series, err := New(Deps{ClickHouse: ch}).Series(testkit.Context(t), request(t, cutoff(), perp, other), SeriesOptions{Health: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := series.HealthOf(model.SeriesTickers, perp); len(got) != 0 {
		t.Errorf("the price of an open interest reading is a ticker: %+v", got)
	}
	ages := map[string]time.Duration{}
	for _, row := range series.HealthOf(model.SeriesTickers, other) {
		ages[row.Kind] = cutoff().Sub(*row.LastAt)
	}
	if want := map[string]time.Duration{"": 4 * time.Minute, "MARK_PRICE": 5 * time.Minute}; !maps.Equal(ages, want) {
		t.Errorf("tickers %v, want %v", ages, want)
	}
}

func TestARateIsReadWithoutRoundingNoise(t *testing.T) {
	t.Parallel()
	ch := testkit.ClickHouse(t)
	want := map[float64]bool{}
	var settled []line
	for k := range 20 {
		units := 13350531 + k*7919
		rate := fmt.Sprintf("0.00%08d", units)
		exact, err := strconv.ParseFloat(rate, 64)
		if err != nil {
			t.Fatal(err)
		}
		want[exact] = true
		settled = append(settled, reading(perp, "FUNDING_SETTLED", time.Duration(k)*8*time.Hour, "rest:binance.usdm.funding", rate).with("interval_h", "8"))
	}
	put(t, ch, "mkt.readings", settled...)
	reader := New(Deps{ClickHouse: ch})
	for k := range settled {
		q := request(t, model.AsOfAll(), perp)
		q.End = cutoff().Add(-time.Duration(k) * 8 * time.Hour)
		funding, err := reader.Funding(testkit.Context(t), q, FundingOptions{Windows: hour(), State: true})
		if err != nil {
			t.Fatal(err)
		}
		if len(funding.Venues) != 1 || funding.Venues[0].SettledEq == nil || !want[*funding.Venues[0].SettledEq] {
			t.Errorf("settlement %d: %+v", k, funding.Venues)
		}
	}
}
