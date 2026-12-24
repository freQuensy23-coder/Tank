package flow

import (
	"sort"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
)

const prec = pydec.Precise

var bucketLimits = []pydec.Dec{
	pydec.FromInt(1000), pydec.FromInt(10000), pydec.FromInt(100000), pydec.FromInt(1000000),
}

var BucketLimitsUSD = []int64{1000, 10000, 100000, 1000000}

type Key struct {
	IID    string
	Minute int64
}

func (k Key) MinuteTime() time.Time { return time.Unix(k.Minute, 0).UTC() }

func (k Key) MinuteISO() string { return pytime.ISO(k.MinuteTime()) }

func KeyOf(iid string, t time.Time) Key { return Key{iid, pytime.MinuteFloor(t).Unix()} }

type Proof struct {
	Start, End time.Time
	Complete   bool
	Source     string
	Reason     string
	Observed   time.Time
}

func (p Proof) sameKind(o Proof) bool {
	return p.Start.Equal(o.Start) && p.Complete == o.Complete && p.Source == o.Source && p.Reason == o.Reason
}

func PointOf(t *normalize.Trade) *TradePoint {
	if t == nil {
		return nil
	}
	return &TradePoint{TradeID: t.TradeID, Price: AmountOf(t.Price), TS: t.TS}
}

type bucket struct {
	buyQty, sellQty, buyNotional, sellNotional pydec.Dec
	n                                          int64
}

type Bar struct {
	marketdata.Instrument

	BuyQty, SellQty, SumSq    pydec.Dec
	BuyNotional, SellNotional *pydec.Dec
	NBuy, NSell               int64
	High, Low, Close          *pydec.Dec
	Buckets                   *[5]bucket
	FirstTradeID, LastTradeID *string
	LastTrade                 *TradePoint
	Complete                  bool
	GapReason                 string
	firstTS, lastTS           *time.Time
	Trades                    []*normalize.Trade
	Coverage                  []Proof
	PriorTrade                *TradePoint
	RESTVerified              bool
}

type Accumulator struct {
	Bars           map[Key]*Bar
	Last           map[string]*normalize.Trade
	Boundaries     map[Key]map[int64]time.Time
	References     map[string]Reference
	CoverageRanges map[string][]Proof
	Dirty          map[Key]bool
}

func New() *Accumulator {
	return &Accumulator{
		Bars:           map[Key]*Bar{},
		Last:           map[string]*normalize.Trade{},
		Boundaries:     map[Key]map[int64]time.Time{},
		References:     map[string]Reference{},
		CoverageRanges: map[string][]Proof{},
		Dirty:          map[Key]bool{},
	}
}

func RefKey(iid string, boundary time.Time) string { return iid + "|" + pytime.ISO(boundary) }

func newBuckets() *[5]bucket { return &[5]bucket{} }

func appendProof(list []Proof, proof Proof) []Proof {
	if n := len(list); n > 0 && list[n-1].sameKind(proof) && !list[n-1].End.After(proof.End) {
		list[n-1] = proof
		return list
	}
	return append(list, proof)
}

func (a *Accumulator) ProveRange(iid string, start, end time.Time, complete bool, source, reason string, observed time.Time) Proof {
	proof := Proof{Start: start, End: end, Complete: complete, Source: source, Reason: reason, Observed: observed}
	recent := appendProof(a.CoverageRanges[iid], proof)
	latest := recent[0].End
	for _, p := range recent {
		if p.End.After(latest) {
			latest = p.End
		}
	}
	kept := recent[:0:0]
	for _, p := range recent {
		if !p.End.Before(latest.Add(-3 * time.Minute)) {
			kept = append(kept, p)
		}
	}
	a.CoverageRanges[iid] = kept
	for key, bar := range a.Bars {
		m := key.MinuteTime()
		if key.IID == iid && m.Before(end) && m.Add(time.Minute).After(start) {
			a.Dirty[key] = true
			bar.Coverage = appendProof(bar.Coverage, proof)
		}
	}
	return proof
}

