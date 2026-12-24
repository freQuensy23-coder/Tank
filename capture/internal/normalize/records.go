package normalize

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
)

const (
	KindSettled  = "SETTLED"
	KindEstimate = "CURRENT_ESTIMATE"

	LongLiquidation  = "LONG_LIQ"
	ShortLiquidation = "SHORT_LIQ"

	fundingPath          = ".funding"
	binanceHistoryBucket = 300
)

func Identity(inst *venue.Instrument) marketdata.Instrument {
	return marketdata.Instrument{InstrumentID: inst.ID, TokenID: inst.TokenID, Venue: inst.VenueName()}
}

func Source(path string, stream, received bool) marketdata.SourcePath {
	if stream {
		return marketdata.StreamSource(path, received)
	}
	return marketdata.RestSource(path, received)
}

func usdRate(inst *venue.Instrument) (*pydec.Dec, error) {
	raw := inst.QuoteUSDRate
	if inst.QuoteValue() == "USD" {
		raw = "1"
	}
	if raw == nil {
		return nil, nil
	}
	rate, err := pyDec(raw)
	if err != nil {
		return nil, err
	}
	return &rate, nil
}

type Candle struct {
	marketdata.Kline
	QuoteReported bool
}

type candleFields struct {
	ts, open, high, low, close, volume, quote any
	complete                                  bool
}

func KlineRecord(inst *venue.Instrument, row any, now time.Time, fx *FX) (Candle, error) {
	fields, err := candle(inst, row, now)
	if err != nil {
		return Candle{}, err
	}
	openTime, err := pytime.Parse(fields.ts)
	if err != nil {
		return Candle{}, err
	}
	result := Candle{
		Kline:         marketdata.Kline{Instrument: Identity(inst), OpenTime: openTime, Complete: fields.complete},
		QuoteReported: fields.quote != nil,
	}
	for _, field := range []struct {
		to  *pydec.Dec
		raw any
	}{{&result.O, fields.open}, {&result.H, fields.high}, {&result.L, fields.low}, {&result.C, fields.close}, {&result.VolumeNative, fields.volume}} {
		if *field.to, err = pyDec(field.raw); err != nil {
			return Candle{}, err
		}
	}
	text, _, known := fx.Rate(inst, openTime.Add(minute))
	if !known {
		return result, nil
	}
	rate, err := pyDec(text)
	if err != nil {
		return Candle{}, err
	}
	result.QuoteUSDRate = &rate
	if result.QuoteReported {
		quote, err := pyDec(fields.quote)
		if err != nil {
			return Candle{}, err
		}
		usd := pydec.Mul(quote, rate, P)
		result.VolumeUSD = &usd
	}
	return result, nil
}

func candle(inst *venue.Instrument, row any, now time.Time) (candleFields, error) {
	key := inst.Key()
	if strings.HasPrefix(key, "hyperliquid") {
		return hyperliquidCandle(row, now)
	}
	list := asList(row)
	short := func(n int) error {
		if len(list) < n {
			return fmt.Errorf("kline row has %d fields, want %d", len(list), n)
		}
		return nil
	}
	ended := func(f *candleFields) error {
		opened, err := pytime.Parse(f.ts)
		if err != nil {
			return err
		}
		f.complete = !opened.Add(minute).After(now)
		return nil
	}
	switch {
	case strings.HasPrefix(key, "binance"):
		if err := short(11); err != nil {
			return candleFields{}, err
		}
		if _, err := pyval.Int(list[8]); err != nil {
			return candleFields{}, err
		}
		closed, err := pytime.Parse(list[6])
		if err != nil {
			return candleFields{}, err
		}
		return candleFields{list[0], list[1], list[2], list[3], list[4], list[5], list[7], closed.Before(now)}, nil
	case strings.HasPrefix(key, "okx"):
		if err := short(6); err != nil {
			return candleFields{}, err
		}
		found := candleFields{ts: list[0], open: list[1], high: list[2], low: list[3], close: list[4], volume: list[5]}
		if key == "okx.swap" {
			if inst.ContractMultiplier == nil {
				return candleFields{}, errSem("OKX multiplier absent")
			}
			contracts, err := pyDec(list[5])
			if err != nil {
				return candleFields{}, err
			}
			multiplier, err := pyDec(inst.ContractMultiplier)
			if err != nil {
				return candleFields{}, err
			}
			found.volume = pydec.Mul(contracts, multiplier, P)
		}
		if len(list) > 7 {
			found.quote = list[7]
		}
		found.complete = len(list) > 8 && pyStr(list[8]) == "1"
		return found, nil
	case strings.HasPrefix(key, "bybit"):
		if err := short(7); err != nil {
			return candleFields{}, err
		}
		found := candleFields{ts: list[0], open: list[1], high: list[2], low: list[3], close: list[4], volume: list[5], quote: list[6]}
		return found, ended(&found)
	case strings.HasPrefix(key, "coinbase"):
		if err := short(6); err != nil {
			return candleFields{}, err
		}
		found := candleFields{ts: list[0], low: list[1], high: list[2], open: list[3], close: list[4], volume: list[5]}
		return found, ended(&found)
	case strings.HasPrefix(key, "kraken"):
		if err := short(8); err != nil {
			return candleFields{}, err
		}
		found := candleFields{ts: list[0], open: list[1], high: list[2], low: list[3], close: list[4], volume: list[6]}
		if err := ended(&found); err != nil {
			return candleFields{}, err
		}
		if _, err := pyval.Int(list[7]); err != nil {
			return candleFields{}, err
		}
		vwap, err := pyDec(list[5])
		if err != nil {
			return candleFields{}, err
		}
		volume, err := pyDec(list[6])
		if err != nil {
			return candleFields{}, err
		}
		found.quote = pydec.Mul(vwap, volume, P)
		return found, nil
	}
	return candleFields{}, errSem("unsupported kline")
}

