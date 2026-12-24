package flow

import (
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const secondsPerDay = 86400

func SpotTruth(p model.Params, rows []model.FlowWindow, tickers map[string]*model.Dec, start, end time.Time) (model.Spot, error) {
	venues, excluded, err := venuesOf(p, rows, start, end)
	if err != nil {
		return model.Spot{}, err
	}
	composite := model.ComposeFlow(p, venues)
	volume := model.Zero()
	if composite.Volume != nil {
		volume = *composite.Volume
	}
	absent, err := excludedVolume(excluded, tickers, end.Sub(start))
	if err != nil {
		return model.Spot{}, err
	}
	var covered *float64
	var coveredMajority *bool
	if absent != nil {
		all := num.Add(volume, *absent)
		covered, coveredMajority = model.Ratio(&volume, &all), model.StrictMajority(&volume, &all)
	}
	for i := range venues {
		venues[i].VolumeShare = model.Ratio(&venues[i].VolumeNative, &volume)
	}
	buy, sell, neutral := signed(venues, model.Buy), signed(venues, model.Sell), signed(venues, model.Neutral)
	ranked := slices.SortedStableFunc(slices.Values(venues), func(a, b model.FlowVenue) int { return pydec.Cmp(b.VolumeNative, a.VolumeNative) })
	lead := leadership(venues, composite.Sign)
	spot := model.Spot{
		Venues: present(venues), CompositeMax: composite, Breadth: breadth(venues),
		WeightedBreadth: model.WeightedBreadth{
			Buy: model.Ratio(&buy, &volume), Sell: model.Ratio(&sell, &volume), Neutral: model.Ratio(&neutral, &volume),
		},
		ExactMajority: &model.ExactMajority{
			Buy: model.StrictMajority(&buy, &volume), Sell: model.StrictMajority(&sell, &volume),
			Neutral: model.StrictMajority(&neutral, &volume), Covered: coveredMajority,
		},
		Top: topVenues(ranked, volume, composite.Sign), Concentration: lead.concentration(venues, ranked, volume),
		Coverage:         model.SpotCoverage{CoveredShare: covered, ExactMajority: coveredMajority, Complete: len(venues), Excluded: present(excluded)},
		CohortConsistent: model.Ordered[bool]{},
	}
	if len(venues) > 0 {
		spot.Direction = model.Ptr(direction(composite.Sign))
	}
	switch {
	case len(venues) < p.MinSpotVenues || covered == nil || volume.Cmp(*absent) <= 0:
		spot.Classification = model.SpotInsufficient
	case lead.concentrated():
		spot.Classification = model.SpotConcentrated
	case twice(signed(venues, composite.Sign)).Cmp(volume) > 0 && ranked[0].Sign == composite.Sign:
		spot.Classification = model.SpotBroad
	default:
		spot.Classification = model.SpotDivergent
	}
	return spot, nil
}

func present[T any](rows []T) []T { return append([]T{}, rows...) }

func excludedVolume(excluded []model.ExcludedVenue, tickers map[string]*model.Dec, length time.Duration) (*model.Dec, error) {
	total, seconds := model.Zero(), model.FromFloat(model.Seconds(length))
	for _, e := range excluded {
		daily := tickers[e.Venue]
		if daily == nil {
			return nil, nil
		}
		estimate, err := num.Div(num.Mul(*daily, seconds), pydec.FromInt(secondsPerDay))
		if err != nil {
			return nil, err
		}
		total = num.Add(total, estimate)
	}
	return &total, nil
}

func signed(venues []model.FlowVenue, sign int) model.Dec {
	total := model.Zero()
	for _, v := range venues {
		if v.Sign == sign {
			total = num.Add(total, v.VolumeNative)
		}
	}
	return total
}

func countSigned(venues []model.FlowVenue, sign int) int {
	count := 0
	for _, v := range venues {
		if v.Sign == sign {
			count++
		}
	}
	return count
}

func breadth(venues []model.FlowVenue) model.Breadth {
	up, down := countSigned(venues, model.Buy), countSigned(venues, model.Sell)
	return model.Breadth{
		Positive: up, Negative: down, Neutral: len(venues) - up - down,
		PositiveShare: share(up, len(venues)), NegativeShare: share(down, len(venues)),
	}
}

func topVenues(ranked []model.FlowVenue, volume model.Dec, sign int) model.TopVenues {
	top, reached := model.TopVenues{Venues: []string{}}, model.Zero()
	for _, v := range ranked {
		top.Venues = append(top.Venues, v.Venue)
		if reached = num.Add(reached, v.VolumeNative); twice(reached).Cmp(volume) > 0 {
			break
		}
	}
	top.N = len(top.Venues)
	top.Agreement = share(countSigned(ranked[:top.N], sign), top.N)
	return top
}

func direction(sign int) string {
	switch sign {
	case model.Buy:
		return model.DirectionBuy
	case model.Sell:
		return model.DirectionSell
	}
	return model.DirectionNeutral
}

type leader struct {
	at                            int
	most, total, others, agreeing model.Dec
}

func leadership(venues []model.FlowVenue, sign int) leader {
	l := leader{at: -1, most: model.Zero(), total: model.Zero(), others: model.Zero(), agreeing: model.Zero()}
	for i, v := range venues {
		contribution := pydec.Max(model.Zero(), num.Mul(pydec.FromInt(int64(sign)), v.CVD))
		if l.total = num.Add(l.total, contribution); l.at < 0 || contribution.Cmp(l.most) > 0 {
			l.at, l.most = i, contribution
		}
	}
	for i, v := range venues {
		if i == l.at {
			continue
		}
		if l.others = num.Add(l.others, v.VolumeNative); v.Sign == sign {
			l.agreeing = num.Add(l.agreeing, v.VolumeNative)
		}
	}
	return l
}

func (l leader) concentrated() bool {
	return !l.total.IsZero() && twice(l.most).Cmp(l.total) > 0 && !l.others.IsZero() && twice(l.agreeing).Cmp(l.others) < 0
}

func (l leader) concentration(venues, ranked []model.FlowVenue, volume model.Dec) model.Concentration {
	if len(venues) == 0 {
		return model.Concentration{}
	}
	c := model.Concentration{
		TopVolumeVenue: model.Ptr(ranked[0].Venue), TopVolumeShare: ranked[0].VolumeShare,
		TopContributor: model.Ptr(venues[l.at].Venue), TopContribution: model.Ratio(&l.most, &l.total),
		OthersDirection: model.Ratio(&l.agreeing, &l.others),
	}
	if !volume.IsZero() {
		squares := make([]float64, len(venues))
		for i, v := range venues {
			squares[i] = *v.VolumeShare * *v.VolumeShare
		}
		c.HHI = model.Ptr(model.SumFloats(squares))
	}
	return c
}
