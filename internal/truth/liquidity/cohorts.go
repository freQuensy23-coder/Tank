package liquidity

import (
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const unclassified = "N_A"

func CompareCohorts(p model.Params, spots model.Ordered[model.Spot]) model.Ordered[model.Spot] {
	compared := slices.Clone(spots)
	for i, left := range spots {
		var consistent model.Ordered[bool]
		var comparisons model.Ordered[model.CohortComparison]
		for _, right := range spots {
			if left.Key == right.Key {
				continue
			}
			comparison := compare(p, left.Value, right.Value)
			comparisons = comparisons.Set(right.Key, comparison)
			consistent = consistent.Set(right.Key, comparison.Reason == nil)
		}
		compared[i].Value.CohortConsistent, compared[i].Value.CohortComparisons = consistent, comparisons
	}
	return compared
}

func compare(p model.Params, left, right model.Spot) model.CohortComparison {
	mine, theirs := common(left.Venues, right.Venues), common(right.Venues, left.Venues)
	current, other := model.ComposeFlow(p, mine), model.ComposeFlow(p, theirs)
	out := model.CohortComparison{
		Cohort: []string{}, ShareOfMax: model.Ratio(current.Volume, left.CompositeMax.Volume),
		ShareMajority: model.StrictMajority(current.Volume, left.CompositeMax.Volume),
	}
	for _, v := range mine {
		out.Cohort = append(out.Cohort, v.Venue)
	}
	slices.Sort(out.Cohort)
	if len(mine) >= p.MinSpotVenues && model.IsTrue(out.ShareMajority) {
		out.Current, out.Other = &current, &other
	} else {
		out.Reason = model.Ptr(model.NotCohortConsistent)
	}
	return out
}

func common(venues, others []model.FlowVenue) []model.FlowVenue {
	var found []model.FlowVenue
	for _, v := range venues {
		if slices.ContainsFunc(others, func(o model.FlowVenue) bool { return o.Venue == v.Venue }) {
			found = append(found, v)
		}
	}
	return found
}

func SizeProfile(p model.Params, semantics []model.Semantic, venues []string, flow model.FlowEvidence, window string) *model.SizeProfile {
	compatible := sameAggregation(semantics, venues)
	if len(compatible) == 0 || p.LargeBuckets() == nil {
		return nil
	}
	now, complete := largeTickets(model.FlowRows(flow.Spot, window, false), compatible)
	if !complete {
		return nil
	}
	traded := num.Add(now.buy, now.sell)
	out := &model.SizeProfile{
		LargeBuyShare: model.Ratio(&now.buy, &traded), LargeSellShare: model.Ratio(&now.sell, &traded),
		LargeBuyMajority: model.StrictMajority(&now.buy, &traded), LargeBuyNotional: now.buy, LargeSellNotional: now.sell,
		CompatibleVenues: compatible,
	}
	if now.total != nil && !now.total.IsZero() {
		out.LargeMinority = model.Ptr(num.Add(traded, traded).Cmp(*now.total) < 0)
	}
	before, complete := largeTickets(model.FlowRows(flow.Spot, window, true), compatible)
	tradedBefore := num.Add(before.buy, before.sell)
	if complete && !tradedBefore.IsZero() && !traded.IsZero() {
		out.SellShareRising = model.Ptr(num.Mul(now.sell, tradedBefore).Cmp(num.Mul(before.sell, traded)) > 0)
	}
	return out
}

func sameAggregation(semantics []model.Semantic, venues []string) []string {
	var groups model.Ordered[[]string]
	for _, venue := range venues {
		aggregation := ""
		for _, s := range semantics {
			if s.Venue == venue && s.TradeAggregation != "" && s.TradeAggregation != unclassified {
				aggregation = s.TradeAggregation
			}
		}
		if aggregation != "" {
			group, _ := groups.Get(aggregation)
			groups = groups.Set(aggregation, append(group, venue))
		}
	}
	var largest []string
	for _, group := range groups {
		if len(group.Value) > len(largest) {
			largest = group.Value
		}
	}
	return largest
}

type tickets struct {
	buy, sell model.Dec
	total     *model.Dec
}

func largeTickets(rows []model.FlowWindow, venues []string) (sum tickets, complete bool) {
	sum = tickets{model.Zero(), model.Zero(), model.Ptr(model.Zero())}
	for _, r := range rows {
		if !slices.Contains(venues, r.Venue) {
			continue
		}
		if !r.Coverage().Complete() || r.Missing&model.MissingSizeBuckets != 0 {
			return sum, false
		}
		complete = true
		sum.buy, sum.sell = num.Add(sum.buy, model.FromFloat(r.LargeBuy)), num.Add(sum.sell, model.FromFloat(r.LargeSell))
		if r.Missing&model.MissingNotionals != 0 {
			sum.total = nil
		}
		if sum.total != nil {
			sum.total = model.Ptr(num.Add(*sum.total, model.FromFloat(r.BuyUSD+r.SellUSD)))
		}
	}
	return sum, complete
}
