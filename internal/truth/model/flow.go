package model

import (
	"cmp"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	Incomplete = "INCOMPLETE"

	Buy     = 1
	Sell    = -1
	Neutral = 0
)

type PartialMinute struct {
	Start, End time.Time
	Left       bool
}

func PartialMinutes(start, end time.Time) []PartialMinute {
	floorStart, floorEnd := Minute(start), Minute(end)
	var partial []PartialMinute
	offStart := !start.Equal(floorStart)
	if offStart {
		partial = append(partial, PartialMinute{start, earlier(floorStart.Add(time.Minute), end), true})
	}
	if !end.Equal(floorEnd) && (!offStart || !floorEnd.Equal(floorStart)) {
		partial = append(partial, PartialMinute{later(start, floorEnd), end, false})
	}
	return partial
}

func earlier(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func (p Params) FlowSign(cvd, sumSq Dec) int {
	if num.Mul(cvd, cvd).Cmp(num.Mul(num.Mul(p.FlowSigma, p.FlowSigma), sumSq)) < 0 {
		return Neutral
	}
	return cvd.Sign()
}

type FlowSegment struct {
	Start      time.Time `json:"start"`
	Cutoff     time.Time `json:"cutoff"`
	TradeCount int64     `json:"trade_count"`
	Aggregates []any     `json:"aggregates"`
}

type FlowVenue struct {
	Venue            string        `json:"venue"`
	Complete         bool          `json:"complete"`
	VolumeNative     Dec           `json:"volume_native"`
	BuyQty           Dec           `json:"buy_qty"`
	SellQty          Dec           `json:"sell_qty"`
	CVD              Dec           `json:"cvd"`
	BuyShare         *float64      `json:"buy_share"`
	BuySellRatio     *float64      `json:"bs_ratio"`
	Sign             int           `json:"sign"`
	SumSqQty         Dec           `json:"sum_sq_qty"`
	BoundarySegments []FlowSegment `json:"boundary_segments"`
	VolumeShare      *float64      `json:"volume_share"`
}

type ExcludedVenue struct {
	Venue          string   `json:"venue"`
	Reason         string   `json:"reason"`
	Detail         string   `json:"detail"`
	SourceReasons  []string `json:"source_reasons,omitempty"`
	MissingMetrics []string `json:"missing_metrics,omitempty"`
}

func FlowVenues(p Params, rows []FlowWindow, start, end time.Time) (venues []FlowVenue, excluded []ExcludedVenue, err error) {
	partial := PartialMinutes(start, end)
	for _, r := range slices.SortedStableFunc(slices.Values(rows), func(a, b FlowWindow) int { return cmp.Compare(a.Venue, b.Venue) }) {
		segments, err := r.segments(partial)
		if err != nil {
			return nil, nil, err
		}
		if r.Minutes < r.Expected || r.Incomplete != 0 || !r.BoundaryOK {
			detail := "FULL_MINUTE_COVERAGE_INCOMPLETE"
			if !r.BoundaryOK {
				detail = "BOUNDARY_AGGREGATE_UNAVAILABLE"
			}
			reasons := append([]string{}, r.Reasons...)
			slices.Sort(reasons)
			excluded = append(excluded, ExcludedVenue{Venue: r.Venue, Reason: Incomplete, Detail: detail, SourceReasons: reasons})
			continue
		}
		if r.Missing&MissingQuantities != 0 {
			excluded = append(excluded, ExcludedVenue{
				Venue: r.Venue, Reason: Incomplete, Detail: "FLOW_AGGREGATE_FIELDS_MISSING", MissingMetrics: r.missingMetrics(),
			})
			continue
		}
		buy, sell, sumSq := FromColumn(r.Buy), FromColumn(r.Sell), FromColumn(r.SumSq)
		volume, cvd := num.Add(buy, sell), num.Sub(buy, sell)
		venues = append(venues, FlowVenue{
			Venue: r.Venue, Complete: true, VolumeNative: volume, BuyQty: buy, SellQty: sell, CVD: cvd,
			BuyShare: Ratio(&buy, &volume), BuySellRatio: Ratio(&buy, &sell), Sign: p.FlowSign(cvd, sumSq), SumSqQty: sumSq,
			BoundarySegments: segments,
		})
	}
	return venues, excluded, nil
}

func (r FlowWindow) missingMetrics() []string {
	var names []string
	for _, metric := range [...]struct {
		name string
		bit  int64
	}{{"buy_qty", MissingBuy}, {"sell_qty", MissingSell}, {"sum_sq_qty", MissingSumSq}} {
		if r.Missing&metric.bit != 0 {
			names = append(names, metric.name)
		}
	}
	return names
}

func (r FlowWindow) segments(partial []PartialMinute) ([]FlowSegment, error) {
	segments := []FlowSegment{}
	if !r.BoundaryOK {
		return segments, nil
	}
	for _, part := range partial {
		pieces := r.RightPieces
		if part.Left {
			pieces = r.LeftPieces
		}
		segment := FlowSegment{Start: part.Start, Cutoff: part.End, Aggregates: []any{}}
		for _, piece := range pieces {
			aggregate, err := record.DecodeRecord([]byte(piece))
			if err != nil {
				return nil, err
			}
			buys, _ := record.Int(aggregate, "n_buy")
			sells, _ := record.Int(aggregate, "n_sell")
			segment.TradeCount += buys + sells
			segment.Aggregates = append(segment.Aggregates, aggregate)
		}
		segments = append(segments, segment)
	}
	return segments, nil
}

type CompositeFlow struct {
	CVD          *Dec     `json:"cvd"`
	Volume       *Dec     `json:"volume"`
	BuyShare     *float64 `json:"buy_share"`
	BuySellRatio *float64 `json:"bs_ratio"`
	Venues       []string `json:"venues"`
	Sign         int      `json:"sign"`
	Reason       string   `json:"reason,omitempty"`
}

func ComposeFlow(p Params, venues []FlowVenue) CompositeFlow {
	if len(venues) == 0 {
		return CompositeFlow{Venues: []string{}, Reason: Incomplete}
	}
	volume, cvd, sumSq := Zero(), Zero(), Zero()
	names := make([]string, len(venues))
	for i, v := range venues {
		volume, cvd, sumSq = num.Add(volume, v.VolumeNative), num.Add(cvd, v.CVD), num.Add(sumSq, v.SumSqQty)
		names[i] = v.Venue
	}
	bought, sold := num.Add(volume, cvd), num.Sub(volume, cvd)
	return CompositeFlow{
		CVD: &cvd, Volume: &volume, BuyShare: Ratio(&bought, Ptr(num.Add(volume, volume))), BuySellRatio: Ratio(&bought, &sold),
		Venues: names, Sign: p.FlowSign(cvd, sumSq),
	}
}
