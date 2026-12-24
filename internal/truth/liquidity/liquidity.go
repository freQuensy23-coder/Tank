package liquidity

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const flowDigits = 128

type Scope struct {
	Window       string
	Start, End   time.Time
	EventAnchor  *time.Time
	SpotVenues   []string
	Evidence     model.LiquidityEvidence
	Flow         model.FlowEvidence
	RawReturn    *float64
	BeyondNormal *bool
}

func Compute(p model.Params, scope Scope) (Liquidity, error) {
	var books, flows []model.BookLiquidity
	for _, r := range scope.Evidence.BooksOf(scope.Window) {
		if r.Books != 0 {
			books = append(books, r)
		}
		if slices.Contains(scope.SpotVenues, r.Venue) {
			flows = append(flows, r)
		}
	}
	out := Liquidity{
		DepthBandPct: int64(1), PreWindow: preWindow(scope.EventAnchor), VolCompression: Compression{Reason: model.Ptr(model.Incomplete)},
		Window: scope.Window, Start: scope.Start, Cutoff: scope.End,
	}
	if configured, present := p.Thresholds["depth_band_pct"]; present {
		out.DepthBandPct = plainNumber(configured)
	}
	var err error
	tiers := notionals(scope.Evidence.TierUSDOf(scope.Window))
	if out.PerVenue, err = perVenue(books, scope.Evidence.TiersOf(scope.Window), tiers); err != nil {
		return Liquidity{}, err
	}
	if out.Replenishment, err = replenishment(scope, flows, len(books) > 0); err != nil {
		return Liquidity{}, err
	}
	out.Coverage = coverage(out.PerVenue)
	bid, ask := readSides(books)
	out.BidDepthUSD, out.AskDepthUSD = whole(bid.usd(bid.now), len(books)), whole(ask.usd(ask.now), len(books))
	out.PreSideDepthUSD = SideDepth{whole(bid.usd(bid.pre), len(books)), whole(ask.usd(ask.pre), len(books))}
	out.DepthUSD, out.PreDepthUSD = totals(out.PerVenue, books)
	if out.SpreadRatio, err = spreadRatio(books); err != nil {
		return Liquidity{}, err
	}
	bidChange, err := bid.change()
	if err != nil {
		return Liquidity{}, err
	}
	askChange, err := ask.change()
	if err != nil {
		return Liquidity{}, err
	}
	out.DepthDropBySide = SideDrop{bidChange.drop, askChange.drop}
	out.DepthDropCohort = SideVenues{bidChange.cohort, askChange.cohort}
	if out.Elasticity, err = elasticity(p, scope, books, bid, ask); err != nil {
		return Liquidity{}, err
	}
	if side := out.Elasticity.HitSide; side != nil {
		hit := bidChange
		if *side == Ask {
			hit = askChange
		}
		out.DepthDrop, out.DepthMajorityLost = hit.drop, hit.majorityLost
	}
	out.State = state(out, scope.BeyondNormal, thinness(bid, ask, tiers.T2, len(books)))
	return out, nil
}

func plainNumber(v any) any {
	number, ok := v.(json.Number)
	if !ok {
		return v
	}
	if whole, err := number.Int64(); err == nil {
		return whole
	}
	if value, err := number.Float64(); err == nil {
		return value
	}
	return string(number)
}

func preWindow(anchor *time.Time) PreEventWindow {
	if anchor == nil {
		return PreEventWindow{Reason: model.Incomplete}
	}
	return PreEventWindow{Start: model.Ptr(anchor.Add(-time.Hour)), Cutoff: anchor, AnchorType: model.Event}
}

func notionals(usd [3]*float64) TierNotional {
	return TierNotional{model.DecOf(usd[0]), model.DecOf(usd[1]), model.DecOf(usd[2])}
}

func perVenue(books []model.BookLiquidity, walked []model.BookTier, tiers TierNotional) ([]Venue, error) {
	venues := make([]Venue, len(books))
	for i, r := range books {
		var covered any
		if r.LatestCovered != nil && *r.LatestCovered != "" {
			var err error
			if covered, err = record.Decode([]byte(*r.LatestCovered)); err != nil {
				return nil, err
			}
			covered = plainNumber(covered)
		}
		v := Venue{
			Venue: r.Venue, Coverage: BookCoverage{r.Venue, covered, true}, ObservedAt: r.LatestAt, SpreadBps: r.LatestSpread,
			BidDepthUSD: model.DecOf(r.LatestBid), AskDepthUSD: model.DecOf(r.LatestAsk), RangeCoveredPct: covered, Tiers: tiers,
		}
		if stamp := r.LatestStamp(); stamp.Precision != "" {
			v.Precision = &stamp.Precision
		}
		if v.BidDepthUSD != nil && v.AskDepthUSD != nil {
			v.DepthUSD = model.Ptr(num.Add(*v.BidDepthUSD, *v.AskDepthUSD))
		}
		for _, tier := range walked {
			if tier.Venue == r.Venue {
				v.Slippage = Slippage{tier.Slippage[0], tier.Slippage[1], tier.Slippage[2]}
			}
		}
		venues[i] = v
	}
	return venues, nil
}