func (a *Accumulator) EmptyMinute(inst *venue.Instrument, minute time.Time) {
	key := KeyOf(inst.ID, minute)
	if _, ok := a.Bars[key]; ok {
		return
	}
	a.Dirty[key] = true
	zero := pydec.Zero
	b := &Bar{
		Instrument: normalize.Identity(inst),
		BuyQty:     zero, SellQty: zero, SumSq: zero, BuyNotional: &zero, SellNotional: &zero,
		Buckets:  newBuckets(),
		Coverage: append([]Proof(nil), a.CoverageRanges[key.IID]...),
	}
	if last := a.Last[key.IID]; last != nil && last.TS.Before(key.MinuteTime()) {
		b.PriorTrade = PointOf(last)
	}
	a.Bars[key] = b
}

func (a *Accumulator) RegisterBoundaries(iid string, points []time.Time) {
	add := func(key Key, at time.Time) {
		set := a.Boundaries[key]
		if set == nil {
			set = map[int64]time.Time{}
			a.Boundaries[key] = set
		}
		set[at.UnixMicro()] = at
		a.Dirty[key] = true
	}
	for _, at := range points {
		at = at.UTC()
		add(KeyOf(iid, at), at)
		if at.Second() == 0 && at.Nanosecond() == 0 {
			add(KeyOf(iid, at.Add(-time.Minute)), at)
		}
	}
}

func Covered(start, end time.Time, ranges []Proof) bool {
	if start.Equal(end) {
		return true
	}
	clamp := func(t time.Time) time.Time {
		if t.After(end) {
			t = end
		}
		if t.Before(start) {
			t = start
		}
		return t
	}
	set := map[int64]time.Time{start.UnixMicro(): start, end.UnixMicro(): end}
	for _, p := range ranges {
		for _, t := range []time.Time{p.Start, p.End} {
			c := clamp(t)
			set[c.UnixMicro()] = c
		}
	}
	points := make([]time.Time, 0, len(set))
	for _, t := range set {
		points = append(points, t)
	}
	sort.Slice(points, func(i, j int) bool { return points[i].Before(points[j]) })
	for i := 0; i+1 < len(points); i++ {
		lo, hi := points[i], points[i+1]
		var last *Proof
		for j := range ranges {
			if !ranges[j].Start.After(lo) && !ranges[j].End.Before(hi) {
				last = &ranges[j]
			}
		}
		if last == nil || !last.Complete {
			return false
		}
	}
	return true
}

func intID(id string) (int64, bool) {
	v, err := pyval.Int(id)
	return v, err == nil
}

