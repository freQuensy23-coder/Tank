package marketdata

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type stamp time.Time

func (s stamp) MarshalJSON() ([]byte, error) {
	return []byte(`"` + momentText(time.Time(s)) + `"`), nil
}

func (s *stamp) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	at, err := timeprec.ParseTime(text)
	*s = stamp(at)
	return err
}

type written struct {
	RecordedAt stamp  `json:"recorded_at"`
	Version    uint64 `json:"_version"`
}

type place struct {
	InstrumentID string `json:"instrument_id"`
	TokenID      string `json:"token_id"`
	Venue        string `json:"venue"`
}

type klineLine struct {
	place
	OpenTime     stamp   `json:"open_time"`
	O            number  `json:"o"`
	H            number  `json:"h"`
	L            number  `json:"l"`
	C            number  `json:"c"`
	VolumeNative number  `json:"volume_native"`
	VolumeUSD    *number `json:"volume_usd"`
	QuoteUSDRate *number `json:"quote_usd_rate"`
	Complete     bool    `json:"complete"`
	written
}

func (k Kline) JSON(recordedAt time.Time, version uint64) []byte {
	k = k.rounded()
	return line(klineLine{
		place: place(k.Instrument), OpenTime: stamp(k.OpenTime),
		O: number(k.O), H: number(k.H), L: number(k.L), C: number(k.C),
		VolumeNative: number(k.VolumeNative), VolumeUSD: optional(k.VolumeUSD), QuoteUSDRate: optional(k.QuoteUSDRate),
		Complete: k.Complete, written: written{stamp(recordedAt), version},
	})
}

func (k klineLine) row() Row {
	return Kline{
		Instrument: Instrument(k.place), OpenTime: time.Time(k.OpenTime),
		O: pydec.Dec(k.O), H: pydec.Dec(k.H), L: pydec.Dec(k.L), C: pydec.Dec(k.C),
		VolumeNative: pydec.Dec(k.VolumeNative), VolumeUSD: (*pydec.Dec)(k.VolumeUSD), QuoteUSDRate: (*pydec.Dec)(k.QuoteUSDRate),
		Complete: k.Complete,
	}
}

type flowLine struct {
	place
	MinuteStart      stamp   `json:"minute_start"`
	BuyQty           number  `json:"buy_qty"`
	SellQty          number  `json:"sell_qty"`
	BuyUSD           *number `json:"buy_usd"`
	SellUSD          *number `json:"sell_usd"`
	NBuy             uint32  `json:"n_buy"`
	NSell            uint32  `json:"n_sell"`
	SumSqQty         number  `json:"sum_sq_qty"`
	H                *number `json:"h"`
	L                *number `json:"l"`
	C                *number `json:"c"`
	SizeBuckets      *string `json:"size_buckets"`
	BoundarySegments *string `json:"boundary_segments"`
	ReferencePoints  *string `json:"reference_points"`
	LastTrade        *string `json:"last_trade"`
	FirstTradeID     *string `json:"first_trade_id"`
	LastTradeID      *string `json:"last_trade_id"`
	Complete         bool    `json:"complete"`
	GapReason        *string `json:"gap_reason"`
	written
}

func (f FlowBar) JSON(recordedAt time.Time, version uint64) []byte {
	f = f.rounded()
	return line(flowLine{
		place: place(f.Instrument), MinuteStart: stamp(f.MinuteStart),
		BuyQty: number(f.BuyQty), SellQty: number(f.SellQty), BuyUSD: optional(f.BuyUSD), SellUSD: optional(f.SellUSD),
		NBuy: f.NBuy, NSell: f.NSell, SumSqQty: number(f.SumSqQty), H: optional(f.H), L: optional(f.L), C: optional(f.C),
		SizeBuckets: f.SizeBuckets, BoundarySegments: f.BoundarySegments, ReferencePoints: f.ReferencePoints,
		LastTrade: f.LastTrade, FirstTradeID: f.FirstTradeID, LastTradeID: f.LastTradeID,
		Complete: f.Complete, GapReason: f.GapReason, written: written{stamp(recordedAt), version},
	})
}

func (f flowLine) row() Row {
	return FlowBar{
		Instrument: Instrument(f.place), MinuteStart: time.Time(f.MinuteStart),
		BuyQty: pydec.Dec(f.BuyQty), SellQty: pydec.Dec(f.SellQty), BuyUSD: (*pydec.Dec)(f.BuyUSD), SellUSD: (*pydec.Dec)(f.SellUSD),
		NBuy: f.NBuy, NSell: f.NSell, SumSqQty: pydec.Dec(f.SumSqQty),
		H: (*pydec.Dec)(f.H), L: (*pydec.Dec)(f.L), C: (*pydec.Dec)(f.C),
		SizeBuckets: f.SizeBuckets, BoundarySegments: f.BoundarySegments, ReferencePoints: f.ReferencePoints,
		LastTrade: f.LastTrade, FirstTradeID: f.FirstTradeID, LastTradeID: f.LastTradeID,
		GapReason: f.GapReason, Complete: f.Complete,
	}
}