func coverage(venues []Venue) *Coverage {
	if len(venues) == 0 {
		return nil
	}
	out := &Coverage{ObservedAt: venues[0].ObservedAt}
	for _, v := range venues {
		out.Coverage.Venues = append(out.Coverage.Venues, v.Venue)
		if v.ObservedAt != nil && (out.ObservedAt == nil || timeprec.ISO(*v.ObservedAt) < timeprec.ISO(*out.ObservedAt)) {
			out.ObservedAt = v.ObservedAt
		}
	}
	return out
}

func totals(venues []Venue, books []model.BookLiquidity) (now, pre *model.Dec) {
	var depths, before []model.Dec
	for i, r := range books {
		if d := venues[i].DepthUSD; d != nil {
			depths = append(depths, *d)
		}
		if r.PreDepth != nil {
			before = append(before, model.FromFloat(*r.PreDepth))
		}
	}
	return whole(depths, len(books)), whole(before, len(books))
}

func spreadRatio(books []model.BookLiquidity) (*float64, error) {
	var spreads, before []float64
	for _, r := range books {
		if r.LatestSpread != nil {
			spreads = append(spreads, *r.LatestSpread)
		}
		if r.PreSpread != nil {
			before = append(before, *r.PreSpread)
		}
	}
	if len(spreads) == 0 || len(before) == 0 {
		return nil, nil
	}
	now, err := num.FloatMean(spreads)
	if err != nil {
		return nil, err
	}
	pre, err := num.FloatMean(before)
	if err != nil {
		return nil, err
	}
	return model.RatioFloat(&now, &pre), nil
}

func replenishment(scope Scope, flows []model.BookLiquidity, booked bool) (Replenishment, error) {
	out := Replenishment{Observations: []Burst{}, Window: scope.Window, Start: scope.Start, Cutoff: scope.End}
	bars, replenished, resilient := false, 0, 0
	var recoveries []float64
	for _, r := range flows {
		bars = bars || r.Bars != 0
		if r.Books == 0 {
			continue
		}
		if n := len(r.BurstAt); len(r.BurstReplenished) != n || len(r.BurstRecoveryS) != n || len(r.BurstResilient) != n {
			return out, fault.Value("The burst lists of %s have different lengths", r.Venue)
		}
		for i, at := range r.BurstAt {
			b := Burst{r.Venue, at, r.BurstReplenished[i], r.BurstRecoveryS[i], r.BurstResilient[i]}
			out.Observations = append(out.Observations, b)
			if model.IsTrue(b.Replenished) {
				replenished++
				if model.IsTrue(b.Resilient) {
					resilient++
				}
			}
			if b.RecoveryS != nil {
				recoveries = append(recoveries, *b.RecoveryS)
			}
		}
	}
	out.MedianRecoveryS = median(recoveries)
	if out.Available = booked && bars; out.Available {
		out.Bursts, out.Replenished, out.Resilient = model.Ptr(len(out.Observations)), &replenished, &resilient
	}
	return out, nil
}

func median(values []float64) *float64 {
	if len(values) == 0 {
		return nil
	}
	slices.Sort(values)
	middle := len(values) / 2
	if len(values)%2 == 1 {
		return &values[middle]
	}
	return model.Ptr((values[middle-1] + values[middle]) / 2)
}

func net(rows []model.FlowWindow, missing int64, pick func(model.FlowWindow) (buy, sell float64)) *model.Dec {
	if len(rows) == 0 {
		return nil
	}
	total := model.Zero()
	for _, r := range rows {
		if r.Missing&missing != 0 {
			return nil
		}
		buy, sell := pick(r)
		flow := pydec.Sub(model.FromFloat(buy), model.FromFloat(sell), flowDigits)
		total = pydec.Add(total, flow, flowDigits)
	}
	return &total
}

