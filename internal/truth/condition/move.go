package condition

import (
	"cmp"
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/truth/liquidity"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
	"github.com/freQuensy23-coder/Tank/internal/truth/quality"
)

const (
	Unknown = "UNKNOWN"
	None    = "NONE"

	SpotLedAccumulation = "SPOT_LED_ACCUMULATION"
	OrganicMixed        = "ORGANIC_MIXED"
	PerpLedChase        = "PERP_LED_CHASE"
	ShortSqueeze        = "SHORT_SQUEEZE"
	SellSideAbsorption  = "SELL_SIDE_ABSORPTION"
	SpotAbsorption      = "PASSIVE_SPOT_ABSORPTION"
	Distribution        = "DISTRIBUTION"
	LiquidityVacuum     = "LIQUIDITY_VACUUM"
	MarketFragmentation = "REAL_MARKET_FRAGMENTATION"
	FakeOI              = "PRICE_MARKUP_FAKE_OI"

	PerpLedMarkup       = "PERP_LED_MARKUP"
	AbsorptionConfirmed = "ABSORPTION_CONFIRMED"
	AbsorptionCandidate = "ABSORPTION_CANDIDATE"
	Fragmented          = "FRAGMENTATION"

	moverSpot = "SPOT"
	moverPerp = "PERP"
)

type Market struct {
	Window           model.Window
	Spot             model.Spot
	Derivatives      model.Derivatives
	Features         Features
	Liquidity        liquidity.Liquidity
	SupplyInEvidence bool
	Return           *float64
	NormalRange      *model.Range
	RanUp            bool
	Confidence       string
}

type Candidate struct {
	State    string `json:"state"`
	Eligible bool   `json:"eligible"`
	Refuted  bool   `json:"refuted"`
	Testable bool   `json:"testable"`
	Support  int    `json:"support"`
}

type Divergence struct {
	State      string      `json:"state"`
	Triggered  bool        `json:"triggered"`
	Candidates []Candidate `json:"candidates"`
	Unresolved []string    `json:"unresolved"`
	Confirmed  bool        `json:"confirmed"`
}

type Selection struct {
	EligibleBefore  []string           `json:"eligible_before_divergence"`
	SupportBefore   model.Ordered[int] `json:"eligible_support_before_divergence"`
	MoveClass       string             `json:"move_class"`
	Support         int                `json:"support"`
	Alternatives    []string           `json:"alternatives"`
	Divergence      Divergence         `json:"divergence"`
	ClassConfidence string             `json:"class_confidence"`
	Flags           []string           `json:"flags"`
}

type reading struct {
	Market
	params                            model.Params
	fragmentation                     liquidity.Fragmentation
	up, notDown, moved                bool
	oi                                model.OIChange
	oiBeyond, oiUp, oiDown, oiWithin  bool
	notUp                             bool
	aboveFunding, quietFunding, paid  bool
	perpMost, spotMost, depthLost     bool
	weak, excess, broad, soldByMargin bool
	direction, mover                  string
}

func count(facts ...bool) (n int) {
	for _, fact := range facts {
		if fact {
			n++
		}
	}
	return n
}

func SelectMove(p model.Params, m Market) Selection {
	r := read(p, m)
	eligible := r.eligible()
	out := Selection{
		EligibleBefore: []string{}, SupportBefore: append(model.Ordered[int]{}, eligible...),
		Divergence: Divergence{State: None, Candidates: []Candidate{}, Unresolved: []string{}},
	}
	for _, entry := range eligible {
		out.EligibleBefore = append(out.EligibleBefore, entry.Key)
	}
	slices.Sort(out.EligibleBefore)
	if r.notDown && r.direction == model.DirectionSell {
		out.Divergence, eligible = r.diverge()
	}
	slices.SortStableFunc(eligible, func(a, b model.Entry[int]) int {
		return cmp.Or(cmp.Compare(b.Value, a.Value), cmp.Compare(risk(a.Key), risk(b.Key)))
	})
	ordered := make([]string, len(eligible))
	for i, entry := range eligible {
		ordered[i] = entry.Key
	}
	out.MoveClass, out.Alternatives = Unknown, ordered
	if m.Confidence == quality.Low {
		if out.Divergence.State = None; out.Divergence.Triggered {
			out.Divergence.State = Unknown
		}
	} else if len(ordered) > 0 {
		out.MoveClass = ordered[0]
	}
	out.Support, _ = eligible.Get(out.MoveClass)
	switch {
	case out.MoveClass == Unknown:
		out.ClassConfidence = quality.Low
	case len(ordered) > 1 || len(out.Divergence.Unresolved) > 0:
		out.ClassConfidence = quality.Medium
	default:
		out.ClassConfidence = quality.High
	}
	if out.MoveClass != Unknown {
		out.Alternatives = ordered[1:]
	}
	out.Flags = r.flags(out.Divergence)
	return out
}

