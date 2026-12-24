package normalize_test

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const stamp = int64(1781654400000)

func at(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

func market(venueName, kind string) *venue.Instrument {
	return &venue.Instrument{
		ID: venueName + ":" + kind + ":ABC", TokenID: "test:ABC", Venue: venueName, MarketType: kind, Symbol: "ABCUSDT",
		QuoteAsset: "USDT", QuoteUSDRate: "1.00001", ContractMultiplier: "2", Active: true,
	}
}

func trade(t *testing.T, inst *venue.Instrument, raw any) (*normalize.Trade, error) {
	t.Helper()
	return normalize.NormalizeTrade(inst, raw, testkit.Now(), "WS", normalize.NewFX())
}

func isSemantic(err error) bool {
	var found *pyval.SemanticError
	return errors.As(err, &found)
}

func TestPort_test_nine_trade_paths_exact_native_and_aggressor(t *testing.T) {
	ms := strconv.FormatInt(stamp, 10)
	for _, c := range []struct {
		venue, kind string
		raw         any
		side, qty   string
		price       string
	}{
		{"binance", "SPOT", map[string]any{"a": 1, "p": "1.000000000000000001", "q": "3", "T": stamp, "m": false}, "BUY", "3", "1.000000000000000001"},
		{"binance", "PERP_LINEAR", map[string]any{"a": 1, "p": "2", "q": "3", "T": stamp, "m": true}, "SELL", "3", "2"},
		{"coinbase", "SPOT", map[string]any{"trade_id": 1, "price": "2", "size": "3", "time": stamp, "side": "sell"}, "BUY", "3", "2"},
		{"okx", "SPOT", map[string]any{"tradeId": "1", "px": "2", "sz": "3", "ts": ms, "side": "buy"}, "BUY", "3", "2"},
		{"okx", "PERP_LINEAR", map[string]any{"tradeId": "1", "px": "2", "sz": "3", "ts": ms, "side": "sell"}, "SELL", "6", "2"},
		{"bybit", "SPOT", map[string]any{"i": "uuid", "p": "2", "v": "3", "T": stamp, "S": "Buy"}, "BUY", "3", "2"},
		{"bybit", "PERP_LINEAR", map[string]any{"execId": "uuid", "price": "2", "size": "3", "time": stamp, "side": "Sell"}, "SELL", "3", "2"},
		{"kraken", "SPOT", []any{"2", "3", stamp / 1000, "b", "m", "", 1}, "BUY", "3", "2"},
		{"hyperliquid", "PERP_LINEAR", map[string]any{"tid": 1, "px": "2", "sz": "3", "time": stamp, "side": "A"}, "SELL", "3", "2"},
	} {
		got, err := trade(t, market(c.venue, c.kind), c.raw)
		if err != nil {
			t.Errorf("%s %s: %v", c.venue, c.kind, err)
			continue
		}
		usd := pydec.Mul(pydec.Mul(pydec.MustParse(c.qty), pydec.MustParse(c.price), pydec.Precise), pydec.MustParse("1.00001"), pydec.Precise)
		if got.Side != c.side || got.Qty.String() != c.qty || !got.NotionalUSD.Equal(usd) || got.TradeID != "1" && got.TradeID != "uuid" {
			t.Errorf("%s %s: %s %s %s %s", c.venue, c.kind, got.Side, got.Qty, got.NotionalUSD, got.TradeID)
		}
	}
}

func TestPort_test_missing_or_future_usd_rate_never_assumed(t *testing.T) {
	inst := market("binance", "SPOT")
	raw := map[string]any{"a": 1, "p": "2", "q": "3", "T": stamp, "m": false}
	for _, known := range [][2]any{{nil, nil}, {"1", stamp + 1}} {
		inst.QuoteUSDRate, inst.QuoteUSDRateAsOf = known[0], known[1]
		if got, err := trade(t, inst, raw); err != nil || got.NotionalUSD != nil {
			t.Errorf("rate %v: %v %v", known, got, err)
		}
	}
}

func TestPort_test_okx_contract_multiplier_mandatory(t *testing.T) {
	inst := market("okx", "PERP_LINEAR")
	inst.ContractMultiplier = nil
	if _, err := trade(t, inst, map[string]any{"tradeId": "1", "px": "2", "sz": "3", "ts": stamp, "side": "buy"}); !isSemantic(err) {
		t.Fatal(err)
	}
}

func TestPort_test_binance_bool_not_string_and_coinbase_unknown_side(t *testing.T) {
	for name, raw := range map[string]map[string]any{
		"binance":  {"a": 1, "p": "2", "q": "3", "T": stamp, "m": "false"},
		"coinbase": {"trade_id": 1, "side": "unknown", "price": "2", "size": "3", "time": stamp},
	} {
		if _, err := trade(t, market(name, "SPOT"), raw); !isSemantic(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPort_test_evm_precision_products_are_not_rounded_to28digits(t *testing.T) {
	qty, price := pydec.MustParse("123456789012345678.123456789012345678"), pydec.MustParse("12345.123456789012345678")
	got, err := trade(t, market("binance", "SPOT"), map[string]any{"a": 1, "p": price.String(), "q": qty.String(), "T": stamp, "m": false})
	if err != nil {
		t.Fatal(err)
	}
	if want := pydec.Mul(pydec.Mul(qty, price, 200), pydec.MustParse("1.00001"), 200); !got.NotionalUSD.Equal(want) {
		t.Fatalf("got %s, want %s", got.NotionalUSD, want)
	}
}

func TestPort_test_prints_are_valued_with_the_latest_quote_usd_sample_at_or_before_them(t *testing.T) {
	inst := market("bybit", "SPOT")
	start := time.Date(2026, 10, 21, 7, 0, 0, 0, time.UTC)
	inst.QuoteUSDRate, inst.QuoteUSDRateAsOf = "1.001", pytime.ISO(start.Add(5*time.Minute))
	fx := normalize.NewFX()
	fx.Remember("USDT", map[time.Time]string{start: "0.999", start.Add(5 * time.Minute): "1.001"})
	for _, c := range []struct {
		after time.Duration
		usd   string
	}{{4*time.Minute + 59*time.Second, "199.800"}, {5 * time.Minute, "200.200"}, {-time.Second, ""}, {7 * time.Hour, ""}} {
		raw := map[string]any{"S": "Buy", "v": "2", "p": "100", "T": start.Add(c.after).UnixMilli(), "i": "1"}
		got, err := normalize.NormalizeTrade(inst, raw, testkit.Now(), "WS", fx)
		if err != nil {
			t.Fatal(err)
		}
		if known := got.NotionalUSD != nil; known != (c.usd != "") || known && got.NotionalUSD.String() != c.usd {
			t.Errorf("after %s: %v", c.after, got.NotionalUSD)
		}
	}
	candle, err := normalize.KlineRecord(inst, []any{start.Add(3 * time.Minute).UnixMilli(), "1", "1", "1", "1", "2", "10"}, testkit.Now(), fx)
	if err != nil || candle.QuoteUSDRate.String() != "0.999" || candle.VolumeUSD.String() != "9.990" || !candle.QuoteReported {
		t.Fatalf("%+v %v", candle, err)
	}
}

func TestSourceNamesTheClockOfTheRow(t *testing.T) {
	received := at(stamp + 5)
	for _, c := range []struct {
		inst   *venue.Instrument
		raw    map[string]any
		stream bool
		source marketdata.SourcePath
		ts     time.Time
	}{
		{market("binance", "PERP_LINEAR"), map[string]any{"openInterest": "1", "time": stamp}, false, "rest:binance.usdm.openInterest", at(stamp)},
		{market("okx", "PERP_LINEAR"), map[string]any{"oiCcy": "1", "ts": stamp}, true, "ws:okx.swap.open-interest", at(stamp)},
		{market("hyperliquid", "PERP_LINEAR"), map[string]any{"openInterest": "1"}, true, "ws:hyperliquid.perp.ctx@received", received},
		{market("hyperliquid", "PERP_LINEAR"), map[string]any{"openInterest": "1", "_capture_observed_at": pytime.ISO(at(stamp + 9))}, false, "rest:hyperliquid.perp.ctx@received", received},
	} {
		row, err := normalize.OIRecord(c.inst, c.raw, normalize.OIOptions{Received: &received, Stream: c.stream}, testkit.Now())
		if err != nil || row.Source != c.source || !row.TS.Equal(c.ts) || row.Venue != c.inst.Venue {
			t.Errorf("%s: %+v %v", c.source, row, err)
		}
	}
	observed := map[string]any{"fundingRate": "0.1", "_capture_observed_at": pytime.ISO(received)}
	row, err := normalize.FundingRecord(market("bybit", "PERP_LINEAR"), observed, normalize.KindEstimate, normalize.FundingOptions{IntervalH: "8", Stream: true}, testkit.Now())
	if err != nil || row.Source != "ws:bybit.linear.funding@received" || !row.TS.Equal(received) {
		t.Fatalf("%+v %v", row, err)
	}
}

func TestEqualLiquidationsDifferOnlyByTheirPosition(t *testing.T) {
	raw := map[string]any{"S": "Buy", "v": "3", "p": "2", "T": stamp}
	first, err := normalize.LiquidationRecord(market("bybit", "PERP_LINEAR"), raw)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := normalize.LiquidationRecord(market("bybit", "PERP_LINEAR"), raw)
	second := normalize.Repeated(first, 2)
	if first.EventHash != again.EventHash || first.EventHash == second.EventHash || normalize.Repeated(second, 1).EventHash != first.EventHash {
		t.Fatalf("%s %s %s", first.EventHash, again.EventHash, second.EventHash)
	}
	if !first.CompleteFeed || first.Side != normalize.LongLiquidation {
		t.Fatalf("%+v", first)
	}
}

func TestMalformedFramesAreErrors(t *testing.T) {
	now, fx := testkit.Now(), normalize.NewFX()
	perp := func(name string) *venue.Instrument { return market(name, "PERP_LINEAR") }
	for name, call := range map[string]func() error{
		"short binance": func() error {
			_, err := normalize.KlineRecord(market("binance", "SPOT"), []any{stamp}, now, fx)
			return err
		},
		"short okx": func() error {
			_, err := normalize.KlineRecord(market("okx", "SPOT"), []any{stamp}, now, fx)
			return err
		},
		"short bybit": func() error {
			_, err := normalize.KlineRecord(market("bybit", "SPOT"), []any{stamp}, now, fx)
			return err
		},
		"short coinbase": func() error {
			_, err := normalize.KlineRecord(market("coinbase", "SPOT"), []any{stamp}, now, fx)
			return err
		},
		"short kraken": func() error {
			_, err := normalize.KlineRecord(market("kraken", "SPOT"), []any{stamp}, now, fx)
			return err
		},
		"hyperliquid list": func() error { _, err := normalize.KlineRecord(perp("hyperliquid"), []any{}, now, fx); return err },
		"hyperliquid empty": func() error {
			_, err := normalize.KlineRecord(perp("hyperliquid"), map[string]any{}, now, fx)
			return err
		},
		"unknown venue": func() error { _, err := normalize.KlineRecord(market("dydx", "SPOT"), []any{}, now, fx); return err },
		"bad number": func() error {
			_, err := normalize.KlineRecord(market("coinbase", "SPOT"), []any{stamp / 1000, "x", "1", "1", "1", "1"}, now, fx)
			return err
		},
		"oi without a field": func() error {
			_, err := normalize.OIRecord(perp("okx"), map[string]any{}, normalize.OIOptions{}, now)
			return err
		},
		"liquidation order": func() error {
			_, err := normalize.LiquidationRecord(perp("binance"), map[string]any{"o": "x"})
			return err
		},
		"liquidation side only": func() error {
			_, err := normalize.LiquidationRecord(perp("bybit"), map[string]any{"S": "Buy"})
			return err
		},
		"funding without a rate": func() error {
			_, err := normalize.FundingRecord(perp("okx"), map[string]any{}, normalize.KindEstimate, normalize.FundingOptions{IntervalH: "8"}, now)
			return err
		},
	} {
		if err := call(); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
