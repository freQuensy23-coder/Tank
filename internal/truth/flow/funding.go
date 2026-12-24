package flow

import (
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

func setFunding(v *model.VenueDerivatives, r model.FundingVenue, p model.Params) {
	v.FundingSettled, v.FundingSettledIntervalH, v.FundingSettledAt = r.SettledRate, r.SettledIntervalH, r.SettledStamp()
	v.FundingEstimate, v.FundingEstimateInterval, v.FundingEstimateAt = r.EstimateRate, r.EstimateIntervalH, r.EstimateStamp()
	v.FundingStart, v.FundingStartIntervalH, v.FundingStartAt = r.StartRate, r.StartIntervalH, r.StartStamp()
	v.FundingSettled8h, v.FundingEstimate8h = model.DecOf(r.SettledEq), model.DecOf(r.EstimateEq)
	v.IntervalH, v.Funding8h, v.Funding8hKind = r.SettledIntervalH, v.FundingSettled8h, model.FundingSettled
	if v.FundingEstimate8h != nil {
		v.IntervalH, v.Funding8h, v.Funding8hKind = r.EstimateIntervalH, v.FundingEstimate8h, model.FundingEstimate
	}
	if !p.HistoryUsable(r.HistoryFirst, r.HistoryLast) {
		return
	}
	normal := model.NewDecRange(r.NormalLow, r.NormalHigh)
	switch {
	case v.Funding8h == nil || normal == nil:
	case v.Funding8h.Cmp(normal.Low) < 0:
		v.FundingVersusNormal = model.Ptr(model.Below)
	case v.Funding8h.Cmp(normal.High) > 0:
		v.FundingVersusNormal = model.Ptr(model.Above)
	default:
		v.FundingVersusNormal = model.Ptr(model.Inside)
	}
}

func fundingRates(venues []model.VenueDerivatives) []model.Dec {
	var rates []model.Dec
	for _, v := range venues {
		if v.Funding8h != nil {
			rates = append(rates, *v.Funding8h)
		}
	}
	return rates
}