func risk(move string) int {
	if at := slices.Index(model.RiskOrder(), move); at >= 0 {
		return at
	}
	return len(model.RiskOrder())
}

func read(p model.Params, m Market) reading {
	r := reading{Market: m, params: p, mover: m.Derivatives.LeadLag.FirstMover, broad: m.Spot.Classification == model.SpotBroad}
	if m.Liquidity.Enrichment != nil {
		r.fragmentation = m.Liquidity.Fragmentation
	}
	if m.Spot.Direction != nil {
		r.direction = *m.Spot.Direction
	}
	if m.Return != nil && m.NormalRange != nil {
		r.up, r.notDown = *m.Return > m.NormalRange.High, *m.Return >= m.NormalRange.Low
		r.moved = model.IsTrue(model.Beyond(m.Return, m.NormalRange))
	}
	if m.Derivatives.Synchronized != nil {
		r.oi = *m.Derivatives.Synchronized
	}
	if len(r.oi.NativeNormalRange) == 2 && r.oi.NativeChange != nil {
		normal, change := model.Range{Low: r.oi.NativeNormalRange[0], High: r.oi.NativeNormalRange[1]}, *r.oi.NativeChange
		beyond := model.IsTrue(model.Beyond(&change, &normal))
		r.oiBeyond, r.oiWithin = beyond, !beyond
		r.oiUp, r.oiDown = beyond && change > 0, beyond && change < 0
		r.notUp = r.oiWithin || r.oiDown
	}
	venues := m.Derivatives.PerVenue
	r.quietFunding, r.paid = len(venues) > 0, len(venues) > 0
	for _, v := range venues {
		state := ""
		if v.FundingVersusNormal != nil {
			state = *v.FundingVersusNormal
		}
		r.aboveFunding = r.aboveFunding || state == model.Above
		r.quietFunding = r.quietFunding && (state == model.Inside || state == model.Below)
		r.paid = r.paid && v.FundingStart != nil && v.FundingStart.Sign() <= 0
	}
	if share := m.Derivatives.IncrementalShare; share != nil {
		spot, perp := share.IncrementUSD.Spot, share.IncrementUSD.Perp
		total := model.SumFloats([]float64{spot, perp})
		r.spotMost, r.perpMost = 2*spot > total, 2*perp > total
	}
	r.weak, r.excess = model.IsTrue(m.Liquidity.Elasticity.WeakResponse), model.IsTrue(m.Liquidity.Elasticity.ExcessResponse)
	r.depthLost = model.IsTrue(m.Liquidity.DepthMajorityLost)
	sides := m.Derivatives.Liquidations.Complete
	r.soldByMargin = sides.Short != nil && sides.Long != nil && sides.Short.Cmp(*sides.Long) > 0
	return r
}