type bookLine struct {
	place
	ExchangeTS          stamp   `json:"exchange_ts"`
	Mid                 number  `json:"mid"`
	SpreadBps           number  `json:"spread_bps"`
	Depth               *string `json:"depth"`
	RangeCoveredPct     *string `json:"range_covered_pct"`
	AskImpact           *string `json:"ask_impact"`
	QuoteUSDRate        *number `json:"quote_usd_rate"`
	IntegrityOK         bool    `json:"integrity_ok"`
	SecondPathConfirmed bool    `json:"second_path_confirmed"`
	IndependentREST     *string `json:"independent_rest"`
	written
}

func (b Book) JSON(recordedAt time.Time, version uint64) []byte {
	b = b.rounded()
	return line(bookLine{
		place: place(b.Instrument), ExchangeTS: stamp(b.ExchangeTS), Mid: number(b.Mid), SpreadBps: number(b.SpreadBps),
		Depth: b.Depth, RangeCoveredPct: b.RangeCoveredPct, AskImpact: b.AskImpact, QuoteUSDRate: optional(b.QuoteUSDRate),
		IntegrityOK: b.IntegrityOK, SecondPathConfirmed: b.SecondPathConfirmed, IndependentREST: b.IndependentREST,
		written: written{stamp(recordedAt), version},
	})
}

func (b bookLine) row() Row {
	return Book{
		Instrument: Instrument(b.place), ExchangeTS: time.Time(b.ExchangeTS), Mid: pydec.Dec(b.Mid), SpreadBps: pydec.Dec(b.SpreadBps),
		Depth: b.Depth, RangeCoveredPct: b.RangeCoveredPct, AskImpact: b.AskImpact, QuoteUSDRate: (*pydec.Dec)(b.QuoteUSDRate),
		IntegrityOK: b.IntegrityOK, SecondPathConfirmed: b.SecondPathConfirmed, IndependentREST: b.IndependentREST,
	}
}

type readingLine struct {
	place
	Metric      Metric     `json:"metric"`
	TS          stamp      `json:"ts"`
	Source      SourcePath `json:"source"`
	Value       number     `json:"value"`
	ValueUSD    *number    `json:"value_usd"`
	IntervalH   *number    `json:"interval_h"`
	FundingTime *stamp     `json:"funding_time"`
	BucketS     *uint32    `json:"ts_bucket_s"`
	written
}

func (r Reading) JSON(recordedAt time.Time, version uint64) []byte {
	r = r.rounded()
	return line(readingLine{
		place: place(r.Instrument), Metric: r.Metric, TS: stamp(r.TS), Source: r.Source,
		Value: number(r.Value), ValueUSD: optional(r.ValueUSD), IntervalH: optional(r.IntervalH),
		FundingTime: (*stamp)(r.FundingTime), BucketS: r.BucketS, written: written{stamp(recordedAt), version},
	})
}

func (r readingLine) row() Row {
	return Reading{
		Instrument: Instrument(r.place), Metric: r.Metric, TS: time.Time(r.TS), Source: r.Source,
		Value: pydec.Dec(r.Value), ValueUSD: (*pydec.Dec)(r.ValueUSD), IntervalH: (*pydec.Dec)(r.IntervalH),
		FundingTime: (*time.Time)(r.FundingTime), BucketS: r.BucketS,
	}
}

type liquidationLine struct {
	place
	TS           stamp   `json:"ts"`
	EventHash    string  `json:"event_hash"`
	Side         string  `json:"side"`
	Price        *number `json:"price"`
	QtyNative    number  `json:"qty_native"`
	NotionalUSD  *number `json:"notional_usd"`
	CompleteFeed bool    `json:"complete_feed"`
	written
}

func (l Liquidation) JSON(recordedAt time.Time, version uint64) []byte {
	l = l.rounded()
	return line(liquidationLine{
		place: place(l.Instrument), TS: stamp(l.TS), EventHash: l.EventHash, Side: l.Side, Price: optional(l.Price),
		QtyNative: number(l.QtyNative), NotionalUSD: optional(l.NotionalUSD), CompleteFeed: l.CompleteFeed,
		written: written{stamp(recordedAt), version},
	})
}

func (l liquidationLine) row() Row {
	return Liquidation{
		Instrument: Instrument(l.place), TS: time.Time(l.TS), EventHash: l.EventHash, Side: l.Side, Price: (*pydec.Dec)(l.Price),
		QtyNative: pydec.Dec(l.QtyNative), NotionalUSD: (*pydec.Dec)(l.NotionalUSD), CompleteFeed: l.CompleteFeed,
	}
}

func Decode(table string, text []byte) (Row, error) {
	switch table {
	case KlinesTable:
		return decode[klineLine](text)
	case FlowBarsTable:
		return decode[flowLine](text)
	case BooksTable:
		return decode[bookLine](text)
	case ReadingsTable:
		return decode[readingLine](text)
	case LiquidationsTable:
		return decode[liquidationLine](text)
	}
	return nil, fmt.Errorf("no market row is stored in the table %s", table)
}

func decode[T interface{ row() Row }](text []byte) (Row, error) {
	var found T
	if err := json.Unmarshal(text, &found); err != nil {
		return nil, err
	}
	return found.row(), nil
}
