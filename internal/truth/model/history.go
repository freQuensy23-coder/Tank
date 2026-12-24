package model

import (
	"math"
	"time"
)

func FloatRange(low, high *float64) *Range {
	if low == nil || high == nil || math.Abs(*high-*low) <= 1e-12*max(1, math.Abs(*low), math.Abs(*high)) {
		return nil
	}
	return &Range{Low: *low, High: *high}
}

func (p Params) HistoryUsable(first, last *time.Time) bool {
	return first != nil && last != nil && Seconds(last.Sub(*first)) >= p.HistoryMinDays*86400
}

func (p Params) HorizonRange(e RelativeEvidence, name string) *Range {
	h, found := e.Horizon(name)
	if !found || h.SampleCount == 0 || !p.HistoryUsable(e.Horizons[0].PriceFirstClose, e.Horizons[0].PriceLastClose) {
		return nil
	}
	return FloatRange(h.HistoryQ025, h.HistoryQ975)
}