func (r reading) eligible() model.Ordered[int] {
	f, drop := r.Features, r.Liquidity.DepthDrop
	bought := r.direction == model.DirectionBuy
	var found model.Ordered[int]
	if bought && r.broad && r.notDown && model.IsFalse(r.Liquidity.Elasticity.WeakResponse) && r.oiWithin && r.quietFunding {
		found = found.Set(SpotLedAccumulation, count(model.IsTrue(f.SpotVolumeUp), r.mover == moverSpot, r.spotMost,
			model.IsTrue(f.LargeTicketBuyMajority), drop != nil && *drop <= 0))
	}
	if bought && (r.broad || r.Spot.Classification == model.SpotConcentrated) && r.oiWithin && *r.oi.NativeChange > 0 &&
		(r.oiClass(model.OIRealNative) || r.oiClass(model.OIMixed)) && r.quietFunding {
		found = found.Set(OrganicMixed, count(model.IsTrue(f.SpotVolumeUp) && model.IsTrue(f.PerpVolumeUp), model.IsTrue(f.BasisWithin)))
	}
	if r.up && r.oiUp && (r.perpMost || r.mover == moverPerp) && (!bought || !r.broad) {
		found = found.Set(PerpLedChase, count(r.aboveFunding, model.IsTrue(f.BasisWidening),
			r.direction == model.DirectionSell || r.direction == model.DirectionNeutral, model.IsTrue(f.PerpTakerBuy)))
	}
	if r.up && (r.oiDown || r.soldByMargin) && r.paid {
		found = found.Set(ShortSqueeze, count(model.IsTrue(f.LiquidationsFirstHalf), model.IsTrue(f.PerpTakerBuy)))
	}
	if bought && r.weak {
		found = found.Set(SellSideAbsorption, count(model.IsTrue(f.AskReplenishment), r.SupplyInEvidence, r.notUp))
	}
	sold := r.direction == model.DirectionSell && model.IsTrue(r.Spot.Majority(model.DirectionSell))
	if r.notDown && (sold || r.cohortTurnedToSell()) && r.SupplyInEvidence {
		found = found.Set(Distribution, count(model.IsTrue(f.LargeTicketSellShareRising), model.IsTrue(f.AskDepthBuilding), model.IsTrue(f.ExchangeInflows)))
	}
	if r.moved && r.depthLost && r.excess {
		found = found.Set(LiquidityVacuum, count(model.IsTrue(f.LargeTicketsMinority), model.IsTrue(f.SpotVolumeWithin)))
	}
	if r.fragmentation.Validated {
		found = found.Set(MarketFragmentation, count(r.venuesDisagree(), r.fragmentation.GapClosedQuickly))
	}
	if len(found) == 0 && r.oiClass(model.OIPriceMarkup) && markedUp(r.oi) && model.IsTrue(r.oi.USDBeyond) {
		found = found.Set(FakeOI, 0)
	}
	return found
}

func (r reading) oiClass(class string) bool { return r.oi.Class != nil && *r.oi.Class == class }

func markedUp(c model.OIChange) bool { return c.USDChange != nil && *c.USDChange > 0 }

func (r reading) venuesDisagree() bool {
	return slices.ContainsFunc(r.Spot.Venues, func(v model.FlowVenue) bool { return v.Sign == model.Buy }) &&
		slices.ContainsFunc(r.Spot.Venues, func(v model.FlowVenue) bool { return v.Sign == model.Sell })
}

func (r reading) cohortTurnedToSell() bool {
	length := r.Window.Length
	if fixed, known := model.WindowOf(model.FixedWindows(), r.Window.Name); known {
		length = fixed.Length
	}
	for _, c := range r.Spot.CohortComparisons {
		longer, known := model.WindowOf(model.FixedWindows(), c.Key)
		if known && longer.Length > length && c.Value.Current != nil && c.Value.Current.Sign == model.Sell &&
			c.Value.Other != nil && c.Value.Other.Sign == model.Buy && model.IsTrue(c.Value.ShareMajority) {
			return true
		}
	}
	return false
}

