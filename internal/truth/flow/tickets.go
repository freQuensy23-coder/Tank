package flow

import (
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const notApplicable = "N_A"

func (in Input) SizeProfile(spot model.Spot) *model.SizeProfile {
	compatible := compatibleVenues(in.Snapshot.Semantics, spot.VenueNames())
	if len(compatible) == 0 || len(in.Params.LargeBuckets()) == 0 {
		return nil
	}
	rows := func(previous bool) []model.FlowWindow {
		return slices.DeleteFunc(model.FlowRows(in.Evidence.Flow.Spot, spot.Window, previous), func(r model.FlowWindow) bool {
			return !slices.Contains(compatible, r.Venue)
		})
	}
	current := rows(false)
	bought, sold, usable := largeTickets(current)
	if !usable {
		return nil
	}
	large := num.Add(bought, sold)
	profile := &model.SizeProfile{
		LargeBuyShare: model.Ratio(&bought, &large), LargeSellShare: model.Ratio(&sold, &large),
		LargeBuyMajority: model.StrictMajority(&bought, &large), LargeBuyNotional: bought, LargeSellNotional: sold,
		CompatibleVenues: compatible,
	}
	if all := notional(current); all != nil && !all.IsZero() {
		profile.LargeMinority = model.Ptr(twice(large).Cmp(*all) < 0)
	}
	if boughtBefore, soldBefore, known := largeTickets(rows(true)); known && !large.IsZero() {
		if before := num.Add(boughtBefore, soldBefore); !before.IsZero() {
			profile.SellShareRising = model.Ptr(num.Mul(sold, before).Cmp(num.Mul(soldBefore, large)) > 0)
		}
	}
	return profile
}

func compatibleVenues(semantics []model.Semantic, venues []string) []string {
	aggregation := map[string]string{}
	for _, s := range semantics {
		if s.TradeAggregation != "" && s.TradeAggregation != notApplicable {
			aggregation[s.Venue] = s.TradeAggregation
		}
	}
	var classes model.Ordered[[]string]
	for _, venue := range venues {
		if class := aggregation[venue]; class != "" {
			members, _ := classes.Get(class)
			classes = classes.Set(class, append(members, venue))
		}
	}
	var largest []string
	for _, class := range classes {
		if len(class.Value) > len(largest) {
			largest = class.Value
		}
	}
	return largest
}

func largeTickets(rows []model.FlowWindow) (bought, sold model.Dec, usable bool) {
	bought, sold = model.Zero(), model.Zero()
	for _, r := range rows {
		if !r.Coverage().Complete() || r.Missing&model.MissingSizeBuckets != 0 {
			return bought, sold, false
		}
		bought, sold = num.Add(bought, model.FromFloat(r.LargeBuy)), num.Add(sold, model.FromFloat(r.LargeSell))
	}
	return bought, sold, len(rows) > 0
}

func notional(rows []model.FlowWindow) *model.Dec {
	total := model.Zero()
	for _, r := range rows {
		if r.Missing&model.MissingNotionals != 0 {
			return nil
		}
		total = num.Add(total, model.FromFloat(r.BuyUSD+r.SellUSD))
	}
	return &total
}