func hyperliquidCandle(row any, now time.Time) (candleFields, error) {
	m := asMap(row)
	if m == nil {
		return candleFields{}, fmt.Errorf("hyperliquid candle is not an object")
	}
	var found candleFields
	var closeTime, trades any
	var err error
	for _, f := range []struct {
		to   *any
		name string
	}{
		{&found.ts, "t"}, {&found.open, "o"}, {&found.high, "h"}, {&found.low, "l"}, {&found.close, "c"}, {&found.volume, "v"},
		{&closeTime, "T"}, {&trades, "n"},
	} {
		if *f.to, err = keyOf(m, f.name); err != nil {
			return candleFields{}, err
		}
	}
	closed, err := pytime.Parse(closeTime)
	if err != nil {
		return candleFields{}, err
	}
	if _, err := pyval.Int(trades); err != nil {
		return candleFields{}, err
	}
	found.complete = closed.Before(now)
	return found, nil
}

func plainNumber(v any) any {
	switch x := v.(type) {
	case pydec.Dec:
		return x.String()
	case json.Number:
		return jsonable(x)
	}
	return v
}

type OIOptions struct {
	Mark     any
	MarkTS   any
	Received *time.Time
	BucketS  any
	Stream   bool
}

var (
	bybitBuckets   = []int64{300, 900, 1800, 3600, 14400, 86400}
	binanceBuckets = []int64{300, 900, 1800, 3600, 7200, 14400, 21600, 43200, 86400}
)

func observedAt(raw map[string]any, received *time.Time) any {
	if received != nil {
		return *received
	}
	if v := raw["_capture_observed_at"]; isTrue(v) {
		return v
	}
	return nil
}

func OIRecord(inst *venue.Instrument, raw map[string]any, opt OIOptions, now time.Time) (marketdata.Reading, error) {
	var none marketdata.Reading
	key := inst.Key()
	var value, ts any
	var metric string
	var err error
	switch key {
	case "binance.usdm":
		field := "openInterest"
		metric = marketdata.OIBinance
		if pyval.Has(raw, "sumOpenInterest") {
			field, metric = "sumOpenInterest", marketdata.OIBinanceHistory
		}
		if value, err = keyOf(raw, field); err != nil {
			return none, err
		}
		ts = getOr(raw, "time", raw["timestamp"])
	case "okx.swap":
		metric = marketdata.OIOKX
		if value, err = keyOf(raw, "oiCcy"); err != nil {
			return none, err
		}
		if ts, err = keyOf(raw, "ts"); err != nil {
			return none, err
		}
	case "bybit.linear":
		if !pyval.Has(raw, "singleOpenInterest") {
			return none, errSem("Bybit singleOpenInterest absent; openInterest cannot substitute")
		}
		metric, value, ts = marketdata.OIBybit, raw["singleOpenInterest"], raw["timestamp"]
	case "hyperliquid.perp":
		metric = marketdata.OIHyperliquid
		if value, err = keyOf(raw, "openInterest"); err != nil {
			return none, err
		}
		if ts = observedAt(raw, opt.Received); ts == nil {
			ts = now
		}
	default:
		return none, errSem("spot has no OI")
	}
	if ts == nil {
		return none, errSem("OI source timestamp absent")
	}
	history := metric == marketdata.OIBinanceHistory
	var bucket *uint32
	if history || key == "bybit.linear" {
		allowed := binanceBuckets
		if key == "bybit.linear" {
			allowed = bybitBuckets
		}
		seconds, err := bucketSeconds(opt.BucketS, allowed)
		if err != nil {
			return none, err
		}
		if history {
			bucket = &seconds
		}
	}
	amount, err := pyDec(value)
	if err != nil {
		return none, err
	}
	if amount.Sign() < 0 {
		return none, errSem("negative open interest")
	}
	at, err := pytime.Parse(ts)
	if err != nil {
		return none, err
	}
	usd, err := oiUSD(inst, raw, opt, amount, at)
	if err != nil {
		return none, err
	}
	return marketdata.Reading{
		Instrument: Identity(inst), Metric: marketdata.OI, TS: at,
		Source: Source(metric, opt.Stream, key == "hyperliquid.perp"),
		Value:  amount, ValueUSD: usd, BucketS: bucket,
	}, nil
}

