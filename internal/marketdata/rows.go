package marketdata

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	KlinesTable       = "klines_1m"
	FlowBarsTable     = "flow_bars_1m"
	BooksTable        = "book_summaries"
	ReadingsTable     = "readings"
	LiquidationsTable = "liq_obs"

	timeText = "2006-01-02 15:04:05.000000"
)

func moment(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

func momentText(t time.Time) string { return moment(t).Format(timeText) }

func key(parts ...string) string { return strings.Join(parts, "|") }

func (k Kline) Table() string { return KlinesTable }

func (k Kline) Key() string { return key(k.Table(), momentText(k.OpenTime), k.InstrumentID) }

func (k Kline) Rounded() Row { return k.rounded() }

func (k Kline) rounded() Kline {
	k.OpenTime = moment(k.OpenTime)
	roundEach(scale, &k.O, &k.H, &k.L, &k.C, &k.VolumeNative)
	k.VolumeUSD, k.QuoteUSDRate = rounded(k.VolumeUSD), rounded(k.QuoteUSDRate)
	return k
}

func (k Kline) SameFacts(stored Row) bool {
	s, ok := stored.(Kline)
	if !ok || k.Key() != s.Key() {
		return false
	}
	k, s = k.rounded(), s.rounded()
	return k.Instrument == s.Instrument && k.Complete == s.Complete &&
		k.O.Equal(s.O) && k.H.Equal(s.H) && k.L.Equal(s.L) && k.C.Equal(s.C) && k.VolumeNative.Equal(s.VolumeNative) &&
		same(k.VolumeUSD, s.VolumeUSD) && same(k.QuoteUSDRate, s.QuoteUSDRate)
}

func (f FlowBar) Table() string { return FlowBarsTable }

func (f FlowBar) Key() string { return key(f.Table(), momentText(f.MinuteStart), f.InstrumentID) }

func (f FlowBar) Rounded() Row { return f.rounded() }

func (f FlowBar) rounded() FlowBar {
	f.MinuteStart = moment(f.MinuteStart)
	roundEach(scale, &f.BuyQty, &f.SellQty)
	roundEach(squareScale, &f.SumSqQty)
	f.BuyUSD, f.SellUSD = rounded(f.BuyUSD), rounded(f.SellUSD)
	f.H, f.L, f.C = rounded(f.H), rounded(f.L), rounded(f.C)
	return f
}

func (f FlowBar) SameFacts(stored Row) bool {
	s, ok := stored.(FlowBar)
	if !ok || f.Key() != s.Key() {
		return false
	}
	f, s = f.rounded(), s.rounded()
	return f.Instrument == s.Instrument && f.Complete == s.Complete && f.NBuy == s.NBuy && f.NSell == s.NSell &&
		f.BuyQty.Equal(s.BuyQty) && f.SellQty.Equal(s.SellQty) && f.SumSqQty.Equal(s.SumSqQty) &&
		same(f.BuyUSD, s.BuyUSD) && same(f.SellUSD, s.SellUSD) &&
		same(f.H, s.H) && same(f.L, s.L) && same(f.C, s.C) &&
		sameJSON(f.SizeBuckets, s.SizeBuckets) && sameJSON(f.BoundarySegments, s.BoundarySegments) &&
		sameJSON(f.ReferencePoints, s.ReferencePoints) && sameJSON(f.LastTrade, s.LastTrade) &&
		sameText(f.FirstTradeID, s.FirstTradeID) && sameText(f.LastTradeID, s.LastTradeID) && sameText(f.GapReason, s.GapReason)
}

func (b Book) Table() string { return BooksTable }

func (b Book) Key() string { return key(b.Table(), momentText(b.ExchangeTS), b.InstrumentID) }

func (b Book) Rounded() Row { return b.rounded() }

func (b Book) rounded() Book {
	b.ExchangeTS = moment(b.ExchangeTS)
	roundEach(scale, &b.Mid, &b.SpreadBps)
	b.QuoteUSDRate = rounded(b.QuoteUSDRate)
	return b
}

func (b Book) SameFacts(stored Row) bool {
	s, ok := stored.(Book)
	if !ok || b.Key() != s.Key() {
		return false
	}
	b, s = b.rounded(), s.rounded()
	return b.Instrument == s.Instrument && b.IntegrityOK == s.IntegrityOK && b.SecondPathConfirmed == s.SecondPathConfirmed &&
		b.Mid.Equal(s.Mid) && b.SpreadBps.Equal(s.SpreadBps) && same(b.QuoteUSDRate, s.QuoteUSDRate) &&
		sameJSON(b.Depth, s.Depth) && sameJSON(b.RangeCoveredPct, s.RangeCoveredPct) &&
		sameJSON(b.AskImpact, s.AskImpact) && sameJSON(b.IndependentREST, s.IndependentREST)
}

func (r Reading) Table() string { return ReadingsTable }

func (r Reading) Key() string {
	return key(r.Table(), string(r.Metric), momentText(r.TS), string(r.Source), r.InstrumentID)
}

func (r Reading) Rounded() Row { return r.rounded() }

func (r Reading) rounded() Reading {
	r.TS = moment(r.TS)
	roundEach(scale, &r.Value)
	r.ValueUSD, r.IntervalH = rounded(r.ValueUSD), rounded(r.IntervalH)
	if r.FundingTime != nil {
		at := moment(*r.FundingTime)
		r.FundingTime = &at
	}
	return r
}

func (r Reading) SameFacts(stored Row) bool {
	s, ok := stored.(Reading)
	if !ok || r.Key() != s.Key() {
		return false
	}
	r, s = r.rounded(), s.rounded()
	return r.Instrument == s.Instrument && r.Value.Equal(s.Value) &&
		same(r.ValueUSD, s.ValueUSD) && same(r.IntervalH, s.IntervalH) &&
		sameTime(r.FundingTime, s.FundingTime) && sameNumber(r.BucketS, s.BucketS)
}

func (l Liquidation) Table() string { return LiquidationsTable }

func (l Liquidation) Key() string {
	return key(l.Table(), momentText(l.TS), l.EventHash, l.InstrumentID)
}

func (l Liquidation) Rounded() Row { return l.rounded() }

func (l Liquidation) rounded() Liquidation {
	l.TS = moment(l.TS)
	roundEach(scale, &l.QtyNative)
	l.Price, l.NotionalUSD = rounded(l.Price), rounded(l.NotionalUSD)
	return l
}

func (l Liquidation) SameFacts(stored Row) bool {
	s, ok := stored.(Liquidation)
	if !ok || l.Key() != s.Key() {
		return false
	}
	l, s = l.rounded(), s.rounded()
	return l.Instrument == s.Instrument && l.Side == s.Side && l.CompleteFeed == s.CompleteFeed &&
		l.QtyNative.Equal(s.QtyNative) && same(l.Price, s.Price) && same(l.NotionalUSD, s.NotionalUSD)
}

func sameText(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func sameNumber(a, b *uint32) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func sameJSON(a, b *string) bool {
	if sameText(a, b) {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	left, err := record.Decode([]byte(*a))
	if err != nil {
		return false
	}
	right, err := record.Decode([]byte(*b))
	return err == nil && record.Equal(left, right)
}

func optional(d *pydec.Dec) *number { return (*number)(d) }

func line(v any) []byte {
	text, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return text
}
