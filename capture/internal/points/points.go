package points

import (
	"strings"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/flow"
	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
)

const (
	pairTolerance = time.Minute
	streamMark    = ".mark_context"
)

type Sink func(marketdata.Row)

type moment struct {
	price    pydec.Dec
	at       time.Time
	received bool
	known    bool
}

func (m *moment) take(next moment) {
	if !m.known || !next.at.Before(m.at) {
		*m = next
	}
}

type pathKey struct {
	instrument string
	stream     bool
}

type prices struct{ mark, index moment }

type Points struct {
	mu     sync.Mutex
	clock  pytime.Clock
	sink   Sink
	bars   *bars
	prices map[pathKey]*prices
}

func New(clock pytime.Clock, sink Sink) *Points {
	return &Points{clock: clock, sink: sink, bars: newBars(), prices: map[pathKey]*prices{}}
}

func (p *Points) now() time.Time { return p.clock.Now() }

func (p *Points) Put(row marketdata.Row) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sink(row)
}

func barKey(bar marketdata.FlowBar) flow.Key { return flow.KeyOf(bar.InstrumentID, bar.MinuteStart) }

func (p *Points) PutFlow(bar marketdata.FlowBar) {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := barKey(bar)
	if known, ok := p.bars.get(key); ok {
		merged, changed := flow.Supersede(known, bar)
		if !changed {
			return
		}
		bar = merged
	}
	p.bars.put(key, bar)
	p.sink(bar)
}

func (p *Points) CachedFlow(key flow.Key) (marketdata.FlowBar, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.bars.get(key)
}

func (p *Points) ForgetFlow(key flow.Key) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.bars.drop(key)
}

type MarkInput struct {
	Price, TS, Index, IndexTS any
	Stream                    bool
	IndexFromVenueClock       bool
	Persist                   bool
}

func markPath(key string, stream bool) string {
	switch {
	case stream:
		return key + streamMark
	case key == "hyperliquid.perp":
		return key + ".metaAndAssetCtxs"
	case strings.HasPrefix(key, "bybit"):
		return key + ".tickers"
	case key == "binance.usdm":
		return key + ".premiumIndex"
	}
	return key + ".mark-price"
}

func readPrice(price, ts any, received bool) (moment, error) {
	value, err := pyval.Decimal(price)
	if err != nil {
		return moment{}, err
	}
	at, err := pytime.Parse(ts)
	return moment{price: value, at: at, received: received, known: true}, err
}

func (p *Points) path(instrumentID string, stream bool) *prices {
	key := pathKey{instrumentID, stream}
	found := p.prices[key]
	if found == nil {
		found = &prices{}
		p.prices[key] = found
	}
	return found
}

func (p *Points) SaveMark(inst *venue.Instrument, in MarkInput) error {
	received := !in.Stream || inst.Key() == "hyperliquid.perp"
	mark, err := readPrice(in.Price, in.TS, received)
	if err != nil {
		return err
	}
	var index moment
	if in.Index != nil {
		at := in.IndexTS
		if !pyval.Truthy(at) {
			at = in.TS
		}
		if index, err = readPrice(in.Index, at, received && !in.IndexFromVenueClock); err != nil {
			return err
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	path := p.path(inst.ID, in.Stream)
	path.mark.take(mark)
	if index.known {
		path.index.take(index)
	}
	if in.Persist {
		p.savePair(inst, path, in.Stream)
	}
	return nil
}

func (p *Points) savePair(inst *venue.Instrument, path *prices, stream bool) {
	observed := path.mark
	paired := path.index.known && path.index.at.Sub(path.mark.at).Abs() <= pairTolerance
	if paired {
		switch {
		case path.index.at.After(observed.at):
			observed = path.index
		case path.index.at.Equal(observed.at):
			observed.received = observed.received || path.index.received
		}
	}
	row := marketdata.Reading{
		Instrument: normalize.Identity(inst), Metric: marketdata.Mark, TS: observed.at,
		Source: normalize.Source(markPath(inst.Key(), stream), stream, observed.received), Value: path.mark.price,
	}
	p.sink(row)
	if paired {
		row.Metric, row.Value = marketdata.Index, path.index.price
		p.sink(row)
	}
}

func (p *Points) OKXIndex(inst *venue.Instrument, price, ts any, persist func() bool) error {
	index, err := readPrice(price, ts, false)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	path := p.path(inst.ID, true)
	path.index = index
	if path.mark.known && persist() {
		p.savePair(inst, path, true)
	}
	return nil
}

func (p *Points) Funding(inst *venue.Instrument, raw map[string]any, kind string, intervalH any, stream bool) error {
	row, err := normalize.FundingRecord(inst, raw, kind, normalize.FundingOptions{IntervalH: intervalH, Stream: stream}, p.now())
	if err != nil {
		return err
	}
	p.Put(row)
	return nil
}

func (p *Points) OI(inst *venue.Instrument, raw map[string]any, opt normalize.OIOptions) error {
	row, err := normalize.OIRecord(inst, raw, opt, p.now())
	if err != nil {
		return err
	}
	p.Put(row)
	return nil
}

func (p *Points) StoreKline(candle normalize.Candle) {
	p.mu.Lock()
	defer p.mu.Unlock()
	row := candle.Kline
	bar, known := p.bars.get(flow.KeyOf(row.InstrumentID, row.OpenTime))
	if !candle.QuoteReported && known && bar.Complete && bar.BuyUSD != nil && bar.SellUSD != nil &&
		pydec.Add(bar.BuyQty, bar.SellQty, pydec.Precise).Equal(row.VolumeNative) {
		usd := pydec.Add(*bar.BuyUSD, *bar.SellUSD, pydec.Precise)
		row.VolumeUSD = &usd
	}
	p.sink(row)
}
