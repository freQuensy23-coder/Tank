package flow

import (
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const (
	notApplicable = "N_A"
	fewestFlips   = 3
)

func (in Input) sizeProfile(spot model.Spot) *model.SizeProfile {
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

func TopSignFlips(p model.Params, flips []model.FlowFlip, spot model.Spot) *bool {
	signs := map[int64]map[string]int{}
	var steps []int64
	for _, f := range flips {
		if f.Window != spot.Window {
			continue
		}
		if signs[f.K] == nil {
			signs[f.K] = map[string]int{}
			steps = append(steps, f.K)
		}
		if f.Coverage().Complete() && f.Missing&model.MissingQuantities == 0 {
			signs[f.K][f.Venue] = p.FlowSign(num.Sub(model.FromFloat(f.Buy), model.FromFloat(f.Sell)), model.FromFloat(f.SumSq))
		}
	}
	if len(spot.Top.Venues) == 0 || len(steps) < fewestFlips {
		return nil
	}
	slices.Sort(steps)
	unstable := false
	for _, venue := range spot.Top.Venues {
		last, changes := model.Neutral, 0
		for _, k := range steps {
			sign, known := signs[k][venue]
			if !known {
				return nil
			}
			if sign == model.Neutral {
				continue
			}
			if last != model.Neutral && sign != last {
				changes++
			}
			last = sign
		}
		unstable = unstable || changes > 1
	}
	return &unstable
}
