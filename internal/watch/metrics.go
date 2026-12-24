package watch

import (
	"errors"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	leastRatioPrecision = 128
	spareRatioDigits    = 32
)

func MetricValue(truth, event record.Record, metric, window string) (any, error) {
	spot := record.Map(record.Map(truth, "spot"), window)
	derivatives := record.Map(truth, "derivatives")
	if _, split := derivatives["windows"]; split {
		derivatives = record.Map(record.Map(derivatives, "windows"), window)
	}
	synchronized := record.Map(derivatives, "synchronized")
	relative := record.Map(truth, "relative")
	switch metric {
	case "event.state":
		return event["event_state"], nil
	case "event.contradiction_fatal":
		return event["contradiction_fatal"], nil
	case "milestone.outcome":
		return record.Path(event, "next_milestone", "outcome"), nil
	case "spot.cohort.direction":
		return spot["direction"], nil
	case "spot.cohort.cwb_buy":
		return cohortShare(spot, "buy"), nil
	case "spot.cohort.cwb_sell":
		return cohortShare(spot, "sell"), nil
	case "spot.classification":
		return spot["classification"], nil
	case "deriv.native_oi_chg_pct":
		return synchronized["oi_native_chg_pct"], nil
	case "deriv.native_oi_vs_normal":
		return synchronized["native_oi_vs_normal"], nil
	case "deriv.oi_class":
		return synchronized["oi_class"], nil
	case "deriv.funding_vs_normal":
		return FundingState(derivatives), nil
	case "mt.move_class":
		return truth["move_class"], nil
	case "mt.divergence_state":
		return record.Path(truth, "divergence", "state"), nil
	case "dc.class":
		return record.Path(truth, "data_confidence", "class"), nil
	case "price.repricing_band":
		return relative["repricing_band"], nil
	case "price.close_vs_level":
		return relative["close_1h_price"], nil
	case "price.vs_anchor_pct":
		return record.Path(relative, "windows", "EVENT", "r_raw"), nil
	case "liq.depth_p1_vs_pre":
		return DepthRatio(record.Map(truth, "liquidity"))
	case "liq.spread_ratio":
		return record.Path(truth, "liquidity", "spread_ratio"), nil
	}
	return record.Path(truth, strings.Split(metric, ".")...), nil
}

func cohortShare(spot record.Record, side string) any {
	value := record.Path(spot, "cw_breadth", side)
	if majority, exact := record.Map(spot, "exact_majority")[side]; exact {
		return record.Record{"kind": "EXACT_STRICT_MAJORITY", "value": value, "strict_majority": majority}
	}
	return value
}

func DepthRatio(liquidity record.Record) (any, error) {
	current, before := liquidity["aggregate_depth_p1_usd"], liquidity["pre_event_depth_p1_usd"]
	if current == nil || before == nil {
		return nil, nil
	}
	a, err := decimal(current)
	if err != nil {
		return nil, err
	}
	b, err := decimal(before)
	if err != nil || b.IsZero() {
		return nil, err
	}
	digits, adjusted := shape(a)
	otherDigits, otherAdjusted := shape(b)
	distance := max(adjusted-otherAdjusted, otherAdjusted-adjusted)
	ratio, err := pydec.Div(a, b, max(leastRatioPrecision, digits+otherDigits+distance+spareRatioDigits))
	if err != nil {
		return nil, err
	}
	return ratio, nil
}

func decimal(v any) (pydec.Dec, error) {
	number, err := pydec.Parse(record.PyStr(v))
	switch {
	case errors.Is(err, pydec.ErrInvalid):
		return number, fault.Wrap(fault.InvalidOperation, err, "[<class 'decimal.ConversionSyntax'>]")
	case err != nil:
		return number, fault.Value("A market depth must be a finite number")
	}
	return number, nil
}

func shape(d pydec.Dec) (digits, adjusted int) {
	mantissa, _, _ := strings.Cut(d.String(), "E")
	mantissa = strings.ReplaceAll(strings.TrimPrefix(mantissa, "-"), ".", "")
	digits = max(len(strings.TrimLeft(mantissa, "0")), 1)
	return digits, d.Exp() + digits - 1
}

func FundingState(derivatives record.Record) any {
	venues := record.List(derivatives, "per_venue")
	state := any("WITHIN")
	below := 0
	for _, venue := range venues {
		fields, _ := venue.(record.Record)
		switch fields["funding_vs_normal"] {
		case nil:
			return nil
		case "ABOVE":
			state = "ABOVE"
		case "BELOW":
			below++
		}
	}
	if len(venues) == 0 {
		return nil
	}
	if below == len(venues) {
		return "BELOW"
	}
	return state
}
