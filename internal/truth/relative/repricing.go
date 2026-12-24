package relative

import (
	"time"

	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const (
	Heavy       = "HEAVY"
	Negative    = "NEGATIVE"
	Substantial = "SUBSTANTIAL"
	Early       = "EARLY"
	Unpriced    = "UNPRICED"

	Stress        = "STRESS"
	Headwind      = "HEADWIND"
	NeutralMarket = "NEUTRAL"
)

type quantiles struct{ low, lower, upper, high *float64 }

func (c calculation) quantiles(name string) quantiles {
	h, found := c.Evidence.Horizon(name)
	if !found || !c.usable || h.SampleCount == 0 {
		return quantiles{}
	}
	return quantiles{h.HistoryQ025, h.HistoryQ25, h.HistoryQ75, h.HistoryQ975}
}

func negated(v *float64) *float64 {
	if v == nil {
		return nil
	}
	return model.Ptr(-*v)
}

func (q quantiles) signed(sign int) (normal *model.Range, upper *float64) {
	if sign == 1 {
		return model.FloatRange(q.low, q.high), q.upper
	}
	return model.FloatRange(negated(q.high), negated(q.low)), negated(q.lower)
}

func band(value *float64, event, day quantiles, sign int) *string {
	if value == nil {
		return nil
	}
	normal, upper := event.signed(sign)
	daily, _ := day.signed(sign)
	switch {
	case daily != nil && *value > daily.High:
		return model.Ptr(Heavy)
	case normal == nil:
		return nil
	case *value < normal.Low:
		return model.Ptr(Negative)
	case *value > normal.High:
		return model.Ptr(Substantial)
	case upper != nil && *value > *upper:
		return model.Ptr(Early)
	}
	return model.Ptr(Unpriced)
}

func (c calculation) repricing(moved *float64, sign int) *string {
	if moved != nil {
		moved = model.Ptr(*moved * float64(sign))
	}
	return band(moved, c.quantiles(model.Event), c.quantiles(model.PreEvent), sign)
}

func (c calculation) runup() Runup {
	out := Runup{Window: "PRE_EVENT_W24H", Start: c.Start.Add(-model.Day), Cutoff: c.Start}
	h, found := c.Evidence.Horizon(model.PreEvent)
	if !found {
		return out
	}
	out.Return = h.Measure
	if c.usable && h.SampleCount != 0 && h.Measure != nil {
		out.Percentile = h.Percentile
		out.Flag = model.Beyond(h.Measure, model.FloatRange(h.HistoryQ025, h.HistoryQ975))
	}
	return out
}

func marketContext(moved, volatility, low, lower, wild *float64) *string {
	switch {
	case moved == nil || volatility == nil || low == nil || lower == nil || wild == nil:
		return nil
	case *moved < *low || *volatility > *wild:
		return model.Ptr(Stress)
	case *moved < *lower:
		return model.Ptr(Headwind)
	}
	return model.Ptr(NeutralMarket)
}

func (c calculation) context() (*string, ContextInputs) {
	out := ContextInputs{VolatilityResolutionS: 3600, Rule: "normal_range"}
	hour := c.End.UTC().Truncate(time.Hour)
	if c.reference != nil && c.reference.HourlyCloseTime != nil && c.reference.HourlyCloseTime.Equal(hour) {
		out.ObservedClose = &ObservedClose{c.reference.HourlyCloseStamp()}
	} else {
		out.ExpectedClose = &ExpectedClose{hour}
	}
	h, found := c.Evidence.Horizon(model.W24H)
	if !found {
		if c.sample == nil {
			return nil, out
		}
		h = *c.sample
	}
	out.BTCReturn24h, out.Volatility24h = h.BTCReturn, h.BTCVolatility24h
	var low, lower, high, calm, wild *float64
	if c.params.HistoryUsable(c.sample.BTCFirstClose, c.sample.BTCLastClose) {
		if h.BTCReturn24hSamples != 0 {
			low, lower, high = h.BTCReturn24hQ025, h.BTCReturn24hQ25, h.BTCReturn24hQ975
		}
		if h.BTCVolatility24hCount != 0 {
			calm, wild = h.BTCVolatility24hQ025, h.BTCVolatility24hQ975
		}
	}
	out.ReturnLowerQuartile = lower
	if low != nil && lower != nil && high != nil {
		out.ReturnRange = &Bounds{*low, *high}
	}
	if calm != nil && wild != nil {
		out.VolatilityRange = &Bounds{*calm, *wild}
		return marketContext(h.BTCReturn, h.BTCVolatility24h, low, lower, wild), out
	}
	return nil, out
}
