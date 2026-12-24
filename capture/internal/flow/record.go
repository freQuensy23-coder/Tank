package flow

import (
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
)

func bucketsOf(found *[5]bucket) map[string]Bucket {
	if found == nil {
		return nil
	}
	result := make(map[string]Bucket, len(found))
	for i, b := range found {
		result["B"+string(rune('1'+i))] = Bucket{
			BuyQty: AmountOf(b.buyQty), SellQty: AmountOf(b.sellQty),
			BuyNotional: AmountOf(b.buyNotional), SellNotional: AmountOf(b.sellNotional), N: b.n,
		}
	}
	return result
}

func reasonUnless(known bool) *string {
	if known {
		return nil
	}
	reason := Incomplete
	return &reason
}

func (b *Bar) row(minute time.Time) marketdata.FlowBar {
	row := marketdata.FlowBar{
		Instrument: b.Instrument, MinuteStart: minute,
		BuyQty: b.BuyQty, SellQty: b.SellQty, BuyUSD: b.BuyNotional, SellUSD: b.SellNotional,
		NBuy: uint32(b.NBuy), NSell: uint32(b.NSell), SumSqQty: b.SumSq,
		H: b.High, L: b.Low, C: b.Close,
		FirstTradeID: b.FirstTradeID, LastTradeID: b.LastTradeID, Complete: b.Complete,
	}
	if b.Buckets != nil {
		row.SizeBuckets = encoded(bucketsOf(b.Buckets))
	}
	if b.LastTrade != nil {
		row.LastTrade = encoded(b.LastTrade)
	}
	if b.GapReason != "" {
		reason := b.GapReason
		row.GapReason = &reason
	}
	return row
}

func (a *Accumulator) Record(key Key, complete *bool, now time.Time) marketdata.FlowBar {
	b := a.Bars[key]
	if complete != nil {
		b.Complete = *complete && b.GapReason == ""
	}
	row := b.row(key.MinuteTime())
	points := a.pointsInside(key)
	row.BoundarySegments = encoded(b.segments(key, points, now))
	row.ReferencePoints = encoded(a.references(key, b, points, now))
	return row
}

func (a *Accumulator) pointsInside(key Key) []time.Time {
	start := key.MinuteTime()
	end := start.Add(time.Minute)
	var points []time.Time
	for _, p := range a.Boundaries[key] {
		if !p.Before(start) && !p.After(end) {
			points = append(points, p)
		}
	}
	return uniqueSorted(points)
}

type interval struct{ lo, hi time.Time }

func intervals(start, end time.Time, points []time.Time) []interval {
	var found []interval
	for _, p := range points {
		if p.After(start) {
			found = append(found, interval{start, p})
		}
		if p.Before(end) {
			found = append(found, interval{p, end})
		}
	}
	adjacent := uniqueSorted(append([]time.Time{start, end}, points...))
	for i := 0; i+1 < len(adjacent); i++ {
		found = append(found, interval{adjacent[i], adjacent[i+1]})
	}
	slices.SortFunc(found, func(a, b interval) int {
		if c := a.lo.Compare(b.lo); c != 0 {
			return c
		}
		return a.hi.Compare(b.hi)
	})
	return slices.CompactFunc(found, func(a, b interval) bool { return a.lo.Equal(b.lo) && a.hi.Equal(b.hi) })
}

func (b *Bar) segments(key Key, points []time.Time, now time.Time) []Segment {
	found := []Segment{}
	if len(points) == 0 {
		return found
	}
	start := key.MinuteTime()
	for _, iv := range intervals(start, start.Add(time.Minute), points) {
		part := New()
		for _, t := range b.Trades {
			if !t.TS.Before(iv.lo) && t.TS.Before(iv.hi) {
				part.Add(t, false)
			}
		}
		known := Covered(iv.lo, iv.hi, b.Coverage)
		segment := Segment{BuyQty: "0", SellQty: "0", SumSqQty: "0", SizeBuckets: bucketsOf(newBuckets())}
		zero := Amount("0")
		segment.BuyNotional, segment.SellNotional = &zero, &zero
		if sum := part.Bars[key]; sum != nil {
			segment = Segment{
				BuyQty: AmountOf(sum.BuyQty), SellQty: AmountOf(sum.SellQty), SumSqQty: AmountOf(sum.SumSq),
				BuyNotional: optionalAmount(sum.BuyNotional), SellNotional: optionalAmount(sum.SellNotional),
				NBuy: sum.NBuy, NSell: sum.NSell, High: optionalAmount(sum.High), Low: optionalAmount(sum.Low),
				SizeBuckets: bucketsOf(sum.Buckets), LastTrade: sum.LastTrade,
			}
		}
		segment.Start, segment.End, segment.ObservedAt = pytime.ISO(iv.lo), pytime.ISO(iv.hi), pytime.ISO(now)
		segment.Complete, segment.CoverageReason = known, reasonUnless(known)
		found = append(found, segment)
	}
	return found
}

func (a *Accumulator) references(key Key, b *Bar, points []time.Time, now time.Time) []Reference {
	start := key.MinuteTime()
	boundaries := points
	if b.LastTrade == nil {
		boundaries = uniqueSorted(append(slices.Clone(points), start.Add(time.Minute)))
	}
	found := []Reference{}
	for _, boundary := range boundaries {
		latest := b.latestBefore(boundary)
		known := latest != nil && Covered(start, boundary, b.Coverage)
		explicit, given := a.References[RefKey(key.IID, boundary)]
		newer := known && (explicit.LastTrade == nil || latest.TS.After(explicit.LastTrade.TS))
		if given && !newer {
			found = append(found, explicit)
			continue
		}
		found = append(found, Reference{
			Boundary: pytime.ISO(boundary), Complete: known, CoverageReason: reasonUnless(known),
			ObservedAt: pytime.ISO(now), LastTrade: latest,
		})
	}
	return found
}

func (b *Bar) latestBefore(boundary time.Time) *TradePoint {
	var last *normalize.Trade
	for _, t := range b.Trades {
		if t.TS.Before(boundary) && (last == nil || t.TS.After(last.TS)) {
			last = t
		}
	}
	latest := PointOf(last)
	if latest == nil || b.PriorTrade != nil && b.PriorTrade.TS.After(latest.TS) {
		return b.PriorTrade
	}
	return latest
}