func elasticity(p model.Params, scope Scope, books []model.BookLiquidity, bid, ask sideBook) (Elasticity, error) {
	out := Elasticity{
		DepthUnit: "USD", CoveredVenues: []string{}, PreCoveredVenues: []string{},
		Window: scope.Window, Start: scope.Start, Cutoff: scope.End,
	}
	var rows []model.FlowWindow
	for _, r := range model.FlowRows(scope.Flow.Spot, scope.Window, false) {
		if slices.Contains(scope.SpotVenues, r.Venue) {
			rows = append(rows, r)
		}
	}
	netUSD := net(rows, model.MissingNotionals, func(r model.FlowWindow) (float64, float64) { return r.BuyUSD, r.SellUSD })
	out.NetFlow = net(rows, model.MissingBuy|model.MissingSell, func(r model.FlowWindow) (float64, float64) { return r.Buy, r.Sell })
	if out.NetFlow != nil {
		out.DepthUnit = "NATIVE"
	} else {
		out.NetFlow = netUSD
	}
	if out.NetFlow == nil || out.NetFlow.IsZero() {
		out.ExcessResponse = excessResponse(model.Zero(), bound{}, scope.BeyondNormal)
		return out, nil
	}
	side, sign := bid, -1.0
	if out.NetFlow.Sign() > 0 {
		side, sign = ask, 1
	}
	out.HitSide = &side.name
	native := out.DepthUnit == "NATIVE"
	now, pre := lowerBound(side.now, native, len(books)), lowerBound(side.pre, native, len(books))
	out.DepthBound, out.CoveredVenues, out.CoverageComplete = now.depth, now.venues, now.complete
	out.PreDepthBound, out.PreCoveredVenues = pre.depth, pre.venues
	out.HitDepthUSD, out.PreHitDepthUSD = whole(side.usd(side.now), len(books)), whole(side.usd(side.pre), len(books))
	out.MeanHitDepthUSD = meanDepth(books, side.name)
	size := model.Abs(*out.NetFlow)
	out.WeakResponse = weakResponse(p, size, now, scope.RawReturn, sign)
	out.ExcessResponse = excessResponse(size, pre, scope.BeyondNormal)
	if scope.RawReturn != nil && netUSD != nil && !netUSD.IsZero() && out.MeanHitDepthUSD != nil && !out.MeanHitDepthUSD.IsZero() {
		units, err := num.Div(model.Abs(*netUSD), *out.MeanHitDepthUSD)
		if err != nil {
			return out, err
		}
		out.BpsPerDepthUnit = model.Ptr(*scope.RawReturn * 10000 / num.Float(units))
	}
	return out, nil
}

func meanDepth(books []model.BookLiquidity, side string) *model.Dec {
	var values []model.Dec
	for _, r := range books {
		value := r.WindowBid
		if side == Ask {
			value = r.WindowAsk
		}
		if value != nil {
			values = append(values, model.FromFloat(*value))
		}
	}
	return whole(values, len(books))
}

func weakResponse(p model.Params, size model.Dec, now bound, raw *float64, sign float64) *bool {
	var small, absorbed *bool
	if raw != nil {
		small = model.Ptr(*raw*sign < num.Float(p.DepthBandPct)/100)
	}
	if now.depth != nil {
		switch {
		case size.Cmp(*now.depth) < 0:
			absorbed = model.Ptr(false)
		case now.complete:
			absorbed = model.Ptr(true)
		}
	}
	switch {
	case model.IsFalse(absorbed) || model.IsFalse(small):
		return model.Ptr(false)
	case model.IsTrue(absorbed) && model.IsTrue(small):
		return model.Ptr(true)
	}
	return nil
}

func excessResponse(size model.Dec, pre bound, beyond *bool) *bool {
	switch {
	case model.IsFalse(beyond):
		return model.Ptr(false)
	case beyond == nil || pre.depth == nil:
		return nil
	case size.Cmp(*pre.depth) < 0:
		return model.Ptr(true)
	case pre.complete:
		return model.Ptr(false)
	}
	return nil
}

func state(out Liquidity, beyond, thin *bool) *string {
	excess := out.Elasticity.ExcessResponse
	switch {
	case out.DepthDrop != nil && model.IsTrue(excess) && model.IsTrue(beyond) && model.IsTrue(out.DepthMajorityLost):
		return model.Ptr(Vacuum)
	case thin == nil:
		return nil
	case *thin:
		return model.Ptr(Thin)
	}
	return model.Ptr(Normal)
}