func bucketSeconds(requested any, allowed []int64) (uint32, error) {
	if requested == nil {
		return binanceHistoryBucket, nil
	}
	refused := errSem("OI bucket must match a documented source request period in seconds")
	if _, isBool := requested.(bool); isBool {
		return 0, refused
	}
	d, err := pyDec(plainNumber(requested))
	if err != nil {
		return 0, err
	}
	at := slices.IndexFunc(allowed, func(seconds int64) bool { return d.Equal(pydec.FromInt(seconds)) })
	if at < 0 {
		return 0, refused
	}
	return uint32(allowed[at]), nil
}

func oiUSD(inst *venue.Instrument, raw map[string]any, opt OIOptions, amount pydec.Dec, at time.Time) (*pydec.Dec, error) {
	aligned := false
	if opt.Mark != nil && opt.MarkTS != nil {
		marked, err := pytime.Parse(opt.MarkTS)
		if err != nil {
			return nil, err
		}
		aligned = marked.Sub(at).Abs() <= time.Minute
	}
	for _, field := range []string{"sumOpenInterestValue", "oiUsd"} {
		if raw[field] != nil {
			usd, err := pyDec(raw[field])
			return &usd, err
		}
	}
	if !aligned {
		return nil, nil
	}
	rate, err := usdRate(inst)
	if err != nil || rate == nil {
		return nil, err
	}
	mark, err := pyDec(opt.Mark)
	if err != nil {
		return nil, err
	}
	usd := pydec.Mul(pydec.Mul(amount, mark, P), *rate, P)
	return &usd, nil
}

type FundingOptions struct {
	IntervalH any
	Received  *time.Time
	Stream    bool
}

func FundingRecord(inst *venue.Instrument, raw map[string]any, kind string, opt FundingOptions, now time.Time) (marketdata.Reading, error) {
	var none marketdata.Reading
	fallback := observedAt(raw, opt.Received)
	if fallback == nil {
		fallback = now
	}
	key := inst.Key()
	interval, err := pyDec(plainNumber(opt.IntervalH))
	if err != nil {
		return none, err
	}
	if interval.Sign() <= 0 {
		return none, errSem("invalid funding interval")
	}
	settled := kind == KindSettled
	var rate, stamp any
	var next any
	switch {
	case strings.HasPrefix(key, "binance"):
		if settled {
			if rate, err = keyOf(raw, "fundingRate"); err != nil {
				return none, err
			}
			if stamp, err = keyOf(raw, "fundingTime"); err != nil {
				return none, err
			}
		} else {
			rate = getOr(raw, "lastFundingRate", raw["r"])
			stamp = getOr(raw, "time", getOr(raw, "E", fallback))
			next = getOr(raw, "nextFundingTime", raw["T"])
		}
	case strings.HasPrefix(key, "okx"):
		if settled {
			rate = raw["realizedRate"]
			if !isTrue(rate) {
				if rate, err = keyOf(raw, "fundingRate"); err != nil {
					return none, err
				}
			}
			if stamp, err = keyOf(raw, "fundingTime"); err != nil {
				return none, err
			}
		} else {
			if rate, err = keyOf(raw, "fundingRate"); err != nil {
				return none, err
			}
			stamp = getOr(raw, "ts", fallback)
			next = raw["fundingTime"]
		}
	case strings.HasPrefix(key, "bybit"):
		if rate, err = keyOf(raw, "fundingRate"); err != nil {
			return none, err
		}
		if settled {
			if stamp, err = keyOf(raw, "fundingRateTimestamp"); err != nil {
				return none, err
			}
		} else {
			stamp, next = fallback, raw["nextFundingTime"]
		}
	case strings.HasPrefix(key, "hyperliquid"):
		field := "funding"
		if settled {
			field = "fundingRate"
		}
		if rate, err = keyOf(raw, field); err != nil {
			return none, err
		}
		stamp = getOr(raw, "time", fallback)
	default:
		return none, errSem("spot has no funding")
	}
	value, err := pyDec(rate)
	if err != nil {
		return none, err
	}
	sourceClock := settled ||
		strings.HasPrefix(key, "binance") && (raw["time"] != nil || raw["E"] != nil) ||
		strings.HasPrefix(key, "okx") && raw["ts"] != nil ||
		strings.HasPrefix(key, "hyperliquid") && raw["time"] != nil
	at, err := pytime.Parse(stamp)
	if err != nil {
		return none, err
	}
	reading := marketdata.Reading{
		Instrument: Identity(inst), Metric: marketdata.FundingEstimate, TS: at,
		Source: Source(key+fundingPath, opt.Stream, !sourceClock),
		Value:  value, IntervalH: &interval,
	}
	if settled {
		reading.Metric, reading.FundingTime = marketdata.FundingSettled, &at
	} else if isTrue(next) {
		if paid, err := pytime.Parse(next); err == nil && paid.After(time.Unix(0, 0)) {
			reading.FundingTime = &paid
		}
	}
	return reading, nil
}

