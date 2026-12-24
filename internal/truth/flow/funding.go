package flow

import (
	"slices"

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

func (in Input) FundingPath(window string, d model.Derivatives) (normal model.DispersionNormal, validated bool) {
	var usual *model.DecRange
	if history, found := in.Evidence.Funding.DispersionOf(window); found && in.Params.HistoryUsable(history.HistoryFirst, history.HistoryLast) {
		usual = model.NewDecRange(history.NormalLow, history.NormalHigh)
	}
	if usual != nil {
		normal.Range = usual.List()
	}
	normal.Beyond = model.BeyondDec(d.FundingDispersion8h, usual)
	confirmed := in.confirmedDispersion(d.PerVenue)
	validated = model.IsTrue(normal.Beyond) && model.IsTrue(model.BeyondDec(confirmed, usual)) && in.perpFlowComplete(d.PerVenue)
	return normal, validated
}

func (in Input) confirmedDispersion(venues []model.VenueDerivatives) *model.Dec {
	var funded, confirmed []string
	var rates []model.Dec
	for _, v := range venues {
		if v.Funding8h != nil {
			funded = append(funded, v.InstrumentID)
		}
	}
	for _, c := range in.Evidence.Funding.Confirmations {
		if c.Rate8h != nil {
			confirmed, rates = append(confirmed, c.InstrumentID), append(rates, model.FromFloat(*c.Rate8h))
		}
	}
	slices.Sort(funded)
	slices.Sort(confirmed)
	if !slices.Equal(funded, confirmed) {
		return nil
	}
	return dispersion(rates)
}

func (in Input) perpFlowComplete(venues []model.VenueDerivatives) bool {
	flows := byVenue(model.FlowRows(in.Evidence.Flow.Perp, model.W15M, false))
	for _, v := range venues {
		if r, found := flows[v.InstrumentID]; v.Funding8h != nil && (!found || !r.Coverage().Complete()) {
			return false
		}
	}
	return true
}
