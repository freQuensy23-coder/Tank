package condition

import (
	"slices"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/truth/model"
	"github.com/freQuensy23-coder/Tank/internal/truth/quality"
)

func defaults(t *testing.T) model.Params {
	t.Helper()
	p, err := model.NewParams(nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPort_test_distribution_cohort_buy_to_sell_does_not_require_current_selling_majority(t *testing.T) {
	market := func(majority bool) Market {
		m := Market{
			Window: model.Window{Name: model.W1H, Length: time.Hour}, SupplyInEvidence: true, Return: model.Ptr(0.0),
			NormalRange: &model.Range{Low: -0.1, High: 0.1}, Confidence: quality.High,
			Features: Features{LargeTicketSellShareRising: model.Ptr(true), AskDepthBuilding: model.Ptr(true), ExchangeInflows: model.Ptr(true)},
			Spot: model.Spot{
				Direction: model.Ptr(model.DirectionSell), Classification: "DIVERGENT", ExactMajority: &model.ExactMajority{Sell: model.Ptr(false)},
				CohortComparisons: model.Ordered[model.CohortComparison]{}.Set("W24H", model.CohortComparison{
					Current: &model.CompositeFlow{Sign: -1}, Other: &model.CompositeFlow{Sign: 1}, ShareMajority: &majority,
				}),
			},
		}
		m.Derivatives.LeadLag.FirstMover = Unknown
		m.Liquidity.Elasticity.WeakResponse, m.Liquidity.Elasticity.ExcessResponse = model.Ptr(false), model.Ptr(false)
		m.Liquidity.DepthDrop, m.Liquidity.SpreadRatio, m.Liquidity.State = model.Ptr(0.0), model.Ptr(1.0), model.Ptr("NORMAL")
		return m
	}
	if support, eligible := SelectMove(defaults(t), market(true)).SupportBefore.Get(Distribution); !eligible || support != 3 {
		t.Fatalf("%v %d", eligible, support)
	}
	if found := SelectMove(defaults(t), market(false)).EligibleBefore; slices.Contains(found, Distribution) {
		t.Fatalf("%v", found)
	}
}

func TestPort_test_price_markup_flag_keeps_measured_venue_when_composite_is_unavailable(t *testing.T) {
	for _, c := range []struct {
		class  *string
		change *float64
		want   bool
	}{
		{model.Ptr("PRICE_MARKUP"), model.Ptr(0.2), true},
		{model.Ptr("PRICE_MARKUP"), model.Ptr(0.0), false},
		{model.Ptr("PRICE_MARKUP"), model.Ptr(-0.2), false},
		{model.Ptr("PRICE_MARKUP"), nil, false},
		{model.Ptr("REAL_NATIVE"), model.Ptr(0.2), false},
		{nil, nil, false},
	} {
		m := Market{
			Window: model.Window{Name: model.W4H, Length: 4 * time.Hour}, Confidence: quality.Low,
			Spot: model.Spot{Direction: model.Ptr("INSUFFICIENT_DATA"), Classification: "INSUFFICIENT_DATA"},
			Derivatives: model.Derivatives{PerVenue: []model.VenueDerivatives{
				{Venue: "binance", OIChange: &model.OIChange{Class: c.class, USDChange: c.change}},
				{Venue: "okx", OIChange: &model.OIChange{}},
			}},
		}
		m.Derivatives.LeadLag.FirstMover = Unknown
		found := SelectMove(defaults(t), m)
		if slices.Contains(found.Flags, "PRICE_MARKUP_OI") != c.want || found.MoveClass != Unknown || found.ClassConfidence != quality.Low {
			t.Errorf("%v %v: %+v", c.class, c.change, found)
		}
	}
}
