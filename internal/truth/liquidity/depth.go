package liquidity

import (
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const (
	missingBid = 1
	missingAsk = 2
)

type sideReading struct {
	venue       string
	usd, native *model.Dec
}

type sideBook struct {
	name     string
	now, pre []sideReading
}

func (s sideBook) usd(readings []sideReading) []model.Dec {
	var values []model.Dec
	for _, r := range readings {
		if r.usd != nil {
			values = append(values, *r.usd)
		}
	}
	return values
}

func whole(values []model.Dec, venues int) *model.Dec {
	if len(values) == 0 || len(values) != venues {
		return nil
	}
	return model.Ptr(num.Sum(values))
}

func readSides(books []model.BookLiquidity) (bid, ask sideBook) {
	bid.name, ask.name = Bid, Ask
	for _, r := range books {
		bid.add(r.Venue, r.LatestBid, r.LatestBidNative, r.PreBid, preNative(r, r.PreBidNative, missingBid))
		ask.add(r.Venue, r.LatestAsk, r.LatestAskNative, r.PreAsk, preNative(r, r.PreAskNative, missingAsk))
	}
	return bid, ask
}

func preNative(r model.BookLiquidity, native *float64, bit int64) *float64 {
	if r.PreBooks == 0 || r.PreNativeMissing&bit != 0 {
		return nil
	}
	return native
}

func (s *sideBook) add(venue string, usd, native, preUSD, preNative *float64) {
	if usd != nil {
		s.now = append(s.now, sideReading{venue, model.DecOf(usd), model.DecOf(native)})
	}
	if preUSD != nil {
		s.pre = append(s.pre, sideReading{venue, model.DecOf(preUSD), model.DecOf(preNative)})
	}
}

type bound struct {
	depth    *model.Dec
	venues   []string
	complete bool
}

func lowerBound(readings []sideReading, native bool, venues int) bound {
	out := bound{venues: []string{}}
	var values []model.Dec
	for _, r := range readings {
		value := r.usd
		if native {
			value = r.native
		}
		if value != nil {
			values, out.venues = append(values, *value), append(out.venues, r.venue)
		}
	}
	slices.Sort(out.venues)
	if len(values) > 0 {
		out.depth = model.Ptr(num.Sum(values))
	}
	out.complete = venues > 0 && len(values) == venues
	return out
}

type sideChange struct {
	cohort       []string
	drop         *float64
	majorityLost *bool
}

func (s sideBook) change() (sideChange, error) {
	out := sideChange{cohort: []string{}}
	var now, pre []model.Dec
	for _, r := range s.now {
		at := slices.IndexFunc(s.pre, func(p sideReading) bool { return p.venue == r.venue })
		if at >= 0 {
			out.cohort = append(out.cohort, r.venue)
			now, pre = append(now, *r.usd), append(pre, *s.pre[at].usd)
		}
	}
	slices.Sort(out.cohort)
	left, before := num.Sum(now), num.Sum(pre)
	if before.IsZero() {
		return out, nil
	}
	share, err := num.Div(left, before)
	if err != nil {
		return out, err
	}
	out.drop = model.Ptr(num.Float(num.Sub(pydec.FromInt(1), share)))
	out.majorityLost = model.Ptr(num.Add(left, left).Cmp(before) < 0)
	return out, nil
}

func thinness(bid, ask sideBook, tier *model.Dec, venues int) *bool {
	known := true
	for _, side := range [...]sideBook{bid, ask} {
		b := lowerBound(side.now, false, venues)
		switch {
		case b.depth == nil || tier == nil:
			known = false
		case b.depth.Cmp(*tier) >= 0:
			continue
		case b.complete:
			return model.Ptr(true)
		default:
			known = false
		}
	}
	if !known {
		return nil
	}
	return model.Ptr(false)
}