func LiquidationRecord(inst *venue.Instrument, raw map[string]any) (marketdata.Liquidation, error) {
	var none marketdata.Liquidation
	key := inst.Key()
	var side string
	var qtyRaw, priceRaw, ts any
	var err error
	complete := false
	switch key {
	case "binance.usdm":
		x := raw
		if o, ok := raw["o"]; ok {
			x = asMap(o)
			if x == nil {
				return none, fmt.Errorf("liquidation order is not an object")
			}
		}
		switch x["S"] {
		case "SELL":
			side = LongLiquidation
		case "BUY":
			side = ShortLiquidation
		default:
			return none, errSem("unknown Binance liquidation order side")
		}
		if isTrue(x["z"]) {
			qtyRaw = x["z"]
		} else if qtyRaw, err = keyOf(x, "q"); err != nil {
			return none, err
		}
		if priceRaw, err = keyOf(x, "ap"); err != nil {
			return none, err
		}
		if ts, err = keyOf(x, "T"); err != nil {
			return none, err
		}
	case "bybit.linear":
		switch raw["S"] {
		case "Buy":
			side = LongLiquidation
		case "Sell":
			side = ShortLiquidation
		default:
			return none, errSem("unknown Bybit liquidated position side")
		}
		if qtyRaw, err = keyOf(raw, "v"); err != nil {
			return none, err
		}
		if priceRaw, err = keyOf(raw, "p"); err != nil {
			return none, err
		}
		if ts, err = keyOf(raw, "T"); err != nil {
			return none, err
		}
		complete = true
	case "okx.swap":
		pos, err := keyOf(raw, "posSide")
		if err != nil {
			return none, err
		}
		switch pos {
		case "long":
			side = LongLiquidation
		case "short":
			side = ShortLiquidation
		default:
			return none, errSem("OKX liquidation position side absent")
		}
		if inst.ContractMultiplier == nil {
			return none, errSem("OKX multiplier absent")
		}
		size, err := keyOf(raw, "sz")
		if err != nil {
			return none, err
		}
		contracts, err := pyDec(size)
		if err != nil {
			return none, err
		}
		multiplier, err := pyDec(inst.ContractMultiplier)
		if err != nil {
			return none, err
		}
		qtyRaw = pydec.Mul(contracts, multiplier, P)
		if priceRaw, err = keyOf(raw, "bkPx"); err != nil {
			return none, err
		}
		if ts, err = keyOf(raw, "ts"); err != nil {
			return none, err
		}
	default:
		return none, errSem("liquidations unsupported")
	}
	qty, err := pyDec(qtyRaw)
	if err != nil {
		return none, err
	}
	price, err := pyDec(priceRaw)
	if err != nil {
		return none, err
	}
	if qty.Sign() < 0 || price.Sign() <= 0 {
		return none, errSem("invalid liquidation quantity/price")
	}
	at, err := pytime.Parse(ts)
	if err != nil {
		return none, err
	}
	rate, err := usdRate(inst)
	if err != nil {
		return none, err
	}
	row := marketdata.Liquidation{
		Instrument: Identity(inst), TS: at, Side: side, QtyNative: qty, Price: &price, CompleteFeed: complete,
	}
	if rate != nil {
		usd := pydec.Mul(pydec.Mul(qty, price, P), *rate, P)
		row.NotionalUSD = &usd
	}
	return Repeated(row, 1), nil
}

func Repeated(row marketdata.Liquidation, nth int) marketdata.Liquidation {
	row.EventHash = marketdata.EventHash(row.InstrumentID, row.TS, row.Side, row.Price, row.QtyNative, nth)
	return row
}
