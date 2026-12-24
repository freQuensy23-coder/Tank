package liquidity

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

var end = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func defaults(t *testing.T) model.Params {
	t.Helper()
	params, err := model.NewParams(nil)
	if err != nil {
		t.Fatal(err)
	}
	return params
}

func bookOf(venue string, depth float64) model.BookLiquidity {
	return model.BookLiquidity{
		Window: model.W1H, Venue: venue, Books: 3, LatestAt: &end, LatestSpread: model.Ptr(1.5), Bars: 60,
		LatestBid: &depth, LatestAsk: &depth, LatestBidNative: &depth, LatestAskNative: &depth,
		PreBooks: 3, PreBid: model.Ptr(4 * depth), PreAsk: model.Ptr(4 * depth), PreBidNative: model.Ptr(4 * depth), PreAskNative: model.Ptr(4 * depth),
		PreDepth: model.Ptr(8 * depth), PreSpread: model.Ptr(1.0), WindowBid: &depth, WindowAsk: &depth,
	}
}

func tierOf(venue string, depth float64, slippage, split [3]*float64) model.BookTier {
	return model.BookTier{Window: model.W1H, Venue: venue, ObservedAt: end, AskP1: &depth, Slippage: slippage, Split: split}
}

func impact(t1, t2, t3 float64) [3]*float64 { return [3]*float64{&t1, &t2, &t3} }

func assessed(t *testing.T, tiers []model.BookTier) Liquidity {
	t.Helper()
	params := defaults(t)
	evidence := model.Evidence{
		Liquidity: model.LiquidityEvidence{
			Books: []model.BookLiquidity{bookOf("binance", 300), bookOf("okx", 100)}, Tiers: tiers,
			TierUSD: []model.Tiers{{Window: model.W1H, USD: impact(100, 1000, 5000)}},
		},
		Flow: model.FlowEvidence{Spot: []model.FlowWindow{
			{Window: model.W1H, Venue: "binance", Expected: 60, Minutes: 60, BoundaryOK: true, Buy: 10, Sell: 60, BuyUSD: 10, SellUSD: 60},
		}},
	}
	out, err := Compute(params, Scope{
		Window: model.W1H, Start: end.Add(-time.Hour), End: end, SpotVenues: []string{"binance"}, Evidence: evidence.Liquidity,
		Flow: evidence.Flow, RawReturn: model.Ptr(-0.05), BeyondNormal: model.Ptr(true),
	})
	if err != nil {
		t.Fatal(err)
	}
	if out, _, err = out.Enriched(params, Context{Window: model.W1H, End: end, Evidence: evidence}); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPriceImpactFillsTheSlippageAndNothingElse(t *testing.T) {
	without := assessed(t, []model.BookTier{tierOf("binance", 300, [3]*float64{}, [3]*float64{}), tierOf("okx", 100, [3]*float64{}, [3]*float64{})})
	with := assessed(t, []model.BookTier{
		tierOf("binance", 300, impact(4, 9, 30), impact(2, 8, 20)), tierOf("okx", 100, [3]*float64{model.Ptr(3.0), model.Ptr(12.0), nil}, impact(1, 4, 40)),
	})
	if without.BestSlippage != (Slippage{}) || without.SplitSlippage != (Slippage{}) {
		t.Errorf("slippage without price impact: %v %v", without.BestSlippage, without.SplitSlippage)
	}
	for name, pair := range map[string][2]*float64{
		"best T1": {with.BestSlippage.T1, model.Ptr(3.0)}, "best T2": {with.BestSlippage.T2, model.Ptr(9.0)}, "best T3": {with.BestSlippage.T3, model.Ptr(30.0)},
		"split T1": {with.SplitSlippage.T1, model.Ptr(1.75)}, "split T2": {with.SplitSlippage.T2, model.Ptr(7.0)}, "split T3": {with.SplitSlippage.T3, model.Ptr(25.0)},
	} {
		if pair[0] == nil || *pair[0] != *pair[1] {
			t.Errorf("%s = %v, want %v", name, pair[0], *pair[1])
		}
	}
	if with.State == nil || *with.State != Vacuum {
		t.Errorf("state %v", with.State)
	}
	with.BestSlippage, with.SplitSlippage = without.BestSlippage, without.SplitSlippage
	for i := range with.PerVenue {
		with.PerVenue[i].Slippage = Slippage{}
	}
	if !reflect.DeepEqual(with, without) {
		t.Errorf("price impact changed other fields:\n%+v\n%+v", with, without)
	}
}

func TestSplitNeedsEveryVenueWalked(t *testing.T) {
	out := assessed(t, []model.BookTier{
		tierOf("binance", 300, impact(4, 9, 30), impact(2, 8, 20)), tierOf("okx", 100, impact(3, 12, 50), [3]*float64{model.Ptr(1.0), nil, nil}),
	})
	if out.SplitSlippage.T1 == nil || out.SplitSlippage.T2 != nil || out.SplitSlippage.T3 != nil {
		t.Errorf("split %+v", out.SplitSlippage)
	}
}

func TestBurstListsOfDifferentLengthsAreRefused(t *testing.T) {
	book := bookOf("binance", 1)
	book.BurstAt = []time.Time{end}
	_, err := Compute(defaults(t), Scope{
		Window: model.W1H, Start: end.Add(-time.Hour), End: end, SpotVenues: []string{"binance"},
		Evidence: model.LiquidityEvidence{Books: []model.BookLiquidity{book}},
	})
	if err == nil {
		t.Fatal("no error")
	}
}

func TestComparingCohortsLeavesTheGivenWindowsAlone(t *testing.T) {
	params := defaults(t)
	venue := func(name string) model.FlowVenue {
		return model.FlowVenue{Venue: name, VolumeNative: model.FromFloat(10), CVD: model.FromFloat(4), SumSqQty: model.FromFloat(1)}
	}
	spot := func(names ...string) model.Spot {
		var s model.Spot
		for _, name := range names {
			s.Venues = append(s.Venues, venue(name))
		}
		s.CompositeMax = model.ComposeFlow(params, s.Venues)
		return s
	}
	given := model.Ordered[model.Spot]{{Key: model.W1H, Value: spot("a", "b", "c")}, {Key: model.W4H, Value: spot("a", "b", "d", "e", "f")}}
	compared := CompareCohorts(params, given)
	if given[0].Value.CohortComparisons != nil {
		t.Error("the given windows changed")
	}
	near, _ := compared[0].Value.CohortComparisons.Get(model.W4H)
	far, _ := compared[1].Value.CohortComparisons.Get(model.W1H)
	if near.Reason != nil || !slices.Equal(near.Cohort, []string{"a", "b"}) || near.Current.Sign != model.Buy {
		t.Errorf("W1H with W4H: %+v", near)
	}
	if far.Reason == nil || far.Current != nil || *far.ShareOfMax != 0.4 {
		t.Errorf("W4H with W1H: %+v", far)
	}
}