func (r reading) diverge() (Divergence, model.Ordered[int]) {
	f, refill := r.Features, r.Liquidity.Replenishment
	out := Divergence{State: Unknown, Triggered: true, Candidates: []Candidate{}, Unresolved: []string{}}
	var found model.Ordered[int]
	if r.oiUp || r.perpMost {
		found = found.Set(PerpLedMarkup, count(r.mover == moverPerp, model.IsTrue(f.FundingRising) || model.IsTrue(f.BasisWidening),
			r.Spot.Classification == model.SpotConcentrated || r.Spot.Classification == model.SpotDivergent, model.IsTrue(f.PerpTakerBuy)))
	}
	tested := refill.Bursts != nil && *refill.Bursts >= r.params.AbsorptionMinBursts
	refuted := tested && refill.Replenished != nil && 2**refill.Replenished < *refill.Bursts || r.depthLost
	absorption := AbsorptionCandidate
	if !refuted {
		if tested && refill.Replenished != nil && *refill.Replenished == *refill.Bursts &&
			refill.Resilient != nil && *refill.Resilient == *refill.Bursts && r.notUp {
			absorption = AbsorptionConfirmed
		}
		profile := r.Spot.SizeProfile
		found = found.Set(absorption, count(r.Liquidity.SpreadRatio != nil && *r.Liquidity.SpreadRatio <= 1,
			profile != nil && profile.LargeSellShare != nil && *profile.LargeSellShare > 0.5 && r.weak, r.notUp))
	}
	if r.depthLost || r.excess {
		found = found.Set(LiquidityVacuum, count(r.Liquidity.State != nil && *r.Liquidity.State == liquidity.Thin, r.excess))
	}
	if g := r.fragmentation; !r.broad && (model.IsTrue(g.PersistentGap) || model.IsTrue(g.FundingBeyondNormal) ||
		r.Spot.Classification == model.SpotDivergent && model.IsTrue(g.TopSignFlips)) {
		found = found.Set(Fragmented, count(model.IsTrue(f.LocalizedInventoryTransfer), g.GapClosedQuickly))
	}
	for _, c := range []Candidate{
		{State: PerpLedMarkup, Testable: r.oiBeyond || r.oiWithin || r.Derivatives.IncrementalShare != nil},
		{State: absorption, Refuted: refuted, Testable: true},
		{State: LiquidityVacuum, Testable: r.Liquidity.DepthDrop != nil || r.Liquidity.Elasticity.ExcessResponse != nil},
		{State: Fragmented, Refuted: r.broad, Testable: r.Liquidity.Enrichment != nil},
	} {
		c.Support, c.Eligible = found.Get(c.State)
		out.Candidates = append(out.Candidates, c)
	}
	if len(found) == 0 {
		return out, nil
	}
	chosen := slices.MaxFunc(found, func(a, b model.Entry[int]) int {
		return cmp.Or(cmp.Compare(a.Value, b.Value), cmp.Compare(gravity(a.Key), gravity(b.Key)))
	})
	for _, entry := range found {
		if entry.Key != chosen.Key {
			out.Unresolved = append(out.Unresolved, entry.Key)
		}
	}
	out.State, out.Confirmed = chosen.Key, chosen.Key == AbsorptionConfirmed
	return out, model.Ordered[int]{{Key: r.moveOf(chosen.Key), Value: chosen.Value}}
}

func gravity(state string) int {
	return slices.Index([]string{Fragmented, AbsorptionCandidate, AbsorptionConfirmed, PerpLedMarkup, LiquidityVacuum}, state)
}

func (r reading) moveOf(state string) string {
	switch state {
	case PerpLedMarkup:
		return PerpLedChase
	case LiquidityVacuum:
		return LiquidityVacuum
	case AbsorptionConfirmed, AbsorptionCandidate:
		return SpotAbsorption
	}
	if r.fragmentation.Validated {
		return MarketFragmentation
	}
	return Unknown
}

func (r reading) flags(d Divergence) []string {
	flags := []string{}
	marked := r.oiClass(model.OIPriceMarkup) && markedUp(r.oi)
	for _, v := range r.Derivatives.PerVenue {
		c := v.OIChange
		marked = marked || c != nil && c.Class != nil && *c.Class == model.OIPriceMarkup && markedUp(*c)
	}
	if marked {
		flags = append(flags, "PRICE_MARKUP_OI")
	}
	if slices.ContainsFunc(r.Spot.CohortConsistent, func(e model.Entry[bool]) bool { return !e.Value }) {
		flags = append(flags, model.NotCohortConsistent)
	}
	if r.RanUp {
		flags = append(flags, "PRE_EVENT_RUNUP")
	}
	if (d.State == Fragmented || slices.Contains(d.Unresolved, Fragmented)) && !r.fragmentation.Validated {
		flags = append(flags, "FRAGMENTATION_INVESTIGATE")
	}
	return flags
}