func (a *Accumulator) Add(t *normalize.Trade, continuity bool) {
	iid := t.InstrumentID
	key := KeyOf(iid, t.TS)
	prior := a.Last[iid]
	gap := ""
	if continuity && prior != nil && (t.Venue == "binance" || t.Venue == "coinbase" || t.Venue == "kraken") {
		cur, ok1 := intID(t.TradeID)
		prev, ok2 := intID(prior.TradeID)
		if ok1 && ok2 && cur != prev+1 {
			gap = "TRADE_ID_GAP"
		}
	}
	if continuity && prior != nil && t.Venue == "okx" {
		cur, ok1 := intID(t.TradeID)
		prev, ok2 := intID(prior.TradeID)
		if ok1 && ok2 && cur <= prev {
			gap = "NON_MONOTONIC_TRADE_ID"
		}
	}
	if continuity && t.Venue == "bybit" {
		if t.Sequence == nil {
			gap = "BYBIT_SEQUENCE_UNAVAILABLE"
		} else if prior != nil && prior.Sequence != nil {
			cur, err1 := pyval.Int(t.Sequence)
			prev, err2 := pyval.Int(prior.Sequence)
			if err1 == nil && err2 == nil && cur < prev {
				gap = "BYBIT_SEQUENCE_REGRESSION"
			}
		}
	}
	if prior == nil || !t.TS.Before(prior.TS) {
		a.Last[iid] = t
	}
	q, p := t.Qty, t.Price
	usd := t.NotionalUSD
	b, ok := a.Bars[key]
	if !ok {
		zero := pydec.Zero
		b = &Bar{
			Instrument: marketdata.Instrument{InstrumentID: iid, TokenID: t.TokenID, Venue: t.Venue},
			BuyQty:     zero, SellQty: zero, SumSq: zero,
			High: &p, Low: &p, Close: &p,
			Buckets: newBuckets(), GapReason: gap, Coverage: append([]Proof(nil), a.CoverageRanges[iid]...),
		}
		id := t.TradeID
		b.FirstTradeID, b.LastTradeID = &id, &id
		ts := t.TS
		b.firstTS, b.lastTS = &ts, &ts
		if usd != nil {
			z1, z2 := pydec.Zero, pydec.Zero
			b.BuyNotional, b.SellNotional = &z1, &z2
		}
		if prior != nil && prior.TS.Before(pytime.MinuteFloor(t.TS)) {
			b.PriorTrade = PointOf(prior)
		}
		a.Bars[key] = b
	}
	a.Dirty[key] = true
	b.Trades = append(b.Trades, t)
	buy := t.Side == "BUY"
	if buy {
		b.BuyQty = pydec.Add(b.BuyQty, q, prec)
		b.NBuy++
	} else {
		b.SellQty = pydec.Add(b.SellQty, q, prec)
		b.NSell++
	}
	b.SumSq = pydec.Add(b.SumSq, pydec.Mul(q, q, prec), prec)
	if usd == nil {
		b.BuyNotional, b.SellNotional, b.Buckets = nil, nil, nil
	} else if (buy && b.BuyNotional != nil) || (!buy && b.SellNotional != nil) {
		if buy {
			v := pydec.Add(*b.BuyNotional, *usd, prec)
			b.BuyNotional = &v
		} else {
			v := pydec.Add(*b.SellNotional, *usd, prec)
			b.SellNotional = &v
		}
		if b.Buckets != nil {
			index := 4
			for i, limit := range bucketLimits {
				if usd.Cmp(limit) < 0 {
					index = i
					break
				}
			}
			bk := &b.Buckets[index]
			if buy {
				bk.buyQty = pydec.Add(bk.buyQty, q, prec)
				bk.buyNotional = pydec.Add(bk.buyNotional, *usd, prec)
			} else {
				bk.sellQty = pydec.Add(bk.sellQty, q, prec)
				bk.sellNotional = pydec.Add(bk.sellNotional, *usd, prec)
			}
			bk.n++
		}
	}
	if b.High == nil {
		b.High = &p
	} else {
		v := pydec.Max(*b.High, p)
		b.High = &v
	}
	if b.Low == nil {
		b.Low = &p
	} else {
		v := pydec.Min(*b.Low, p)
		b.Low = &v
	}
	if b.firstTS == nil || t.TS.Before(*b.firstTS) {
		ts, id := t.TS, t.TradeID
		b.firstTS, b.FirstTradeID = &ts, &id
	}
	if b.lastTS == nil || !t.TS.Before(*b.lastTS) {
		ts, id := t.TS, t.TradeID
		b.lastTS, b.Close, b.LastTradeID, b.LastTrade = &ts, &p, &id, PointOf(t)
	}
	if gap != "" {
		b.GapReason = gap
	}
}

func uniqueSorted(ts []time.Time) []time.Time {
	set := map[int64]time.Time{}
	for _, t := range ts {
		set[t.UnixMicro()] = t
	}
	out := make([]time.Time, 0, len(set))
	for _, t := range set {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Before(out[j]) })
	return out
}

func (a *Accumulator) MarkGap(iid string, start, end time.Time, reason string) {
	lo := pytime.MinuteFloor(start)
	for key, b := range a.Bars {
		m := key.MinuteTime()
		if key.IID == iid && !m.Before(lo) && !m.After(end) {
			b.GapReason, b.Complete = reason, false
			a.Dirty[key] = true
		}
	}
}
